package library

import (
	"os"
	"path/filepath"
	"testing"
)

type mockStorage struct {
	artists       map[string]*Artist
	albums        map[string]*Album
	tracks        map[string]*Track
	existingPaths map[string]int64
}

func newMockStorage() *mockStorage {
	return &mockStorage{
		artists:       make(map[string]*Artist),
		albums:        make(map[string]*Album),
		tracks:        make(map[string]*Track),
		existingPaths: make(map[string]int64),
	}
}

func (m *mockStorage) UpsertArtist(name string) (*Artist, error) {
	if a, exists := m.artists[name]; exists {
		return a, nil
	}
	a := &Artist{ID: "art-" + name, Name: name}
	m.artists[name] = a
	return a, nil
}

func (m *mockStorage) UpsertAlbum(title, artistID, artistName string, year int, coverPath string, isSingle bool) (*Album, error) {
	key := artistID + ":" + title
	if alb, exists := m.albums[key]; exists {
		return alb, nil
	}
	alb := &Album{ID: "alb-" + key, Title: title, ArtistID: artistID, ArtistName: artistName, Year: year, CoverArtPath: coverPath, IsSingle: isSingle}
	m.albums[key] = alb
	return alb, nil
}

func (m *mockStorage) UpsertTrack(track *Track) error {
	m.tracks[track.Path] = track
	m.existingPaths[track.Path] = track.ModTime
	return nil
}

func (m *mockStorage) GetAllTrackPaths() (map[string]int64, error) {
	res := make(map[string]int64)
	for k, v := range m.existingPaths {
		res[k] = v
	}
	return res, nil
}

func (m *mockStorage) DeleteTracksNotIn(validPaths []string) error {
	valid := make(map[string]bool)
	for _, p := range validPaths {
		valid[p] = true
	}
	for p := range m.tracks {
		if !valid[p] {
			delete(m.tracks, p)
			delete(m.existingPaths, p)
		}
	}
	return nil
}

func (m *mockStorage) UpdateAlbumAndArtistCounts() error {
	return nil
}

func TestScannerWithFallbackFilename(t *testing.T) {
	tmpDir := t.TempDir()
	coverCacheDir := filepath.Join(tmpDir, "covers")
	musicDir := filepath.Join(tmpDir, "Music", "ArtistName", "AlbumName")
	if err := os.MkdirAll(musicDir, 0755); err != nil {
		t.Fatalf("failed to create music dir: %v", err)
	}

	// Create dummy audio file without tags
	fakeTrackPath := filepath.Join(musicDir, "01. Test Song.mp3")
	if err := os.WriteFile(fakeTrackPath, []byte("fake-mp3-audio-content"), 0644); err != nil {
		t.Fatalf("failed to create fake track: %v", err)
	}

	// Create dummy cover
	coverPath := filepath.Join(musicDir, "Cover.jpg")
	if err := os.WriteFile(coverPath, []byte("fake-cover-image"), 0644); err != nil {
		t.Fatalf("failed to create fake cover: %v", err)
	}

	st := newMockStorage()
	scanner := NewScanner(st, coverCacheDir)

	result, err := scanner.Scan([]string{filepath.Join(tmpDir, "Music")}, nil)
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}

	if result.TotalFilesScanned != 1 {
		t.Errorf("expected 1 file scanned, got %d", result.TotalFilesScanned)
	}
	if result.NewTracksAdded != 1 {
		t.Errorf("expected 1 new track, got %d", result.NewTracksAdded)
	}

	track := st.tracks[fakeTrackPath]
	if track == nil {
		t.Fatalf("track not found in storage")
	}
	if track.Title != "Test Song" {
		t.Errorf("expected title 'Test Song', got '%s'", track.Title)
	}
	if track.TrackNumber != 1 {
		t.Errorf("expected track number 1, got %d", track.TrackNumber)
	}
	if track.AlbumTitle != "AlbumName" {
		t.Errorf("expected album 'AlbumName', got '%s'", track.AlbumTitle)
	}
	if track.CoverArtPath != coverPath {
		t.Errorf("expected cover path '%s', got '%s'", coverPath, track.CoverArtPath)
	}

	// Test incremental scan: second scan should skip unchanged track
	result2, err := scanner.Scan([]string{filepath.Join(tmpDir, "Music")}, nil)
	if err != nil {
		t.Fatalf("second scan failed: %v", err)
	}
	if result2.TracksSkipped != 1 {
		t.Errorf("expected 1 track skipped on incremental scan, got %d", result2.TracksSkipped)
	}
}

func TestScannerRealXandriaIfPresent(t *testing.T) {
	xandriaDir := "/mnt/hd/Music/Xandria/2003 - Kill the sun"
	if _, err := os.Stat(xandriaDir); err != nil {
		t.Skip("skipping real files test: /mnt/hd/Music not mounted")
	}

	tmpDir := t.TempDir()
	coverCacheDir := filepath.Join(tmpDir, "covers")
	st := newMockStorage()
	scanner := NewScanner(st, coverCacheDir)

	res, err := scanner.Scan([]string{xandriaDir}, nil)
	if err != nil {
		t.Fatalf("failed scanning real Xandria: %v", err)
	}
	if res.TotalFilesScanned != 10 {
		t.Errorf("expected 10 tracks for Kill the sun, got %d", res.TotalFilesScanned)
	}

	artist := st.artists["Xandria"]
	if artist == nil {
		t.Errorf("expected artist Xandria")
	}
}
