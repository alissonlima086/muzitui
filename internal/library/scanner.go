package library

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dhowden/tag"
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
)

// StorageInterface defines the methods required by Scanner to persist data.
type StorageInterface interface {
	UpsertArtist(name string) (*Artist, error)
	UpsertAlbum(title, artistID, artistName string, year int, coverPath string, isSingle bool) (*Album, error)
	UpsertTrack(track *Track) error
	GetAllTrackPaths() (map[string]int64, error)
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
	TracksSkipped     int
	ErrorsCount       int
}

// Scan walks the given directories, parses audio metadata, and updates storage.
func (s *Scanner) Scan(directories []string, onProgress func(scanned int, currentPath string)) (*ScanResult, error) {
	existingPaths, err := s.storage.GetAllTrackPaths()
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve existing track paths: %w", err)
	}

	result := &ScanResult{}
	var validPaths []string

	for _, rootDir := range directories {
		rootDir = filepath.Clean(rootDir)
		if _, err := os.Stat(rootDir); err != nil {
			result.ErrorsCount++
			continue
		}

		err := filepath.Walk(rootDir, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil || info == nil || info.IsDir() {
				return nil
			}

			ext := strings.ToLower(filepath.Ext(path))
			if !supportedExtensions[ext] {
				return nil
			}

			result.TotalFilesScanned++
			validPaths = append(validPaths, path)

			if onProgress != nil && result.TotalFilesScanned%10 == 0 {
				onProgress(result.TotalFilesScanned, path)
			}

			modTime := info.ModTime().Unix()
			if existingModTime, exists := existingPaths[path]; exists && existingModTime == modTime {
				result.TracksSkipped++
				return nil
			}

			// Parse track
			track, err := s.parseTrackFile(path, info)
			if err != nil {
				result.ErrorsCount++
				return nil
			}

			// Ensure Artist exists
			artist, err := s.storage.UpsertArtist(track.ArtistName)
			if err != nil {
				result.ErrorsCount++
				return nil
			}
			track.ArtistID = artist.ID

			// Ensure Album exists
			album, err := s.storage.UpsertAlbum(track.AlbumTitle, artist.ID, artist.Name, track.Year, track.CoverArtPath, track.IsSingle)
			if err != nil {
				result.ErrorsCount++
				return nil
			}
			track.AlbumID = album.ID

			// Save track
			if err := s.storage.UpsertTrack(track); err != nil {
				result.ErrorsCount++
				return nil
			}

			if _, exists := existingPaths[path]; exists {
				result.TracksUpdated++
			} else {
				result.NewTracksAdded++
			}

			return nil
		})

		if err != nil {
			result.ErrorsCount++
		}
	}

	// Safely clean up removed tracks
	if len(validPaths) > 0 {
		_ = s.storage.DeleteTracksNotIn(validPaths)
	}

	// Update aggregated statistics
	_ = s.storage.UpdateAlbumAndArtistCounts()

	return result, nil
}

func (s *Scanner) parseTrackFile(path string, info os.FileInfo) (*Track, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	track := &Track{
		Path:    path,
		Format:  strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
		Size:    info.Size(),
		ModTime: info.ModTime().Unix(),
	}

	// Read audio tags
	m, err := tag.ReadFrom(f)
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
	if track.Format == "flac" {
		_, _ = f.Seek(0, io.SeekStart)
		if dur, err := getFLACDuration(f); err == nil && dur > 0 {
			track.Duration = dur
		}
	}

	return track, nil
}

func (s *Scanner) saveCoverData(data []byte, ext string) string {
	if s.coverCacheDir == "" || len(data) == 0 {
		return ""
	}
	hash := sha256.Sum256(data)
	hashStr := hex.EncodeToString(hash[:])[:16]
	if ext == "" {
		ext = "jpg"
	}
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	filePath := filepath.Join(s.coverCacheDir, fmt.Sprintf("%s.%s", hashStr, ext))

	if _, err := os.Stat(filePath); err == nil {
		return filePath
	}

	_ = os.MkdirAll(s.coverCacheDir, 0755)
	if err := os.WriteFile(filePath, data, 0644); err != nil {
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
		if _, err := os.Stat(full); err == nil {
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
