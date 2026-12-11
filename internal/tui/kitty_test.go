package tui

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"music/internal/library"
)

// Helper to create a dummy image on disk (JPEG or PNG)
func createTestImage(t *testing.T, dir, filename string, isJPEG bool) string {
	t.Helper()
	imgPath := filepath.Join(dir, filename)
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))

	// Fill with some pattern
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 2), B: 150, A: 255})
		}
	}

	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatalf("failed to create image file: %v", err)
	}
	defer f.Close()

	if isJPEG {
		if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 80}); err != nil {
			t.Fatalf("failed to encode jpeg: %v", err)
		}
	} else {
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("failed to encode png: %v", err)
		}
	}

	return imgPath
}

func TestKittySupportDetection(t *testing.T) {
	origKittyWindow := os.Getenv("KITTY_WINDOW_ID")
	origTerm := os.Getenv("TERM")
	origTermProg := os.Getenv("TERM_PROGRAM")
	defer func() {
		os.Setenv("KITTY_WINDOW_ID", origKittyWindow)
		os.Setenv("TERM", origTerm)
		os.Setenv("TERM_PROGRAM", origTermProg)
	}()

	// 1. KITTY_WINDOW_ID set
	os.Setenv("KITTY_WINDOW_ID", "1")
	os.Setenv("TERM", "xterm-256color")
	os.Setenv("TERM_PROGRAM", "")
	if !IsKittySupported() {
		t.Errorf("expected Kitty supported when KITTY_WINDOW_ID is set")
	}

	// 2. TERM=xterm-kitty
	os.Setenv("KITTY_WINDOW_ID", "")
	os.Setenv("TERM", "xterm-kitty")
	os.Setenv("TERM_PROGRAM", "")
	if !IsKittySupported() {
		t.Errorf("expected Kitty supported when TERM=xterm-kitty")
	}

	// 3. TERM_PROGRAM=ghostty
	os.Setenv("KITTY_WINDOW_ID", "")
	os.Setenv("TERM", "xterm-256color")
	os.Setenv("TERM_PROGRAM", "ghostty")
	if !IsKittySupported() {
		t.Errorf("expected Kitty supported when TERM_PROGRAM=ghostty")
	}

	// 4. Incompatible terminal
	os.Setenv("KITTY_WINDOW_ID", "")
	os.Setenv("TERM", "vt100")
	os.Setenv("TERM_PROGRAM", "dumb")
	if IsKittySupported() {
		t.Errorf("expected Kitty unsupported on dumb/vt100")
	}
}

func TestCoverManagerThumbnailGenerationAndCache(t *testing.T) {
	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "thumb_cache")
	cm := NewCoverManager(cacheDir)

	// Create test JPEG image
	srcJPEG := createTestImage(t, tmpDir, "sample.jpg", true)

	// First run: generate thumbnail
	thumbBytes, err := cm.getOrGenerateThumbnail(srcJPEG, 240)
	if err != nil {
		t.Fatalf("failed to generate thumbnail from JPEG: %v", err)
	}
	if len(thumbBytes) == 0 {
		t.Fatalf("expected non-empty thumbnail data")
	}

	// Verify thumbnail is valid PNG
	img, format, err := image.Decode(strings.NewReader(string(thumbBytes)))
	if err != nil {
		t.Fatalf("decoded thumbnail failed: %v", err)
	}
	if format != "png" {
		t.Errorf("expected thumbnail to be png, got %s", format)
	}
	if img.Bounds().Dx() != 240 || img.Bounds().Dy() != 240 {
		t.Errorf("expected thumbnail size 240x240, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}

	// Second run: should hit in-memory/disk cache
	cachedBytes, err := cm.getOrGenerateThumbnail(srcJPEG, 240)
	if err != nil {
		t.Fatalf("failed to read from cache: %v", err)
	}
	if len(cachedBytes) != len(thumbBytes) {
		t.Errorf("expected same length from cache, got %d vs %d", len(cachedBytes), len(thumbBytes))
	}
}

func TestCoverManagerRealSacrificiumCoverIfPresent(t *testing.T) {
	origKitty := os.Getenv("KITTY_WINDOW_ID")
	defer os.Setenv("KITTY_WINDOW_ID", origKitty)
	os.Setenv("KITTY_WINDOW_ID", "1")

	sacrificiumPath := os.Getenv("MUSIC_TEST_COVER_PATH")
	if sacrificiumPath == "" {
		t.Skip("set MUSIC_TEST_COVER_PATH to run the optional real cover test")
	}
	if _, err := os.Stat(sacrificiumPath); os.IsNotExist(err) {
		t.Skip("configured cover image not found, skipping real cover test")
	}

	tmpCache := t.TempDir()
	cm := NewCoverManager(tmpCache)

	cmd := cm.LoadCoverCmd(sacrificiumPath, 5, 28, 20, 10)
	if cmd == nil {
		t.Fatalf("expected non-nil tea.Cmd for real cover")
	}

	msg := cmd()
	loadedMsg, ok := msg.(CoverLoadedMsg)
	if !ok {
		t.Fatalf("expected CoverLoadedMsg, got %T", msg)
	}

	if loadedMsg.SourcePath != sacrificiumPath {
		t.Errorf("expected SourcePath %s, got %s", sacrificiumPath, loadedMsg.SourcePath)
	}
	if !strings.Contains(loadedMsg.EscapeSequence, "f=100") {
		t.Errorf("expected PNG format in escape sequence")
	}
	if !strings.Contains(loadedMsg.EscapeSequence, "i=10") {
		t.Errorf("expected image ID 10 in escape sequence")
	}
	if !strings.Contains(loadedMsg.EscapeSequence, "p=1") {
		t.Errorf("expected placement ID p=1 in escape sequence")
	}
	if !strings.Contains(loadedMsg.EscapeSequence, "z=1") {
		t.Errorf("expected z-index z=1 in escape sequence")
	}
	if !strings.HasPrefix(loadedMsg.EscapeSequence, "\x1b[s\x1b[5;28H") {
		t.Errorf("expected cursor positioning at 5;28, got %q", loadedMsg.EscapeSequence[:15])
	}
	if !strings.HasSuffix(loadedMsg.EscapeSequence, "\x1b[u") {
		t.Errorf("expected cursor restore at end")
	}
}

func TestCoverManagerBuildKittySequence(t *testing.T) {
	cm := NewCoverManager(t.TempDir())
	dummyData := []byte("fake-png-image-payload-data-that-should-be-base64-encoded")

	seq := cm.buildKittySequence(dummyData, 5, 28, 20, 10)

	// Check cursor save and restore
	if !strings.HasPrefix(seq, "\x1b[s\x1b[5;28H") {
		t.Errorf("expected sequence to start with cursor save and positioning, got: %q", seq)
	}
	if !strings.HasSuffix(seq, "\x1b[u") {
		t.Errorf("expected sequence to end with cursor restore, got: %q", seq)
	}

	// Check Kitty protocol tags
	if !strings.Contains(seq, "a=T") {
		t.Errorf("expected action=Transmit (a=T) in sequence")
	}
	if !strings.Contains(seq, "f=100") {
		t.Errorf("expected format=PNG (f=100) in sequence")
	}
	if !strings.Contains(seq, "i=10") {
		t.Errorf("expected cover image ID i=10 in sequence")
	}
	if !strings.Contains(seq, "p=1") {
		t.Errorf("expected placement ID p=1 in sequence")
	}
	if !strings.Contains(seq, "z=1") {
		t.Errorf("expected z-index z=1 in sequence")
	}
	if !strings.Contains(seq, "c=20") || !strings.Contains(seq, "r=10") {
		t.Errorf("expected c=20 and r=10 in sequence")
	}
}

func TestCoverManagerClearCmd(t *testing.T) {
	origKitty := os.Getenv("KITTY_WINDOW_ID")
	defer os.Setenv("KITTY_WINDOW_ID", origKitty)
	os.Setenv("KITTY_WINDOW_ID", "1")

	cm := NewCoverManager(t.TempDir())

	// Initially not displayed -> ClearCmd should return nil
	if cmd := cm.ClearCmd(); cmd != nil {
		t.Errorf("expected nil cmd when nothing displayed")
	}

	// Set displayed -> ClearCmd should return tea.Cmd and set isDisplayed = false
	cm.SetDisplayed("/path/to/cover.jpg", 5, 29, 20, 9)
	if !cm.IsDisplayed() {
		t.Fatalf("expected cm.IsDisplayed() to be true")
	}

	cmd := cm.ClearCmd()
	if cmd == nil {
		t.Fatalf("expected non-nil tea.Cmd from ClearCmd")
	}
	if cm.IsDisplayed() {
		t.Errorf("expected cm.IsDisplayed() to be false after ClearCmd")
	}

	// Calling ClearCmd again immediately should return nil
	if cmd2 := cm.ClearCmd(); cmd2 != nil {
		t.Errorf("expected nil cmd on repeated ClearCmd")
	}
}

func TestCoverManagerRenderPlaceholderAndFallback(t *testing.T) {
	cm := NewCoverManager(t.TempDir())

	// Test Placeholder
	placeholder := cm.RenderPlaceholder(20, 9, "Sacrificium", "Xandria", 2014, 12, "54:30")
	if !strings.Contains(placeholder, "Sacrificium") {
		t.Errorf("expected placeholder to contain album title")
	}
	if !strings.Contains(placeholder, "Xandria") {
		t.Errorf("expected placeholder to contain artist name")
	}
	if !strings.Contains(placeholder, "2014") {
		t.Errorf("expected placeholder to contain year")
	}

	// Test Text Fallback
	fallback := TextCoverBox("Sacrificium", "Xandria", 2014, 12, "54:30")
	if !strings.Contains(fallback, "[ ♫ COVER ]") {
		t.Errorf("expected fallback to contain [ ♫ COVER ]")
	}
	if !strings.Contains(fallback, "Sacrificium") {
		t.Errorf("expected fallback to contain Sacrificium")
	}
}

func TestTuiModelCoverLifecycle(t *testing.T) {
	origKitty := os.Getenv("KITTY_WINDOW_ID")
	defer os.Setenv("KITTY_WINDOW_ID", origKitty)
	os.Setenv("KITTY_WINDOW_ID", "1")

	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	tmpDir := t.TempDir()
	coverFile := createTestImage(t, tmpDir, "sacrificium.jpg", true)

	album := &library.Album{
		ID:           "alb-1",
		Title:        "Sacrificium",
		ArtistName:   "Xandria",
		Year:         2014,
		TrackCount:   12,
		Duration:     3270,
		CoverArtPath: coverFile,
	}

	// 1. Enter album view
	model.activePanel = PanelContent
	model.selectedAlbum = album
	cmd := model.loadAlbumCoverCmd(album)
	if cmd == nil {
		t.Fatalf("expected non-nil loadAlbumCoverCmd")
	}

	// Execute command to simulate async loading
	msg := cmd()
	loadedMsg, ok := msg.(CoverLoadedMsg)
	if !ok {
		t.Fatalf("expected CoverLoadedMsg, got %T", msg)
	}
	if loadedMsg.SourcePath != coverFile {
		t.Errorf("expected SourcePath %s, got %s", coverFile, loadedMsg.SourcePath)
	}

	// Process CoverLoadedMsg in Update
	newModel, rawCmd := model.Update(loadedMsg)
	m := newModel.(Model)
	if rawCmd == nil {
		t.Errorf("expected rawCmd emitting escape sequence")
	}
	if !m.coverManager.IsDisplayed() {
		t.Errorf("expected coverManager.IsDisplayed() true")
	}

	// 2. Terminal resize
	newModel, resizeCmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = newModel.(Model)
	if resizeCmd == nil {
		t.Errorf("expected batch cmd on resize")
	}

	// 3. Navigate back with 'h'
	newModel, backCmd := m.Update(tea.KeyPressMsg{Code: 'h'})
	m = newModel.(Model)
	if m.selectedAlbum != nil {
		t.Errorf("expected selectedAlbum to be nil after back")
	}
	if backCmd == nil {
		t.Errorf("expected batch cmd clearing cover")
	}
	if m.coverManager.IsDisplayed() {
		t.Errorf("expected coverManager.IsDisplayed() false after back")
	}

	// 4. Ctrl+C quits cleanly
	_, quitCmd := m.Update(tea.KeyPressMsg{Text: "ctrl+c", Code: 'c', Mod: tea.ModCtrl})
	if quitCmd == nil {
		t.Errorf("expected sequence cmd on ctrl+c")
	}
}

func TestCoverManager_RepeatedWindowResize(t *testing.T) {
	origKitty := os.Getenv("KITTY_WINDOW_ID")
	defer os.Setenv("KITTY_WINDOW_ID", origKitty)
	os.Setenv("KITTY_WINDOW_ID", "1")

	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	tmpDir := t.TempDir()
	coverFile := createTestImage(t, tmpDir, "album_cover.jpg", true)

	album := &library.Album{
		ID:           "alb-resize-1",
		Title:        "Resize Test",
		ArtistName:   "Tester",
		Year:         2024,
		TrackCount:   10,
		CoverArtPath: coverFile,
	}

	model.activePanel = PanelContent
	model.selectedAlbum = album

	// Initial load
	loadCmd := model.loadAlbumCoverCmd(album)
	msg1 := loadCmd()
	loadedMsg1 := msg1.(CoverLoadedMsg)
	newModel, _ := model.Update(loadedMsg1)
	m := newModel.(Model)

	if !m.coverManager.IsDisplayed() {
		t.Fatalf("expected cover to be displayed")
	}

	// Rapid succession of resize events (simulating window drag)
	sizes := []struct{ w, h int }{
		{115, 33},
		{110, 32},
		{95, 28},
		{85, 24},
		{65, 18},  // Below 70x20 threshold -> should clear
		{100, 30}, // Restored back to full size
	}

	for _, sz := range sizes {
		newModel, cmd := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = newModel.(Model)
		if cmd != nil {
			msg := cmd()
			if msg != nil {
				// Process the resulting message
				newModel, _ = m.Update(msg)
				m = newModel.(Model)
			}
		}
	}

	// In the end at 100x30, cover MUST be displayed
	if !m.coverManager.IsDisplayed() {
		t.Errorf("expected cover to remain displayed after repeated resizes ending at 100x30")
	}

	// Verify that an obsolete message (e.g. from generation 1) is discarded
	oldMsg := CoverLoadedMsg{
		Generation:     1,
		SourcePath:     coverFile,
		EscapeSequence: "obsolete-escape-sequence",
		Row:            5,
		Col:            28,
		Cols:           20,
		Rows:           10,
	}
	_, obsoleteCmd := m.Update(oldMsg)
	if obsoleteCmd != nil {
		t.Errorf("expected obsolete generation CoverLoadedMsg to be discarded, got cmd: %v", obsoleteCmd)
	}
}

func TestTextCoverBox_ResponsiveWidths(t *testing.T) {
	testWidths := []struct {
		targetWidth   int
		expectedWidth int
	}{
		{20, 24}, // Clamped to min 24
		{24, 24},
		{30, 30},
		{35, 35},
		{38, 38},
		{48, 48},
		{60, 48}, // Clamped to max 48
	}

	for _, tc := range testWidths {
		box := TextCoverBox("The Elders' Call", "Dianne", 2025, 1, "05:01", tc.targetWidth)
		lines := strings.Split(box, "\n")
		if len(lines) < 4 {
			t.Fatalf("width %d: expected at least 4 lines, got %d", tc.targetWidth, len(lines))
		}

		for lineIdx, line := range lines {
			w := runewidth.StringWidth(line)
			if w != tc.expectedWidth {
				t.Errorf("targetWidth %d, line %d (%q): expected visual width %d, got %d",
					tc.targetWidth, lineIdx, line, tc.expectedWidth, w)
			}
			if lineIdx == 0 {
				if !strings.HasPrefix(line, "┌") || !strings.HasSuffix(line, "┐") {
					t.Errorf("targetWidth %d: top border malformed: %s", tc.targetWidth, line)
				}
			} else if lineIdx == len(lines)-1 {
				if !strings.HasPrefix(line, "└") || !strings.HasSuffix(line, "┘") {
					t.Errorf("targetWidth %d: bottom border malformed: %s", tc.targetWidth, line)
				}
			} else {
				if !strings.HasPrefix(line, "│") || !strings.HasSuffix(line, "│") {
					t.Errorf("targetWidth %d: inner line malformed: %s", tc.targetWidth, line)
				}
			}
		}
	}
}

func TestTuiModelCover_SelfHealingAndOcclusion(t *testing.T) {
	origKitty := os.Getenv("KITTY_WINDOW_ID")
	defer os.Setenv("KITTY_WINDOW_ID", origKitty)
	os.Setenv("KITTY_WINDOW_ID", "1")

	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30

	tmpDir := t.TempDir()
	coverFile := createTestImage(t, tmpDir, "dianne.jpg", true)

	album := &library.Album{
		ID:           "alb-dianne",
		Title:        "The Elders' Call",
		ArtistName:   "Dianne",
		Year:         2025,
		TrackCount:   1,
		Duration:     301,
		CoverArtPath: coverFile,
	}

	model.activePanel = PanelContent
	model.selectedAlbum = album

	// Load initial cover
	loadCmd := model.loadAlbumCoverCmd(album)
	loadedMsg := loadCmd().(CoverLoadedMsg)
	newModel, _ := model.Update(loadedMsg)
	m := newModel.(Model)

	if !m.coverManager.IsDisplayed() {
		t.Fatalf("expected cover to be displayed initially")
	}

	// 1. Simulate cover occlusion / terminal invalidation (e.g. desktop switch or buffer reflow)
	m.coverManager.InvalidateDisplay()
	if m.coverManager.IsDisplayed() {
		t.Fatalf("expected isDisplayed to be false after InvalidateDisplay")
	}

	// 2. Self-healing on TickMsg: periodic tick should detect missing cover and schedule loadAlbumCoverCmd
	newModel, healCmd := m.Update(TickMsg(time.Now()))
	m = newModel.(Model)
	if healCmd == nil {
		t.Fatalf("expected healCmd from TickMsg when cover is missing")
	}

	// 3. Shrink window below threshold (< 70 cols) -> must trigger ForceClearCmd with d=I,i=10
	newModel, shrinkCmd := m.Update(tea.WindowSizeMsg{Width: 60, Height: 25})
	m = newModel.(Model)
	if shrinkCmd == nil {
		t.Fatalf("expected non-nil shrinkCmd when shrinking below 70 cols")
	}
	rawMsg := shrinkCmd()
	if raw, ok := rawMsg.(tea.RawMsg); ok {
		str := fmt.Sprint(raw.Msg)
		if !strings.Contains(str, "d=I,i=10") {
			t.Errorf("expected shrinkCmd to contain full deletion d=I,i=10, got: %q", str)
		}
	} else {
		t.Fatalf("expected tea.RawMsg from shrinkCmd, got %T", rawMsg)
	}

	if m.coverManager.IsDisplayed() {
		t.Errorf("expected cover to not be displayed when window is narrow")
	}
}

func TestRenderTrackList_CJKAlignment(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	tracks := []library.Track{
		{
			ID:          "t-1",
			TrackNumber: 1,
			Title:       "The Grim Reaper is a Live-Streamer",
			ArtistName:  "Mori Calliope",
			Duration:    192,
		},
		{
			ID:          "t-4",
			TrackNumber: 4,
			Title:       "いじめっ子Bully",
			ArtistName:  "Mori Calliope",
			Duration:    245,
		},
	}

	for _, w := range []int{80, 100, 120, 150} {
		rendered := model.renderTrackList(tracks, w, 10)
		lines := strings.Split(rendered, "\n")
		if len(lines) != 2 {
			t.Fatalf("width %d: expected exactly 2 lines, got %d:\n%s", w, len(lines), rendered)
		}

		line1 := lines[0]
		line4 := lines[1]

		w1 := runewidth.StringWidth(line1)
		w4 := runewidth.StringWidth(line4)

		if w1 != w4 {
			t.Errorf("width %d: visual widths mismatch! line1=%d, line4=%d\nline1: %q\nline4: %q",
				w, w1, w4, line1, line4)
		}

		if !strings.Contains(line1, "03:12") {
			t.Errorf("width %d: line1 expected to contain 03:12, got: %q", w, line1)
		}
		if !strings.Contains(line4, "04:05") {
			t.Errorf("width %d: line4 expected to contain 04:05, got: %q", w, line4)
		}
	}
}

func TestCoverManager_LRUBound(t *testing.T) {
	cacheDir := t.TempDir()
	cm := NewCoverManager(cacheDir)

	for i := 0; i < 60; i++ {
		key := fmt.Sprintf("/covers/album_%d.jpg", i)
		cm.putThumbnail(key, []byte(fmt.Sprintf("img_data_%d", i)))
	}

	if size := cm.ThumbnailCacheSize(); size != MaxThumbnailCacheSize {
		t.Fatalf("expected cache size == %d, got %d", MaxThumbnailCacheSize, size)
	}

	// First 10 (0..9) should have been evicted
	for i := 0; i < 10; i++ {
		key := fmt.Sprintf("/covers/album_%d.jpg", i)
		if _, ok := cm.getThumbnail(key); ok {
			t.Errorf("expected key %s to have been evicted", key)
		}
	}

	// Last 50 (10..59) should be present
	for i := 10; i < 60; i++ {
		key := fmt.Sprintf("/covers/album_%d.jpg", i)
		if _, ok := cm.getThumbnail(key); !ok {
			t.Errorf("expected key %s to be present in cache", key)
		}
	}
}

func TestCoverManager_CancelDebouncedLoadClearsLoadingState(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	tmpDir := t.TempDir()
	coverFile := createTestImage(t, tmpDir, "debounce_cancel.jpg", true)

	for _, tc := range []struct {
		name   string
		cancel func(cm *CoverManager)
	}{
		{name: "ClearCmd", cancel: func(cm *CoverManager) { _ = cm.ClearCmd() }},
		{name: "ForceClearCmd", cancel: func(cm *CoverManager) { _ = cm.ForceClearCmd() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cm := NewCoverManager(t.TempDir())
			cmd := cm.DebouncedLoadCoverCmd(coverFile, 5, 28, 20, 10, 60*time.Millisecond)
			if cmd == nil {
				t.Fatalf("expected non-nil debounced load cmd")
			}
			if !cm.IsLoading() {
				t.Fatalf("expected IsLoading() == true immediately after scheduling")
			}

			msgCh := make(chan tea.Msg, 1)
			go func() {
				msgCh <- cmd()
			}()

			// Cancel during the debounce window; IsLoading must clear immediately.
			tc.cancel(cm)
			if cm.IsLoading() {
				t.Fatalf("expected IsLoading() == false immediately after %s", tc.name)
			}

			msg := <-msgCh
			if msg != nil {
				t.Fatalf("expected obsolete debounced load to return nil, got %T", msg)
			}
			if cm.IsLoading() {
				t.Fatalf("expected IsLoading() == false after canceled debounced goroutine exits")
			}
		})
	}
}

func TestTuiModelCover_NotificationsModalBlocksCoverAndRestoresOnClose(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")

	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30

	tmpDir := t.TempDir()
	coverFile := createTestImage(t, tmpDir, "notif_cover.jpg", true)
	album := &library.Album{
		ID:           "alb-notif",
		Title:        "Notifications Modal Test",
		ArtistName:   "Tester",
		Year:         2026,
		TrackCount:   5,
		Duration:     900,
		CoverArtPath: coverFile,
	}

	model.activePanel = PanelContent
	model.selectedAlbum = album
	model.showNotifications = true

	// 1. WindowSizeMsg while showNotifications is open must force-clear and not load cover.
	updated, resizeCmd := model.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	m := updated.(Model)
	if resizeCmd == nil {
		t.Fatalf("expected ForceClearCmd on WindowSizeMsg with showNotifications open")
	}
	if raw, ok := resizeCmd().(tea.RawMsg); !ok || !strings.Contains(fmt.Sprint(raw.Msg), "d=I,i=10") {
		t.Fatalf("expected Kitty clear sequence on WindowSizeMsg with notifications open")
	}
	if m.coverManager.IsDisplayed() || m.coverManager.IsLoading() {
		t.Fatalf("cover must not be displayed or loading while showNotifications is open")
	}

	// 2. Late CoverLoadedMsg while showNotifications is open must be blocked and force-cleared.
	loaded := CoverLoadedMsg{
		Generation:     m.coverManager.Generation(),
		SourcePath:     coverFile,
		EscapeSequence: "should-not-render",
		Row:            5,
		Col:            28,
		Cols:           20,
		Rows:           10,
	}
	updated, loadedCmd := m.Update(loaded)
	m = updated.(Model)
	if loadedCmd == nil {
		t.Fatalf("expected ForceClearCmd on CoverLoadedMsg with showNotifications open")
	}
	if raw, ok := loadedCmd().(tea.RawMsg); !ok || !strings.Contains(fmt.Sprint(raw.Msg), "d=I,i=10") {
		t.Fatalf("expected Kitty clear sequence instead of cover sequence while notifications open")
	}
	if m.coverManager.IsDisplayed() {
		t.Fatalf("cover must remain undisplayed while showNotifications is open")
	}

	// 3. TickMsg self-healing must NOT trigger cover reload while showNotifications is open.
	updated, _ = m.Update(TickMsg(time.Now()))
	m = updated.(Model)
	if m.coverManager.IsDisplayed() || m.coverManager.IsLoading() {
		t.Fatalf("TickMsg self-healing must not reload cover while showNotifications is open")
	}

	// 4. Closing showNotifications via keyboard must reload the album cover.
	updated, closeCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(Model)
	if m.showNotifications {
		t.Fatalf("expected showNotifications to close on Esc")
	}
	if closeCmd == nil {
		t.Fatalf("expected cover reload cmd when closing showNotifications with selectedAlbum != nil")
	}
	msg := closeCmd()
	reloadedMsg, ok := msg.(CoverLoadedMsg)
	if !ok {
		t.Fatalf("expected CoverLoadedMsg from keyboard close of notifications, got %T", msg)
	}
	if reloadedMsg.SourcePath != coverFile {
		t.Fatalf("expected reloaded cover path %q, got %q", coverFile, reloadedMsg.SourcePath)
	}
}
