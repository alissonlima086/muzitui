package library

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dhowden/tag"

	"music/internal/localfile"
)

var (
	supportedExtensions = map[string]bool{
		".flac": true,
		".mp3":  true,
		".ogg":  true,
		".m4a":  true,
		".opus": true,
		".wav":  true,
	}

	trackPrefixRegex = regexp.MustCompile(`^(\d+)[\s._-]+(.+)$`)

	featRegex = regexp.MustCompile(`(?i)\s+[\(\[]?(?:feat\.?|ft\.?|featuring)\b.*$`)
)

const (
	maxEmbeddedCoverBytes = 20 << 20
	maxMetadataReadBytes  = 32 << 20
	maxMetadataReadCalls  = 32_768
)

// DeterminePrimaryArtist resolves the main artist for grouping and album association.
// 1. Prioritizes AlbumArtist if present (and not a generic "Various Artists" placeholder).
// 2. Extracts primary artist by stripping featured performers (feat., ft., featuring).
func DeterminePrimaryArtist(albumArtist, trackArtist string) string {
	candidate := strings.TrimSpace(albumArtist)
	if candidate == "" || strings.EqualFold(candidate, "Various Artists") || strings.EqualFold(candidate, "Vários Artistas") {
		candidate = strings.TrimSpace(trackArtist)
	}
	if candidate == "" {
		return "Desconhecido"
	}

	cleaned := candidate
	if loc := featRegex.FindStringIndex(cleaned); loc != nil {
		cleaned = strings.TrimSpace(cleaned[:loc[0]])
	}

	if cleaned != "" {
		return cleaned
	}
	return candidate
}

// StorageInterface defines the methods required by Scanner to persist data.
type StorageInterface interface {
	UpsertArtist(name string) (*Artist, error)
	UpsertAlbum(title, artistID, artistName string, year int, coverPath string, isSingle bool) (*Album, error)
	UpsertTrack(track *Track) error
	GetAllTrackPaths() (map[string]TrackFileInfo, error)
	SyncTrackAvailability(validPaths []string) error
	DeleteTracksNotIn(validPaths []string) error
	UpdateAlbumAndArtistCounts() error
}

// Scanner scans local directories for audio files and updates the database.
type Scanner struct {
	storage       StorageInterface
	coverCacheDir string
}

// NewScanner creates a new Scanner.
func NewScanner(storage StorageInterface, coverCacheDir string) *Scanner {
	return &Scanner{
		storage:       storage,
		coverCacheDir: coverCacheDir,
	}
}

// ScanResult contains metrics about a library scan run.
type ScanResult struct {
	TotalFilesScanned int
	NewTracksAdded    int
	TracksUpdated     int
	TracksMoved       int
	TracksSkipped     int
	ErrorsCount       int
	BatchesCommitted  int
	Issues            []ScanIssue
}

// ScanIssue identifies the exact path and stage that failed during a scan.
type ScanIssue struct {
	Path  string
	Stage string
	Error string
}

func (r *ScanResult) addIssue(path, stage string, err error) {
	r.ErrorsCount++
	r.Issues = append(r.Issues, ScanIssue{Path: path, Stage: stage, Error: err.Error()})
}

type scanBatchStorage interface {
	ApplyScanBatch(tracks []*Track) error
}

type scanFinalizer interface {
	FinalizeScan(validPaths []string) error
}

type scanFile struct {
	path string
	info os.FileInfo
}

// Scan walks the given directories, parses audio metadata, and updates storage.
func (s *Scanner) Scan(directories []string, onProgress func(scanned int, currentPath string)) (*ScanResult, error) {
	return s.ScanContext(context.Background(), directories, onProgress)
}

// ScanContext scans the library and aborts safely when the context is
// canceled. Availability is not reconciled for an interrupted root.
func (s *Scanner) ScanContext(ctx context.Context, directories []string, onProgress func(scanned int, currentPath string)) (*ScanResult, error) {
	existingPaths, err := s.storage.GetAllTrackPaths()
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve existing track paths: %w", err)
	}

	result := &ScanResult{}
	var files []scanFile
	var validPaths []string
	var reliableRoots []string

	for _, rootDir := range directories {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		rootDir = filepath.Clean(rootDir)
		if info, err := os.Lstat(rootDir); err != nil || !info.IsDir() {
			if err == nil {
				err = fmt.Errorf("library root must be a real directory")
			}
			result.addIssue(rootDir, "root", err)
			continue
		}

		rootReliable := true
		err := filepath.Walk(rootDir, func(path string, info os.FileInfo, walkErr error) error {
			if err := ctx.Err(); err != nil {
				rootReliable = false
				return err
			}
			if walkErr != nil {
				rootReliable = false
				result.addIssue(path, "walk", walkErr)
				return nil
			}
			if info == nil || !info.Mode().IsRegular() {
				return nil
			}

			ext := strings.ToLower(filepath.Ext(path))
			if !supportedExtensions[ext] {
				return nil
			}

			result.TotalFilesScanned++
			validPaths = append(validPaths, path)
			files = append(files, scanFile{path: path, info: info})

			if onProgress != nil && result.TotalFilesScanned%10 == 0 {
				onProgress(result.TotalFilesScanned, path)
			}

			return nil
		})

		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.addIssue(rootDir, "walk", err)
			rootReliable = false
		}
		if rootReliable {
			reliableRoots = append(reliableRoots, rootDir)
		}
	}

	validSet := make(map[string]bool, len(validPaths))
	for _, path := range validPaths {
		validSet[path] = true
	}
	type fingerprintMatch struct {
		path string
		info TrackFileInfo
	}
	existingByFingerprint := make(map[string]fingerprintMatch)
	existingByMBID := make(map[string]fingerprintMatch)
	for path, info := range existingPaths {
		if info.Fingerprint != "" {
			existingByFingerprint[info.Fingerprint] = fingerprintMatch{path: path, info: info}
		}
		if info.MusicBrainzTrackID != "" {
			existingByMBID[strings.ToLower(info.MusicBrainzTrackID)] = fingerprintMatch{path: path, info: info}
		}
	}

	batchStore, supportsBatch := s.storage.(scanBatchStorage)
	const batchSize = 100
	batch := make([]*Track, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := batchStore.ApplyScanBatch(batch); err != nil {
			return err
		}
		result.BatchesCommitted++
		batch = batch[:0]
		return nil
	}

	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		existing, exists := existingPaths[file.path]
		if exists && existing.ModTime == file.info.ModTime().Unix() && existing.Size == file.info.Size() && (existing.Fingerprint != "" || !supportsBatch) {
			result.TracksSkipped++
			continue
		}
		track, err := s.parseTrackFile(file.path, file.info)
		if err != nil {
			result.addIssue(file.path, "metadata", err)
			continue
		}
		if exists {
			track.ID = existing.ID
			result.TracksUpdated++
		} else if match, ok := existingByMBID[strings.ToLower(track.MusicBrainzTrackID)]; track.MusicBrainzTrackID != "" && ok && !validSet[match.path] {
			track.ID = match.info.ID
			result.TracksMoved++
		} else if match, ok := existingByFingerprint[track.Fingerprint]; track.Fingerprint != "" && ok && !validSet[match.path] {
			track.ID = match.info.ID
			result.TracksMoved++
		} else {
			result.NewTracksAdded++
		}

		if supportsBatch {
			batch = append(batch, track)
			if len(batch) >= batchSize {
				if err := flush(); err != nil {
					result.addIssue(file.path, "batch_commit", err)
					return result, fmt.Errorf("failed to commit scan batch: %w", err)
				}
			}
			continue
		}

		primaryArtist := DeterminePrimaryArtist(track.AlbumArtist, track.ArtistName)
		artist, err := s.storage.UpsertArtist(primaryArtist)
		if err != nil {
			result.addIssue(file.path, "artist", err)
			continue
		}
		track.ArtistID = artist.ID
		album, err := s.storage.UpsertAlbum(track.AlbumTitle, artist.ID, artist.Name, track.Year, track.CoverArtPath, track.IsSingle)
		if err != nil {
			result.addIssue(file.path, "album", err)
			continue
		}
		track.AlbumID = album.ID
		if err := s.storage.UpsertTrack(track); err != nil {
			result.addIssue(file.path, "track", err)
		}
	}
	if supportsBatch {
		if err := flush(); err != nil {
			result.addIssue("", "batch_commit", err)
			return result, fmt.Errorf("failed to commit final scan batch: %w", err)
		}
	}

	// Reconcile only roots that were walked without errors. Existing tracks from
	// unavailable, unconfigured, or partially unreadable roots retain their
	// previous availability state.
	reconciledPaths := append([]string(nil), validPaths...)
	for existingPath := range existingPaths {
		if !pathUnderAnyRoot(existingPath, reliableRoots) {
			reconciledPaths = append(reconciledPaths, existingPath)
		}
	}
	if finalizer, ok := s.storage.(scanFinalizer); ok {
		if err := finalizer.FinalizeScan(reconciledPaths); err != nil {
			result.addIssue("", "finalize", err)
			return result, fmt.Errorf("failed to finalize scan: %w", err)
		}
	} else {
		if err := s.storage.SyncTrackAvailability(reconciledPaths); err != nil {
			return result, fmt.Errorf("failed to reconcile track availability: %w", err)
		}
		if err := s.storage.UpdateAlbumAndArtistCounts(); err != nil {
			return result, fmt.Errorf("failed to update library counts: %w", err)
		}
	}

	return result, nil
}

func pathUnderAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (s *Scanner) parseTrackFile(path string, info os.FileInfo) (*Track, error) {
	f, err := localfile.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("%q changed during the library scan", path)
	}
	info = opened

	track := &Track{
		Path:        path,
		Format:      strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
		Size:        info.Size(),
		ModTime:     info.ModTime().Unix(),
		IsAvailable: true,
	}
	if fingerprint, err := fingerprintFile(f, info.Size()); err == nil {
		track.Fingerprint = fingerprint
	}
	_, _ = f.Seek(0, io.SeekStart)

	// Read audio tags
	m, err := tag.ReadFrom(&metadataReader{ReadSeeker: f, remaining: maxMetadataReadBytes})
	if err == nil && m != nil {
		track.Title = strings.TrimSpace(m.Title())
		track.ArtistName = strings.TrimSpace(m.Artist())
		track.AlbumTitle = strings.TrimSpace(m.Album())
		track.AlbumArtist = strings.TrimSpace(m.AlbumArtist())
		track.Year = m.Year()
		trackNum, _ := m.Track()
		track.TrackNumber = trackNum
		discNum, _ := m.Disc()
		if discNum == 0 {
			discNum = 1
		}
		track.DiscNumber = discNum

		// Read MusicBrainz IDs from raw tags
		raw := m.Raw()
		track.MusicBrainzTrackID = getRawString(raw, "musicbrainz_trackid")
		track.MusicBrainzArtistID = getRawString(raw, "musicbrainz_artistid")
		track.MusicBrainzAlbumID = getRawString(raw, "musicbrainz_albumid")
		track.MusicBrainzReleaseGroupID = getRawString(raw, "musicbrainz_releasegroupid")

		// Check for single flag in tags
		relType := strings.ToLower(getRawString(raw, "releasetype"))
		if relType == "single" {
			track.IsSingle = true
		}

		// Extract embedded picture if present
		if pic := m.Picture(); pic != nil && len(pic.Data) > 0 {
			coverPath := s.saveCoverData(pic.Data, pic.Ext)
			if coverPath != "" {
				track.CoverArtPath = coverPath
			}
		}
	}

	// Fallbacks for missing tags
	fileName := filepath.Base(path)
	nameWithoutExt := strings.TrimSuffix(fileName, filepath.Ext(path))

	if track.Title == "" {
		matches := trackPrefixRegex.FindStringSubmatch(nameWithoutExt)
		if len(matches) == 3 {
			if track.TrackNumber == 0 {
				track.TrackNumber, _ = strconv.Atoi(matches[1])
			}
			track.Title = strings.TrimSpace(matches[2])
		} else {
			track.Title = nameWithoutExt
		}
	}

	dir := filepath.Dir(path)
	if track.AlbumTitle == "" {
		track.AlbumTitle = filepath.Base(dir)
	}

	if track.ArtistName == "" {
		if track.AlbumArtist != "" {
			track.ArtistName = track.AlbumArtist
		} else {
			// Try grandparent folder
			parentDir := filepath.Dir(dir)
			if parentDir != "" && parentDir != "." && parentDir != "/" {
				track.ArtistName = filepath.Base(parentDir)
			} else {
				track.ArtistName = "Artista Desconhecido"
			}
		}
	}

	// Fallback for cover: folder image
	if track.CoverArtPath == "" {
		folderCover := findFolderCover(dir)
		if folderCover != "" {
			track.CoverArtPath = folderCover
		}
	}

	// Calculate audio duration
	switch track.Format {
	case "flac":
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getFLACDuration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	case "mp3":
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getMP3Duration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	case "wav":
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getWAVDuration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	case "ogg", "opus":
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getOggDuration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	case "m4a":
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getM4ADuration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	}

	return track, nil
}

// metadataReader bounds both bytes and parser work, including recursive reads in MP4 containers.
type metadataReader struct {
	io.ReadSeeker
	remaining int
	readCalls int
}

func (r *metadataReader) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if r.remaining == 0 || r.readCalls >= maxMetadataReadCalls {
		return 0, fmt.Errorf("audio metadata exceeds read limit")
	}
	r.readCalls++
	n, err := r.ReadSeeker.Read(buffer[:min(len(buffer), r.remaining)])
	r.remaining -= n
	return n, err
}

func fingerprintFile(r io.ReadSeeker, size int64) (string, error) {
	if size < 0 {
		return "", fmt.Errorf("invalid file size")
	}
	h := sha256.New()
	var sizeBytes [8]byte
	binary.BigEndian.PutUint64(sizeBytes[:], uint64(size))
	_, _ = h.Write(sizeBytes[:])
	const sampleSize = int64(64 << 10)
	first := sampleSize
	if size < first {
		first = size
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.CopyN(h, r, first); err != nil && err != io.EOF {
		return "", err
	}
	if size > sampleSize {
		start := size - sampleSize
		if start < first {
			start = first
		}
		if _, err := r.Seek(start, io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.Copy(h, io.LimitReader(r, sampleSize)); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func getWAVDuration(r io.ReadSeeker) (float64, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, err
	}
	if string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return 0, fmt.Errorf("not a wav")
	}
	var byteRate uint32
	var dataSize uint32
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(r, chunk[:]); err != nil {
			break
		}
		size := binary.LittleEndian.Uint32(chunk[4:])
		switch string(chunk[:4]) {
		case "fmt ":
			if size < 16 {
				return 0, fmt.Errorf("invalid wav fmt chunk")
			}
			buf := make([]byte, 16)
			if _, err := io.ReadFull(r, buf); err != nil {
				return 0, err
			}
			byteRate = binary.LittleEndian.Uint32(buf[8:12])
			_, _ = r.Seek(int64(size)-16+int64(size%2), io.SeekCurrent)
		case "data":
			dataSize = size
			_, _ = r.Seek(int64(size)+int64(size%2), io.SeekCurrent)
		default:
			_, _ = r.Seek(int64(size)+int64(size%2), io.SeekCurrent)
		}
		if byteRate > 0 && dataSize > 0 {
			return float64(dataSize) / float64(byteRate), nil
		}
	}
	return 0, fmt.Errorf("wav duration metadata not found")
}

func getOggDuration(r io.ReadSeeker) (float64, error) {
	var sampleRate uint32
	var preSkip uint16
	var lastGranule uint64
	for {
		var header [27]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return 0, err
		}
		if string(header[:4]) != "OggS" {
			return 0, fmt.Errorf("invalid ogg page")
		}
		segmentCount := int(header[26])
		segments := make([]byte, segmentCount)
		if _, err := io.ReadFull(r, segments); err != nil {
			return 0, err
		}
		payloadSize := 0
		for _, segment := range segments {
			payloadSize += int(segment)
		}
		payload := make([]byte, payloadSize)
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, err
		}
		granule := binary.LittleEndian.Uint64(header[6:14])
		if granule != ^uint64(0) {
			lastGranule = granule
		}
		if sampleRate == 0 {
			if len(payload) >= 12 && string(payload[:8]) == "OpusHead" {
				sampleRate = 48000
				preSkip = binary.LittleEndian.Uint16(payload[10:12])
			} else if len(payload) >= 16 && payload[0] == 1 && string(payload[1:7]) == "vorbis" {
				sampleRate = binary.LittleEndian.Uint32(payload[12:16])
			}
		}
	}
	if sampleRate == 0 || lastGranule <= uint64(preSkip) {
		return 0, fmt.Errorf("ogg duration metadata not found")
	}
	return float64(lastGranule-uint64(preSkip)) / float64(sampleRate), nil
}

func getM4ADuration(r io.ReadSeeker) (float64, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	moovStart, moovEnd, err := findMP4Box(r, 0, end, "moov")
	if err != nil {
		return 0, err
	}
	mvhdStart, _, err := findMP4Box(r, moovStart, moovEnd, "mvhd")
	if err != nil {
		return 0, err
	}
	if _, err := r.Seek(mvhdStart, io.SeekStart); err != nil {
		return 0, err
	}
	var version [4]byte
	if _, err := io.ReadFull(r, version[:]); err != nil {
		return 0, err
	}
	if version[0] == 1 {
		var data [28]byte
		if _, err := io.ReadFull(r, data[:]); err != nil {
			return 0, err
		}
		timescale := binary.BigEndian.Uint32(data[16:20])
		duration := binary.BigEndian.Uint64(data[20:28])
		if timescale == 0 {
			return 0, fmt.Errorf("invalid m4a timescale")
		}
		return float64(duration) / float64(timescale), nil
	}
	var data [16]byte
	if _, err := io.ReadFull(r, data[:]); err != nil {
		return 0, err
	}
	timescale := binary.BigEndian.Uint32(data[8:12])
	duration := binary.BigEndian.Uint32(data[12:16])
	if timescale == 0 {
		return 0, fmt.Errorf("invalid m4a timescale")
	}
	return float64(duration) / float64(timescale), nil
}

func findMP4Box(r io.ReadSeeker, start, end int64, target string) (int64, int64, error) {
	for offset := start; offset+8 <= end; {
		if _, err := r.Seek(offset, io.SeekStart); err != nil {
			return 0, 0, err
		}
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return 0, 0, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		headerSize := int64(8)
		if size == 1 {
			var extended [8]byte
			if _, err := io.ReadFull(r, extended[:]); err != nil {
				return 0, 0, err
			}
			size = int64(binary.BigEndian.Uint64(extended[:]))
			headerSize = 16
		} else if size == 0 {
			size = end - offset
		}
		if size < headerSize || offset+size > end {
			return 0, 0, fmt.Errorf("invalid mp4 box")
		}
		if string(header[4:8]) == target {
			return offset + headerSize, offset + size, nil
		}
		offset += size
	}
	return 0, 0, fmt.Errorf("mp4 box %s not found", target)
}

func (s *Scanner) saveCoverData(data []byte, ext string) string {
	if s.coverCacheDir == "" || len(data) == 0 || len(data) > maxEmbeddedCoverBytes {
		return ""
	}
	hash := sha256.Sum256(data)
	hashStr := hex.EncodeToString(hash[:])[:16]
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	if ext == "" || len(ext) > 8 || strings.ContainsFunc(ext, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		ext = "jpg"
	}
	filePath := filepath.Join(s.coverCacheDir, fmt.Sprintf("%s.%s", hashStr, ext))

	if info, err := os.Lstat(filePath); err == nil && info.Mode().IsRegular() {
		return filePath
	}

	_ = os.MkdirAll(s.coverCacheDir, 0700)
	if err := localfile.ReplacePrivate(filePath, data); err != nil {
		return ""
	}
	return filePath
}

func findFolderCover(dir string) string {
	candidates := []string{
		"Cover.jpg", "cover.jpg", "Cover.png", "cover.png",
		"folder.jpg", "Folder.jpg", "folder.png", "Folder.png",
		"front.jpg", "Front.jpg", "front.png", "Front.png",
	}
	for _, c := range candidates {
		full := filepath.Join(dir, c)
		if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() {
			return full
		}
	}
	return ""
}

func getFLACDuration(r io.ReadSeeker) (float64, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return 0, err
	}
	if string(magic[:]) != "fLaC" {
		return 0, fmt.Errorf("not a flac")
	}

	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, err
	}
	if (header[0] & 0x7F) != 0 {
		return 0, fmt.Errorf("not streaminfo")
	}

	var streamInfo [34]byte
	if _, err := io.ReadFull(r, streamInfo[:]); err != nil {
		return 0, err
	}

	sr := uint32(streamInfo[10])<<12 | uint32(streamInfo[11])<<4 | uint32(streamInfo[12])>>4
	totalSamples := uint64(streamInfo[13]&0x0F)<<32 |
		uint64(streamInfo[14])<<24 |
		uint64(streamInfo[15])<<16 |
		uint64(streamInfo[16])<<8 |
		uint64(streamInfo[17])

	if sr == 0 {
		return 0, fmt.Errorf("invalid sample rate")
	}
	return float64(totalSamples) / float64(sr), nil
}

func getRawString(raw map[string]interface{}, key string) string {
	if raw == nil {
		return ""
	}
	// Case-insensitive lookup
	for k, v := range raw {
		if strings.EqualFold(k, key) {
			if s, ok := v.(string); ok {
				return strings.TrimSpace(s)
			}
			return fmt.Sprintf("%v", v)
		}
	}
	return ""
}

var (
	mp3Bitrates = map[string][]int{
		"v1l3": {0, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 160000, 192000, 224000, 256000, 320000, 0},
		"v2l3": {0, 8000, 16000, 24000, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 144000, 160000, 0},
	}
	mp3SampleRates = map[int][]int{
		1:  {44100, 48000, 32000},
		2:  {22050, 24000, 16000},
		25: {11025, 12000, 8000},
	}
)

func getMP3Duration(r io.ReadSeeker) (float64, error) {
	_, err := r.Seek(0, io.SeekStart)
	if err != nil {
		return 0, err
	}

	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	_, _ = r.Seek(0, io.SeekStart)

	var id3Header [10]byte
	if _, err := io.ReadFull(r, id3Header[:]); err != nil {
		return 0, err
	}

	audioStart := int64(0)
	if string(id3Header[:3]) == "ID3" {
		tagSize := int64(id3Header[6])<<21 | int64(id3Header[7])<<14 | int64(id3Header[8])<<7 | int64(id3Header[9])
		audioStart = 10 + tagSize
	}

	audioEnd := size
	if size > 128 {
		_, _ = r.Seek(size-128, io.SeekStart)
		var id3v1 [3]byte
		if _, err := io.ReadFull(r, id3v1[:]); err == nil && string(id3v1[:]) == "TAG" {
			audioEnd -= 128
		}
	}

	_, _ = r.Seek(audioStart, io.SeekStart)
	buf := make([]byte, 8192)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return 0, err
	}
	buf = buf[:n]

	for i := 0; i < len(buf)-4; i++ {
		if buf[i] == 0xFF && (buf[i+1]&0xE0) == 0xE0 {
			h := binary.BigEndian.Uint32(buf[i : i+4])
			vBits := (h >> 19) & 3
			var ver int
			switch vBits {
			case 0:
				ver = 25
			case 2:
				ver = 2
			case 3:
				ver = 1
			default:
				continue
			}

			lBits := (h >> 17) & 3
			var layer int
			switch lBits {
			case 1:
				layer = 3
			case 2:
				layer = 2
			case 3:
				layer = 1
			default:
				continue
			}

			brIdx := (h >> 12) & 0x0F
			srIdx := (h >> 10) & 0x03
			if brIdx == 0 || brIdx == 15 || srIdx == 3 {
				continue
			}

			srList := mp3SampleRates[ver]
			if int(srIdx) >= len(srList) {
				continue
			}
			sr := srList[srIdx]

			key := "v2l3"
			if ver == 1 {
				key = "v1l3"
			}
			brList := mp3Bitrates[key]
			if int(brIdx) >= len(brList) {
				continue
			}
			br := brList[brIdx]

			channelMode := (h >> 6) & 3
			samplesPerFrame := 1152
			if ver != 1 {
				samplesPerFrame = 576
			}
			if layer == 1 {
				samplesPerFrame = 384
			}

			xingOffset := 32
			if ver == 1 {
				if channelMode == 3 {
					xingOffset = 17
				} else {
					xingOffset = 32
				}
			} else {
				if channelMode == 3 {
					xingOffset = 9
				} else {
					xingOffset = 17
				}
			}

			headerStart := i + 4 + xingOffset
			if headerStart+12 <= len(buf) {
				tagStr := string(buf[headerStart : headerStart+4])
				if tagStr == "Xing" || tagStr == "Info" {
					flags := binary.BigEndian.Uint32(buf[headerStart+4 : headerStart+8])
					if flags&1 != 0 {
						totalFrames := binary.BigEndian.Uint32(buf[headerStart+8 : headerStart+12])
						duration := float64(totalFrames) * float64(samplesPerFrame) / float64(sr)
						return duration, nil
					}
				}
			}

			vbriStart := i + 4 + 32
			if vbriStart+26 <= len(buf) {
				if string(buf[vbriStart:vbriStart+4]) == "VBRI" {
					totalFrames := binary.BigEndian.Uint32(buf[vbriStart+14 : vbriStart+18])
					duration := float64(totalFrames) * float64(samplesPerFrame) / float64(sr)
					return duration, nil
				}
			}

			if br > 0 {
				audioSize := audioEnd - (audioStart + int64(i))
				if audioSize > 0 {
					duration := float64(audioSize*8) / float64(br)
					return duration, nil
				}
			}
		}
	}

	return 0, fmt.Errorf("unable to determine mp3 duration")
}
