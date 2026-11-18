package tui

import (
	"path/filepath"
	"testing"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/config"
	"music/internal/subsonic"
)

func setupTestApp(t *testing.T) *app.App {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.toml")

	cfg := config.DefaultConfig()
	cfg.Storage.DBPath = filepath.Join(tmpDir, "test.db")
	cfg.Storage.CoverCacheDir = filepath.Join(tmpDir, "covers")
	cfg.Player.MpvSocket = filepath.Join(tmpDir, "mpv.sock")
	_ = cfg.Save(cfgPath)

	application, err := app.NewApp(cfgPath)
	if err != nil {
		t.Fatalf("failed to create app: %v", err)
	}
	return application
}

func TestTuiModelNavigationAndVim(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 100
	model.height = 30

	// Populate with mock artists
	model.artists = subsonic.MockArtists
	model.artistIndex = 0

	// Test j (move down)
	newModel, _ := model.Update(tea.KeyPressMsg{Code: 'j'})
	m := newModel.(Model)
	if m.artistIndex != 1 {
		t.Errorf("expected artistIndex 1 after 'j', got %d", m.artistIndex)
	}

	// Test k (move up)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'k'})
	m = newModel.(Model)
	if m.artistIndex != 0 {
		t.Errorf("expected artistIndex 0 after 'k', got %d", m.artistIndex)
	}

	// Test G (move to last)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'G'})
	m = newModel.(Model)
	if m.artistIndex != len(subsonic.MockArtists)-1 {
		t.Errorf("expected last artist index, got %d", m.artistIndex)
	}

	// Test gg (move to first)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'g'})
	m = newModel.(Model)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: 'g'})
	m = newModel.(Model)
	if m.artistIndex != 0 {
		t.Errorf("expected artistIndex 0 after 'gg', got %d", m.artistIndex)
	}

	// Test tab (switch panel)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '\t'})
	m = newModel.(Model)
	if m.activePanel != PanelContent {
		t.Errorf("expected active panel Content, got %d", m.activePanel)
	}

	// Test help (?)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '?'})
	m = newModel.(Model)
	if !m.showHelp {
		t.Errorf("expected showHelp true")
	}

	// Close help (? again)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '?'})
	m = newModel.(Model)
	if m.showHelp {
		t.Errorf("expected showHelp false")
	}

	// Test search mode (/)
	newModel, _ = m.Update(tea.KeyPressMsg{Code: '/'})
	m = newModel.(Model)
	if !m.searchMode {
		t.Errorf("expected searchMode true")
	}
}

func TestTuiViewRendering(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()

	model := New(application)
	model.width = 120
	model.height = 35
	model.artists = subsonic.MockArtists
	model.artistIndex = 0

	view := model.View()
	if view.Content == "" {
		t.Errorf("expected non-empty view content")
	}
}
