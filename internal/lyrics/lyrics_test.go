package lyrics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLRC_StandardTimestamps(t *testing.T) {
	content := `
[ti:Sacrificium]
[ar:Xandria]
[al:Sacrificium]
[00:05.50]Line 1
[00:10.00]Line 2
[00:15.750]Line 3
[01:00]Line 4
`
	lyrics, err := ParseLRCString(content)
	if err != nil {
		t.Fatalf("unexpected error parsing LRC: %v", err)
	}

	if lyrics.Title != "Sacrificium" {
		t.Errorf("expected Title 'Sacrificium', got %q", lyrics.Title)
	}
	if lyrics.Artist != "Xandria" {
		t.Errorf("expected Artist 'Xandria', got %q", lyrics.Artist)
	}
	if lyrics.Album != "Sacrificium" {
		t.Errorf("expected Album 'Sacrificium', got %q", lyrics.Album)
	}

	if len(lyrics.Lines) != 4 {
		t.Fatalf("expected 4 lines, got %d", len(lyrics.Lines))
	}

	expected := []LyricLine{
		{Time: 5.5, Text: "Line 1"},
		{Time: 10.0, Text: "Line 2"},
		{Time: 15.75, Text: "Line 3"},
		{Time: 60.0, Text: "Line 4"},
	}

	for i, exp := range expected {
		if lyrics.Lines[i].Time != exp.Time {
			t.Errorf("line %d: expected time %f, got %f", i, exp.Time, lyrics.Lines[i].Time)
		}
		if lyrics.Lines[i].Text != exp.Text {
			t.Errorf("line %d: expected text %q, got %q", i, exp.Text, lyrics.Lines[i].Text)
		}
	}
}

func TestParseLRC_MultipleTimestampsPerLine(t *testing.T) {
	content := `
[00:10.00][00:30.00][00:50.00]Chorus repeating
[00:20.00]Verse 1
[00:40.00]Verse 2
`
	lyrics, err := ParseLRCString(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(lyrics.Lines) != 5 {
		t.Fatalf("expected 5 lines after unrolling timestamps, got %d", len(lyrics.Lines))
	}

	// Should be sorted chronologically:
	// 10.0s -> Chorus repeating
	// 20.0s -> Verse 1
	// 30.0s -> Chorus repeating
	// 40.0s -> Verse 2
	// 50.0s -> Chorus repeating
	expected := []LyricLine{
		{Time: 10.0, Text: "Chorus repeating"},
		{Time: 20.0, Text: "Verse 1"},
		{Time: 30.0, Text: "Chorus repeating"},
		{Time: 40.0, Text: "Verse 2"},
		{Time: 50.0, Text: "Chorus repeating"},
	}

	for i, exp := range expected {
		if lyrics.Lines[i].Time != exp.Time {
			t.Errorf("index %d: expected time %f, got %f", i, exp.Time, lyrics.Lines[i].Time)
		}
		if lyrics.Lines[i].Text != exp.Text {
			t.Errorf("index %d: expected text %q, got %q", i, exp.Text, lyrics.Lines[i].Text)
		}
	}
}

func TestParseLRC_Offset(t *testing.T) {
	// +500 ms shifts lyrics earlier by 0.5s
	contentPos := `
[offset:+500]
[00:10.00]Line 1
[00:20.00]Line 2
`
	lPos, err := ParseLRCString(contentPos)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lPos.Offset != 0.5 {
		t.Errorf("expected offset 0.5, got %f", lPos.Offset)
	}
	if lPos.Lines[0].Time != 9.5 {
		t.Errorf("expected line 1 at 9.5s with +500ms offset, got %f", lPos.Lines[0].Time)
	}

	// -500 ms shifts lyrics later by 0.5s
	contentNeg := `
[offset:-500]
[00:10.00]Line 1
[00:20.00]Line 2
`
	lNeg, err := ParseLRCString(contentNeg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lNeg.Offset != -0.5 {
		t.Errorf("expected offset -0.5, got %f", lNeg.Offset)
	}
	if lNeg.Lines[0].Time != 10.5 {
		t.Errorf("expected line 1 at 10.5s with -500ms offset, got %f", lNeg.Lines[0].Time)
	}
}

func TestLyrics_CurrentLine(t *testing.T) {
	content := `
[00:05.00]First line
[00:10.00]Second line
[00:15.00]
[00:20.00]Third line
`
	lyrics, err := ParseLRCString(content)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tests := []struct {
		position float64
		expected string
	}{
		{position: 0.0, expected: ""},             // Before intro
		{position: 4.99, expected: ""},            // Just before first line
		{position: 5.0, expected: "First line"},   // Exactly on line 1
		{position: 7.5, expected: "First line"},   // Between line 1 and line 2
		{position: 10.0, expected: "Second line"}, // Line 2
		{position: 14.9, expected: "Second line"},
		{position: 15.0, expected: ""},           // Blank musical break line
		{position: 18.0, expected: ""},           // Still in musical break
		{position: 20.0, expected: "Third line"}, // Line 3
		{position: 99.0, expected: "Third line"}, // Well after last line
	}

	for _, tc := range tests {
		got := lyrics.CurrentLine(tc.position)
		if got != tc.expected {
			t.Errorf("at position %.2fs: expected %q, got %q", tc.position, tc.expected, got)
		}
	}

	// Test lead compensation (e.g. 120ms lead time)
	// At position 4.90s, with 0.12s lead, effective position is 5.02s, activating "First line"
	if early := lyrics.CurrentLineWithLead(4.90, 0.12); early != "First line" {
		t.Errorf("expected 'First line' at 4.90s with 0.12s lead, got %q", early)
	}
	// At position 4.80s, effective is 4.92s < 5.0s, so still empty
	if beforeLead := lyrics.CurrentLineWithLead(4.80, 0.12); beforeLead != "" {
		t.Errorf("expected empty before lead threshold, got %q", beforeLead)
	}
}

func TestLyrics_EmptyOrNil(t *testing.T) {
	var nilLyrics *Lyrics
	if nilLyrics.CurrentLine(10.0) != "" {
		t.Errorf("expected empty string for nil Lyrics")
	}

	emptyLyrics := &Lyrics{Lines: nil}
	if emptyLyrics.CurrentLine(10.0) != "" {
		t.Errorf("expected empty string for empty Lyrics")
	}
}

func TestFindLyricFile(t *testing.T) {
	tmpDir := t.TempDir()

	// Create audio file
	trackPath := filepath.Join(tmpDir, "01. Song Title.flac")
	_ = os.WriteFile(trackPath, []byte("audio"), 0644)

	// Case 1: missing LRC
	if found := FindLyricFile(trackPath, "Song Title"); found != "" {
		t.Errorf("expected empty when no lrc exists, got %s", found)
	}

	// Case 2: exact match
	lrcPath := filepath.Join(tmpDir, "01. Song Title.lrc")
	_ = os.WriteFile(lrcPath, []byte("[00:01.00]Test"), 0644)

	if found := FindLyricFile(trackPath, "Song Title"); found != lrcPath {
		t.Errorf("expected %s, got %s", lrcPath, found)
	}

	// Case 3: case-insensitive match
	_ = os.Remove(lrcPath)
	lowerLrcPath := filepath.Join(tmpDir, "01. song title.lrc")
	_ = os.WriteFile(lowerLrcPath, []byte("[00:01.00]Test"), 0644)

	if found := FindLyricFile(trackPath, "Song Title"); found != lowerLrcPath {
		t.Errorf("expected %s, got %s", lowerLrcPath, found)
	}

	// Case 4: title match
	_ = os.Remove(lowerLrcPath)
	titleLrcPath := filepath.Join(tmpDir, "Song Title.lrc")
	_ = os.WriteFile(titleLrcPath, []byte("[00:01.00]Test"), 0644)

	if found := FindLyricFile(trackPath, "Song Title"); found != titleLrcPath {
		t.Errorf("expected %s, got %s", titleLrcPath, found)
	}
}

func TestManager_Caching(t *testing.T) {
	tmpDir := t.TempDir()
	trackPath := filepath.Join(tmpDir, "track.mp3")
	lrcPath := filepath.Join(tmpDir, "track.lrc")

	_ = os.WriteFile(trackPath, []byte("audio"), 0644)
	_ = os.WriteFile(lrcPath, []byte("[00:05.00]Cached Lyric"), 0644)

	mgr := NewManager()

	// First call loads and caches
	lyr1 := mgr.GetLyricsForTrack(trackPath, "track")
	if lyr1 == nil {
		t.Fatalf("expected non-nil lyrics on first load")
	}
	if lyr1.CurrentLine(5.0) != "Cached Lyric" {
		t.Errorf("expected 'Cached Lyric', got %q", lyr1.CurrentLine(5.0))
	}

	// Delete file from disk to verify second call is served from in-memory cache
	_ = os.Remove(lrcPath)

	lyr2 := mgr.GetLyricsForTrack(trackPath, "track")
	if lyr2 == nil {
		t.Fatalf("expected cached lyrics even after disk file deleted")
	}
	if lyr2 != lyr1 {
		t.Errorf("expected exact same pointer from cache")
	}

	// Missing track caching
	missingTrack := filepath.Join(tmpDir, "nonexistent.mp3")
	if lyrMissing := mgr.GetLyricsForTrack(missingTrack, "nonexistent"); lyrMissing != nil {
		t.Errorf("expected nil for nonexistent track")
	}
	// Call again, should return nil from cache without error
	if lyrMissing2 := mgr.GetLyricsForTrack(missingTrack, "nonexistent"); lyrMissing2 != nil {
		t.Errorf("expected nil for nonexistent track on second call")
	}

	// Test LRU bounded size
	for i := 0; i < 250; i++ {
		p := fmt.Sprintf("/music/fake_track_%d.mp3", i)
		mgr.GetLyricsForTrack(p, "title")
	}
	if size := mgr.CacheSize(); size > MaxLyricsCacheSize {
		t.Errorf("expected cache size <= %d, got %d", MaxLyricsCacheSize, size)
	}
}

func TestRealSacrificiumLRCIfPresent(t *testing.T) {
	realLrcPath := os.Getenv("MUSIC_TEST_LRC_PATH")
	if realLrcPath == "" {
		t.Skip("set MUSIC_TEST_LRC_PATH to run the optional real LRC test")
	}
	if _, err := os.Stat(realLrcPath); os.IsNotExist(err) {
		t.Skip("configured LRC file not found on disk, skipping")
	}

	lyrics, err := ParseLRCFile(realLrcPath)
	if err != nil {
		t.Fatalf("failed to parse real Sacrificium LRC: %v", err)
	}

	if len(lyrics.Lines) == 0 {
		t.Fatalf("expected lines in Sacrificium LRC, got 0")
	}

	// 01:15.39 = 75.39s should be "In this dark cell"
	line := lyrics.CurrentLine(75.5)
	if line != "In this dark cell" {
		t.Errorf("at 75.5s expected 'In this dark cell', got %q", line)
	}

	// Before 75.39s should be empty (intro)
	if intro := lyrics.CurrentLine(30.0); intro != "" {
		t.Errorf("at 30s intro expected empty string, got %q", intro)
	}
}

func TestParseLRCSizeLimit(t *testing.T) {
	const line = "[00:00]Example\n"
	for _, size := range []int{maxLyricBytes, maxLyricBytes + 1} {
		input := line + strings.Repeat("\n", size-len(line))
		parsed, err := ParseLRCString(input)
		if size == maxLyricBytes {
			if err != nil || len(parsed.Lines) != 1 {
				t.Fatalf("expected one lyric at the byte limit, got %v, %v", parsed, err)
			}
		} else if err == nil {
			t.Fatal("accepted lyrics over the byte limit")
		}
	}
}
