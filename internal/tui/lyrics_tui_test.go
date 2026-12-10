package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"music/internal/library"
)

func TestTuiSynchronizedLyricsIntegration(t *testing.T) {
	app := setupTestApp(t)
	defer app.Close()

	model := New(app)
	model.width = 100
	model.height = 30

	tmpDir := t.TempDir()
	audioPath := filepath.Join(tmpDir, "01. Song With Lyrics.flac")
	lrcPath := filepath.Join(tmpDir, "01. Song With Lyrics.lrc")

	_ = os.WriteFile(audioPath, []byte("fake audio"), 0644)
	lrcContent := `
[00:05.00]First line of song
[00:10.00]Second line of song
[00:15.00]
[00:20.00]Third line of song
`
	_ = os.WriteFile(lrcPath, []byte(lrcContent), 0644)

	track := library.Track{
		ID:         "t-lyr-1",
		Path:       audioPath,
		Title:      "Song With Lyrics",
		ArtistName: "Test Artist",
		AlbumTitle: "Test Album",
		Duration:   120,
	}

	// 1. Play track
	app.Player.Play(track)
	newModel, _ := model.Update(TickMsg(time.Now()))
	m := newModel.(Model)

	if m.currentLyrics == nil {
		t.Fatalf("expected currentLyrics to be loaded for track with lrc")
	}

	// 2. Position 0s: Intro before first line (at 5.0s) -> no lyrics displayed
	viewIntro := m.View().Content
	introLines := strings.Split(viewIntro, "\n")
	if strings.Contains(viewIntro, "First line of song") {
		t.Errorf("expected no lyrics during intro, got view: %s", viewIntro)
	}

	// 3. Position 6.0s: Line 1 active (relative seek +6s)
	app.Player.Seek(6.0)
	newModel, _ = m.Update(TickMsg(time.Now()))
	m = newModel.(Model)

	viewLyric := m.View().Content
	lyricLines := strings.Split(viewLyric, "\n")

	// Total height must be strictly identical (fixed layout, no jitter)
	if len(lyricLines) != len(introLines) {
		t.Errorf("expected fixed view line count %d, got %d", len(introLines), len(lyricLines))
	}

	if !strings.Contains(viewLyric, "First line of song") {
		t.Errorf("expected 'First line of song' at 6.0s, got view: %s", viewLyric)
	}
	if strings.Contains(viewLyric, "Second line of song") {
		t.Errorf("unexpected 'Second line of song' at 6.0s")
	}

	// Lyric must appear ABOVE the playing status line
	lyricPos := strings.Index(viewLyric, "First line of song")
	tocandoPos := strings.Index(viewLyric, m.i18n.PlayingTag)
	if tocandoPos == -1 {
		tocandoPos = strings.Index(viewLyric, "TOCANDO")
	}
	if lyricPos == -1 || tocandoPos == -1 || lyricPos >= tocandoPos {
		t.Errorf("expected lyric line to appear above playing tag line (lyricPos=%d, tocandoPos=%d)", lyricPos, tocandoPos)
	}

	_ = viewLyric

	// 4. Position 12.0s: Line 2 active (relative seek +6s)
	app.Player.Seek(6.0)
	newModel, _ = m.Update(TickMsg(time.Now()))
	m = newModel.(Model)

	view := m.View().Content
	if !strings.Contains(view, "Second line of song") {
		t.Errorf("expected 'Second line of song' at 12.0s")
	}

	// 5. Position 16.0s: Musical break (blank timestamp [00:15.00], relative seek +4s)
	app.Player.Seek(4.0)
	newModel, _ = m.Update(TickMsg(time.Now()))
	m = newModel.(Model)

	view = m.View().Content
	if strings.Contains(view, "Second line of song") || strings.Contains(view, "Third line of song") {
		t.Errorf("expected no lyrics during musical break at 16.0s")
	}

	// 6. Pause: line 3 active and paused (relative seek +6s -> 22.0s)
	app.Player.Seek(6.0)
	app.Player.TogglePause()
	newModel, _ = m.Update(TickMsg(time.Now()))
	m = newModel.(Model)

	view = m.View().Content
	if !strings.Contains(view, "Third line of song") {
		t.Errorf("expected 'Third line of song' to remain visible while paused")
	}
	if !strings.Contains(view, m.i18n.PausedTag) && !strings.Contains(view, "PAUSADO") {
		t.Errorf("expected player status PAUSED/PAUSADO, got view:\n%s", view)
	}

	// 7. Track without lyrics: should not show lyrics or empty space
	trackNoLyrics := library.Track{
		ID:         "t-lyr-2",
		Path:       filepath.Join(tmpDir, "02. Instrumental.flac"),
		Title:      "Instrumental",
		ArtistName: "Test Artist",
		AlbumTitle: "Test Album",
		Duration:   100,
	}
	_ = os.WriteFile(trackNoLyrics.Path, []byte("fake audio"), 0644)

	app.Player.Play(trackNoLyrics)
	app.Player.Seek(10.0)
	newModel, _ = m.Update(TickMsg(time.Now()))
	m = newModel.(Model)

	if m.currentLyrics != nil {
		t.Errorf("expected nil currentLyrics for instrumental track")
	}
	view = m.View().Content
	if strings.Contains(view, "First line of song") || strings.Contains(view, "Third line of song") {
		t.Errorf("unexpected lyrics for instrumental track")
	}

	// 8. Test :offset command
	m.ExecuteCommand("offset 200")
	if m.lyricsLeadOffset != 0.2 {
		t.Errorf("expected lyricsLeadOffset 0.2, got %f", m.lyricsLeadOffset)
	}
	if !strings.Contains(m.statusMsg, "+200ms") {
		t.Errorf("expected statusMsg to report +200ms, got %q", m.statusMsg)
	}

	m.ExecuteCommand("lyrics offset -50")
	if m.lyricsLeadOffset != -0.05 {
		t.Errorf("expected lyricsLeadOffset -0.05, got %f", m.lyricsLeadOffset)
	}
}
