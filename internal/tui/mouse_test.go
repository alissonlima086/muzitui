package tui

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"music/internal/app"
	"music/internal/config"
	"music/internal/i18n"
	"music/internal/library"
	"music/internal/player"
	"music/internal/secrets"
)

func TestMouseClick_SidebarCategories(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.sidebarVisible = true

	// Category 0: Artistas (Y = 3)
	// Category 1: Álbuns (Y = 4)
	// Category 2: Todas as Faixas (Y = 5)

	// Click Category 1 (Álbuns)
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      5,
		Y:      4,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.activeCategory != CategoryAlbums {
		t.Fatalf("expected activeCategory CategoryAlbums, got %v", m.activeCategory)
	}
	if m.sidebarIndex != 1 {
		t.Fatalf("expected sidebarIndex 1, got %d", m.sidebarIndex)
	}
	if m.activePanel != PanelContent {
		t.Fatalf("expected activePanel PanelContent after category click, got %d", m.activePanel)
	}

	// Click Category 2 (Todas as Faixas)
	newModel, _ = m.Update(tea.MouseClickMsg{
		X:      10,
		Y:      5,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.activeCategory != CategoryTracks {
		t.Fatalf("expected activeCategory CategoryTracks, got %v", m.activeCategory)
	}
	if m.sidebarIndex != 2 {
		t.Fatalf("expected sidebarIndex 2, got %d", m.sidebarIndex)
	}
}

func TestMouseClick_ContentSelectionAndAlternation(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.activePanel = PanelSidebar
	m.activeCategory = CategoryArtists
	m.artists = []library.Artist{
		{ID: "1", Name: "Artist 1", AlbumCount: 1, TrackCount: 5},
		{ID: "2", Name: "Artist 2", AlbumCount: 2, TrackCount: 10},
		{ID: "3", Name: "Artist 3", AlbumCount: 3, TrackCount: 15},
		{ID: "4", Name: "Artist 4", AlbumCount: 4, TrackCount: 20},
	}

	// Click on item 2 (Y = 3 + 2 = 5, X in content area e.g. 40)
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      40,
		Y:      5,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.activePanel != PanelContent {
		t.Fatalf("expected activePanel PanelContent, got %d", m.activePanel)
	}
	if m.contentIndex != 2 {
		t.Fatalf("expected contentIndex 2, got %d", m.contentIndex)
	}

	// Seamless keyboard navigation from mouse selection:
	// Press 'j' (down) -> should move to index 3
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'j'})
	m = newModel.(Model)
	if m.contentIndex != 3 {
		t.Fatalf("expected contentIndex 3 after 'j', got %d", m.contentIndex)
	}

	// Press 'k' (up) -> should move back to index 2
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'k'})
	m = newModel.(Model)
	if m.contentIndex != 2 {
		t.Fatalf("expected contentIndex 2 after 'k', got %d", m.contentIndex)
	}
}

func TestMouseDoubleClick_OpenArtistAndAlbum(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	// Seed test database
	art, err := application.Storage.UpsertArtist("Nightwish")
	if err != nil {
		t.Fatalf("upsert artist error: %v", err)
	}
	alb, err := application.Storage.UpsertAlbum("Once", art.ID, "Nightwish", 2004, "", false)
	if err != nil {
		t.Fatalf("upsert album error: %v", err)
	}
	trk := library.Track{
		ID:         "trk-1",
		Title:      "Nemo",
		AlbumID:    alb.ID,
		AlbumTitle: "Once",
		ArtistID:   art.ID,
		ArtistName: "Nightwish",
		Duration:   276,
		Path:       "/dummy/path/nemo.flac",
	}
	_ = application.Storage.UpsertTrack(&trk)

	m := New(application)
	m.width = 100
	m.height = 30
	m.activeCategory = CategoryArtists
	m.artists = []library.Artist{*art}

	// First click on artist 0 (X=40, Y=3)
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      40,
		Y:      3,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	if m.contentIndex != 0 {
		t.Fatalf("expected contentIndex 0, got %d", m.contentIndex)
	}
	if m.selectedArtist != nil {
		t.Fatalf("single click should not open artist")
	}

	// Double click (second click immediately at same coordinates)
	newModel, _ = m.Update(tea.MouseClickMsg{
		X:      40,
		Y:      3,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	if m.selectedArtist == nil {
		t.Fatalf("double click should open selected artist")
	}
	if m.selectedArtist.Name != "Nightwish" {
		t.Fatalf("expected selectedArtist Nightwish, got %s", m.selectedArtist.Name)
	}
	if len(m.albums) == 0 {
		t.Fatalf("expected albums to be loaded for artist")
	}

	// Now in album list for Nightwish: double click on album 0 (X=40, Y=3)
	// First click:
	newModel, _ = m.Update(tea.MouseClickMsg{
		X:      40,
		Y:      3,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	// Second click immediately:
	newModel, _ = m.Update(tea.MouseClickMsg{
		X:      40,
		Y:      3,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	if m.selectedAlbum == nil {
		t.Fatalf("double click should open album")
	}
	if m.selectedAlbum.Title != "Once" {
		t.Fatalf("expected selectedAlbum Once, got %s", m.selectedAlbum.Title)
	}
	if len(m.tracks) == 0 {
		t.Fatalf("expected tracks to be loaded for album")
	}
}

func TestMouseScroll_Isolation(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.activePanel = PanelSidebar
	m.sidebarIndex = 0
	m.contentIndex = 5
	m.artists = make([]library.Artist, 20)
	for i := range m.artists {
		m.artists[i] = library.Artist{ID: string(rune('A' + i)), Name: "Artist"}
	}

	// 1. Scroll on sidebar (X=10, Y=5)
	newModel, _ := m.Update(tea.MouseWheelMsg{
		X:      10,
		Y:      5,
		Button: tea.MouseWheelDown,
	})
	m = newModel.(Model)
	if m.sidebarIndex != 1 {
		t.Fatalf("expected sidebarIndex 1, got %d", m.sidebarIndex)
	}
	// Content index must NOT have changed!
	if m.contentIndex != 5 {
		t.Fatalf("sidebar scroll should not change contentIndex, got %d", m.contentIndex)
	}

	// Scroll back up on sidebar
	newModel, _ = m.Update(tea.MouseWheelMsg{
		X:      10,
		Y:      5,
		Button: tea.MouseWheelUp,
	})
	m = newModel.(Model)
	if m.sidebarIndex != 0 {
		t.Fatalf("expected sidebarIndex 0, got %d", m.sidebarIndex)
	}

	// 2. Scroll on content panel (X=50, Y=5)
	newModel, _ = m.Update(tea.MouseWheelMsg{
		X:      50,
		Y:      5,
		Button: tea.MouseWheelDown,
	})
	m = newModel.(Model)
	if m.contentIndex != 8 { // 5 + 3
		t.Fatalf("expected contentIndex 8 after wheel down, got %d", m.contentIndex)
	}

	newModel, _ = m.Update(tea.MouseWheelMsg{
		X:      50,
		Y:      5,
		Button: tea.MouseWheelUp,
	})
	m = newModel.(Model)
	if m.contentIndex != 5 { // 8 - 3
		t.Fatalf("expected contentIndex 5 after wheel up, got %d", m.contentIndex)
	}
}

func TestMouseClickKeepsScrolledAlbumOnSameRow(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.activePanel = PanelContent
	m.activeCategory = CategoryAlbums
	m.albums = make([]library.Album, 65)
	for i := range m.albums {
		title := fmt.Sprintf("Album %02d", i)
		m.albums[i] = library.Album{ID: title, Title: title, ArtistName: "Artist"}
	}

	const x, y = 40, 7
	for range 9 {
		updated, _ := m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
		m = updated.(Model)
	}
	hit := m.resolveHitbox(x, y)
	if hit.Type != HitboxContentItem || hit.Index <= y {
		t.Fatalf("expected to hit a scrolled album, got %+v", hit)
	}
	album := m.albums[hit.Index]
	checkRow := func(m Model) {
		t.Helper()
		row := strings.Split(m.View().Content, "\n")[y]
		if !strings.Contains(row, album.Title) {
			t.Fatalf("expected %q on row %d, got %q", album.Title, y, row)
		}
		if got := m.resolveHitbox(x, y); got.Type != HitboxContentItem || got.Index != hit.Index {
			t.Fatalf("expected album index %d on row %d, got %+v", hit.Index, y, got)
		}
	}
	checkRow(m)

	click := tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
	updated, _ := m.Update(click)
	m = updated.(Model)
	if m.contentIndex != hit.Index || m.selectedAlbum != nil {
		t.Fatalf("expected a single click to select album index %d, got %d", hit.Index, m.contentIndex)
	}
	checkRow(m)

	updated, _ = m.Update(click)
	m = updated.(Model)
	if m.selectedAlbum == nil || m.selectedAlbum.ID != album.ID {
		t.Fatalf("expected double click to open %q, got %+v", album.ID, m.selectedAlbum)
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h'})
	checkRow(updated.(Model))
}

func TestMouseScroll_PlayerVolume(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	application.Player.SetVolume(80)
	m.playerStatus = application.Player.GetStatus()

	playerStartY := m.height - 6 // 24

	// Scroll up on player bar
	newModel, _ := m.Update(tea.MouseWheelMsg{
		X:      50,
		Y:      playerStartY + 2,
		Button: tea.MouseWheelUp,
	})
	m = newModel.(Model)
	if m.playerStatus.Volume <= 80 {
		t.Fatalf("expected volume > 80 after wheel up, got %d", m.playerStatus.Volume)
	}

	volAfterUp := m.playerStatus.Volume
	// Scroll down on player bar
	newModel, _ = m.Update(tea.MouseWheelMsg{
		X:      50,
		Y:      playerStartY + 2,
		Button: tea.MouseWheelDown,
	})
	m = newModel.(Model)
	if m.playerStatus.Volume >= volAfterUp {
		t.Fatalf("expected volume to decrease after wheel down, got %d", m.playerStatus.Volume)
	}
}

func TestMouseSeek_ProgressBar(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30

	// Set duration on player mock
	application.Player.Play(library.Track{ID: "t1", Title: "Track", Duration: 200, Path: "/dummy/path.flac"})
	m.playerStatus = application.Player.GetStatus()

	playerStartY := m.height - 6
	progressBarY := playerStartY + 3 // 27

	// Progress bar starts at X = 8 (2 + 5 + 1)
	// progressWidth = 100 - 24 = 76
	// Middle of bar is X = 8 + 38 = 46
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      46,
		Y:      progressBarY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	// Middle should seek to ~50% of 200s = ~100s
	expectedSec := 100.0
	actualSec := m.playerStatus.Position
	if math.Abs(actualSec-expectedSec) > 5.0 {
		t.Fatalf("expected position close to 100s, got %.2fs", actualSec)
	}
}

func TestMouseDrag_PreventsAccidentalSeek(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	application.Player.Play(library.Track{ID: "t1", Title: "Track", Duration: 200, Path: "/dummy/path.flac"})
	m.playerStatus = application.Player.GetStatus()

	playerStartY := m.height - 6
	progressBarY := playerStartY + 3

	// Start click at 8 (0s)
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      8,
		Y:      progressBarY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	initPos := m.playerStatus.Position

	// Motion drag to X = 60
	newModel, _ = m.Update(tea.MouseMotionMsg{
		X:      60,
		Y:      progressBarY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	if !m.mouseState.IsDragging {
		t.Fatalf("expected isDragging true after motion")
	}

	// Mouse release
	newModel, _ = m.Update(tea.MouseReleaseMsg{
		X:      60,
		Y:      progressBarY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)
	if m.mouseState.IsDragging {
		t.Fatalf("expected isDragging false after release")
	}

	// Ensure dragging did not perform an uncontrolled jump
	if m.playerStatus.Position != initPos {
		t.Fatalf("expected position unchanged by dragging release, got %.2f", m.playerStatus.Position)
	}
}

func TestMouse_SidebarCollapsedHitboxes(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.sidebarVisible = false // Collapsed
	m.artists = []library.Artist{
		{ID: "1", Name: "Artist 1"},
		{ID: "2", Name: "Artist 2"},
	}

	// When sidebar is hidden, content panel starts at X = 0.
	// Click at X = 5, Y = 3 should select artist 0, NOT a sidebar category!
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      5,
		Y:      3,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.contentIndex != 0 {
		t.Fatalf("expected contentIndex 0, got %d", m.contentIndex)
	}
	if m.activePanel != PanelContent {
		t.Fatalf("expected activePanel PanelContent, got %d", m.activePanel)
	}
}

func TestMouse_ControlsPlayPauseAndVolumeClick(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	application.Player.Play(library.Track{ID: "t1", Title: "Track", Duration: 200, Path: "/dummy/path.flac"})
	m.playerStatus = application.Player.GetStatus()

	playerStartY := m.height - 6
	ctrlY := playerStartY + 2 // Row 26

	// Click on Play/Pause icon (X = 4, Y = 26)
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      4,
		Y:      ctrlY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.playerStatus.State != player.StatePaused {
		t.Fatalf("expected player StatePaused after click, got %v", m.playerStatus.State)
	}

	// Click again to resume
	newModel, _ = m.Update(tea.MouseClickMsg{
		X:      4,
		Y:      ctrlY,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.playerStatus.State != player.StatePlaying {
		t.Fatalf("expected player StatePlaying after second click, got %v", m.playerStatus.State)
	}
}

func TestMouse_CommandAndSearchModesIgnored(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.commandMode = true
	m.commandBuffer = "rescan"

	// Click anywhere while typing command
	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      5,
		Y:      4,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	// Command mode and buffer must remain intact
	if !m.commandMode || m.commandBuffer != "rescan" {
		t.Fatalf("mouse click disrupted command mode: cmdMode=%v buf=%s", m.commandMode, m.commandBuffer)
	}
}

func TestMouse_ModalHelpClosedOnClick(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.showHelp = true

	newModel, _ := m.Update(tea.MouseClickMsg{
		X:      50,
		Y:      15,
		Button: tea.MouseLeft,
	})
	m = newModel.(Model)

	if m.showHelp {
		t.Fatalf("expected showHelp false after click")
	}
}

func TestMouseHoverTracksWithoutChangingKeyboardSelection(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 60
	m.height = 20
	m.activePanel = PanelContent
	m.activeCategory = CategoryTracks
	m.contentIndex = 0
	m.tracks = []library.Track{
		{ID: "one", Title: "One", IsAvailable: true},
		{ID: "two", Title: "Two", IsAvailable: true},
	}

	newModel, _ := m.Update(tea.MouseMotionMsg{X: 30, Y: 4, Button: tea.MouseNone})
	m = newModel.(Model)
	if m.mouseState.HoveredType != HitboxContentItem || m.mouseState.HoveredIndex != 1 {
		t.Fatalf("expected hover on track 1, got type=%v index=%d", m.mouseState.HoveredType, m.mouseState.HoveredIndex)
	}
	if m.contentIndex != 0 {
		t.Fatalf("hover changed keyboard selection to %d", m.contentIndex)
	}

	newModel, _ = m.Update(tea.MouseMotionMsg{X: 0, Y: 0, Button: tea.MouseNone})
	m = newModel.(Model)
	if m.mouseState.HoveredType != HitboxNone {
		t.Fatal("hover remained active after leaving the track list")
	}
}

func TestCompressedHeaderDoesNotShiftMouseRows(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 50
	m.height = 20
	m.statusMsg = strings.Repeat("long scan failure ", 20)
	m.activeCategory = CategoryTracks
	m.tracks = []library.Track{
		{ID: "one", Title: "One", IsAvailable: true},
		{ID: "two", Title: "Two", IsAvailable: true},
	}

	if got := lipgloss.Width(m.renderHeader()); got > m.width {
		t.Fatalf("header width %d exceeds terminal width %d", got, m.width)
	}
	newModel, _ := m.Update(tea.MouseClickMsg{X: 30, Y: 3, Button: tea.MouseLeft})
	m = newModel.(Model)
	if m.contentIndex != 0 {
		t.Fatalf("click on first rendered track selected index %d", m.contentIndex)
	}
}

func TestAlbumTrackHitboxStartsOnFirstRenderedTrack(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 80
	m.height = 30
	m.selectedAlbum = &library.Album{ID: "album", Title: "Album", ArtistName: "Artist"}
	m.tracks = []library.Track{
		{ID: "one", Title: "One", IsAvailable: true},
		{ID: "two", Title: "Two", IsAvailable: true},
	}

	firstTrackY := 5 + m.getAlbumCardHeight()
	if hit := m.resolveHitbox(40, firstTrackY-1); hit.Type != HitboxNone {
		t.Fatalf("track header row resolved to type=%v index=%d", hit.Type, hit.Index)
	}
	hit := m.resolveHitbox(40, firstTrackY)
	if hit.Type != HitboxAlbumTrackItem || hit.Index != 0 {
		t.Fatalf("first rendered album track resolved to type=%v index=%d", hit.Type, hit.Index)
	}
	hit = m.resolveHitbox(40, firstTrackY+1)
	if hit.Type != HitboxAlbumTrackItem || hit.Index != 1 {
		t.Fatalf("second rendered album track resolved to type=%v index=%d", hit.Type, hit.Index)
	}
}

func TestMouseHoverLibraryAndNonTrackContent(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.artists = []library.Artist{{ID: "one", Name: "Artist One"}, {ID: "two", Name: "Artist Two"}}

	newModel, _ := m.Update(tea.MouseMotionMsg{X: 5, Y: 4, Button: tea.MouseNone})
	m = newModel.(Model)
	if m.mouseState.HoveredType != HitboxSidebarCategory || m.mouseState.HoveredIndex != 1 {
		t.Fatalf("expected hover on library category 1, got type=%v index=%d", m.mouseState.HoveredType, m.mouseState.HoveredIndex)
	}

	newModel, _ = m.Update(tea.MouseMotionMsg{X: 40, Y: 4, Button: tea.MouseNone})
	m = newModel.(Model)
	if m.mouseState.HoveredType != HitboxContentItem || m.mouseState.HoveredIndex != 1 {
		t.Fatalf("expected hover on artist 1, got type=%v index=%d", m.mouseState.HoveredType, m.mouseState.HoveredIndex)
	}
}

func TestMouseClickOutsideSearchCommitsAndKeepsResults(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.searchMode = true
	m.searchQuery = "miles"
	m.searchResults = []library.SearchResult{{EntityType: "track", Title: "So What"}}

	searchY := m.height - lipgloss.Height(m.renderPlayer()) - lipgloss.Height(m.renderSearchBar())
	updated, _ := m.Update(tea.MouseClickMsg{X: 20, Y: searchY, Button: tea.MouseLeft})
	m = updated.(Model)
	if !m.searchMode {
		t.Fatal("click inside search bar unexpectedly closed search")
	}

	updated, _ = m.Update(tea.MouseClickMsg{X: 40, Y: 5, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.searchMode {
		t.Fatal("click outside search bar did not close search")
	}
	if m.searchQuery != "miles" || len(m.searchResults) != 1 {
		t.Fatalf("outside click cleared search state: query=%q results=%d", m.searchQuery, len(m.searchResults))
	}
}

func TestMouseClick_VolumeWithRepeatAndScrobbledIndicator(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/validate-token":
			_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer server.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 50},
		Interface:    config.InterfaceSettings{Language: "en"},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("vol-click-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("vol-click-pass")); err != nil {
		t.Fatal(err)
	}

	application, err := app.NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()
	if err := application.UnlockVault(context.Background(), []byte("vol-click-pass")); err != nil {
		t.Fatalf("UnlockVault failed: %v", err)
	}

	track := library.Track{ID: "t-scrob", Title: "Scrobbled Song", ArtistName: "Artist", AlbumTitle: "Album", Duration: 120, IsAvailable: true}
	application.Player.SetRepeat(player.RepeatOne)
	application.PlayTrack(track)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(application.GetStatusMsg(), track.Title) {
		time.Sleep(2 * time.Millisecond)
	}
	if !strings.Contains(application.GetStatusMsg(), track.Title) {
		t.Fatalf("expected track start callback to run, status=%q", application.GetStatusMsg())
	}

	for range 125 {
		application.Player.TickMock(0.5)
		application.UpdatePlayerTick()
		if application.IsCurrentTrackScrobbled() {
			break
		}
	}
	if !application.IsCurrentTrackScrobbled() {
		t.Fatal("expected track to be scrobbled for [LB ✓] volume hitbox test")
	}

	for _, mode := range []player.RepeatMode{player.RepeatOne, player.RepeatAll} {
		application.Player.SetRepeat(mode)
		application.Player.SetVolume(50)

		m := New(application)
		m.width = 120
		m.height = 30
		m.showUnlock = false
		m.playerStatus = application.Player.GetStatus()

		viewLines := strings.Split(m.View().Content, "\n")
		ctrlY := m.height - 6 + 2
		plainLine := ansi.Strip(viewLines[ctrlY])
		if !strings.Contains(plainLine, "[LB ✓]") {
			t.Fatalf("mode %s: expected [LB ✓] in player line: %q", mode, plainLine)
		}

		volTag, _ := playerMetaRight(m.playerStatus, m.i18n, true)
		byteIdx := strings.Index(plainLine, volTag)
		if byteIdx < 0 {
			t.Fatalf("mode %s: volume tag %q not found in rendered player line: %q", mode, volTag, plainLine)
		}
		volStartX := lipgloss.Width(plainLine[:byteIdx])
		volW := lipgloss.Width(volTag)

		// Click left half of rendered volume tag -> VolumeDown (50 -> 45)
		updated, _ := m.Update(tea.MouseClickMsg{X: volStartX + 1, Y: ctrlY, Button: tea.MouseLeft})
		m = updated.(Model)
		if m.playerStatus.Volume != 45 {
			t.Fatalf("mode %s: left volume click at X=%d did not decrease volume: got %d (line: %q)", mode, volStartX+1, m.playerStatus.Volume, plainLine)
		}

		// Click right half of rendered volume tag -> VolumeUp (45 -> 50)
		updated, _ = m.Update(tea.MouseClickMsg{X: volStartX + volW - 1, Y: ctrlY, Button: tea.MouseLeft})
		m = updated.(Model)
		if m.playerStatus.Volume != 50 {
			t.Fatalf("mode %s: right volume click at X=%d did not increase volume: got %d", mode, volStartX+volW-1, m.playerStatus.Volume)
		}
	}
}

func TestMouse_NotificationsModalBlocksClickAndWheel(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	m := New(application)
	m.width = 100
	m.height = 30
	m.activeCategory = CategoryArtists
	m.sidebarIndex = 0
	m.contentIndex = 0
	m.artists = make([]library.Artist, 10)
	for i := range m.artists {
		m.artists[i] = library.Artist{ID: fmt.Sprintf("a-%d", i), Name: fmt.Sprintf("Artist %d", i)}
	}
	application.Player.SetVolume(70)
	m.playerStatus = application.Player.GetStatus()
	m.showNotifications = true

	// Wheel over content panel and player bar must be blocked.
	updated, _ := m.Update(tea.MouseWheelMsg{X: 40, Y: 5, Button: tea.MouseWheelDown})
	m = updated.(Model)
	if m.contentIndex != 0 || !m.showNotifications {
		t.Fatalf("wheel leaked through notifications modal: contentIndex=%d showNotifications=%v", m.contentIndex, m.showNotifications)
	}
	updated, _ = m.Update(tea.MouseWheelMsg{X: 50, Y: m.height - 4, Button: tea.MouseWheelUp})
	m = updated.(Model)
	if m.playerStatus.Volume != 70 {
		t.Fatalf("player bar wheel leaked through notifications modal: volume=%d", m.playerStatus.Volume)
	}

	// Click closes notifications modal without leaking to sidebar category underneath.
	updated, _ = m.Update(tea.MouseClickMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.showNotifications {
		t.Fatal("click did not dismiss notifications modal")
	}
	if m.activeCategory != CategoryArtists || m.sidebarIndex != 0 {
		t.Fatalf("click leaked to sidebar underneath notifications modal: cat=%v idx=%d", m.activeCategory, m.sidebarIndex)
	}
}

func TestMouse_WheelBlockedInCommandSearchAndHelpModes(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*Model)
	}{
		{name: "commandMode", setup: func(m *Model) { m.commandMode = true }},
		{name: "searchMode", setup: func(m *Model) { m.searchMode = true }},
		{name: "showHelp", setup: func(m *Model) { m.showHelp = true }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := setupTestApp(t)
			defer application.Close()

			m := New(application)
			m.width = 100
			m.height = 30
			m.sidebarIndex = 0
			m.contentIndex = 0
			m.artists = make([]library.Artist, 10)
			for i := range m.artists {
				m.artists[i] = library.Artist{ID: fmt.Sprintf("a-%d", i), Name: fmt.Sprintf("Artist %d", i)}
			}
			application.Player.SetVolume(75)
			m.playerStatus = application.Player.GetStatus()
			tc.setup(&m)

			for _, msg := range []tea.MouseWheelMsg{
				{X: 5, Y: 5, Button: tea.MouseWheelDown},
				{X: 45, Y: 5, Button: tea.MouseWheelDown},
				{X: 50, Y: m.height - 4, Button: tea.MouseWheelUp},
			} {
				updated, _ := m.Update(msg)
				m = updated.(Model)
			}

			if m.sidebarIndex != 0 || m.contentIndex != 0 || m.playerStatus.Volume != 75 {
				t.Fatalf("%s did not block mouse wheel: sidebar=%d content=%d vol=%d", tc.name, m.sidebarIndex, m.contentIndex, m.playerStatus.Volume)
			}
		})
	}
}

func TestMouseHitbox_CompressedScreenOpenAlbumMatchesRenderedRows(t *testing.T) {
	prevLocale := i18n.CurrentLocale()
	i18n.SetLocale("pt")
	defer i18n.SetLocale(prevLocale)

	sizes := []struct {
		width  int
		height int
	}{
		{55, 18},
		{65, 20},
		{72, 22},
		{80, 24},
		{100, 30},
	}

	modes := []struct {
		name     string
		useKitty bool
	}{
		{name: "no_kitty", useKitty: false},
		{name: "kitty", useKitty: true},
	}

	coverDir := t.TempDir()
	coverFile := createTestImage(t, coverDir, "compressed_album.jpg", true)

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			if mode.useKitty {
				t.Setenv("KITTY_WINDOW_ID", "1")
			} else {
				t.Setenv("KITTY_WINDOW_ID", "")
				t.Setenv("TERM", "xterm-256color")
				t.Setenv("TERM_PROGRAM", "")
			}

			application := setupTestApp(t)
			defer application.Close()
			i18n.SetLocale("pt")

			longArtist := &library.Artist{
				ID:   "art-long",
				Name: "Orquestra Sinfônica Extremamente Longa de Exemplo",
			}
			longAlbum := &library.Album{
				ID:         "alb-long",
				Title:      "Sinfonia Completa em Ré Menor (Edição Comemorativa Estendida)",
				ArtistID:   longArtist.ID,
				ArtistName: longArtist.Name,
				Year:       2025,
				TrackCount: 12,
				Duration:   2400,
			}
			if mode.useKitty {
				longAlbum.CoverArtPath = coverFile
			}

			tracks := make([]library.Track, 12)
			for i := range tracks {
				tracks[i] = library.Track{
					ID:          fmt.Sprintf("trk-%02d", i),
					Title:       fmt.Sprintf("Track-%02d", i),
					ArtistID:    longArtist.ID,
					ArtistName:  longArtist.Name,
					AlbumID:     longAlbum.ID,
					AlbumTitle:  longAlbum.Title,
					TrackNumber: i + 1,
					Duration:    200,
					Path:        fmt.Sprintf("/dummy/track-%02d.flac", i),
					IsAvailable: true,
				}
			}

			// Start playback with a long title + RepeatOne + Shuffle so header and player
			// exercise full-width text in PT locale on compressed terminals.
			application.Player.Play(library.Track{
				ID:          "playing-other",
				Title:       "Faixa Atual em Reprodução com Título Muito Longo para Cabeçalho e Rodapé",
				ArtistName:  longArtist.Name,
				AlbumTitle:  longAlbum.Title,
				Duration:    240,
				Path:        "/dummy/playing.flac",
				IsAvailable: true,
			})
			application.Player.SetRepeat(player.RepeatOne)
			application.Player.SetShuffle(true)

			for _, sz := range sizes {
				t.Run(fmt.Sprintf("%dx%d", sz.width, sz.height), func(t *testing.T) {
					m := New(application)
					m.i18n = i18n.New("pt").Messages()
					m.width = sz.width
					m.height = sz.height
					m.activeCategory = CategoryArtists
					m.activePanel = PanelContent
					m.selectedArtist = longArtist
					m.selectedAlbum = longAlbum
					m.tracks = tracks
					m.contentIndex = 0
					m.contentOffset = 0
					m.playerStatus = application.Player.GetStatus()

					if ph := lipgloss.Height(m.renderPlayer()); ph != 6 {
						t.Fatalf("%dx%d (%s): expected renderPlayer height 6, got %d", sz.width, sz.height, mode.name, ph)
					}

					view := m.View()
					lines := strings.Split(view.Content, "\n")
					if len(lines) != m.height {
						t.Fatalf("%dx%d (%s): expected rendered height %d, got %d", sz.width, sz.height, mode.name, m.height, len(lines))
					}

					contentX := sidebarWidthFor(m.width) + 4
					visibleChecked := 0

					for y, rawLine := range lines {
						plain := ansi.Strip(rawLine)
						for expectedIdx, tr := range tracks {
							if !strings.Contains(plain, tr.Title) {
								continue
							}
							visibleChecked++

							hit := m.resolveHitbox(contentX, y)
							if hit.Type != HitboxAlbumTrackItem || hit.Index != expectedIdx {
								t.Fatalf("%dx%d (%s): row %d rendered %q, but resolveHitbox(%d, %d) returned %+v (want HitboxAlbumTrackItem index %d)",
									sz.width, sz.height, mode.name, y, plain, contentX, y, hit, expectedIdx)
							}

							// Hover on row y must target expectedIdx, never expectedIdx+1.
							hoverModel, _ := m.Update(tea.MouseMotionMsg{X: contentX, Y: y})
							hm := hoverModel.(Model)
							if hm.mouseState.HoveredType != HitboxAlbumTrackItem || hm.mouseState.HoveredIndex != expectedIdx {
								t.Fatalf("%dx%d (%s): hover at row %d targeted type=%v index=%d, want index=%d",
									sz.width, sz.height, mode.name, y, hm.mouseState.HoveredType, hm.mouseState.HoveredIndex, expectedIdx)
							}

							// Click on row y must select expectedIdx, never expectedIdx+1.
							clickBase := m
							clickModel, _ := clickBase.Update(tea.MouseClickMsg{X: contentX, Y: y, Button: tea.MouseLeft})
							cm := clickModel.(Model)
							if cm.contentIndex != expectedIdx {
								t.Fatalf("%dx%d (%s): click at row %d selected index %d, want %d",
									sz.width, sz.height, mode.name, y, cm.contentIndex, expectedIdx)
							}
							break
						}
					}

					// Every tested size has visible tracks except 72x22 in Kitty mode where the
					// 10-line cover placeholder + 3 header/tracks-header lines fill all 13 inner rows.
					if !(mode.useKitty && sz.width == 72 && sz.height == 22) && visibleChecked == 0 {
						t.Fatalf("%dx%d (%s): expected at least one visible album track row in rendered output:\n%s",
							sz.width, sz.height, mode.name, ansi.Strip(view.Content))
					}
				})
			}
		})
	}
}

func TestMouse_FavoritesVerticalMenuAndUniformHitboxes(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	i18n.SetLocale("en")

	m := New(application)
	m.i18n = i18n.T()
	m.width = 100
	m.height = 30
	m.activeCategory = CategoryFavorites
	m.activePanel = PanelContent
	m.tracks = []library.Track{
		{ID: "t1", Title: "Track Alpha", ArtistName: "Artist 1", Duration: 180, IsAvailable: true},
		{ID: "t2", Title: "Track Beta", ArtistName: "Artist 2", Duration: 200, IsAvailable: true},
	}
	m.albums = []library.Album{
		{ID: "a1", Title: "Album One", ArtistID: "art1", ArtistName: "Artist 1", TrackCount: 5},
	}
	m.artists = []library.Artist{
		{ID: "art1", Name: "Artist One", AlbumCount: 1, TrackCount: 5},
	}

	// Verify rows 3..5 render the 3 vertical Favorites menu items with uniform layout (no tab offset).
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(lines) <= 6 {
		t.Fatalf("unexpected view line count %d", len(lines))
	}
	if !strings.Contains(lines[3], "Tracks (2)") {
		t.Fatalf("expected Tracks (2) on row 3, got %q", lines[3])
	}
	if !strings.Contains(lines[4], "Albums (1)") {
		t.Fatalf("expected Albums (1) on row 4, got %q", lines[4])
	}
	if !strings.Contains(lines[5], "Artists (1)") {
		t.Fatalf("expected Artists (1) on row 5, got %q", lines[5])
	}

	contentX := sidebarWidthFor(m.width) + 4
	for row, wantIdx := range map[int]int{3: 0, 4: 1, 5: 2} {
		if hit := m.resolveHitbox(contentX, row); hit.Type != HitboxContentItem || hit.Index != wantIdx {
			t.Fatalf("row %d hitbox = %+v, want HitboxContentItem index %d", row, hit, wantIdx)
		}
	}

	// Single-clicking row 4 ("Albums (1)") opens Favorites > Albums directly.
	updated, _ := m.Update(tea.MouseClickMsg{X: contentX, Y: 4, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.favoritesSection != favoritesSectionAlbums {
		t.Fatalf("clicking row 4 gave favoritesSection=%v, want favoritesSectionAlbums", m.favoritesSection)
	}
	// Clicking row 3 in the Albums list must select it without treating it as a double-click drill-down.
	updated, _ = m.Update(tea.MouseClickMsg{X: contentX, Y: 3, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.selectedAlbum != nil || m.contentIndex != 0 {
		t.Fatalf("expected single click in Albums list to select index 0 without opening album, selectedAlbum=%+v index=%d", m.selectedAlbum, m.contentIndex)
	}

	// Back to menu, then click row 5 ("Artists (1)").
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = updated.(Model)
	if m.favoritesSection != favoritesSectionMenu {
		t.Fatalf("expected back to favoritesSectionMenu, got %v", m.favoritesSection)
	}
	updated, _ = m.Update(tea.MouseClickMsg{X: contentX, Y: 5, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.favoritesSection != favoritesSectionArtists {
		t.Fatalf("clicking row 5 gave favoritesSection=%v, want favoritesSectionArtists", m.favoritesSection)
	}

	// Back via Esc, then click row 3 ("Tracks (2)").
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = updated.(Model)
	updated, _ = m.Update(tea.MouseClickMsg{X: contentX, Y: 3, Button: tea.MouseLeft})
	m = updated.(Model)
	if m.favoritesSection != favoritesSectionTracks {
		t.Fatalf("clicking row 3 gave favoritesSection=%v, want favoritesSectionTracks", m.favoritesSection)
	}
}

func TestMouse_AlbumCardHintButtons(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	t.Setenv("TERM", "xterm-kitty")
	defer i18n.SetLocale("en")

	coverFile := filepath.Join(t.TempDir(), "cover.png")

	cases := []struct {
		name     string
		locale   string
		width    int
		height   int
		playLbl  string
		queueLbl string
		favLbl   string
		backLbl  string
	}{
		{
			name:     "en-full",
			locale:   "en",
			width:    130,
			height:   30,
			playLbl:  "[Enter] Play album",
			queueLbl: "[a] Add to queue",
			favLbl:   "[F] Favorite",
			backLbl:  "[h/q] Back",
		},
		{
			name:     "pt-full",
			locale:   "pt",
			width:    130,
			height:   30,
			playLbl:  "[Enter] Tocar álbum",
			queueLbl: "[a] Adicionar à fila",
			favLbl:   "[F] Favorito",
			backLbl:  "[h/q] Voltar",
		},
		{
			name:     "en-short",
			locale:   "en",
			width:    100,
			height:   30,
			playLbl:  "[Enter] Play",
			queueLbl: "[a] Queue",
			favLbl:   "[F] Fav",
			backLbl:  "[h] Back",
		},
		{
			name:     "pt-short",
			locale:   "pt",
			width:    100,
			height:   30,
			playLbl:  "[Enter] Tocar",
			queueLbl: "[a] Fila",
			favLbl:   "[F] Fav",
			backLbl:  "[h] Volt",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := setupTestApp(t)
			defer application.Close()
			i18n.SetLocale(tc.locale)

			art, err := application.Storage.UpsertArtist("Test Artist")
			if err != nil {
				t.Fatal(err)
			}
			alb, err := application.Storage.UpsertAlbum("Test Album", art.ID, art.Name, 2024, coverFile, false)
			if err != nil {
				t.Fatal(err)
			}
			trk := &library.Track{
				ID:          "trk-card-1",
				Title:       "Track One",
				ArtistID:    art.ID,
				ArtistName:  art.Name,
				AlbumID:     alb.ID,
				AlbumTitle:  alb.Title,
				TrackNumber: 1,
				Duration:    180,
				Path:        "/music/track1.flac",
				IsAvailable: true,
			}
			if err := application.Storage.UpsertTrack(trk); err != nil {
				t.Fatal(err)
			}

			m := New(application)
			m.i18n = i18n.T()
			m.width = tc.width
			m.height = tc.height
			m.activeCategory = CategoryAlbums
			m.activePanel = PanelContent
			m.albums = []library.Album{*alb}
			m.selectedAlbum = alb
			m.tracks = []library.Track{*trk}

			lines := strings.Split(ansi.Strip(m.View().Content), "\n")
			hintsRow := -1
			var hintsPlain string
			for y, line := range lines {
				if strings.Contains(line, tc.favLbl) {
					hintsRow = y
					hintsPlain = line
					break
				}
			}
			if hintsRow < 0 {
				t.Fatalf("could not find rendered hints row containing %q in view:\n%s", tc.favLbl, strings.Join(lines, "\n"))
			}

			findLabelX := func(lbl string) int {
				idx := strings.Index(hintsPlain, lbl)
				if idx < 0 {
					t.Fatalf("rendered hints row %q does not contain %q", hintsPlain, lbl)
				}
				return ansi.StringWidth(hintsPlain[:idx]) + 1
			}

			playX := findLabelX(tc.playLbl)
			queueX := findLabelX(tc.queueLbl)
			favX := findLabelX(tc.favLbl)
			backX := findLabelX(tc.backLbl)

			if hit := m.resolveHitbox(playX, hintsRow); hit.Type != HitboxAlbumPlayBtn {
				t.Fatalf("play button at (%d,%d) resolved to %+v, want HitboxAlbumPlayBtn", playX, hintsRow, hit)
			}
			if hit := m.resolveHitbox(queueX, hintsRow); hit.Type != HitboxAlbumQueueBtn {
				t.Fatalf("queue button at (%d,%d) resolved to %+v, want HitboxAlbumQueueBtn", queueX, hintsRow, hit)
			}
			if hit := m.resolveHitbox(favX, hintsRow); hit.Type != HitboxAlbumFavoriteBtn {
				t.Fatalf("favorite button at (%d,%d) resolved to %+v, want HitboxAlbumFavoriteBtn", favX, hintsRow, hit)
			}
			if hit := m.resolveHitbox(backX, hintsRow); hit.Type != HitboxAlbumBackBtn {
				t.Fatalf("back button at (%d,%d) resolved to %+v, want HitboxAlbumBackBtn", backX, hintsRow, hit)
			}

			// Clicking [F] Favorite toggles album favorite on, then off.
			updated, _ := m.Update(tea.MouseClickMsg{X: favX, Y: hintsRow, Button: tea.MouseLeft})
			m = updated.(Model)
			if !application.Storage.IsFavoriteAlbum(alb.ID) {
				t.Fatalf("clicking favorite button at (%d,%d) did not favorite album", favX, hintsRow)
			}
			updated, _ = m.Update(tea.MouseClickMsg{X: favX, Y: hintsRow, Button: tea.MouseLeft})
			m = updated.(Model)
			if application.Storage.IsFavoriteAlbum(alb.ID) {
				t.Fatalf("second click on favorite button at (%d,%d) did not unfavorite album", favX, hintsRow)
			}

			// Clicking [h/q] Back leaves the album detail view.
			updated, _ = m.Update(tea.MouseClickMsg{X: backX, Y: hintsRow, Button: tea.MouseLeft})
			m = updated.(Model)
			if m.selectedAlbum != nil {
				t.Fatalf("clicking back button at (%d,%d) did not leave album detail", backX, hintsRow)
			}
		})
	}
}
