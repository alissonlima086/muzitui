package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/config"
	"music/internal/secrets"
)

func setupLockedTestApp(t *testing.T, token, passphrase string) *app.App {
	t.Helper()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		Interface:    config.InterfaceSettings{Language: "en"},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: "https://api.listenbrainz.org", TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	boundPayload, err := secrets.EncodeListenBrainzCredential(token, "https://api.listenbrainz.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, boundPayload, []byte(passphrase)); err != nil {
		t.Fatal(err)
	}
	application, err := app.NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	application.Player.EnableMockForTests()
	return application
}

func TestUnlockModalOpensOnStartupMasksPassphraseAndSupportsSkipAndReopen(t *testing.T) {
	passphrase := "secret-vault-passphrase"
	application := setupLockedTestApp(t, "lb-token-xyz", passphrase)
	defer application.Close()

	model := New(application)
	model.width, model.height = 100, 35
	if !model.showUnlock || model.unlock == nil {
		t.Fatal("expected unlock modal to open automatically when vault is locked")
	}

	// Type passphrase and ensure it is never rendered in plaintext.
	for _, r := range passphrase {
		updated, _ := model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		model = updated.(Model)
	}
	view := model.renderUnlockModal()
	if strings.Contains(view, passphrase) {
		t.Fatal("unlock modal rendered passphrase in plaintext")
	}
	if !strings.Contains(view, "••••") {
		t.Fatal("unlock modal did not render masked passphrase")
	}

	// Pressing Esc skips unlock and allows using the player offline.
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(Model)
	if model.showUnlock {
		t.Fatal("Esc did not dismiss unlock modal")
	}
	if !application.IsVaultLocked() {
		t.Fatal("vault should remain locked after skipping")
	}

	// :unlock reopens the modal.
	model.ExecuteCommand("unlock")
	if !model.showUnlock {
		t.Fatal(":unlock did not reopen unlock modal")
	}

	// Wrong passphrase shows error and keeps modal open.
	updated, _ = model.Update(tea.PasteMsg{Content: "wrong-pass\n"})
	model = updated.(Model)
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("expected async unlock command on Enter")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !model.showUnlock || model.unlock.errorMsg == "" {
		t.Fatalf("expected modal to remain open with error on wrong passphrase: show=%v err=%q", model.showUnlock, model.unlock.errorMsg)
	}

	// Correct passphrase unlocks vault and closes modal.
	updated, _ = model.Update(tea.PasteMsg{Content: passphrase})
	model = updated.(Model)
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("expected async unlock command")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if model.showUnlock {
		t.Fatalf("expected unlock modal to close on valid passphrase, err=%q", model.unlock.errorMsg)
	}
	if application.IsVaultLocked() {
		t.Fatal("expected vault to be unlocked")
	}
}

func TestUnlockModalStyleIsNeutralAndTransparent(t *testing.T) {
	application := setupLockedTestApp(t, "lb-token-xyz", "secret-vault-passphrase")
	defer application.Close()

	model := New(application)
	model.width, model.height = 100, 35
	model.unlock.errorMsg = "invalid passphrase"

	rendered := model.renderUnlockModal()
	for _, want := range []string{"╭", "╮", "╰", "╯", model.i18n.UnlockTitle, model.i18n.UnlockPrompt, model.i18n.UnlockPassLabel, model.i18n.UnlockHint, "invalid passphrase"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("unlock modal missing %q", want)
		}
	}
	for _, unwanted := range []string{"╔", "╗", "╚", "╝"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("unlock modal should use rounded border, found %q", unwanted)
		}
	}

	sgrRe := regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	findColorEscape := func(s string) (string, bool, bool, bool) {
		var hasSGR, hasBold, hasFaint bool
		for _, m := range sgrRe.FindAllStringSubmatch(s, -1) {
			hasSGR = true
			if m[1] == "" {
				continue
			}
			for _, part := range strings.Split(m[1], ";") {
				if part == "" {
					continue
				}
				code, err := strconv.Atoi(part)
				if err != nil {
					continue
				}
				switch {
				case code == 1:
					hasBold = true
				case code == 2:
					hasFaint = true
				case code == 38, code == 48,
					code >= 30 && code <= 37,
					code >= 40 && code <= 47,
					code >= 90 && code <= 97,
					code >= 100 && code <= 107:
					return m[0], hasSGR, hasBold, hasFaint
				}
			}
		}
		return "", hasSGR, hasBold, hasFaint
	}

	// Control check: confirm lipgloss emits SGR color sequences and our detector catches them.
	if match, _, _, _ := findColorEscape(HelpModalStyle.Render("x")); match == "" {
		t.Fatal("expected color detector to catch hardcoded color escape in HelpModalStyle")
	}

	// Ensure SGR attributes (bold title/error, faint hint) are emitted without any foreground/background colors.
	colorMatch, hasSGR, hasBold, hasFaint := findColorEscape(rendered)
	if colorMatch != "" {
		t.Fatalf("unlock modal emitted hardcoded color escape %q", colorMatch)
	}
	if !hasSGR || !hasBold || !hasFaint {
		t.Fatalf("expected SGR bold and faint attributes in unlock modal (hasSGR=%v, hasBold=%v, hasFaint=%v)", hasSGR, hasBold, hasFaint)
	}
}

func TestSettingsCancelEditOnUnconfiguredTokenDoesNotShowConfigured(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsStateWithVault(application.SettingsSnapshot(), application.ActiveConfigSnapshot(), application.VaultStatus())
	model.settings.selectPage(1)
	model.settings.selected = settingsLBToken

	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(Model)

	if model.settings.fields[settingsLBToken].value != "" {
		t.Fatalf("expected unconfigured token field to remain empty after cancel, got %q", model.settings.fields[settingsLBToken].value)
	}
	if model.settings.tokenChanged {
		t.Fatal("tokenChanged should revert to false on cancel")
	}
}

func TestSettingsPassphraseMaskingAndMismatchValidation(t *testing.T) {
	application := setupTestApp(t)
	defer application.Close()
	model := New(application)
	model.width, model.height = 100, 35
	model.showSettings = true
	model.settings = newSettingsStateWithVault(application.SettingsSnapshot(), application.ActiveConfigSnapshot(), application.VaultStatus())
	model.settings.selectPage(1)

	pass := "my-secret-passphrase"
	model.settings.fields[settingsLBToken].value = "lb-new-token"
	model.settings.tokenChanged = true
	model.settings.fields[settingsLBPassphrase].value = pass
	model.settings.fields[settingsLBPassphraseConfirm].value = "different-pass"

	rendered := model.renderSettings()
	if strings.Contains(rendered, pass) || strings.Contains(rendered, "different-pass") || strings.Contains(rendered, "lb-new-token") {
		t.Fatal("settings rendered token or passphrase in plaintext")
	}

	updated, _ := model.finishSettingsSave()
	saved := updated.(Model)
	if !saved.showSettings {
		t.Fatal("expected settings to remain open on passphrase mismatch")
	}
	if saved.settings.fieldErrors[settingsLBPassphraseConfirm] == "" {
		t.Fatalf("expected passphrase mismatch error on confirm field, got errorMsg=%q", saved.settings.errorMsg)
	}

	// Matching passphrase saves cleanly.
	saved.settings.fields[settingsLBPassphraseConfirm].value = pass
	updated, _ = saved.finishSettingsSave()
	final := updated.(Model)
	if final.showSettings {
		t.Fatalf("expected settings to close after valid token+passphrase save, err=%q", final.settings.errorMsg)
	}
	if !application.ActiveConfigSnapshot().ListenBrainzTokenConfigured || application.VaultStatus() != "unlocked" {
		t.Fatalf("expected unlocked configured vault, status=%s", application.VaultStatus())
	}

	// Toggling keyring cache off persists cleanly.
	model2 := New(application)
	model2.width, model2.height = 100, 35
	model2.showSettings = true
	model2.settings = newSettingsStateWithVault(application.SettingsSnapshot(), application.ActiveConfigSnapshot(), application.VaultStatus())
	model2.settings.selectPage(1)
	model2.settings.fields[settingsLBKeyringCache].value = "false"
	updated, _ = model2.finishSettingsSave()
	final2 := updated.(Model)
	if final2.showSettings {
		t.Fatalf("expected settings to close after disabling keyring cache, err=%q", final2.settings.errorMsg)
	}
	if application.SettingsSnapshot().ListenBrainzKeyringCache {
		t.Fatal("expected ListenBrainzKeyringCache == false after save")
	}
}

func TestUnlockVaultConcurrentWithTUIViewAndCommands(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
	}))
	defer server.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	passphrase := "concurrent-tui-passphrase"
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		Interface:    config.InterfaceSettings{Language: "en"},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	boundPayload, err := secrets.EncodeListenBrainzCredential("lb-token-xyz", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, boundPayload, []byte(passphrase)); err != nil {
		t.Fatal(err)
	}
	application, err := app.NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	application.Player.EnableMockForTests()

	viewModel := New(application)
	viewModel.width, viewModel.height = 100, 35
	viewModel.showUnlock = false

	cmdModel := New(application)
	cmdModel.width, cmdModel.height = 100, 35
	cmdModel.showUnlock = false

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				_ = viewModel.View()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				cmdModel.ExecuteCommand("lb status")
				cmdModel.ExecuteCommand("lb sync")
			}
		}
	}()

	if err := application.UnlockVault(context.Background(), []byte(passphrase)); err != nil {
		close(done)
		wg.Wait()
		application.Close()
		t.Fatalf("UnlockVault failed: %v", err)
	}
	close(done)
	wg.Wait()
	application.Close()
}
