package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"music/internal/app"
	"music/internal/config"
	"music/internal/i18n"
	"music/internal/library"
	"music/internal/player"
)

func setupTestApp(t *testing.T) *app.App {
	t.Helper()
	return setupTestAppWithConfig(t, nil)
}

func setupTestAppWithConfig(t *testing.T, configure func(*config.FileConfig)) *app.App {
	t.Helper()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	dbPath := filepath.Join(tmpDir, "test.db")

	settings := &config.FileConfig{
		Library: config.LibrarySettings{MusicDirs: []string{tmpDir}, DatabasePath: dbPath},
		Player:  config.PlayerSettings{MpvPath: "mock-mpv", DefaultVolume: 80},
	}
	if configure != nil {
		configure(settings)
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}

	application, err := app.NewApp(configPath)
	if err != nil {
		t.Fatalf("failed to create app: %v", err)
	}
	application.Player.EnableMockForTests()
	return application
}

func TestTuiModelKeyHandling(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30

	// Test j / k on sidebar
	newModel, _ := model.Update(tea.KeyPressMsg{Code: 'j'})
	m := newModel.(Model)
	if m.sidebarIndex != 1 {
		t.Errorf("expected sidebar index 1 after j, got %d", m.sidebarIndex)
	}

	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'k'})
	m = newModel.(Model)
	if m.sidebarIndex != 0 {
		t.Errorf("expected sidebar index 0 after k, got %d", m.sidebarIndex)
	}

	// Test tab (switch to content)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '\t'})
	m = newModel.(Model)
	if m.activePanel != PanelContent {
		t.Errorf("expected active panel Content, got %d", m.activePanel)
	}

	// Test Ctrl+B (toggle sidebar)
	newModel, _ = m.Update(tea.KeyPressMsg{Text: "ctrl+b", Code: 'b', Mod: tea.ModCtrl})
	m = newModel.(Model)
	if m.sidebarVisible {
		t.Errorf("expected sidebar hidden after ctrl+b")
	}

	// Test : (command mode)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: ':'})
	m = newModel.(Model)
	if !m.commandMode {
		t.Errorf("expected commandMode true")
	}

	// Type 'q' in command mode
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'q'})
	m = newModel.(Model)
	if m.commandBuffer != "q" {
		t.Errorf("expected commandBuffer 'q', got '%s'", m.commandBuffer)
	}

	// Cancel command mode with Esc
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 27}) // Esc
	m = newModel.(Model)
	if m.commandMode {
		t.Errorf("expected commandMode false after Esc")
	}

	// Test / (search mode)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '/'})
	m = newModel.(Model)
	if !m.searchMode {
		t.Errorf("expected searchMode true after /")
	}
}

func TestTuiViewOutput(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	// Populate some mock data in model
	model.artists = []library.Artist{{ID: "1", Name: "Xandria", AlbumCount: 11, TrackCount: 120}}
	model.albums = []library.Album{{ID: "a1", Title: "Kill the Sun", ArtistName: "Xandria", Year: 2003, TrackCount: 10}}
	model.tracks = []library.Track{{ID: "t1", Title: "Kill the Sun", ArtistName: "Xandria", Duration: 203}}

	view := model.View()
	if view.Content == "" {
		t.Fatalf("expected non-empty rendered view")
	}
}

func TestHeaderOnlyShowsStatusWhilePlaying(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.statusMsg = m.i18n.StatusReady
	if header := m.renderHeader(); strings.Contains(header, m.i18n.StatusReady) || strings.Contains(header, "●") {
		t.Fatalf("idle header displayed status notification: %q", header)
	}

	m.playerStatus.State = player.StatePlaying
	m.playerStatus.CurrentTrack = &library.Track{ID: "track", Title: "Example Track"}
	header := m.renderHeader()
	if !strings.Contains(header, fmt.Sprintf(m.i18n.NowPlaying, "Example Track")) {
		t.Fatalf("playing header omitted current track: %q", header)
	}
}

func TestSmallTerminalAndNotificationHistory(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.width, m.height = 40, 8
	if got := m.View().Content; !strings.Contains(got, m.i18n.TerminalTooSmall) {
		t.Fatalf("small terminal fallback missing: %q", got)
	}
	m.notify("one")
	m.notify("one")
	m.notify("two")
	if len(m.notifications) != 3 { // initial application status plus two distinct messages
		t.Fatalf("notification deduplication/history = %d", len(m.notifications))
	}
	m.width, m.height = 100, 30
	m.showNotifications = true
	if got := m.View().Content; !strings.Contains(got, "two") {
		t.Fatalf("notification modal missing history: %q", got)
	}
}

func TestConfigurableShortcutAndNoColor(t *testing.T) {
	application := setupTestAppWithConfig(t, func(cfg *config.FileConfig) {
		cfg.Interface.Shortcuts = map[string]string{"play_pause": "x"}
		cfg.Interface.NoColor = true
	})
	defer application.Close()
	m := New(application)
	m.width, m.height = 100, 30
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'x'})
	m = updated.(Model)
	if strings.Contains(m.View().Content, "\x1b[") {
		t.Fatal("no-color mode emitted ANSI control sequences")
	}
}

func TestListenBrainzCommandsWhenServiceUnavailable(t *testing.T) {
	m := Model{
		app:  &app.App{},
		i18n: i18n.T(),
	}

	for _, cmd := range []string{"lb sync", "lb status", "lb retry"} {
		m.statusMsg = ""
		m.ExecuteCommand(cmd)
		if m.statusMsg != m.i18n.ListenBrainzUnavailable {
			t.Fatalf("ExecuteCommand(%q) set statusMsg=%q, want %q", cmd, m.statusMsg, m.i18n.ListenBrainzUnavailable)
		}
	}
}

func TestPlaylistCommandLifecycle(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	artist, err := application.Storage.UpsertArtist("Command Artist")
	if err != nil {
		t.Fatal(err)
	}
	album, err := application.Storage.UpsertAlbum("Command Album", artist.ID, artist.Name, 2026, "", false)
	if err != nil {
		t.Fatal(err)
	}
	track := library.Track{ID: "playlist-track", Path: filepath.Join(t.TempDir(), "track.mp3"), Title: "Command Track", ArtistID: artist.ID, ArtistName: artist.Name, AlbumID: album.ID, AlbumTitle: album.Title, IsAvailable: true}
	if err := application.Storage.UpsertTrack(&track); err != nil {
		t.Fatal(err)
	}
	m := New(application)
	m.ExecuteCommand("playlist create Road Trip")
	playlist, err := application.Storage.FindPlaylistByName("Road Trip")
	if err != nil {
		t.Fatalf("create command: %v", err)
	}
	m.activeCategory = CategoryTracks
	m.tracks = []library.Track{track}
	m.activePanel = PanelContent
	m.ExecuteCommand("playlist add Road Trip")
	tracks, _ := application.Storage.GetPlaylistTracks(playlist.ID)
	if len(tracks) != 1 {
		t.Fatalf("add command stored %d tracks", len(tracks))
	}
	m.activeCategory = CategoryPlaylists
	m.selectedPlaylist = playlist
	m.tracks = tracks
	m.ExecuteCommand("playlist rename Highway")
	if _, err := application.Storage.FindPlaylistByName("Highway"); err != nil {
		t.Fatalf("rename command: %v", err)
	}
	m.ExecuteCommand("playlist remove")
	tracks, _ = application.Storage.GetPlaylistTracks(playlist.ID)
	if len(tracks) != 0 {
		t.Fatalf("remove command left %d tracks", len(tracks))
	}
	m.ExecuteCommand("playlist delete")
	if _, err := application.Storage.FindPlaylistByName("Highway"); err == nil {
		t.Fatal("delete command left playlist behind")
	}
}

func TestTuiSearch_NoLineWrapAndFixedBars(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30
	model.searchMode = true
	model.searchQuery = "nig"

	// Create long search results that would previously wrap onto 2 lines
	var results []library.SearchResult
	for i := 0; i < 36; i++ {
		results = append(results, library.SearchResult{
			EntityType: "track",
			EntityID:   fmt.Sprintf("t-%d", i),
			Title:      "A Nightmare at Green Lake (Reverse: 1999 Soundtrack)",
			Subtitle:   "Faixa • The 1999 — A Nightmare at Green Lake (Reverse: 1999 Original Game Soundtrack) (04:15)",
		})
	}
	model.searchResults = results

	view := model.View()
	lines := strings.Split(view.Content, "\n")

	if len(lines) > model.height {
		t.Fatalf("rendered view height %d exceeds terminal height %d (lines wrapped and pushed bars)", len(lines), model.height)
	}

	// Verify that the search input bar and player bar are present in the rendered view
	if !strings.Contains(view.Content, "Search:") && !strings.Contains(view.Content, "Pesquisar:") {
		t.Errorf("expected search bar to remain visible at bottom, not pushed off")
	}
	if !strings.Contains(view.Content, "No track playing") && !strings.Contains(view.Content, "Nenhuma música em reprodução") &&
		!strings.Contains(view.Content, "STOPPED") && !strings.Contains(view.Content, "PARADO") {
		t.Errorf("expected player bar to remain visible at bottom, not pushed off")
	}
}

func TestTui_LanguageSwitchingCommand(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30

	// 1. Initial should be English
	if model.i18n.CatArtists != "Artists" {
		t.Fatalf("expected English Artists, got: %s", model.i18n.CatArtists)
	}

	// 2. Switch to Portuguese via command
	model.commandMode = true
	model.commandBuffer = "lang pt"
	newModel, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = newModel.(Model)

	if model.i18n.CatArtists != "Artistas" {
		t.Fatalf("expected Portuguese Artistas, got: %s", model.i18n.CatArtists)
	}
	if !strings.Contains(model.statusMsg, "pt") {
		t.Fatalf("expected status message confirming pt, got: %s", model.statusMsg)
	}

	// Check view content in Portuguese
	viewPT := model.View().Content
	if !strings.Contains(viewPT, "Artistas") {
		t.Errorf("expected view to contain 'Artistas', got:\n%s", viewPT)
	}

	// 3. Switch back to English via command
	model.commandMode = true
	model.commandBuffer = "lang en"
	newModel, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = newModel.(Model)

	if model.i18n.CatArtists != "Artists" {
		t.Fatalf("expected English Artists, got: %s", model.i18n.CatArtists)
	}
	if !strings.Contains(model.statusMsg, "en") {
		t.Fatalf("expected status message confirming en, got: %s", model.statusMsg)
	}

	// Check view content in English
	viewEN := model.View().Content
	if !strings.Contains(viewEN, "Artists") {
		t.Errorf("expected view to contain 'Artists', got:\n%s", viewEN)
	}
}

func TestTUI_MostPlayedCategory(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	// 1. Initially in Most Played category, empty state
	model.activeCategory = CategoryMostPlayed
	model.tracks = nil
	view := model.View().Content
	if !strings.Contains(view, model.i18n.EmptyMostPlayed) {
		t.Fatalf("expected view to contain empty state message %q, got: %s", model.i18n.EmptyMostPlayed, view)
	}

	// 2. Insert tracks and simulate playback history
	art, _ := application.Storage.UpsertArtist("Nightwish")
	alb, _ := application.Storage.UpsertAlbum("Once", art.ID, "Nightwish", 2004, "", false)
	t1 := &library.Track{Path: "/m/nemo.mp3", Title: "Nemo", ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title, Duration: 276}
	t2 := &library.Track{Path: "/m/wish.mp3", Title: "Wish I Had An Angel", ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title, Duration: 243}
	_ = application.Storage.UpsertTrack(t1)
	_ = application.Storage.UpsertTrack(t2)
	t1Saved, _ := application.Storage.GetTrackByPath(t1.Path)
	t2Saved, _ := application.Storage.GetTrackByPath(t2.Path)

	_ = application.Storage.RecordPlayback(t1Saved, 276)
	_ = application.Storage.RecordPlayback(t1Saved, 276)
	_ = application.Storage.RecordPlayback(t2Saved, 243)

	// 3. Test ExecuteCommand :top
	cmd := model.ExecuteCommand("top")
	if cmd == nil {
		t.Fatalf("expected command for :top")
	}
	if model.activeCategory != CategoryMostPlayed {
		t.Fatalf("expected activeCategory to be CategoryMostPlayed, got %v", model.activeCategory)
	}
	if model.sidebarIndex != int(CategoryMostPlayed) {
		t.Fatalf("expected sidebarIndex to be %d, got %d", CategoryMostPlayed, model.sidebarIndex)
	}
	if model.activePanel != PanelContent {
		t.Fatalf("expected activePanel to be PanelContent, got %v", model.activePanel)
	}

	// 4. Test loadCategoryDataCmd
	dataCmd := model.loadCategoryDataCmd()
	msg := dataCmd()
	dataLoaded, ok := msg.(DataLoadedMsg)
	if !ok {
		t.Fatalf("expected DataLoadedMsg, got %T", msg)
	}
	if len(dataLoaded.Tracks) != 2 {
		t.Fatalf("expected 2 most played tracks, got %d", len(dataLoaded.Tracks))
	}
	if dataLoaded.Tracks[0].ID != t1Saved.ID || dataLoaded.Tracks[0].PlayCount != 2 {
		t.Errorf("expected 1st track to be Nemo with play count 2, got %s (%d)", dataLoaded.Tracks[0].Title, dataLoaded.Tracks[0].PlayCount)
	}
	if dataLoaded.Tracks[1].ID != t2Saved.ID || dataLoaded.Tracks[1].PlayCount != 1 {
		t.Errorf("expected 2nd track to be Wish I Had An Angel with play count 1, got %s (%d)", dataLoaded.Tracks[1].Title, dataLoaded.Tracks[1].PlayCount)
	}

	// 5. Update model with loaded data and verify view rendering
	newModel, _ := model.Update(dataLoaded)
	model = newModel.(Model)
	contentView := model.View().Content

	if !strings.Contains(contentView, "01.") || !strings.Contains(contentView, "Nemo") || !strings.Contains(contentView, "[2x]") {
		t.Errorf("expected view to contain '01.', 'Nemo' and '[2x]', got:\n%s", contentView)
	}
	if !strings.Contains(contentView, "02.") || !strings.Contains(contentView, "Wish I Had An Angel") || !strings.Contains(contentView, "[1x]") {
		t.Errorf("expected view to contain '02.', 'Wish I Had An Angel' and '[1x]', got:\n%s", contentView)
	}

	// 6. Test Enter on top track initiates playback
	model.contentIndex = 0
	newModel, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = newModel.(Model)
	if !strings.Contains(model.statusMsg, "Nemo") {
		t.Errorf("expected statusMsg to indicate Nemo is playing, got %q", model.statusMsg)
	}
}

func TestTUI_MuteShortcutAndCommand(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	// 1. Initial state: not muted
	if model.app.Player.IsMuted() {
		t.Fatalf("expected initial player not muted")
	}

	// 2. Press Ctrl+M
	newModel, _ := model.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModCtrl, Text: "ctrl+m"})
	model = newModel.(Model)

	if !model.app.Player.IsMuted() {
		t.Fatalf("expected player to be muted after Ctrl+M")
	}
	if !strings.Contains(model.statusMsg, model.i18n.AudioMuted) {
		t.Errorf("expected statusMsg to contain %q, got %q", model.i18n.AudioMuted, model.statusMsg)
	}

	// Verify view rendering has Vol: MUDO or Vol: MUTED
	view := model.View().Content
	expectedMutedTag := fmt.Sprintf(model.i18n.VolMuted, model.app.Player.GetStatus().Volume)
	if !strings.Contains(view, expectedMutedTag) {
		t.Errorf("expected view to contain %q, got:\n%s", expectedMutedTag, view)
	}

	// 3. Press Shift+M ('M') -> un-mute (fallback alias)
	newModel, _ = model.Update(tea.KeyPressMsg{Code: 'M', Text: "M"})
	model = newModel.(Model)

	if model.app.Player.IsMuted() {
		t.Fatalf("expected player to be un-muted after second Mute shortcut")
	}
	expectedUnmutedMsg := fmt.Sprintf(model.i18n.AudioUnmuted, model.app.Player.GetStatus().Volume)
	if !strings.Contains(model.statusMsg, expectedUnmutedMsg) {
		t.Errorf("expected statusMsg to contain %q, got %q", expectedUnmutedMsg, model.statusMsg)
	}

	// 4. Test :mute command
	cmd := model.ExecuteCommand("mute")
	if cmd != nil {
		t.Errorf("expected nil cmd from :mute")
	}
	if !model.app.Player.IsMuted() {
		t.Fatalf("expected player to be muted after :mute command")
	}

	model.ExecuteCommand("mute")
	if model.app.Player.IsMuted() {
		t.Fatalf("expected player to be un-muted after second :mute command")
	}
}

func TestTUI_EscNavigatesBackLikeH(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35

	// 1. Move focus to content panel inside an album
	model.activePanel = PanelContent
	model.selectedAlbum = &library.Album{ID: "alb-1", Title: "Test Album"}

	// 2. Press Esc -> should go back from album view (selectedAlbum = nil)
	newModel, _ := model.Update(tea.KeyPressMsg{Code: 27}) // Esc
	model = newModel.(Model)

	if model.selectedAlbum != nil {
		t.Fatalf("expected selectedAlbum to be nil after Esc, got %+v", model.selectedAlbum)
	}

	// 3. From top-level content panel, pressing Esc should focus sidebar (just like 'h')
	if model.activePanel != PanelContent {
		t.Fatalf("expected activePanel still Content, got %v", model.activePanel)
	}
	newModel, _ = model.Update(tea.KeyPressMsg{Code: 27}) // Esc
	model = newModel.(Model)

	if model.activePanel != PanelSidebar {
		t.Fatalf("expected activePanel to be PanelSidebar after Esc, got %v", model.activePanel)
	}

	// 4. Pressing Esc while already on sidebar stays on sidebar and does NOT quit
	newModel, cmd := model.Update(tea.KeyPressMsg{Code: 27}) // Esc
	model = newModel.(Model)
	if cmd != nil {
		t.Errorf("expected nil cmd (no quit) when pressing Esc on sidebar, got %v", cmd)
	}
	if model.activePanel != PanelSidebar {
		t.Errorf("expected activePanel still PanelSidebar, got %v", model.activePanel)
	}
}

func TestTuiUnicodeAndAccentsInput(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)

	// 1. Enter Search mode
	newModel, _ := model.Update(tea.KeyPressMsg{Code: '/'})
	m := newModel.(Model)
	if !m.searchMode {
		t.Fatalf("expected searchMode true")
	}

	// Type "Legião Urbana" with accents and spaces
	inputRunes := []rune("Legião Urbana")
	for _, r := range inputRunes {
		newModel, _ = m.Update(tea.KeyPressMsg{Text: string(r), Code: r})
		m = newModel.(Model)
	}

	if m.searchQuery != "Legião Urbana" {
		t.Errorf("expected searchQuery 'Legião Urbana', got %q", m.searchQuery)
	}

	// Test backspace on multi-byte rune ('a')
	newModel, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = newModel.(Model)
	if m.searchQuery != "Legião Urban" {
		t.Errorf("expected 'Legião Urban' after backspace, got %q", m.searchQuery)
	}

	// Exit search mode
	newModel, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = newModel.(Model)
	if m.searchMode || m.searchQuery != "" {
		t.Errorf("expected searchMode false and empty query after Esc")
	}

	// 2. Enter Command mode
	newModel, _ = m.Update(tea.KeyPressMsg{Code: ':'})
	m = newModel.(Model)
	if !m.commandMode {
		t.Fatalf("expected commandMode true")
	}

	// Type accented command text e.g. "canção"
	for _, r := range []rune("canção") {
		newModel, _ = m.Update(tea.KeyPressMsg{Text: string(r), Code: r})
		m = newModel.(Model)
	}
	if m.commandBuffer != "canção" {
		t.Errorf("expected commandBuffer 'canção', got %q", m.commandBuffer)
	}

	// Backspace on multi-byte rune ('o', then 'ã')
	newModel, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = newModel.(Model)
	if m.commandBuffer != "cançã" {
		t.Errorf("expected 'cançã', got %q", m.commandBuffer)
	}

	newModel, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = newModel.(Model)
	if m.commandBuffer != "canç" {
		t.Errorf("expected 'canç', got %q", m.commandBuffer)
	}
}

func TestSearchDebounceCancelsStaleQueries(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	stale := model.searchCmd("a")
	latest := model.searchCmd("ab")
	staleMsg := stale().(SearchResultsMsg)
	if !staleMsg.Canceled {
		t.Fatal("stale search was not canceled before hitting storage")
	}
	latestMsg := latest().(SearchResultsMsg)
	if latestMsg.Canceled || latestMsg.Err != nil || latestMsg.Query != "ab" {
		t.Fatalf("latest search result = %+v", latestMsg)
	}
}

func TestCompletedScanReloadsCurrentCategoryOnTick(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	before := model.lastScanGeneration
	if err := os.WriteFile(filepath.Join(application.ActiveConfigSnapshot().MusicDirs[0], "scan-reload.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	application.TriggerRescan()
	if application.GetScanGeneration() == before {
		t.Fatal("scan generation did not advance")
	}
	updated, cmd := model.Update(TickMsg(time.Now().Add(time.Second)))
	after := updated.(Model)
	if after.lastScanGeneration != application.GetScanGeneration() {
		t.Fatal("model did not observe completed scan")
	}
	if cmd == nil {
		t.Fatal("completed scan did not schedule category reload")
	}
	if after.scanCompletionMsg == "" || !after.statusExpiry.After(time.Now()) {
		t.Fatal("completed scan did not receive a temporary display lifetime")
	}
	updated, _ = after.Update(TickMsg(time.Now().Add(12 * time.Second)))
	after = updated.(Model)
	if after.statusMsg != after.i18n.StatusReady {
		t.Fatalf("completed scan status did not expire: %q", after.statusMsg)
	}
}

func TestCommandPaletteAutocompleteAndPersistentFeedback(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.width, m.height = 110, 36

	updated, _ := m.Update(tea.KeyPressMsg{Code: ':'})
	m = updated.(Model)
	if !strings.Contains(m.renderCommandBar(), m.i18n.CommandListTitle) || !strings.Contains(m.renderCommandBar(), ":settings") {
		t.Fatal("command palette did not preview available commands")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.commandBuffer != "listenbrainz " {
		t.Fatalf("Tab completion = %q", m.commandBuffer)
	}
	if !strings.Contains(m.renderCommandBar(), "listenbrainz status") {
		t.Fatal("ListenBrainz subcommands were not previewed")
	}

	m.commandMode = false
	m.ExecuteCommand("listenbrainz status")
	status := m.statusMsg
	if status == "" || !m.statusExpiry.After(time.Now()) {
		t.Fatal("command feedback did not receive a readable lifetime")
	}
	updated, _ = m.Update(TickMsg(time.Now().Add(100 * time.Millisecond)))
	m = updated.(Model)
	if m.statusMsg != status {
		t.Fatalf("tick erased command feedback immediately: %q", m.statusMsg)
	}
}

func TestSearchEnterHidesInputAndEscapeRestoresPreviousContext(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.width, m.height = 100, 30
	m.activePanel = PanelSidebar
	m.contentIndex = 3

	updated, _ := m.Update(tea.KeyPressMsg{Code: '/'})
	m = updated.(Model)
	for _, r := range []rune("miles") {
		updated, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = updated.(Model)
	}
	m.searchResults = []library.SearchResult{{EntityType: "track", Title: "So What"}}
	m.contentIndex = 0
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.searchMode {
		t.Fatal("Enter should leave search editing mode")
	}
	if strings.Contains(m.View().Content, m.i18n.SearchPrompt) {
		t.Fatal("search input remained visible after Enter")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: '/'})
	m = updated.(Model)
	if !m.searchMode || m.searchQuery != "" || m.searchResults != nil {
		t.Fatalf("reopened search did not start empty: mode=%v query=%q results=%v", m.searchMode, m.searchQuery, m.searchResults)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = updated.(Model)
	if m.searchQuery != "" || m.searchResults != nil || m.contentIndex != 3 || m.activePanel != PanelSidebar {
		t.Fatalf("search context was not restored: query=%q index=%d panel=%d", m.searchQuery, m.contentIndex, m.activePanel)
	}
}

func execDataLoad(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			if subMsg := sub(); subMsg != nil {
				if dl, ok := subMsg.(DataLoadedMsg); ok {
					updated, _ := m.Update(dl)
					m = updated.(Model)
				}
			}
		}
		return m
	}
	if dl, ok := msg.(DataLoadedMsg); ok {
		updated, _ := m.Update(dl)
		m = updated.(Model)
	}
	return m
}

func TestTUI_FavoritesEntitiesTabsDrilldownClampAndHeartIndicators(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	art1, _ := application.Storage.UpsertArtist("Dianne")
	art2, _ := application.Storage.UpsertArtist("Xandria")
	alb1, _ := application.Storage.UpsertAlbum("Soul Collector", art1.ID, art1.Name, 2024, "", false)
	alb2, _ := application.Storage.UpsertAlbum("Sacrificium", art2.ID, art2.Name, 2014, "", false)

	trk1 := &library.Track{
		ID: "trk-dianne-1", Path: "/music/dianne/soul/01.flac", Title: "Soul Collector",
		ArtistID: art1.ID, ArtistName: art1.Name, AlbumID: alb1.ID, AlbumTitle: alb1.Title,
		TrackNumber: 1, DiscNumber: 1, Duration: 240, IsAvailable: true,
	}
	trk2 := &library.Track{
		ID: "trk-xandria-1", Path: "/music/xandria/sac/01.flac", Title: "Nightfall",
		ArtistID: art2.ID, ArtistName: art2.Name, AlbumID: alb2.ID, AlbumTitle: alb2.Title,
		TrackNumber: 1, DiscNumber: 1, Duration: 230, IsAvailable: true,
	}
	_ = application.Storage.UpsertTrack(trk1)
	_ = application.Storage.UpsertTrack(trk2)
	_ = application.Storage.UpdateAlbumAndArtistCounts()

	// Consolidated multi-artist album via ApplyScanBatch
	ostTracks := []*library.Track{
		{
			Path: "/music/OST/Atomic/01.flac", Title: "OST One",
			ArtistName: "Dianne", AlbumTitle: "Atomic Heart", Duration: 180, IsAvailable: true,
		},
		{
			Path: "/music/OST/Atomic/02.flac", Title: "OST Two",
			ArtistName: "Xandria", AlbumTitle: "Atomic Heart", Duration: 190, IsAvailable: true,
		},
	}
	if err := application.Storage.ApplyScanBatch(ostTracks); err != nil {
		t.Fatal(err)
	}
	if err := application.Storage.FinalizeScan([]string{trk1.Path, trk2.Path, ostTracks[0].Path, ostTracks[1].Path}); err != nil {
		t.Fatal(err)
	}

	i18n.SetLocale("en")
	m := New(application)
	m.i18n = i18n.T()
	m.width, m.height = 110, 34

	// 1. Verify category switch clears stale tracks slice so 'f' does not toggle a stale track.
	m.activeCategory = CategoryTracks
	m.activePanel = PanelContent
	m.tracks = []library.Track{*trk1}
	m.contentIndex = 0
	m.activePanel = PanelSidebar
	m.sidebarIndex = int(CategoryAlbums)
	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if len(m.tracks) != 0 {
		t.Fatalf("expected stale m.tracks cleared when switching to Albums, got %d", len(m.tracks))
	}
	// Even before DataLoadedMsg arrives, pressing 'f' must NOT favorite stale trk1.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if application.Storage.IsFavorite(trk1.ID) {
		t.Fatal("stale track was favorited after switching away from CategoryTracks")
	}
	m = execDataLoad(m, cmd)

	// 2. Favorite two albums via 'f' in CategoryAlbums and verify ♥ + Various Artists display.
	if len(m.albums) < 3 {
		t.Fatalf("expected 3 albums (Atomic Heart, Sacrificium, Soul Collector), got %d", len(m.albums))
	}
	var ostIdx, sacIdx, soulIdx int
	for idx, a := range m.albums {
		switch a.Title {
		case "Atomic Heart":
			ostIdx = idx
		case "Sacrificium":
			sacIdx = idx
		case "Soul Collector":
			soulIdx = idx
		}
	}

	m.contentIndex = sacIdx
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	m.contentIndex = soulIdx
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if !application.Storage.IsFavoriteAlbum(alb1.ID) || !application.Storage.IsFavoriteAlbum(alb2.ID) {
		t.Fatal("expected both albums to be favorited via 'f'")
	}

	albListView := ansi.Strip(m.View().Content)
	if !strings.Contains(albListView, "♥") {
		t.Fatalf("expected ♥ indicator in album list:\n%s", albListView)
	}
	if !strings.Contains(albListView, "Various Artists") {
		t.Fatalf("expected 'Various Artists' for consolidated album in EN:\n%s", albListView)
	}
	_ = ostIdx

	// Verify Portuguese localization for Various Artists
	i18n.SetLocale("pt")
	m.i18n = i18n.T()
	ptView := ansi.Strip(m.View().Content)
	if !strings.Contains(ptView, "Vários Artistas") {
		t.Fatalf("expected 'Vários Artistas' for consolidated album in PT:\n%s", ptView)
	}
	i18n.SetLocale("en")
	m.i18n = i18n.T()

	// 3. Test 'F' on album detail (non-Kitty TextCoverBox & Kitty RenderPlaceholder) + ♥ indicator.
	m.contentIndex = ostIdx
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.selectedAlbum == nil || m.selectedAlbum.Title != "Atomic Heart" {
		t.Fatalf("expected open album Atomic Heart, got %+v", m.selectedAlbum)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'F', Text: "F"})
	m = updated.(Model)
	if !application.Storage.IsFavoriteAlbum(m.selectedAlbum.ID) {
		t.Fatal("expected 'F' to favorite open album")
	}
	detailView := ansi.Strip(m.View().Content)
	if !strings.Contains(detailView, "♥") {
		t.Fatalf("expected ♥ in album detail card:\n%s", detailView)
	}
	cm := NewCoverManager(t.TempDir())
	kittyPlaceholder := ansi.Strip(cm.renderPlaceholder(20, 9, m.selectedAlbum.Title, m.albumArtistDisplay(*m.selectedAlbum), 2023, 2, "06:10", true, 40))
	if !strings.Contains(kittyPlaceholder, "♥") || !strings.Contains(kittyPlaceholder, "Various Artists") {
		t.Fatalf("expected ♥ and Various Artists in Kitty placeholder:\n%s", kittyPlaceholder)
	}
	// Toggle off Atomic Heart so only Sacrificium & Soul Collector remain favorited.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'F', Text: "F"})
	m = updated.(Model)
	if application.Storage.IsFavoriteAlbum(m.selectedAlbum.ID) {
		t.Fatal("expected second 'F' to unfavorite open album")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = updated.(Model)

	// 4. Test 'f' on artist in CategoryArtists and 'F' on artist detail.
	m.activePanel = PanelSidebar
	m.sidebarIndex = int(CategoryArtists)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = execDataLoad(updated.(Model), cmd)
	m.contentIndex = 0 // Dianne
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if !application.Storage.IsFavoriteArtist(art1.ID) {
		t.Fatal("expected Dianne to be favorited via 'f'")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "♥") {
		t.Fatal("expected ♥ indicator in artist list")
	}
	// Enter Dianne detail and toggle favorite off & back on with 'F'
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.selectedArtist == nil || m.selectedArtist.ID != art1.ID {
		t.Fatalf("expected selectedArtist Dianne, got %+v", m.selectedArtist)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'F', Text: "F"})
	m = updated.(Model)
	if application.Storage.IsFavoriteArtist(art1.ID) {
		t.Fatal("expected 'F' in artist detail to unfavorite artist")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'F', Text: "F"})
	m = updated.(Model)
	if !application.Storage.IsFavoriteArtist(art1.ID) {
		t.Fatal("expected second 'F' in artist detail to favorite artist")
	}

	// 5. Test 'f' in search results for track, album, artist + ♥ rendering.
	m.selectedArtist = nil
	m.searchResults = []library.SearchResult{
		{EntityType: "track", EntityID: trk1.ID, Title: trk1.Title, Track: trk1},
		{EntityType: "album", EntityID: alb1.ID, Title: alb1.Title, Album: alb1},
		{EntityType: "artist", EntityID: art2.ID, Title: art2.Name, Artist: art2},
	}
	m.activePanel = PanelContent
	m.contentIndex = 0
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	m.contentIndex = 2
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if !application.Storage.IsFavorite(trk1.ID) || !application.Storage.IsFavoriteArtist(art2.ID) {
		t.Fatal("expected 'f' in searchResults to toggle track and artist favorites")
	}
	searchView := ansi.Strip(m.View().Content)
	if strings.Count(searchView, "♥") < 3 {
		t.Fatalf("expected 3 ♥ indicators in search results, got view:\n%s", searchView)
	}
	m.searchResults = nil

	// 6. Test CategoryFavorites vertical menu, drill-down, navigateBack (h/Esc), and clamp on removing last item.
	m.activePanel = PanelSidebar
	m.sidebarIndex = int(CategoryFavorites)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = execDataLoad(updated.(Model), cmd)

	if m.favoritesSection != favoritesSectionMenu {
		t.Fatalf("expected favoritesSectionMenu on entering Favorites, got %v", m.favoritesSection)
	}
	favMenu := ansi.Strip(m.View().Content)
	if !strings.Contains(favMenu, "Tracks (1)") || !strings.Contains(favMenu, "Albums (2)") || !strings.Contains(favMenu, "Artists (2)") {
		t.Fatalf("unexpected Favorites menu:\n%s", favMenu)
	}
	if strings.Contains(favMenu, "Tracks (1) | Albums (2)") {
		t.Fatalf("expected vertical menu without horizontal tabs, got:\n%s", favMenu)
	}

	// Legacy '1'/'2'/'3' keys must not switch sections anymore.
	updated, _ = m.Update(tea.KeyPressMsg{Code: '3', Text: "3"})
	m = updated.(Model)
	if m.favoritesSection != favoritesSectionMenu {
		t.Fatalf("expected '3' to leave favoritesSectionMenu unchanged, got %v", m.favoritesSection)
	}

	// Move to Artists (index 2) and open with 'l', then drill-down into artist -> album -> tracks -> back step by step.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionArtists {
		t.Fatalf("expected favoritesSectionArtists after 'l', got %v", m.favoritesSection)
	}
	if bc := m.buildBreadcrumb(); bc != "Favorites > Artists" {
		t.Fatalf("unexpected breadcrumb for Favorites Artists: %q", bc)
	}
	m.contentIndex = 0
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = updated.(Model)
	if m.selectedArtist == nil || len(m.albums) == 0 {
		t.Fatalf("expected drill-down into favorite artist albums, got artist=%+v albums=%d", m.selectedArtist, len(m.albums))
	}
	if bc := m.buildBreadcrumb(); !strings.HasPrefix(bc, "Favorites > Artists > "+m.selectedArtist.Name) {
		t.Fatalf("unexpected breadcrumb inside favorite artist: %q", bc)
	}
	m.contentIndex = 0
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.selectedAlbum == nil || len(m.tracks) == 0 {
		t.Fatalf("expected drill-down into album tracks from favorite artist, got album=%+v tracks=%d", m.selectedAlbum, len(m.tracks))
	}
	if bc := m.buildBreadcrumb(); !strings.Contains(bc, "Favorites > Artists > ") || !strings.HasSuffix(bc, " > "+m.selectedAlbum.Title) {
		t.Fatalf("unexpected breadcrumb inside favorite artist album: %q", bc)
	}
	// Back to artist's albums must preserve artist's albums (not overwrite with favorite albums).
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = updated.(Model)
	if m.selectedAlbum != nil || m.selectedArtist == nil || len(m.albums) == 0 {
		t.Fatalf("expected back to favorite artist's albums, got artist=%+v album=%+v albums=%d", m.selectedArtist, m.selectedAlbum, len(m.albums))
	}
	// Back via Esc to Favorites > Artists list.
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = execDataLoad(updated.(Model), cmd)
	if m.selectedArtist != nil || m.favoritesSection != favoritesSectionArtists {
		t.Fatalf("expected back to Favorites Artists list, got artist=%+v section=%v", m.selectedArtist, m.favoritesSection)
	}
	// Back via 'h' to Favorites vertical menu, restoring cursor at Artists (index 2).
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionMenu || m.contentIndex != 2 {
		t.Fatalf("expected back to Favorites menu at index 2, got section=%v index=%d", m.favoritesSection, m.contentIndex)
	}

	// Move up to Albums (index 1), open with Enter, and remove the LAST album (index 1 -> clamp to index 0).
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionAlbums || len(m.albums) != 2 {
		t.Fatalf("expected 2 favorite albums, got section=%v len=%d", m.favoritesSection, len(m.albums))
	}
	if bc := m.buildBreadcrumb(); bc != "Favorites > Albums" {
		t.Fatalf("unexpected breadcrumb for Favorites Albums: %q", bc)
	}
	m.contentIndex = 1
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = execDataLoad(updated.(Model), cmd)
	if len(m.albums) != 1 || m.contentIndex != 0 {
		t.Fatalf("expected contentIndex clamped to 0 after removing last favorite album, got len=%d index=%d", len(m.albums), m.contentIndex)
	}
	// Drill-down directly from Favorites > Albums -> Album -> Back via Esc -> Back via 'h' to menu.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = updated.(Model)
	if m.selectedAlbum == nil {
		t.Fatal("expected drill-down from Favorites > Albums into album")
	}
	if bc := m.buildBreadcrumb(); bc != "Favorites > Albums > "+m.selectedAlbum.Title {
		t.Fatalf("unexpected breadcrumb for Favorites > Albums > Album: %q", bc)
	}
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = execDataLoad(updated.(Model), cmd)
	if m.selectedAlbum != nil || m.favoritesSection != favoritesSectionAlbums {
		t.Fatalf("expected back from album opened via Favorites > Albums, album=%+v section=%v", m.selectedAlbum, m.favoritesSection)
	}
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionMenu || m.contentIndex != 1 {
		t.Fatalf("expected back to Favorites menu at index 1, got section=%v index=%d", m.favoritesSection, m.contentIndex)
	}

	// Move up to Tracks (index 0), open with 'l', unfavorite track, and step back to menu then sidebar.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionTracks || len(m.tracks) != 1 {
		t.Fatalf("expected favoritesSectionTracks with 1 track, got section=%v len=%d", m.favoritesSection, len(m.tracks))
	}
	if bc := m.buildBreadcrumb(); bc != "Favorites > Tracks" {
		t.Fatalf("unexpected breadcrumb for Favorites Tracks: %q", bc)
	}
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = execDataLoad(updated.(Model), cmd)
	if len(m.tracks) != 0 || m.contentIndex != 0 {
		t.Fatalf("expected 0 favorite tracks after 'f', got len=%d index=%d", len(m.tracks), m.contentIndex)
	}
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionMenu || m.contentIndex != 0 {
		t.Fatalf("expected back to Favorites menu at index 0, got section=%v index=%d", m.favoritesSection, m.contentIndex)
	}
	if updatedMenu := ansi.Strip(m.View().Content); !strings.Contains(updatedMenu, "Tracks (0)") {
		t.Fatalf("expected Tracks (0) in Favorites menu after unfavoriting:\n%s", updatedMenu)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = updated.(Model)
	if m.activePanel != PanelSidebar {
		t.Fatalf("expected 'h' from Favorites menu to focus PanelSidebar, got %v", m.activePanel)
	}
}

func TestTUI_SearchConfirmThenSidebarSwitchToFavorites(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	art, _ := application.Storage.UpsertArtist("Miles Davis")
	alb, _ := application.Storage.UpsertAlbum("Kind of Blue", art.ID, art.Name, 1959, "", false)
	trk := &library.Track{
		ID: "trk-so-what", Path: "/music/miles/so-what.flac", Title: "So What",
		ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title,
		TrackNumber: 1, DiscNumber: 1, Duration: 562, IsAvailable: true,
	}
	if err := application.Storage.UpsertTrack(trk); err != nil {
		t.Fatal(err)
	}
	_ = application.Storage.UpdateAlbumAndArtistCounts()
	_, _ = application.Storage.ToggleFavorite(trk.ID)
	_, _ = application.Storage.ToggleFavoriteAlbum(alb.ID)
	_, _ = application.Storage.ToggleFavoriteArtist(art.ID)

	i18n.SetLocale("en")
	m := New(application)
	m.i18n = i18n.T()
	m.width, m.height = 100, 30

	// 1. Open search, type query, receive search results, and confirm with Enter.
	updated, _ := m.Update(tea.KeyPressMsg{Code: '/'})
	m = updated.(Model)
	for _, r := range []rune("so what") {
		updated, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = updated.(Model)
	}
	staleSearchCmd := m.searchCmd("so what")
	updated, _ = m.Update(SearchResultsMsg{
		Query:      m.searchQuery,
		Generation: m.searchGeneration.Load(),
		Results: []library.SearchResult{
			{EntityType: "track", EntityID: trk.ID, Title: trk.Title, Track: trk},
		},
	})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.searchMode || len(m.searchResults) != 1 {
		t.Fatalf("expected confirmed search results visible, searchMode=%v len=%d", m.searchMode, len(m.searchResults))
	}

	// 2. Return to sidebar via 'h', navigate to Favorites, and enter with 'l'.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = updated.(Model)
	if m.activePanel != PanelSidebar {
		t.Fatalf("expected PanelSidebar after 'h', got %v", m.activePanel)
	}
	m.sidebarIndex = int(CategoryFavorites)
	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = execDataLoad(updated.(Model), cmd)

	// Any in-flight SearchResultsMsg from before switching category must be ignored.
	updated, _ = m.Update(staleSearchCmd())
	m = updated.(Model)

	if m.searchQuery != "" || len(m.searchResults) != 0 {
		t.Fatalf("expected search state cleared when switching to Favorites, query=%q results=%d", m.searchQuery, len(m.searchResults))
	}
	if m.activeCategory != CategoryFavorites || m.activePanel != PanelContent || m.favoritesSection != favoritesSectionMenu {
		t.Fatalf("unexpected state after entering Favorites: cat=%v panel=%v section=%v", m.activeCategory, m.activePanel, m.favoritesSection)
	}
	favView := ansi.Strip(m.View().Content)
	if !strings.Contains(favView, "Tracks (1)") || !strings.Contains(favView, "Albums (1)") || !strings.Contains(favView, "Artists (1)") {
		t.Fatalf("expected Favorites vertical menu instead of search results:\n%s", favView)
	}

	// 3. Navigate inside Favorites with 'j' and 'l' (must open Albums, not stall).
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionAlbums || len(m.albums) != 1 {
		t.Fatalf("expected 'l' inside Favorites to open Albums, got section=%v len=%d", m.favoritesSection, len(m.albums))
	}

	// 4. Repeat search + Enter -> Tab back to sidebar -> Enter on Favorites.
	updated, _ = m.Update(tea.KeyPressMsg{Code: '/'})
	m = updated.(Model)
	for _, r := range []rune("blue") {
		updated, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = updated.(Model)
	}
	updated, _ = m.Update(SearchResultsMsg{
		Query:      m.searchQuery,
		Generation: m.searchGeneration.Load(),
		Results: []library.SearchResult{
			{EntityType: "album", EntityID: alb.ID, Title: alb.Title, Album: alb},
		},
	})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.activePanel != PanelSidebar {
		t.Fatalf("expected PanelSidebar after Tab, got %v", m.activePanel)
	}
	m.sidebarIndex = int(CategoryFavorites)
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = execDataLoad(updated.(Model), cmd)
	if m.searchQuery != "" || len(m.searchResults) != 0 || m.favoritesSection != favoritesSectionMenu {
		t.Fatalf("expected clean Favorites menu after Tab + Enter, query=%q results=%d section=%v", m.searchQuery, len(m.searchResults), m.favoritesSection)
	}
	updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = execDataLoad(updated.(Model), cmd)
	if m.favoritesSection != favoritesSectionTracks || len(m.tracks) != 1 {
		t.Fatalf("expected Enter on Favorites menu row 0 to open Tracks, got section=%v len=%d", m.favoritesSection, len(m.tracks))
	}
}

func TestSelectedTrackForActionNilAfterNavigateBack(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.activeCategory = CategoryAlbums
	m.activePanel = PanelContent
	m.albums = []library.Album{{ID: "alb-1", Title: "Album One"}}
	m.selectedAlbum = &m.albums[0]
	m.tracks = []library.Track{{ID: "trk-1", Title: "Album Track"}}
	m.contentIndex = 0

	if got := m.selectedTrackForAction(); got == nil || got.ID != "trk-1" {
		t.Fatalf("expected selected track trk-1 inside album, got %+v", got)
	}

	if handled, _ := m.navigateBack(); !handled {
		t.Fatal("expected navigateBack to handle leaving album")
	}
	if m.selectedAlbum != nil {
		t.Fatal("expected selectedAlbum=nil after navigateBack")
	}
	// Stale m.tracks remains populated, but current view is now albums.
	if got := m.selectedTrackForAction(); got != nil {
		t.Fatalf("expected nil selectedTrackForAction after leaving album, got %+v", got)
	}
}
