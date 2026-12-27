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

	discFolderRegex = regexp.MustCompile(`(?i)^(?:cd|disc|disk|disco)\s*0*\d+$`)
)

const (
	maxEmbeddedCoverBytes = 20 << 20
	maxMetadataReadBytes  = 32 << 20
	maxMetadataReadCalls  = 32_768
)

// IsVariousArtists reports whether name is a generic compilation album-artist placeholder.
func IsVariousArtists(name string) bool {
	trimmed := strings.TrimSpace(name)
	return strings.EqualFold(trimmed, "Various Artists") ||
		strings.EqualFold(trimmed, "Vários Artistas") ||
		strings.EqualFold(trimmed, "Varios Artistas")
}

// NormalizeAlbumTitle normalizes an album title for canonical album grouping.
func NormalizeAlbumTitle(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return "sem álbum"
	}
	return strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
}

func isUntaggedAlbumTitle(normTitle string) bool {
	return normTitle == "sem álbum" || normTitle == "sem album"
}

// AlbumDirectory returns the canonical album directory for a track path,
// collapsing trailing disc subdirectories (e.g., "CD1", "Disc 2") into their parent.
func AlbumDirectory(trackPath string) string {
	trackPath = strings.TrimSpace(trackPath)
	if trackPath == "" {
		return ""
	}
	dir := filepath.Clean(filepath.Dir(trackPath))
	if dir == "." || dir == string(filepath.Separator) {
		return dir
	}
	base := filepath.Base(dir)
	if discFolderRegex.MatchString(base) {
		parent := filepath.Dir(dir)
		if parent != "" && parent != "." {
			dir = parent
		}
	}
	return dir
}

// IsCompilationTrack reports whether the track carries a compilation flag or Various Artists album artist.
func IsCompilationTrack(t *Track) bool {
	if t == nil {
		return false
	}
	return t.IsCompilation || IsVariousArtists(t.AlbumArtist)
}

// AlbumCanonicalKey computes the stable canonical grouping key for a track's album.
// Priority: MusicBrainzAlbumID -> (album directory, normalized title) -> compilation/artist fallback.
// Untagged ("Sem Álbum") tracks in the same folder without compilation metadata remain separated by primary artist.
func AlbumCanonicalKey(t *Track) string {
	if t == nil {
		return ""
	}
	if mbID := strings.TrimSpace(t.MusicBrainzAlbumID); mbID != "" {
		return "mb:" + strings.ToLower(mbID)
	}

	normTitle := NormalizeAlbumTitle(t.AlbumTitle)
	isComp := IsCompilationTrack(t)
	if dir := AlbumDirectory(t.Path); dir != "" {
		if isUntaggedAlbumTitle(normTitle) && !isComp {
			primary := DeterminePrimaryArtist(t.AlbumArtist, t.ArtistName)
			return "dir:" + dir + "\x00" + normTitle + "\x00" + strings.ToLower(primary)
		}
		return "dir:" + dir + "\x00" + normTitle
	}

	if isComp && !isUntaggedAlbumTitle(normTitle) {
		return "comp:" + normTitle
	}
	primary := DeterminePrimaryArtist(t.AlbumArtist, t.ArtistName)
	return "artist:" + strings.ToLower(primary) + "\x00" + normTitle
}

// DeterminePrimaryArtist resolves the main artist for grouping and album association.
// 1. Prioritizes AlbumArtist if present (and not a generic "Various Artists" placeholder).
// 2. Extracts primary artist by stripping featured performers (feat., ft., featuring).
func DeterminePrimaryArtist(albumArtist, trackArtist string) string {
	candidate := strings.TrimSpace(albumArtist)
	if candidate == "" || IsVariousArtists(candidate) {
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

		// Check for single / compilation flags in tags
		relType := strings.ToLower(getRawString(raw, "releasetype"))
		if relType == "single" {
			track.IsSingle = true
		}
		track.IsCompilation = isCompilationRaw(raw) || IsVariousArtists(track.AlbumArtist)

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

func isCompilationRaw(raw map[string]interface{}) bool {
	for _, key := range []string{"compilation", "tcmp", "cpil", "itunescompilation"} {
		val := strings.TrimSpace(getRawString(raw, key))
		if val == "1" || strings.EqualFold(val, "true") || strings.EqualFold(val, "yes") {
			return true
		}
	}
	return false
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
