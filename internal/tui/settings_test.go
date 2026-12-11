package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"music/internal/config"
)

func TestSettingsShortcutAndCommand(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 35

	updated, _ := model.Update(tea.KeyPressMsg{Code: 's'})
	opened := updated.(Model)
	if !opened.showSettings || opened.settings == nil {
		t.Fatal("shortcut s did not open settings")
	}

	model.showSettings = false
	model.settings = nil
	model.ExecuteCommand("config")
	if !model.showSettings || model.settings == nil {
		t.Fatal(":config did not open settings")
	}
}

func TestSettingsNeverRenderTokenPlaintext(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())
	secret := "private-token-must-not-render"
	model.settings.fields[settingsLBToken].value = secret
	model.settings.tokenChanged = true

	rendered := model.renderSettings()
	if strings.Contains(rendered, secret) {
		t.Fatal("settings rendered the ListenBrainz token in plaintext")
	}
}

func TestSettingsAcceptBracketedPasteAndReplaceDefaults(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())
	model.settings.selected = settingsMusicDirs

	updated, _ := model.Update(tea.PasteMsg{Content: "/music/one\n/music/two\n"})
	pasted := updated.(Model)
	if got := pasted.settings.musicDirs; len(got) != 2 || got[0] != "/music/one" || got[1] != "/music/two" {
		t.Fatalf("pasted paths = %q", got)
	}
	if !pasted.settings.editing {
		t.Fatal("paste should put the field in editing mode")
	}

	pasted.settings.selected = settingsLBToken
	pasted.settings.selectPage(1)
	pasted.settings.selected = settingsLBToken
	updated, _ = pasted.Update(tea.PasteMsg{Content: "secret-token-from-clipboard\n"})
	pasted = updated.(Model)
	if !pasted.settings.tokenChanged || pasted.settings.fields[settingsLBToken].value != "secret-token-from-clipboard" {
		t.Fatal("token paste was not accepted")
	}
	if strings.Contains(pasted.renderSettings(), "secret-token-from-clipboard") {
		t.Fatal("pasted token was rendered in plaintext")
	}
}

func TestSettingsSaveWithVisibleActionAndSimpleShortcut(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	configPath := filepath.Join(t.TempDir(), "config.toml")
	application.ConfigRepo = config.NewRepository(configPath)
	model := New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())

	// The visible Save action is reachable with Tab and Enter.
	for range len(settingsPages[0]) {
		updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		model = updated.(Model)
	}
	if model.settings.action != 0 {
		t.Fatalf("expected focus on Save action, got %d", model.settings.action)
	}
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	saved := updated.(Model)
	if saved.showSettings {
		t.Fatalf("visible Save action did not close settings: %s", saved.settings.errorMsg)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("configuration was not persisted: %v", err)
	}

	// The single-key shortcut also saves, avoiding terminal Ctrl+S/XOFF issues.
	model = New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())
	updated, _ = model.Update(tea.KeyPressMsg{Code: 's'})
	if updated.(Model).showSettings {
		t.Fatal("s shortcut did not save settings")
	}
}

func TestSettingsEditingReplacesExistingValueOnFirstKey(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())
	model.settings.selected = settingsDefaultVolume

	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg{Code: '7', Text: "7"})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg{Code: '0', Text: "0"})
	model = updated.(Model)
	if got := model.settings.fields[settingsDefaultVolume].value; got != "70" {
		t.Fatalf("editing appended to the old value instead of replacing it: %q", got)
	}

	model.settings.selected = settingsLanguage
	model.settings.editing = false
	before := model.settings.fields[settingsLanguage].value
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	after := updated.(Model).settings.fields[settingsLanguage].value
	if before == after {
		t.Fatal("language field did not toggle with Enter")
	}
}

func TestSettingsRenderUsesPagesAndVisibleActions(t *testing.T) {
	application := setupTestAppWithConfig(t, func(cfg *config.FileConfig) {
		cfg.Interface.Language = "en"
	})
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 30
	model.showSettings = true
	model.settings = newSettingsState(application.ActiveConfigSnapshot())

	general := model.renderSettings()
	if !strings.Contains(general, "Save") || !strings.Contains(general, "Discard") {
		t.Fatalf("settings actions are not visible: %s", general)
	}
	if strings.Contains(general, "ListenBrainz token") {
		t.Fatal("general page still renders every setting at once")
	}
	model.settings.selectPage(1)
	listenBrainz := model.renderSettings()
	if !strings.Contains(listenBrainz, "ListenBrainz token") || strings.Contains(listenBrainz, "Database path") {
		t.Fatal("ListenBrainz page contains the wrong fields")
	}
}

func TestSettingsTextEditingSupportsCursorSelectionAndDelete(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.showSettings = true
	m.settings = newSettingsState(application.ActiveConfigSnapshot())
	m.settings.selected = settingsDefaultVolume

	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: '7', Text: "7"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: '5', Text: "5"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	m = updated.(Model)
	if got := m.settings.fields[settingsDefaultVolume].value; got != "7" {
		t.Fatalf("cursor/delete editing produced %q", got)
	}
}

func TestSettingsDirtyStateRequiresDiscardConfirmation(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.showSettings = true
	m.settings = newSettingsState(application.ActiveConfigSnapshot())
	m.settings.selected = settingsScanStartup
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if !m.settings.dirty {
		t.Fatal("changed setting was not marked dirty")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(Model)
	if !m.showSettings || !m.settings.confirmDiscard {
		t.Fatal("first Escape should request discard confirmation")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if updated.(Model).showSettings {
		t.Fatal("second Escape should discard and close settings")
	}
}

func TestSettingsDirectoryBrowserSelectsCurrentPath(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	root := t.TempDir()
	child := filepath.Join(root, "collection")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	m := New(application)
	m.showSettings = true
	m.settings = newSettingsState(application.ActiveConfigSnapshot())
	m.settings.musicDirs = []string{root}
	m.settings.fields[settingsMusicDirs].value = root
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m = updated.(Model)
	if !m.settings.browsing || len(m.settings.browseEntries) != 1 {
		t.Fatalf("directory browser did not open at test root: %+v", m.settings)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = updated.(Model)
	if m.settings.browsing || m.settings.musicDirs[0] != child {
		t.Fatalf("selected directory = %q", m.settings.musicDirs[0])
	}
}

func TestSettingsMousePositionsTextCursor(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	m := New(application)
	m.width, m.height = 100, 35
	m.showSettings = true
	m.settings = newSettingsState(application.ActiveConfigSnapshot())
	_ = m.renderSettings()
	var target settingsHitbox
	for _, box := range m.settings.hitboxes {
		if box.kind == "field" && box.field == settingsDefaultVolume {
			target = box
			break
		}
	}
	updated, _ := m.Update(tea.MouseClickMsg{X: target.valueStart + 1, Y: target.y2, Button: tea.MouseLeft})
	m = updated.(Model)
	if !m.settings.editing || m.settings.selected != settingsDefaultVolume || m.settings.cursor != 1 {
		t.Fatalf("mouse edit state: editing=%v selected=%d cursor=%d", m.settings.editing, m.settings.selected, m.settings.cursor)
	}
}
