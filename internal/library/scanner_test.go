package library

import (
	"bytes"
	"encoding/binary"
	"fmt"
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

type batchMockStorage struct {
	*mockStorage
	batchSizes         []int
	finalizeCalls      int
	lastFinalizedPaths []string
	upsertTrackCalls   int
	nextID             int
}

func newBatchMockStorage() *batchMockStorage {
	return &batchMockStorage{
		mockStorage: newMockStorage(),
	}
}

func (b *batchMockStorage) UpsertTrack(track *Track) error {
	b.upsertTrackCalls++
	return b.mockStorage.UpsertTrack(track)
}

func (b *batchMockStorage) ApplyScanBatch(tracks []*Track) error {
	b.batchSizes = append(b.batchSizes, len(tracks))
	for _, track := range tracks {
		if track == nil {
			continue
		}
		if track.ID == "" {
			b.nextID++
			track.ID = fmt.Sprintf("track-%03d", b.nextID)
		} else {
			// Simulate ON CONFLICT(id) DO UPDATE SET path = excluded.path for moved tracks.
			for oldPath, existing := range b.tracks {
				if existing.ID == track.ID && oldPath != track.Path {
					delete(b.tracks, oldPath)
					delete(b.existingPaths, oldPath)
				}
			}
		}
		artist, err := b.UpsertArtist(DeterminePrimaryArtist(track.AlbumArtist, track.ArtistName))
		if err != nil {
			return err
		}
		track.ArtistID = artist.ID
		album, err := b.UpsertAlbum(track.AlbumTitle, artist.ID, artist.Name, track.Year, track.CoverArtPath, track.IsSingle)
		if err != nil {
			return err
		}
		track.AlbumID = album.ID
		trackCopy := *track
		b.tracks[track.Path] = &trackCopy
		b.existingPaths[track.Path] = TrackFileInfo{
			ID:                 track.ID,
			Fingerprint:        track.Fingerprint,
			MusicBrainzTrackID: track.MusicBrainzTrackID,
			ModTime:            track.ModTime,
			Size:               track.Size,
		}
	}
	return nil
}

func (b *batchMockStorage) FinalizeScan(validPaths []string) error {
	b.finalizeCalls++
	b.lastFinalizedPaths = append([]string(nil), validPaths...)
	return b.SyncTrackAvailability(validPaths)
}

func TestScannerBatchCommitMoveDetectionAndFinalize(t *testing.T) {
	tmpDir := t.TempDir()
	coverCacheDir := filepath.Join(tmpDir, "covers")
	musicRoot := filepath.Join(tmpDir, "Music")
	albumDir := filepath.Join(musicRoot, "BatchArtist", "BatchAlbum")
	if err := os.MkdirAll(albumDir, 0755); err != nil {
		t.Fatalf("failed to create album dir: %v", err)
	}

	const totalFiles = 105
	paths := make([]string, totalFiles)
	for i := range totalFiles {
		p := filepath.Join(albumDir, fmt.Sprintf("%03d. Track %03d.mp3", i+1, i+1))
		content := fmt.Sprintf("unique-audio-payload-%03d", i)
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatalf("failed to create fixture %d: %v", i, err)
		}
		paths[i] = p
	}

	st := newBatchMockStorage()
	scanner := NewScanner(st, coverCacheDir)

	// 1. Initial scan exercises batching (100 + 5) and FinalizeScan.
	res1, err := scanner.Scan([]string{musicRoot}, nil)
	if err != nil {
		t.Fatalf("initial batch scan failed: %v", err)
	}
	if res1.TotalFilesScanned != totalFiles || res1.NewTracksAdded != totalFiles {
		t.Fatalf("unexpected initial counts: %+v", res1)
	}
	if res1.BatchesCommitted != 2 {
		t.Fatalf("expected 2 committed batches, got %d", res1.BatchesCommitted)
	}
	if len(st.batchSizes) != 2 || st.batchSizes[0] != 100 || st.batchSizes[1] != 5 {
		t.Fatalf("unexpected batch sizes: %v", st.batchSizes)
	}
	if st.upsertTrackCalls != 0 {
		t.Fatalf("expected batch path without per-track UpsertTrack fallback, got %d calls", st.upsertTrackCalls)
	}
	if st.finalizeCalls != 1 || len(st.lastFinalizedPaths) != totalFiles {
		t.Fatalf("unexpected finalize state: calls=%d paths=%d", st.finalizeCalls, len(st.lastFinalizedPaths))
	}

	// 2. Second scan without changes skips all tracks via fingerprint + stat cache.
	res2, err := scanner.Scan([]string{musicRoot}, nil)
	if err != nil {
		t.Fatalf("incremental batch scan failed: %v", err)
	}
	if res2.TracksSkipped != totalFiles || res2.BatchesCommitted != 0 {
		t.Fatalf("expected %d skipped and 0 batches, got %+v", totalFiles, res2)
	}
	if st.finalizeCalls != 2 {
		t.Fatalf("expected finalizeCalls=2, got %d", st.finalizeCalls)
	}

	// 3. Move one file and remove another; verify move detection preserves ID and FinalizeScan marks removed unavailable.
	movedOldPath := paths[0]
	movedOrigID := st.tracks[movedOldPath].ID
	movedNewDir := filepath.Join(musicRoot, "BatchArtist", "MovedAlbum")
	if err := os.MkdirAll(movedNewDir, 0755); err != nil {
		t.Fatalf("failed to create moved dir: %v", err)
	}
	movedNewPath := filepath.Join(movedNewDir, "001. Track 001.mp3")
	if err := os.Rename(movedOldPath, movedNewPath); err != nil {
		t.Fatalf("failed to move track: %v", err)
	}

	removedPath := paths[1]
	if err := os.Remove(removedPath); err != nil {
		t.Fatalf("failed to remove track: %v", err)
	}

	res3, err := scanner.Scan([]string{musicRoot}, nil)
	if err != nil {
		t.Fatalf("rescan after move/remove failed: %v", err)
	}
	if res3.TracksMoved != 1 || res3.TracksSkipped != totalFiles-2 || res3.NewTracksAdded != 0 || res3.BatchesCommitted != 1 {
		t.Fatalf("unexpected move/remove scan result: %+v", res3)
	}
	movedTrack := st.tracks[movedNewPath]
	if movedTrack == nil || movedTrack.ID != movedOrigID || !movedTrack.IsAvailable {
		t.Fatalf("moved track did not preserve ID=%q or availability: %+v", movedOrigID, movedTrack)
	}
	removedTrack := st.tracks[removedPath]
	if removedTrack == nil || removedTrack.IsAvailable {
		t.Fatalf("expected removed track to remain stored and unavailable, got %+v", removedTrack)
	}
	if st.finalizeCalls != 3 {
		t.Fatalf("expected finalizeCalls=3, got %d", st.finalizeCalls)
	}
}

func TestCompilationDetectionAndAlbumCanonicalKey(t *testing.T) {
	t.Run("empty AlbumArtist in same folder shares canonical key", func(t *testing.T) {
		t1 := &Track{
			Path:       "/music/OST/Atomic Heart, Vol. 1/01.flac",
			AlbumTitle: "Atomic Heart, Vol. 1",
			ArtistName: "Basta",
		}
		t2 := &Track{
			Path:       "/music/OST/Atomic Heart, Vol. 1/02.flac",
			AlbumTitle: "  atomic heart, vol. 1 ",
			ArtistName: "Geoffplaysguitar",
		}
		k1 := AlbumCanonicalKey(t1)
		k2 := AlbumCanonicalKey(t2)
		if k1 == "" || k1 != k2 {
			t.Fatalf("expected matching canonical keys for same folder OST, got %q vs %q", k1, k2)
		}
	})

	t.Run("Various Artists and Varios Artistas detected and keep per-track primary artist", func(t *testing.T) {
		for _, placeholder := range []string{"Various Artists", "Vários Artistas", "various artists", "Varios Artistas"} {
			if !IsVariousArtists(placeholder) {
				t.Errorf("expected IsVariousArtists(%q) = true", placeholder)
			}
			primary := DeterminePrimaryArtist(placeholder, "Artist X feat. Guest")
			if primary != "Artist X" {
				t.Errorf("DeterminePrimaryArtist(%q, ...) = %q, want Artist X", placeholder, primary)
			}
			tr := &Track{
				Path:        "/music/Comp/CD 1/01.mp3",
				AlbumTitle:  "Summer Mix",
				AlbumArtist: placeholder,
				ArtistName:  "Artist X",
			}
			if !IsCompilationTrack(tr) {
				t.Errorf("expected IsCompilationTrack true for AlbumArtist=%q", placeholder)
			}
			trDisc2 := &Track{
				Path:        "/music/Comp/CD 2/02.mp3",
				AlbumTitle:  "Summer Mix",
				AlbumArtist: placeholder,
				ArtistName:  "Artist Y",
			}
			if AlbumCanonicalKey(tr) != AlbumCanonicalKey(trDisc2) {
				t.Errorf("expected CD 1 and CD 2 of compilation to share canonical key: %q vs %q", AlbumCanonicalKey(tr), AlbumCanonicalKey(trDisc2))
			}
		}
	})

	t.Run("raw compilation tags TCMP cpil compilation", func(t *testing.T) {
		for _, raw := range []map[string]interface{}{
			{"compilation": "1"},
			{"TCMP": "1"},
			{"cpil": true},
			{"iTunesCompilation": "true"},
		} {
			if !isCompilationRaw(raw) {
				t.Errorf("expected isCompilationRaw(%v) = true", raw)
			}
		}
		if isCompilationRaw(map[string]interface{}{"compilation": "0", "TCMP": "0"}) {
			t.Errorf("expected isCompilationRaw = false for zero flags")
		}
	})

	t.Run("mb_album_id takes priority over folder and title", func(t *testing.T) {
		t1 := &Track{
			Path:               "/music/PartA/01.flac",
			AlbumTitle:         "Atomic Heart, Vol. 1",
			ArtistName:         "Artist 1",
			MusicBrainzAlbumID: "AAA-111",
		}
		t2 := &Track{
			Path:               "/music/PartB/02.flac",
			AlbumTitle:         "Atomic Heart Vol. 1 (OST)",
			ArtistName:         "Artist 2",
			MusicBrainzAlbumID: "aaa-111",
		}
		if AlbumCanonicalKey(t1) != AlbumCanonicalKey(t2) {
			t.Fatalf("expected matching keys via mb_album_id: %q vs %q", AlbumCanonicalKey(t1), AlbumCanonicalKey(t2))
		}
		if AlbumCanonicalKey(t1) != "mb:aaa-111" {
			t.Fatalf("expected mb:aaa-111, got %q", AlbumCanonicalKey(t1))
		}
	})

	t.Run("homonyms in distinct folders are not merged", func(t *testing.T) {
		for _, title := range []string{"Greatest Hits", "Unplugged", "Sem Álbum", ""} {
			a := &Track{
				Path:       "/music/Queen/" + title + "/01.flac",
				AlbumTitle: title,
				ArtistName: "Queen",
			}
			b := &Track{
				Path:       "/music/Foo Fighters/" + title + "/01.flac",
				AlbumTitle: title,
				ArtistName: "Foo Fighters",
			}
			if AlbumCanonicalKey(a) == AlbumCanonicalKey(b) {
				t.Fatalf("homonym %q in distinct folders must not share key: %q", title, AlbumCanonicalKey(a))
			}
		}
		// Untagged "Sem Álbum" in the same folder without compilation metadata stays per-artist.
		u1 := &Track{Path: "/music/Unsorted/01.mp3", AlbumTitle: "Sem Álbum", ArtistName: "Artist A"}
		u2 := &Track{Path: "/music/Unsorted/02.mp3", AlbumTitle: "Sem Álbum", ArtistName: "Artist B"}
		if AlbumCanonicalKey(u1) == AlbumCanonicalKey(u2) {
			t.Fatalf("untagged Sem Álbum tracks by different artists in same folder must not merge: %q", AlbumCanonicalKey(u1))
		}
	})
}
