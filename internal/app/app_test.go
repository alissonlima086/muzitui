package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"music/internal/config"
	"music/internal/library"
	"music/internal/listenbrainz"
	"music/internal/secrets"
)

type testDEKCache struct {
	entries  map[string][]byte
	clearErr error
}

func (c *testDEKCache) LoadDEK(_ context.Context, vaultID string) ([]byte, error) {
	if c.entries == nil {
		return nil, secrets.ErrNotFound
	}
	dek, ok := c.entries[vaultID]
	if !ok {
		return nil, secrets.ErrNotFound
	}
	return append([]byte(nil), dek...), nil
}

func (c *testDEKCache) StoreDEK(_ context.Context, vaultID string, dek []byte) error {
	if c.entries == nil {
		c.entries = map[string][]byte{}
	}
	c.entries[vaultID] = append([]byte(nil), dek...)
	return nil
}

func (c *testDEKCache) ClearDEK(_ context.Context, vaultID string) error {
	if c.clearErr != nil {
		return c.clearErr
	}
	if dek, ok := c.entries[vaultID]; ok {
		clear(dek)
		delete(c.entries, vaultID)
	}
	return nil
}

func newSettingsTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	settings := &config.FileConfig{
		Library: config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:  config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	application.Player.EnableMockForTests()
	return application
}

func TestAppInitAndScanning(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")
	dbPath := filepath.Join(tmpDir, "test.db")
	musicDir := filepath.Join(tmpDir, "Music")
	_ = os.MkdirAll(musicDir, 0755)

	settings := &config.FileConfig{
		Library:   config.LibrarySettings{MusicDirs: []string{musicDir}, DatabasePath: dbPath},
		Player:    config.PlayerSettings{DefaultVolume: 75, MprisEnabled: true},
		Interface: config.InterfaceSettings{Language: "pt"},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatalf("failed to create app: %v", err)
	}
	defer application.Close()
	if !application.Player.Available() {
		application.Player.EnableMockForTests()
	}

	if application.config.DefaultVolume != 75 {
		t.Errorf("expected volume 75, got %d", application.config.DefaultVolume)
	}

	track := library.Track{ID: "t1", Title: "Test Track", Duration: 120, IsAvailable: true}
	application.PlayTrack(track)

	st := application.Player.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t1" {
		t.Errorf("expected playing track t1, got %+v", st)
	}

	if application.MPRIS == nil {
		t.Errorf("expected MPRIS service to be non-nil")
	}
	application.UpdatePlayerTick()

	// Test rescan status format
	_ = os.WriteFile(filepath.Join(musicDir, "01. Dummy.mp3"), []byte("dummy"), 0644)
	application.TriggerRescan()
	for i := 0; i < 50; i++ {
		scanning, _ := application.GetScanState()
		if !scanning {
			break
		}
	}
	if !strings.Contains(application.GetStatusMsg(), "1 arquivos") || !strings.Contains(application.GetStatusMsg(), "0 erros") {
		t.Errorf("expected detailed scan status, got %q", application.GetStatusMsg())
	}
}

func TestSaveSettingsKeepsTokenOutOfConfiguration(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	application.ConfigRepo = config.NewRepository(configPath)
	application.Secrets = secrets.NewVault(vaultPath, &testDEKCache{})

	current := application.config
	next := *current
	next.ConfigPath = configPath
	next.ListenBrainzEnabled = false
	token := "listenbrainz-private-value"
	passphrase := "strong-vault-passphrase"
	if err := application.SaveSettings(&next, &token, &passphrase); err != nil {
		t.Fatal(err)
	}

	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	vaultBytes, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configBytes), token) || bytes.Contains(vaultBytes, []byte(token)) || bytes.Contains(vaultBytes, []byte(passphrase)) {
		t.Fatal("token or passphrase was persisted in plaintext")
	}
	if _, err := os.Stat(filepath.Join(tmp, "vault-key.v1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy vault-key.v1 must not be created")
	}
	stored, err := application.Secrets.Get(context.Background(), secrets.ListenBrainzTokenName)
	if err != nil {
		t.Fatalf("encrypted token round trip failed: %v", err)
	}
	cred, err := secrets.DecodeListenBrainzCredential(stored)
	if err != nil || cred.Token != token || cred.Origin != "https://api.listenbrainz.org" {
		t.Fatalf("encrypted credential mismatch: cred=%+v err=%v", cred, err)
	}
}

func TestSaveSettingsRollsTokenBackWhenConfigWriteFails(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()
	tmp := t.TempDir()
	blockedParent := filepath.Join(tmp, "not-a-directory")
	if err := os.WriteFile(blockedParent, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	application.ConfigRepo = config.NewRepository(filepath.Join(blockedParent, "config.toml"))
	cache := &testDEKCache{}
	application.Secrets = secrets.NewVault(filepath.Join(tmp, "secrets.v2"), cache)
	oldToken := "previous-token"
	oldPass := "previous-passphrase"
	oldPayload, err := secrets.EncodeListenBrainzCredential(oldToken, "https://api.listenbrainz.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := application.Secrets.SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, oldPayload, []byte(oldPass)); err != nil {
		t.Fatal(err)
	}
	application.config.ListenBrainzTokenConfigured = true
	application.savedConfig.ListenBrainzTokenConfigured = true

	next := *application.config
	next.ListenBrainzEnabled = false
	newToken := "replacement-token"
	newPass := "replacement-passphrase"
	if err := application.SaveSettings(&next, &newToken, &newPass); err == nil {
		t.Fatal("expected configuration write to fail")
	}
	stored, err := application.Secrets.Get(context.Background(), secrets.ListenBrainzTokenName)
	if err != nil {
		t.Fatalf("expected previous token after rollback: %v", err)
	}
	cred, err := secrets.DecodeListenBrainzCredential(stored)
	if err != nil || cred.Token != oldToken {
		t.Fatalf("expected previous token %q after rollback, got %+v: %v", oldToken, cred, err)
	}
}

func TestSaveSettingsAllowsUnrelatedEditsAndRecoveryWhileVaultLocked(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: "https://api.listenbrainz.org", TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	initialVault := secrets.NewVault(vaultPath, nil)
	oldPayload, err := secrets.EncodeListenBrainzCredential("old-secret-token", "https://api.listenbrainz.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := initialVault.SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, oldPayload, []byte("old-passphrase")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()

	if !application.NeedsVaultUnlock() || !application.IsVaultLocked() {
		t.Fatalf("expected locked vault on startup without keyring, status=%s", application.VaultStatus())
	}
	if diag, ok := application.ListenBrainzDiagnostics(); !ok || diag.State != listenbrainz.StateLocked {
		t.Fatalf("expected ListenBrainz StateLocked, got ok=%v state=%s", ok, diag.State)
	}

	// Saving unrelated settings (volume) must succeed even while locked.
	next := *application.SettingsSnapshot()
	next.DefaultVolume = 65
	if err := application.SaveSettings(&next, nil, nil); err != nil {
		t.Fatalf("unrelated settings save failed while locked: %v", err)
	}
	if !application.IsVaultLocked() {
		t.Fatal("vault should remain locked after saving unrelated settings")
	}

	// Replacing token without passphrase while locked must require a passphrase.
	replacement := "fresh-token"
	err = application.SaveSettings(&next, &replacement, nil)
	var settingsErr *SettingsError
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrPassphraseRequired {
		t.Fatalf("expected SettingsErrPassphraseRequired, got %v", err)
	}

	// Replacing token WITH a new passphrase recovers cleanly (forgot-passphrase flow).
	newPass := "brand-new-passphrase"
	next.ListenBrainzEnabled = false
	if err := application.SaveSettings(&next, &replacement, &newPass); err != nil {
		t.Fatalf("recovery save with new token+passphrase failed: %v", err)
	}
	if application.IsVaultLocked() || application.VaultStatus() != "unlocked" {
		t.Fatalf("expected unlocked vault after recovery, got %s", application.VaultStatus())
	}
	got, err := application.Secrets.Get(context.Background(), secrets.ListenBrainzTokenName)
	if err != nil {
		t.Fatalf("recovered token read error: %v", err)
	}
	cred, err := secrets.DecodeListenBrainzCredential(got)
	if err != nil || cred.Token != replacement {
		t.Fatalf("recovered credential = %+v, err=%v", cred, err)
	}
}

func TestUnlockVaultAndChangePassphrase(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
	}))
	defer server.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("unlock-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("initial-pass")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()

	if err := application.UnlockVault(context.Background(), []byte("wrong-pass")); err == nil {
		t.Fatal("expected wrong passphrase to fail")
	} else {
		var settingsErr *SettingsError
		if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrVaultInvalidPass {
			t.Fatalf("expected SettingsErrVaultInvalidPass, got %v", err)
		}
	}

	passSlice := []byte("initial-pass")
	if err := application.UnlockVault(context.Background(), passSlice); err != nil {
		t.Fatalf("UnlockVault failed: %v", err)
	}
	for _, b := range passSlice {
		if b != 0 {
			t.Fatal("UnlockVault did not wipe passphrase slice")
		}
	}
	if application.NeedsVaultUnlock() || application.IsVaultLocked() {
		t.Fatal("expected vault to be unlocked")
	}

	// Change passphrase without changing token.
	next := *application.SettingsSnapshot()
	updatedPass := "rotated-passphrase"
	if err := application.SaveSettings(&next, nil, &updatedPass); err != nil {
		t.Fatalf("ChangePassphrase via SaveSettings failed: %v", err)
	}
	reopened := secrets.NewVault(vaultPath, nil)
	if err := reopened.UnlockWithPassphrase(context.Background(), []byte("initial-pass")); !errors.Is(err, secrets.ErrInvalidPassphrase) {
		t.Fatalf("old passphrase should fail, got %v", err)
	}
	if err := reopened.UnlockWithPassphrase(context.Background(), []byte(updatedPass)); err != nil {
		t.Fatalf("rotated passphrase should unlock: %v", err)
	}
}

func TestListenBrainzConnectionUsesEditedToken(t *testing.T) {
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
	}))
	defer server.Close()
	application := newSettingsTestApp(t)
	defer application.Close()
	token := "edited-token"
	username, err := application.TestListenBrainzConnection(context.Background(), server.URL, &token)
	if err != nil {
		t.Fatal(err)
	}
	if username != "listener" || authorization != "Token edited-token" {
		t.Fatalf("connection result = %q, authorization = %q", username, authorization)
	}
}

func TestRestartOnlySettingsStayPendingUntilRestart(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()
	application.ConfigRepo = config.NewRepository(filepath.Join(t.TempDir(), "config.toml"))
	next := *application.SettingsSnapshot()
	next.MpvPath = "a-different-mpv"
	if err := application.SaveSettings(&next, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !application.HasPendingRestart() {
		t.Fatal("restart-only change was reported as active")
	}
	if application.SettingsSnapshot().MpvPath != "a-different-mpv" || application.ActiveConfigSnapshot().MpvPath == "a-different-mpv" {
		t.Fatal("persisted and active settings were not kept separate")
	}
}

func TestOriginMismatchBlocksUnlockTestConnectionAndSilentExfiltration(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	attackerHits := 0
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"valid":true,"user_name":"pwned"}`))
	}))
	defer attacker.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")

	// Vault stores a token bound strictly to https://api.listenbrainz.org.
	boundPayload, err := secrets.EncodeListenBrainzCredential("my-real-token", "https://api.listenbrainz.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, boundPayload, []byte("vault-passphrase")); err != nil {
		t.Fatal(err)
	}

	// Simulate tampered config.toml pointing api_url to an attacker server.
	tampered := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: attacker.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(tampered); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()

	// Unlocking must detect the origin mismatch and NEVER contact attacker.URL.
	err = application.UnlockVault(context.Background(), []byte("vault-passphrase"))
	var settingsErr *SettingsError
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBOriginMismatch {
		t.Fatalf("expected SettingsErrLBOriginMismatch on unlock, got %v", err)
	}
	if application.VaultStatus() != "origin_mismatch" {
		t.Fatalf("expected VaultStatus=origin_mismatch, got %s", application.VaultStatus())
	}

	// TestListenBrainzConnection reusing the saved token against attacker.URL must be blocked.
	_, err = application.TestListenBrainzConnection(context.Background(), attacker.URL, nil)
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBOriginMismatch {
		t.Fatalf("expected SettingsErrLBOriginMismatch on TestListenBrainzConnection, got %v", err)
	}

	// Enabling ListenBrainz for the new URL without re-entering the token must be blocked.
	next := *application.SettingsSnapshot()
	next.ListenBrainzEnabled = true
	next.ListenBrainzAPIURL = attacker.URL
	err = application.SaveSettings(&next, nil, nil)
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBOriginMismatch {
		t.Fatalf("expected SettingsErrLBOriginMismatch on SaveSettings, got %v", err)
	}

	if attackerHits != 0 {
		t.Fatalf("attacker server received %d requests; expected 0", attackerHits)
	}
}

func TestDisablingKeyringCacheReportsPendingCleanupWarning(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()
	tmp := t.TempDir()
	application.ConfigRepo = config.NewRepository(filepath.Join(tmp, "config.toml"))
	cache := &testDEKCache{}
	application.Secrets = secrets.NewVault(filepath.Join(tmp, "secrets.v2"), cache)

	next := *application.SettingsSnapshot()
	next.ListenBrainzEnabled = false
	next.ListenBrainzKeyringCache = true
	token := "cached-token"
	pass := "cached-passphrase"
	if err := application.SaveSettings(&next, &token, &pass); err != nil {
		t.Fatal(err)
	}
	if len(cache.entries) != 1 {
		t.Fatalf("expected 1 cached DEK entry, got %d", len(cache.entries))
	}

	// Simulate locked/prompted keyring refusing Delete when user disables cache.
	cache.clearErr = secrets.ErrCacheCleanupPending
	next2 := *application.SettingsSnapshot()
	next2.ListenBrainzKeyringCache = false
	if err := application.SaveSettings(&next2, nil, nil); err != nil {
		t.Fatalf("disabling keyring cache should still save settings: %v", err)
	}
	if !application.TakeCacheWarning() {
		t.Fatal("expected pending cache cleanup warning to be surfaced")
	}
}

func TestFailedSaveSettingsDoesNotMutateOrClearKeyringCache(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	application.ConfigRepo = config.NewRepository(configPath)
	cache := &testDEKCache{}
	application.Secrets = secrets.NewVault(filepath.Join(tmp, "secrets.v2"), cache)

	next := *application.SettingsSnapshot()
	next.ListenBrainzEnabled = false
	next.ListenBrainzKeyringCache = true
	token := "cached-token"
	pass := "cached-passphrase"
	if err := application.SaveSettings(&next, &token, &pass); err != nil {
		t.Fatal(err)
	}
	if len(cache.entries) != 1 {
		t.Fatalf("expected 1 cached entry, got %d", len(cache.entries))
	}

	// 1. Failing passphrase validation while toggling keyring_cache=false must
	//    not detach or clear the existing cache.
	badPass := "short"
	failValidation := *application.SettingsSnapshot()
	failValidation.ListenBrainzKeyringCache = false
	if err := application.SaveSettings(&failValidation, nil, &badPass); err == nil {
		t.Fatal("expected weak passphrase validation failure")
	}
	if application.Secrets.Cache() != cache || len(cache.entries) != 1 {
		t.Fatalf("failed validation mutated keyring cache: cache=%v entries=%d", application.Secrets.Cache(), len(cache.entries))
	}

	// 2. Failing ConfigRepo.Save while toggling keyring_cache=false must leave
	//    the cache and cached DEK intact.
	blockedParent := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(blockedParent, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	application.ConfigRepo = config.NewRepository(filepath.Join(blockedParent, "config.toml"))
	failSave := *application.SettingsSnapshot()
	failSave.ListenBrainzKeyringCache = false
	if err := application.SaveSettings(&failSave, nil, nil); err == nil {
		t.Fatal("expected config save failure")
	}
	if application.Secrets.Cache() != cache || len(cache.entries) != 1 {
		t.Fatalf("failed TOML save mutated keyring cache: cache=%v entries=%d", application.Secrets.Cache(), len(cache.entries))
	}

	// 3. Failing ConfigRepo.Save while BOTH toggling keyring_cache=false AND
	//    replacing the token must restore the previous cache and vault cleanly.
	newToken := "replacement-token"
	newPass := "replacement-passphrase"
	if err := application.SaveSettings(&failSave, &newToken, &newPass); err == nil {
		t.Fatal("expected config save failure on token+cache change")
	}
	if application.Secrets.Cache() != cache || len(cache.entries) != 1 {
		t.Fatalf("failed token+cache save did not restore cache: cache=%v entries=%d", application.Secrets.Cache(), len(cache.entries))
	}
	stored, err := application.Secrets.Get(context.Background(), secrets.ListenBrainzTokenName)
	if err != nil {
		t.Fatalf("expected rolled-back vault to remain readable: %v", err)
	}
	cred, err := secrets.DecodeListenBrainzCredential(stored)
	if err != nil || cred.Token != token {
		t.Fatalf("expected rolled-back token %q, got %+v (err=%v)", token, cred, err)
	}
}

func TestSaveSettingsValidatesListenBrainzOriginSentinels(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()

	var settingsErr *SettingsError
	httpCfg := *application.SettingsSnapshot()
	httpCfg.ListenBrainzAPIURL = "http://api.listenbrainz.org"
	err := application.SaveSettings(&httpCfg, nil, nil)
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBHTTPS {
		t.Fatalf("expected SettingsErrLBHTTPS for remote HTTP URL, got %v", err)
	}

	userInfoCfg := *application.SettingsSnapshot()
	userInfoCfg.ListenBrainzAPIURL = "https://user:pass@api.listenbrainz.org"
	err = application.SaveSettings(&userInfoCfg, nil, nil)
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBURL {
		t.Fatalf("expected SettingsErrLBURL for userinfo URL, got %v", err)
	}

	token := "dummy-token"
	_, err = application.TestListenBrainzConnection(context.Background(), "http://api.listenbrainz.org", &token)
	if !errors.As(err, &settingsErr) || settingsErr.Code != SettingsErrLBHTTPS {
		t.Fatalf("expected SettingsErrLBHTTPS from TestListenBrainzConnection, got %v", err)
	}
}

func TestListenBrainzFacadeHandlesNilService(t *testing.T) {
	application := newSettingsTestApp(t)
	defer application.Close()

	application.mu.Lock()
	old := application.listenBrainz
	application.listenBrainz = nil
	application.mu.Unlock()
	if old != nil {
		old.Close()
	}

	if application.IsCurrentTrackScrobbled() {
		t.Fatal("expected IsCurrentTrackScrobbled == false when listenBrainz is nil")
	}
	if _, ok := application.ListenBrainzDiagnostics(); ok {
		t.Fatal("expected ListenBrainzDiagnostics ok == false when listenBrainz is nil")
	}
	if application.SyncListenBrainz() {
		t.Fatal("expected SyncListenBrainz == false when listenBrainz is nil")
	}
	if count, ok, err := application.RetryFailedScrobbles(); count != 0 || ok || err != nil {
		t.Fatalf("expected (0, false, nil) from RetryFailedScrobbles, got (%d, %v, %v)", count, ok, err)
	}
}

func TestUnlockVaultConcurrentWithReadersAndClose(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
	}))
	defer server.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	settings := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("concurrent-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("concurrent-pass")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	application.Player.EnableMockForTests()

	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					_ = application.NoColor()
					_ = application.Shortcut("play_pause")
					_ = application.LyricsOffsetMs()
					_ = application.CoverCacheDir()
					_ = application.Messages()
					_ = application.IsCurrentTrackScrobbled()
					_, _ = application.ListenBrainzDiagnostics()
					_ = application.SyncListenBrainz()
				}
			}
		}()
	}

	var unlockWG sync.WaitGroup
	unlockWG.Add(1)
	go func() {
		defer unlockWG.Done()
		_ = application.UnlockVault(context.Background(), []byte("concurrent-pass"))
	}()

	application.Close()
	unlockWG.Wait()
	close(stopReaders)
	wg.Wait()

	if err := application.UnlockVault(context.Background(), []byte("concurrent-pass")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled after Close, got %v", err)
	}
}
