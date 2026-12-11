package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"music/internal/config"
	"music/internal/i18n"
	"music/internal/listenbrainz"
	"music/internal/secrets"
)

func newSecretVault(cfg *config.Config) (*secrets.Vault, error) {
	vaultPath := ""
	useCache := true
	if cfg != nil {
		vaultPath = cfg.VaultPath
		useCache = cfg.ListenBrainzKeyringCache
	}
	if vaultPath == "" {
		var err error
		vaultPath, err = secrets.DefaultVaultPath()
		if err != nil {
			return nil, err
		}
	}
	var cache secrets.DEKCache
	if useCache {
		cache = secrets.NewDefaultDEKCache()
	}
	return secrets.NewVault(vaultPath, cache), nil
}

func loadBoundCredential(ctx context.Context, vault *secrets.Vault, targetAPIURL string) (secrets.ListenBrainzCredential, error) {
	if vault == nil {
		return secrets.ListenBrainzCredential{}, secrets.ErrNotFound
	}
	raw, err := vault.Get(ctx, secrets.ListenBrainzTokenName)
	if err != nil {
		return secrets.ListenBrainzCredential{}, err
	}
	defer clear(raw)
	cred, err := secrets.DecodeListenBrainzCredential(raw)
	if err != nil {
		return secrets.ListenBrainzCredential{}, err
	}
	if err := secrets.VerifyCredentialOrigin(cred, targetAPIURL); err != nil {
		return secrets.ListenBrainzCredential{}, err
	}
	return cred, nil
}

func cloneConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return nil
	}
	copy := *cfg
	copy.MusicDirs = append([]string(nil), cfg.MusicDirs...)
	copy.Shortcuts = make(map[string]string, len(cfg.Shortcuts))
	for action, key := range cfg.Shortcuts {
		copy.Shortcuts[action] = key
	}
	return &copy
}

// TakeCacheWarning reports and clears whether a non-fatal keyring cache cleanup
// warning occurred on the last vault operation.
func (a *App) TakeCacheWarning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.cacheWarningPending
	a.cacheWarningPending = false
	return w
}

// NeedsVaultUnlock reports whether ListenBrainz is enabled with a configured
// password-protected vault that still requires user unlock for this session.
func (a *App) NeedsVaultUnlock() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config != nil && a.config.ListenBrainzEnabled && a.config.ListenBrainzTokenConfigured && a.vaultLocked
}

// IsVaultLocked reports whether the configured secret vault is currently locked.
func (a *App) IsVaultLocked() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.vaultLocked
}

// VaultStatus returns a stable summary of the ListenBrainz vault state:
// "unconfigured", "unlocked", "locked", "origin_mismatch", or "missing".
func (a *App) VaultStatus() string {
	a.mu.RLock()
	configured := a.config != nil && a.config.ListenBrainzTokenConfigured
	locked := a.vaultLocked
	missing := a.vaultMissing
	originMismatch := a.vaultOriginMismatch
	vault := a.Secrets
	a.mu.RUnlock()
	if !configured {
		return "unconfigured"
	}
	if originMismatch {
		return "origin_mismatch"
	}
	if locked {
		return "locked"
	}
	if missing {
		return "missing"
	}
	if vault != nil && vault.IsUnlocked() {
		return "unlocked"
	}
	return "locked"
}

// SettingsSnapshot returns persisted values, including values pending restart.
func (a *App) SettingsSnapshot() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.savedConfig != nil {
		return cloneConfig(a.savedConfig)
	}
	return cloneConfig(a.config)
}

// ActiveConfigSnapshot returns values currently used by running components.
func (a *App) ActiveConfigSnapshot() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneConfig(a.config)
}

// HasPendingRestart reports whether persisted process-level settings differ
// from the values used by the running application.
func (a *App) HasPendingRestart() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.savedConfig == nil || a.config == nil {
		return false
	}
	return a.savedConfig.DatabasePath != a.config.DatabasePath ||
		a.savedConfig.MpvPath != a.config.MpvPath ||
		a.savedConfig.MprisEnabled != a.config.MprisEnabled
}

// UnlockVault decrypts the password-protected vault for this session using a
// mutable passphrase slice (wiped on return), verifies the token's authorized
// origin against the configured API URL, and starts ListenBrainz scrobbling.
func (a *App) UnlockVault(ctx context.Context, passphrase []byte) error {
	defer clear(passphrase)

	a.lifecycleMu.Lock()
	if a.closed {
		a.lifecycleMu.Unlock()
		return context.Canceled
	}
	a.wg.Add(1)
	a.lifecycleMu.Unlock()
	defer a.wg.Done()

	opCtx, cleanup := a.deriveOpContext(ctx)
	defer cleanup()

	a.mu.RLock()
	vault := a.Secrets
	cfg := cloneConfig(a.config)
	a.mu.RUnlock()
	if vault == nil {
		return settingsError(SettingsErrGeneric, "", nil)
	}
	if err := vault.UnlockWithPassphrase(opCtx, passphrase); err != nil {
		if errors.Is(err, secrets.ErrInvalidPassphrase) {
			return settingsError(SettingsErrVaultInvalidPass, "", err)
		}
		return err
	}
	cred, err := loadBoundCredential(opCtx, vault, cfg.ListenBrainzAPIURL)
	if err != nil {
		if errors.Is(err, secrets.ErrOriginMismatch) || errors.Is(err, secrets.ErrOriginUnbound) {
			a.lifecycleMu.Lock()
			if a.closed {
				a.lifecycleMu.Unlock()
				return context.Canceled
			}
			a.mu.Lock()
			oldService := a.listenBrainz
			a.listenBrainz = listenbrainz.NewService(listenbrainz.NewClient("", ""), a.Storage, false)
			a.vaultLocked = false
			a.vaultOriginMismatch = true
			a.mu.Unlock()
			a.lifecycleMu.Unlock()
			if oldService != nil {
				oldService.Close()
			}
			return settingsError(SettingsErrLBOriginMismatch, "", err)
		}
		return err
	}

	newService := listenbrainz.NewService(
		listenbrainz.NewOriginBoundClient(cfg.ListenBrainzAPIURL, cred.Token, cred.Origin),
		a.Storage,
		cfg.ListenBrainzEnabled,
	)
	if a.Player != nil {
		if currentTrack := a.Player.GetStatus().CurrentTrack; currentTrack != nil {
			newService.NotifyPlayingNow(currentTrack)
		}
	}

	a.lifecycleMu.Lock()
	if a.closed {
		a.lifecycleMu.Unlock()
		newService.Close()
		return context.Canceled
	}
	a.mu.Lock()
	oldService := a.listenBrainz
	a.listenBrainz = newService
	a.vaultLocked = false
	a.vaultMissing = false
	a.vaultOriginMismatch = false
	a.mu.Unlock()
	newService.Start()
	a.lifecycleMu.Unlock()
	if oldService != nil {
		oldService.Close()
	}
	return nil
}

type vaultUpdateOutcome struct {
	token                    string
	authorizedOrigin         string
	vaultLocked              bool
	vaultMissing             bool
	vaultOriginMismatch      bool
	vaultModified            bool
	cacheTemporarilyDetached bool
	snapshot                 *secrets.VaultSnapshot
}

func validateSettings(next *config.Config) (string, error) {
	if next == nil {
		return "", settingsError(SettingsErrEmpty, "", nil)
	}
	if len(next.MusicDirs) == 0 {
		return "", settingsError(SettingsErrRequiredDir, "", nil)
	}
	home, _ := os.UserHomeDir()
	for i, musicDir := range next.MusicDirs {
		musicDir = strings.TrimSpace(musicDir)
		if strings.HasPrefix(musicDir, "~/") {
			musicDir = filepath.Join(home, strings.TrimPrefix(musicDir, "~/"))
		}
		info, statErr := os.Stat(musicDir)
		if statErr != nil || !info.IsDir() {
			return "", settingsError(SettingsErrInvalidDir, musicDir, statErr)
		}
		next.MusicDirs[i] = filepath.Clean(musicDir)
	}
	if next.DefaultVolume < 0 || next.DefaultVolume > 100 {
		return "", settingsError(SettingsErrVolumeRange, "", nil)
	}
	targetOrigin, err := secrets.NormalizeListenBrainzOrigin(next.ListenBrainzAPIURL)
	if err != nil {
		if errors.Is(err, secrets.ErrHTTPSRequired) {
			return "", settingsError(SettingsErrLBHTTPS, "", err)
		}
		return "", settingsError(SettingsErrLBURL, "", err)
	}
	return targetOrigin, nil
}

func mapVaultWriteErr(writeErr error) error {
	if errors.Is(writeErr, secrets.ErrWeakPassphrase) {
		return settingsError(SettingsErrPassphraseWeak, "", writeErr)
	}
	if errors.Is(writeErr, secrets.ErrInsecureDirectory) || errors.Is(writeErr, secrets.ErrRelativePath) {
		return settingsError(SettingsErrInsecureVaultDir, "", writeErr)
	}
	return settingsError(SettingsErrEncrypt, "", writeErr)
}

func applyVaultSettings(
	ctx context.Context,
	sourceVault *secrets.Vault,
	prevCache secrets.DEKCache,
	current, next *config.Config,
	targetOrigin string,
	changedToken *string,
	passBytes []byte,
	passProvided, disableCache bool,
	prevVaultLocked, prevVaultMissing, prevVaultOriginMismatch bool,
) (vaultUpdateOutcome, error) {
	out := vaultUpdateOutcome{
		vaultLocked:         prevVaultLocked,
		vaultMissing:        prevVaultMissing,
		vaultOriginMismatch: prevVaultOriginMismatch,
	}

	var snap *secrets.VaultSnapshot
	clearSnapOnErr := true
	defer func() {
		if clearSnapOnErr && snap != nil {
			snap.Clear()
		}
	}()

	captureSnapshot := func() error {
		if snap != nil {
			return nil
		}
		var snapErr error
		snap, snapErr = sourceVault.Snapshot()
		return snapErr
	}

	restoreCache := func() {
		if out.cacheTemporarilyDetached {
			sourceVault.SetCache(prevCache)
			out.cacheTemporarilyDetached = false
		}
	}

	switch {
	case changedToken != nil:
		out.token = strings.TrimSpace(*changedToken)
		if out.token == "" {
			if next.ListenBrainzEnabled {
				return vaultUpdateOutcome{}, settingsError(SettingsErrLBToken, "", nil)
			}
			if err := captureSnapshot(); err != nil {
				return vaultUpdateOutcome{}, err
			}
			if err := sourceVault.Reset(ctx); err != nil {
				return vaultUpdateOutcome{}, fmt.Errorf("remover token protegido: %w", err)
			}
			out.vaultModified = true
			next.ListenBrainzTokenConfigured = false
			out.vaultLocked = false
			out.vaultMissing = false
			out.vaultOriginMismatch = false
		} else {
			credBytes, encErr := secrets.EncodeListenBrainzCredential(out.token, next.ListenBrainzAPIURL)
			if encErr != nil {
				return vaultUpdateOutcome{}, settingsError(SettingsErrLBURL, "", encErr)
			}
			defer clear(credBytes)
			out.authorizedOrigin = targetOrigin
			if passProvided {
				if err := captureSnapshot(); err != nil {
					return vaultUpdateOutcome{}, err
				}
				if disableCache {
					sourceVault.SetCache(nil)
					out.cacheTemporarilyDetached = true
				}
				if err := sourceVault.SetWithPassphrase(ctx, secrets.ListenBrainzTokenName, credBytes, passBytes); err != nil {
					restoreCache()
					return vaultUpdateOutcome{}, mapVaultWriteErr(err)
				}
				if out.cacheTemporarilyDetached {
					// Discard premature warning caused by temporary detach; real
					// cleanup against prevCache runs after ConfigRepo.Save succeeds.
					_ = sourceVault.TakeCacheWarning()
				}
				out.vaultModified = true
				next.ListenBrainzTokenConfigured = true
				out.vaultLocked = false
				out.vaultMissing = false
				out.vaultOriginMismatch = false
			} else {
				if !sourceVault.IsUnlocked() {
					return vaultUpdateOutcome{}, settingsError(SettingsErrPassphraseRequired, "", nil)
				}
				if err := captureSnapshot(); err != nil {
					return vaultUpdateOutcome{}, err
				}
				if err := sourceVault.SetUnlocked(ctx, secrets.ListenBrainzTokenName, credBytes); err != nil {
					if errors.Is(err, secrets.ErrLocked) || errors.Is(err, secrets.ErrNotFound) {
						return vaultUpdateOutcome{}, settingsError(SettingsErrPassphraseRequired, "", err)
					}
					return vaultUpdateOutcome{}, mapVaultWriteErr(err)
				}
				out.vaultModified = true
				next.ListenBrainzTokenConfigured = true
				out.vaultLocked = false
				out.vaultMissing = false
				out.vaultOriginMismatch = false
			}
		}

	case passProvided:
		if !current.ListenBrainzTokenConfigured {
			return vaultUpdateOutcome{}, settingsError(SettingsErrLBToken, "", nil)
		}
		if !sourceVault.IsUnlocked() {
			if unlockErr := sourceVault.TryUnlockFromCache(ctx); unlockErr != nil {
				return vaultUpdateOutcome{}, settingsError(SettingsErrVaultLocked, "", unlockErr)
			}
		}
		cred, credErr := loadBoundCredential(ctx, sourceVault, next.ListenBrainzAPIURL)
		if credErr != nil {
			if errors.Is(credErr, secrets.ErrOriginMismatch) || errors.Is(credErr, secrets.ErrOriginUnbound) {
				return vaultUpdateOutcome{}, settingsError(SettingsErrLBOriginMismatch, "", credErr)
			}
			return vaultUpdateOutcome{}, settingsError(SettingsErrEncrypt, "", credErr)
		}
		if err := captureSnapshot(); err != nil {
			return vaultUpdateOutcome{}, err
		}
		if disableCache {
			sourceVault.SetCache(nil)
			out.cacheTemporarilyDetached = true
		}
		if err := sourceVault.ChangePassphrase(ctx, passBytes); err != nil {
			restoreCache()
			if errors.Is(err, secrets.ErrLocked) {
				return vaultUpdateOutcome{}, settingsError(SettingsErrVaultLocked, "", err)
			}
			return vaultUpdateOutcome{}, mapVaultWriteErr(err)
		}
		if out.cacheTemporarilyDetached {
			_ = sourceVault.TakeCacheWarning()
		}
		out.vaultModified = true
		out.token = cred.Token
		out.authorizedOrigin = cred.Origin
		next.ListenBrainzTokenConfigured = true
		out.vaultLocked = false
		out.vaultMissing = false
		out.vaultOriginMismatch = false

	default:
		next.ListenBrainzTokenConfigured = current.ListenBrainzTokenConfigured
		if next.ListenBrainzTokenConfigured {
			cred, getErr := loadBoundCredential(ctx, sourceVault, next.ListenBrainzAPIURL)
			switch {
			case getErr == nil:
				out.token = cred.Token
				out.authorizedOrigin = cred.Origin
				out.vaultLocked = false
				out.vaultMissing = false
				out.vaultOriginMismatch = false
			case errors.Is(getErr, secrets.ErrLocked):
				prevOrigin, prevErr := secrets.NormalizeListenBrainzOrigin(current.ListenBrainzAPIURL)
				if next.ListenBrainzEnabled && prevErr == nil && targetOrigin != prevOrigin {
					return vaultUpdateOutcome{}, settingsError(SettingsErrLBOriginMismatch, "", secrets.ErrOriginMismatch)
				}
				out.vaultLocked = true
				out.vaultMissing = false
				out.vaultOriginMismatch = false
			case errors.Is(getErr, secrets.ErrOriginMismatch), errors.Is(getErr, secrets.ErrOriginUnbound):
				out.vaultLocked = false
				out.vaultMissing = false
				out.vaultOriginMismatch = true
				if next.ListenBrainzEnabled {
					return vaultUpdateOutcome{}, settingsError(SettingsErrLBOriginMismatch, "", getErr)
				}
			default:
				out.vaultLocked = false
				out.vaultMissing = true
				out.vaultOriginMismatch = false
				if next.ListenBrainzEnabled {
					return vaultUpdateOutcome{}, settingsError(SettingsErrLBToken, "", getErr)
				}
			}
		} else if next.ListenBrainzEnabled {
			return vaultUpdateOutcome{}, settingsError(SettingsErrLBToken, "", nil)
		}
	}

	clearSnapOnErr = false
	out.snapshot = snap
	return out, nil
}

func syncKeyringCache(
	ctx context.Context,
	sourceVault *secrets.Vault,
	prevCache secrets.DEKCache,
	oldVaultID string,
	oldDEKCached, disableCache, enableCache bool,
) bool {
	cacheCleanupPending := false
	if disableCache {
		if err := sourceVault.ClearCacheEntry(ctx, prevCache, oldVaultID, oldDEKCached); errors.Is(err, secrets.ErrCacheCleanupPending) {
			cacheCleanupPending = true
		}
		sourceVault.SetCache(nil)
	} else if enableCache {
		sourceVault.SetCache(secrets.NewDefaultDEKCache())
		sourceVault.SyncCacheForUnlocked(ctx)
	}
	if sourceVault.TakeCacheWarning() != nil {
		cacheCleanupPending = true
	}
	return cacheCleanupPending
}

func (a *App) buildListenBrainzService(
	next *config.Config,
	token, authorizedOrigin string,
	vaultLocked, vaultOriginMismatch bool,
) (*listenbrainz.Service, bool) {
	if next.ListenBrainzEnabled && vaultLocked {
		return listenbrainz.NewLockedService(a.Storage), false
	}
	if vaultOriginMismatch {
		return listenbrainz.NewService(listenbrainz.NewClient("", ""), a.Storage, false), false
	}
	svc := listenbrainz.NewService(
		listenbrainz.NewOriginBoundClient(next.ListenBrainzAPIURL, token, authorizedOrigin),
		a.Storage,
		next.ListenBrainzEnabled,
	)
	// Settings may enable or replace ListenBrainz while audio is already playing.
	// Notify playing_now without resetting the active local playback session.
	if a.Player != nil {
		if currentTrack := a.Player.GetStatus().CurrentTrack; currentTrack != nil {
			svc.NotifyPlayingNow(currentTrack)
		}
	}
	return svc, true
}

// SaveSettings validates and atomically persists non-secret settings and updates
// the password-protected secret vault when changedToken or newPassphrase is set.
// Unrelated settings can always be saved even if the vault is locked or missing.
func (a *App) SaveSettings(next *config.Config, changedToken *string, newPassphrase *string) error {
	a.lifecycleMu.Lock()
	if a.closed {
		a.lifecycleMu.Unlock()
		return context.Canceled
	}
	a.wg.Add(1)
	a.lifecycleMu.Unlock()
	defer a.wg.Done()

	targetOrigin, err := validateSettings(next)
	if err != nil {
		return err
	}

	a.mu.RLock()
	current := cloneConfig(a.config)
	sourceVault := a.Secrets
	prevVaultLocked := a.vaultLocked
	prevVaultMissing := a.vaultMissing
	prevVaultOriginMismatch := a.vaultOriginMismatch
	a.mu.RUnlock()

	prevCache := sourceVault.Cache()
	oldVaultID, oldDEKCached := sourceVault.PeekVaultMeta()
	disableCache := current.ListenBrainzKeyringCache && !next.ListenBrainzKeyringCache
	enableCache := !current.ListenBrainzKeyringCache && next.ListenBrainzKeyringCache

	var passBytes []byte
	passProvided := newPassphrase != nil && *newPassphrase != ""
	if passProvided {
		passBytes = []byte(*newPassphrase)
		defer clear(passBytes)
		if err := secrets.ValidatePassphrase(passBytes); err != nil {
			return settingsError(SettingsErrPassphraseWeak, "", err)
		}
	}

	vaultOutcome, err := applyVaultSettings(
		a.ctx,
		sourceVault,
		prevCache,
		current,
		next,
		targetOrigin,
		changedToken,
		passBytes,
		passProvided,
		disableCache,
		prevVaultLocked,
		prevVaultMissing,
		prevVaultOriginMismatch,
	)
	if err != nil {
		return err
	}
	defer func() {
		if vaultOutcome.snapshot != nil {
			vaultOutcome.snapshot.Clear()
		}
	}()

	next.ConfigPath = a.ConfigRepo.Path()
	next.VaultPath = current.VaultPath
	if err := a.ConfigRepo.Save(config.FileFromRuntime(next)); err != nil {
		if vaultOutcome.cacheTemporarilyDetached {
			sourceVault.SetCache(prevCache)
		}
		if vaultOutcome.vaultModified {
			if rollbackErr := sourceVault.RestoreSnapshot(a.ctx, vaultOutcome.snapshot); rollbackErr != nil {
				return fmt.Errorf("salvar configuração: %v; restaurar cofre: %w", err, rollbackErr)
			}
		}
		return err
	}

	cacheCleanupPending := syncKeyringCache(
		a.ctx,
		sourceVault,
		prevCache,
		oldVaultID,
		oldDEKCached,
		disableCache,
		enableCache,
	)
	newService, shouldStart := a.buildListenBrainzService(
		next,
		vaultOutcome.token,
		vaultOutcome.authorizedOrigin,
		vaultOutcome.vaultLocked,
		vaultOutcome.vaultOriginMismatch,
	)
	resolved := i18n.SetLocale(next.Language)
	newI18n := i18n.New(resolved)

	active := cloneConfig(next)
	active.DatabasePath = current.DatabasePath
	active.MpvPath = current.MpvPath
	active.MprisEnabled = current.MprisEnabled
	a.lifecycleMu.Lock()
	if a.closed {
		a.lifecycleMu.Unlock()
		if newService != nil {
			newService.Close()
		}
		return context.Canceled
	}
	a.mu.Lock()
	oldService := a.listenBrainz
	a.listenBrainz = newService
	a.config = active
	a.savedConfig = cloneConfig(next)
	a.i18n = newI18n
	a.vaultLocked = vaultOutcome.vaultLocked
	a.vaultMissing = vaultOutcome.vaultMissing
	a.vaultOriginMismatch = vaultOutcome.vaultOriginMismatch
	if cacheCleanupPending {
		a.cacheWarningPending = true
	}
	a.mu.Unlock()
	if shouldStart && newService != nil {
		newService.Start()
	}
	a.lifecycleMu.Unlock()
	if oldService != nil {
		oldService.Close()
	}
	return nil
}

// TestListenBrainzConnection validates the current or edited token without
// persisting settings. When reusing a saved token, the target apiURL must match
// the origin cryptographically bound to that token in the vault.
func (a *App) TestListenBrainzConnection(ctx context.Context, apiURL string, changedToken *string) (string, error) {
	opCtx, cleanup := a.deriveOpContext(ctx)
	defer cleanup()

	targetOrigin, err := secrets.NormalizeListenBrainzOrigin(apiURL)
	if err != nil {
		if errors.Is(err, secrets.ErrHTTPSRequired) {
			return "", settingsError(SettingsErrLBHTTPS, "", err)
		}
		return "", settingsError(SettingsErrLBURL, "", err)
	}
	token := ""
	authorizedOrigin := targetOrigin
	if changedToken != nil {
		token = strings.TrimSpace(*changedToken)
	} else {
		a.mu.RLock()
		configured := a.config != nil && a.config.ListenBrainzTokenConfigured
		vault := a.Secrets
		a.mu.RUnlock()
		if configured {
			cred, credErr := loadBoundCredential(opCtx, vault, apiURL)
			if credErr != nil {
				if errors.Is(credErr, secrets.ErrLocked) {
					return "", settingsError(SettingsErrVaultLocked, "", credErr)
				}
				if errors.Is(credErr, secrets.ErrOriginMismatch) || errors.Is(credErr, secrets.ErrOriginUnbound) {
					return "", settingsError(SettingsErrLBOriginMismatch, "", credErr)
				}
				if errors.Is(credErr, secrets.ErrNotFound) {
					return "", settingsError(SettingsErrLBToken, "", credErr)
				}
				return "", credErr
			}
			token = cred.Token
			authorizedOrigin = cred.Origin
		}
	}
	if token == "" {
		return "", settingsError(SettingsErrLBToken, "", nil)
	}
	client := listenbrainz.NewOriginBoundClient(strings.TrimSpace(apiURL), token, authorizedOrigin)
	username, valid, err := client.ValidateToken(opCtx)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", settingsError(SettingsErrLBInvalid, "", nil)
	}
	return username, nil
}
