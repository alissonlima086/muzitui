package library

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestDurationsForWAVOggOpusAndM4A(t *testing.T) {
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(36+176400))
	wav.WriteString("WAVEfmt ")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(16))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(1))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(2))
	_ = binary.Write(&wav, binary.LittleEndian, uint32(44100))
	_ = binary.Write(&wav, binary.LittleEndian, uint32(176400))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(4))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(16))
	wav.WriteString("data")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(176400))
	wav.Write(make([]byte, 176400))
	if duration, err := getWAVDuration(bytes.NewReader(wav.Bytes())); err != nil || duration != 1 {
		t.Fatalf("wav duration=%v err=%v", duration, err)
	}

	opusPage := makeOggPage(0, append([]byte("OpusHead\x01\x02"), []byte{0x38, 0x01}...))
	opusPage = append(opusPage, makeOggPage(48312, []byte{0})...)
	if duration, err := getOggDuration(bytes.NewReader(opusPage)); err != nil || duration != 1 {
		t.Fatalf("opus duration=%v err=%v", duration, err)
	}
	vorbisHeader := make([]byte, 16)
	vorbisHeader[0] = 1
	copy(vorbisHeader[1:7], "vorbis")
	binary.LittleEndian.PutUint32(vorbisHeader[12:16], 44100)
	vorbisPages := append(makeOggPage(0, vorbisHeader), makeOggPage(88200, []byte{0})...)
	if duration, err := getOggDuration(bytes.NewReader(vorbisPages)); err != nil || duration != 2 {
		t.Fatalf("vorbis duration=%v err=%v", duration, err)
	}

	mvhdPayload := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhdPayload[12:16], 1000)
	binary.BigEndian.PutUint32(mvhdPayload[16:20], 2500)
	mvhd := mp4Box("mvhd", mvhdPayload)
	m4a := mp4Box("moov", mvhd)
	if duration, err := getM4ADuration(bytes.NewReader(m4a)); err != nil || duration != 2.5 {
		t.Fatalf("m4a duration=%v err=%v", duration, err)
	}
}

func makeOggPage(granule uint64, payload []byte) []byte {
	header := make([]byte, 28)
	copy(header, "OggS")
	binary.LittleEndian.PutUint64(header[6:14], granule)
	header[26] = 1
	header[27] = byte(len(payload))
	return append(header, payload...)
}

func mp4Box(kind string, payload []byte) []byte {
	box := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], kind)
	copy(box[8:], payload)
	return box
}

type mockStorage struct {
	artists       map[string]*Artist
	albums        map[string]*Album
	tracks        map[string]*Track
	existingPaths map[string]TrackFileInfo
}

func newMockStorage() *mockStorage {
	return &mockStorage{
		artists:       make(map[string]*Artist),
		albums:        make(map[string]*Album),
		tracks:        make(map[string]*Track),
		existingPaths: make(map[string]TrackFileInfo),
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
	m.existingPaths[track.Path] = TrackFileInfo{ModTime: track.ModTime, Size: track.Size}
	return nil
}

func (m *mockStorage) GetAllTrackPaths() (map[string]TrackFileInfo, error) {
	res := make(map[string]TrackFileInfo)
	for k, v := range m.existingPaths {
		res[k] = v
	}
	return res, nil
}

func (m *mockStorage) SyncTrackAvailability(validPaths []string) error {
	valid := make(map[string]bool)
	for _, p := range validPaths {
		valid[p] = true
	}
	for p, t := range m.tracks {
		t.IsAvailable = valid[p]
	}
	return nil
}

func (m *mockStorage) DeleteTracksNotIn(validPaths []string) error {
	return m.SyncTrackAvailability(validPaths)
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
	xandriaDir := os.Getenv("MUSIC_TEST_ALBUM_DIR")
	if xandriaDir == "" {
		t.Skip("set MUSIC_TEST_ALBUM_DIR to run the optional real-files test")
	}
	if _, err := os.Stat(xandriaDir); err != nil {
		t.Skip("skipping real-files test: configured album directory is unavailable")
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

func TestScannerRealKamelotMP3IfPresent(t *testing.T) {
	kamelotPath := os.Getenv("MUSIC_TEST_MP3_PATH")
	if kamelotPath == "" {
		t.Skip("set MUSIC_TEST_MP3_PATH to run the optional real MP3 test")
	}
	f, err := os.Open(kamelotPath)
	if err != nil {
		t.Skip("skipping real MP3 test: Haven track not found")
	}
	defer f.Close()

	dur, err := getMP3Duration(f)
	if err != nil {
		t.Fatalf("getMP3Duration failed: %v", err)
	}
	// Expected ~354.9s
	if dur < 350 || dur > 360 {
		t.Errorf("expected duration around 354s, got %f", dur)
	}
}

func TestDeterminePrimaryArtist(t *testing.T) {
	cases := []struct {
		albumArtist string
		trackArtist string
		expected    string
	}{
		// Bands with commas and & must NOT be truncated
		{"Earth, Wind & Fire", "Earth, Wind & Fire", "Earth, Wind & Fire"},
		{"Crosby, Stills, Nash & Young", "Crosby, Stills, Nash & Young", "Crosby, Stills, Nash & Young"},
		{"Tyler, The Creator", "Tyler, The Creator", "Tyler, The Creator"},
		{"AC/DC", "AC/DC", "AC/DC"},
		{"The xx", "The xx", "The xx"},

		// Explicit featuring forms must be cleaned
		{"", "Kamelot feat. Simone Simons", "Kamelot"},
		{"", "Gorillaz featuring De La Soul", "Gorillaz"},
		{"", "Eminem ft. Rihanna", "Eminem"},
		{"", "Linkin Park (feat. Jay-Z)", "Linkin Park"},
		{"", "Artist [feat. Other]", "Artist"},
		{"", "Artist (featuring Other)", "Artist"},

		// Fallback to track artist when album artist is generic or empty
		{"Various Artists", "Queen", "Queen"},
		{"Vários Artistas", "Queen", "Queen"},
		{"", "Iron Maiden", "Iron Maiden"},
		{"", "", "Desconhecido"},
	}

	for _, c := range cases {
		result := DeterminePrimaryArtist(c.albumArtist, c.trackArtist)
		if result != c.expected {
			t.Errorf("DeterminePrimaryArtist(%q, %q) = %q, expected %q", c.albumArtist, c.trackArtist, result, c.expected)
		}
	}
}

func TestScannerNonFLACIncrementalAndAvailability(t *testing.T) {
	tmpDir := t.TempDir()
	coverCacheDir := filepath.Join(tmpDir, "covers")
	musicDir := filepath.Join(tmpDir, "Music", "TestBand", "TestAlbum")
	if err := os.MkdirAll(musicDir, 0755); err != nil {
		t.Fatalf("failed to create music dir: %v", err)
	}

	// Create a dummy .ogg file (non-FLAC/MP3 format that has duration = 0)
	oggPath := filepath.Join(musicDir, "01. Song.ogg")
	if err := os.WriteFile(oggPath, []byte("fake-ogg-audio-stream-content"), 0644); err != nil {
		t.Fatalf("failed to create fake ogg: %v", err)
	}

	st := newMockStorage()
	scanner := NewScanner(st, coverCacheDir)

	// Initial scan
	res1, err := scanner.Scan([]string{filepath.Join(tmpDir, "Music")}, nil)
	if err != nil {
		t.Fatalf("initial scan failed: %v", err)
	}
	if res1.NewTracksAdded != 1 {
		t.Errorf("expected 1 new track added, got %d", res1.NewTracksAdded)
	}

	track := st.tracks[oggPath]
	if track == nil {
		t.Fatalf("track not found in storage")
	}
	if !track.IsAvailable {
		t.Errorf("expected track to be available after scan")
	}

	// Second scan: unchanged .ogg file must be skipped using path, mod_time and size
	res2, err := scanner.Scan([]string{filepath.Join(tmpDir, "Music")}, nil)
	if err != nil {
		t.Fatalf("second scan failed: %v", err)
	}
	if res2.TracksSkipped != 1 {
		t.Errorf("expected 1 track skipped in incremental scan, got %d", res2.TracksSkipped)
	}
	if res2.NewTracksAdded != 0 || res2.TracksUpdated != 0 {
		t.Errorf("expected 0 added or updated, got added=%d, updated=%d", res2.NewTracksAdded, res2.TracksUpdated)
	}

	// Scanning a different configured root must not affect tracks owned by the
	// original root.
	emptyDir := filepath.Join(tmpDir, "EmptyMusic")
	_ = os.MkdirAll(emptyDir, 0755)
	res3, err := scanner.Scan([]string{emptyDir}, nil)
	if err != nil {
		t.Fatalf("empty scan failed: %v", err)
	}
	if res3.TotalFilesScanned != 0 {
		t.Errorf("expected 0 files scanned, got %d", res3.TotalFilesScanned)
	}

	// Track must still exist and retain its previous availability.
	if _, exists := st.tracks[oggPath]; !exists {
		t.Fatalf("track was deleted from storage, but should have been preserved!")
	}
	if !st.tracks[oggPath].IsAvailable {
		t.Errorf("expected track outside the scanned root to remain available")
	}

	// A successful scan of the owning root marks a genuinely removed file
	// unavailable.
	if err := os.Remove(oggPath); err != nil {
		t.Fatalf("remove track fixture: %v", err)
	}
	res4, err := scanner.Scan([]string{filepath.Join(tmpDir, "Music")}, nil)
	if err != nil {
		t.Fatalf("rescan failed: %v", err)
	}
	if st.tracks[oggPath].IsAvailable {
		t.Errorf("expected removed track to be marked unavailable")
	}
	_ = res4
}
