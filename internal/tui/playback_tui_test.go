package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"music/internal/library"
	"music/internal/player"
)

func TestTUI_FavoritesToggleAndVisualIndicator(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	// Seed artist and tracks
	art, _ := application.Storage.UpsertArtist("Nightwish")
	alb, _ := application.Storage.UpsertAlbum("Once", art.ID, "Nightwish", 2004, "", false)
	t1 := library.Track{
		ID:         "trk-1",
		Title:      "Nemo",
		AlbumID:    alb.ID,
		AlbumTitle: "Once",
		ArtistID:   art.ID,
		ArtistName: "Nightwish",
		Duration:   276,
		Path:       "/dummy/nemo.flac",
	}
	_ = application.Storage.UpsertTrack(&t1)

	m := New(application)
	m.width = 100
	m.height = 30
	m.activePanel = PanelContent
	m.activeCategory = CategoryTracks
	m.tracks = []library.Track{t1}
	m.contentIndex = 0

	// Initially not favorite
	if m.isFavorite(t1.ID) {
		t.Fatalf("track should not be favorite initially")
	}

	// Press 'f' to favorite track
	newModel, _ := m.Update(tea.KeyPressMsg{Code: 'f'})
	m = newModel.(Model)

	if !m.isFavorite(t1.ID) {
		t.Fatalf("expected track to be favorite after pressing 'f'")
	}
	if !strings.Contains(m.statusMsg, "Favoritado") && !strings.Contains(m.statusMsg, "favorites") {
		t.Fatalf("expected statusMsg to contain favorite confirmation, got '%s'", m.statusMsg)
	}

	// Render view and check that heart icon '♥' appears in the tracklist
	view := m.View().Content
	if !strings.Contains(view, "♥") {
		t.Fatalf("expected view to contain favorite indicator '♥'")
	}

	// Now start playback of the favorite track
	application.Player.Play(t1)
	m.playerStatus = application.Player.GetStatus()

	// Verify that player bar also displays the favorite indicator '♥'
	playerView := m.renderPlayer()
	if !strings.Contains(playerView, "♥") {
		t.Fatalf("expected playerView to display favorite indicator '♥'")
	}

	// Press 'f' again to unfavorite
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'f'})
	m = newModel.(Model)

	if m.isFavorite(t1.ID) {
		t.Fatalf("expected track to be unfavorited after second 'f'")
	}
	if !strings.Contains(m.statusMsg, "Removido") && !strings.Contains(m.statusMsg, "Removed") {
		t.Fatalf("expected statusMsg to contain remove confirmation, got '%s'", m.statusMsg)
	}

	// Player view should no longer display favorite indicator
	playerView = m.renderPlayer()
	if strings.Contains(playerView, "♥") {
		t.Fatalf("expected playerView not to contain '♥' after unfavorite")
	}
}

func TestTUI_ShortcutsRefinement(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	t1 := library.Track{ID: "t1", Title: "Song 1", Duration: 200, Path: "/dummy/s1.flac"}
	application.Player.Play(t1)

	m := New(application)
	m.width = 100
	m.height = 30
	m.playerStatus = application.Player.GetStatus()

	// 1. Test 'p' as Play/Pause
	if m.playerStatus.State != player.StatePlaying {
		t.Fatalf("expected initial StatePlaying")
	}
	newModel, _ := m.Update(tea.KeyPressMsg{Code: 'p'})
	m = newModel.(Model)
	if m.playerStatus.State != player.StatePaused {
		t.Fatalf("expected StatePaused after 'p', got %v", m.playerStatus.State)
	}

	// Resume with 'p'
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'p'})
	m = newModel.(Model)
	if m.playerStatus.State != player.StatePlaying {
		t.Fatalf("expected StatePlaying after second 'p', got %v", m.playerStatus.State)
	}

	// 2. Test 'Space' as alias for Play/Pause
	newModel, _ = m.Update(tea.KeyPressMsg{Code: ' '})
	m = newModel.(Model)
	if m.playerStatus.State != player.StatePaused {
		t.Fatalf("expected StatePaused after Space, got %v", m.playerStatus.State)
	}
	newModel, _ = m.Update(tea.KeyPressMsg{Code: ' '})
	m = newModel.(Model)
	if m.playerStatus.State != player.StatePlaying {
		t.Fatalf("expected StatePlaying after second Space, got %v", m.playerStatus.State)
	}

	// 3. Test 'L' (Shift+L) for Loop
	if m.playerStatus.Repeat != player.RepeatOff {
		t.Fatalf("expected initial RepeatOff")
	}
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'L'})
	m = newModel.(Model)
	if m.playerStatus.Repeat != player.RepeatOne {
		t.Fatalf("expected RepeatOne after 'L', got %v", m.playerStatus.Repeat)
	}
	if !strings.Contains(m.statusMsg, "Loop da faixa ativado") && !strings.Contains(m.statusMsg, "Track loop enabled") {
		t.Fatalf("expected loop activation statusMsg, got %s", m.statusMsg)
	}

	// Player view should display repeat track tag
	playerView := m.renderPlayer()
	if !strings.Contains(playerView, m.i18n.RepeatTrack) && !strings.Contains(playerView, "[Rep: Faixa]") {
		t.Fatalf("expected player view to contain repeat indicator, got: %s", playerView)
	}

	// Press 'L' again to disable loop
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'L'})
	m = newModel.(Model)
	if m.playerStatus.Repeat != player.RepeatOff {
		t.Fatalf("expected RepeatOff after second 'L', got %v", m.playerStatus.Repeat)
	}

	// 4. Test footer hints reduction:
	// Must only permanently display [p], [f], [L], [Ctrl+B], and [?]
	// Must NOT display [Space], [Enter], [:], or [q]
	hints := m.renderPlayer()
	if !strings.Contains(hints, "[p] Play/Pause") {
		t.Fatalf("expected footer to contain '[p] Play/Pause'")
	}
	if !strings.Contains(hints, "[f] Favorite") && !strings.Contains(hints, "[f] Favorito") {
		t.Fatalf("expected footer to contain favorite shortcut, got: %s", hints)
	}
	if !strings.Contains(hints, "[L] Loop") {
		t.Fatalf("expected footer to contain '[L] Loop'")
	}
	if !strings.Contains(hints, "[Ctrl+B] Sidebar") {
		t.Fatalf("expected footer to contain '[Ctrl+B] Sidebar'")
	}
	if !strings.Contains(hints, "[?] Help") && !strings.Contains(hints, "[?] Ajuda") {
		t.Fatalf("expected footer to contain help shortcut, got: %s", hints)
	}
	if strings.Contains(hints, "[Space]") {
		t.Fatalf("footer must not display [Space]")
	}
	if strings.Contains(hints, "[Enter]") {
		t.Fatalf("footer must not display [Enter]")
	}
}

func TestTUI_HelpModal_KittyCoverHidingAndRestoration(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")

	application := setupTestApp(t)
	defer application.Close()

	alb := library.Album{
		ID:           "alb-1",
		Title:        "Album Test",
		ArtistName:   "Artist",
		CoverArtPath: "/dummy/cover.jpg",
	}

	m := New(application)
	m.width = 100
	m.height = 30
	m.selectedAlbum = &alb

	// Mark cover as displayed
	m.coverManager.SetDisplayed(alb.CoverArtPath, 5, 28, 23, 10)
	if !m.coverManager.IsDisplayed() {
		t.Fatalf("expected coverManager IsDisplayed true")
	}

	// Press '?' to open help modal
	newModel, cmd := m.Update(tea.KeyPressMsg{Code: '?'})
	m = newModel.(Model)

	if !m.showHelp {
		t.Fatalf("expected showHelp true after '?'")
	}
	if cmd == nil {
		t.Fatalf("expected cmd to clear Kitty cover when modal opens")
	}

	// While help modal is open, verify self-healing tick does NOT reload cover
	newModel, tickCmd := m.Update(TickMsg(m.lastTick))
	m = newModel.(Model)
	if m.coverManager.IsLoading() {
		t.Fatalf("cover should not be loading while modal is open")
	}
	_ = tickCmd

	// Press '?' again to close help modal
	newModel, closeCmd := m.Update(tea.KeyPressMsg{Code: '?'})
	m = newModel.(Model)

	if m.showHelp {
		t.Fatalf("expected showHelp false after closing modal")
	}
	if closeCmd == nil {
		t.Fatalf("expected closeCmd to restore Kitty album cover")
	}
}

func TestTUI_NavigationStatePreservation_BackVsSidebar(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	// Seed artists in storage
	_, _ = application.Storage.UpsertArtist("Dianne")
	_, _ = application.Storage.UpsertArtist("Kamelot")
	artMori, _ := application.Storage.UpsertArtist("Mori Calliope")
	_, _ = application.Storage.UpsertArtist("The 1999")
	_, _ = application.Storage.UpsertArtist("Xandria")

	albMori, _ := application.Storage.UpsertAlbum("Your Mori.", artMori.ID, artMori.Name, 2021, "", false)
	_ = application.Storage.UpsertTrack(&library.Track{
		ID:         "t-mori-1",
		Title:      "Red",
		AlbumID:    albMori.ID,
		AlbumTitle: "Your Mori.",
		ArtistID:   artMori.ID,
		ArtistName: artMori.Name,
		Duration:   218,
		Path:       "/dummy/red.flac",
	})

	m := New(application)
	m.width = 100
	m.height = 30
	m.activePanel = PanelContent
	m.activeCategory = CategoryArtists
	m.artists, _ = application.Storage.GetArtists()

	// 1. Move selection to Mori Calliope (index 2)
	m.contentIndex = 2
	if m.artists[m.contentIndex].Name != "Mori Calliope" {
		t.Fatalf("expected Mori Calliope at index 2, got %s", m.artists[m.contentIndex].Name)
	}

	// 2. Enter Mori Calliope (press 'l')
	newModel, _ := m.Update(tea.KeyPressMsg{Code: 'l'})
	m = newModel.(Model)

	if m.selectedArtist == nil || m.selectedArtist.Name != "Mori Calliope" {
		t.Fatalf("expected selectedArtist Mori Calliope, got %+v", m.selectedArtist)
	}
	if m.contentIndex != 0 {
		t.Fatalf("expected contentIndex reset to 0 upon entering artist albums, got %d", m.contentIndex)
	}

	// 3. Return to artists list using 'h'
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'h'})
	m = newModel.(Model)

	if m.selectedArtist != nil {
		t.Fatalf("expected selectedArtist nil after back")
	}
	// Selection position MUST be preserved on Mori Calliope (index 2)!
	if m.contentIndex != 2 {
		t.Fatalf("expected contentIndex to be preserved at 2 (Mori Calliope) after 'h', got %d", m.contentIndex)
	}
	if m.artists[m.contentIndex].Name != "Mori Calliope" {
		t.Fatalf("expected selection to remain on Mori Calliope, got %s", m.artists[m.contentIndex].Name)
	}

	// 4. Now test returning via library menu / sidebar:
	// Focus sidebar and press Enter on CategoryArtists
	m.activePanel = PanelSidebar
	m.sidebarIndex = 0                                // Artistas
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 13}) // Enter
	m = newModel.(Model)

	// Entering from library menu MUST start at index 0 (first item)
	if m.contentIndex != 0 {
		t.Fatalf("expected contentIndex to reset to 0 when navigating from library menu, got %d", m.contentIndex)
	}
	if m.artists[m.contentIndex].Name != "Dianne" {
		t.Fatalf("expected first artist Dianne to be selected, got %s", m.artists[m.contentIndex].Name)
	}
}
