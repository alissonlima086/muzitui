package tui

import (
	"path/filepath"
	"testing"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/config"
	"music/internal/library"
)

func setupTestApp(t *testing.T) *app.App {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	dbPath := filepath.Join(tmpDir, "test.db")

	cfg := &config.Config{
		MusicDirs:     []string{tmpDir},
		DatabasePath:  dbPath,
		CoverCacheDir: filepath.Join(tmpDir, "covers"),
		DefaultVolume: 80,
	}
	_ = cfg

	application, err := app.NewApp(envPath)
	if err != nil {
		t.Fatalf("failed to create app: %v", err)
	}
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
