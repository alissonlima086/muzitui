package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"music/internal/config"
	"music/internal/i18n"
	"music/internal/library"
	"music/internal/listenbrainz"
	"music/internal/mpris"
	"music/internal/player"
	"music/internal/secrets"
	"music/internal/storage"
)

// App is the root coordinator orchestrating storage, scanner, player, and scrobbling.
type App struct {
	mu                  sync.RWMutex
	lifecycleMu         sync.Mutex
	wg                  sync.WaitGroup
	ctx                 context.Context
	cancel              context.CancelFunc
	closed              bool
	Config              *config.Config
	ConfigRepo          *config.Repository
	Secrets             *secrets.Vault
	Storage             *storage.Storage
	Scanner             *library.Scanner
	Player              *player.Player
	ListenBrainz        *listenbrainz.Service
	MPRIS               *mpris.Service
	I18n                *i18n.Bundle
	IsScanning          bool
	ScanProgress        string
	LastScanResult      *library.ScanResult
	scanGeneration      uint64
	StatusMsg           string
	savedConfig         *config.Config
	vaultLocked         bool
	vaultMissing        bool
	vaultOriginMismatch bool
	cacheWarningPending bool
}

// NewApp initializes all core subsystems.
func NewApp(configPath string) (*App, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load(configPath)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	i18nBundle := i18n.New(cfg.Language)
	if cfg.Language != "" {
		i18n.SetLocale(cfg.Language)
	}

	stg, err := storage.Open(cfg.DatabasePath)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to initialize storage: %w", err)
	}

	sc := library.NewScanner(stg, cfg.CoverCacheDir)
	p := player.New(cfg.MpvPath, cfg.DefaultVolume)
	playerStartErr := p.Start()

	configRepo := config.NewRepository(cfg.ConfigPath)
	secretVault, err := newSecretVault(cfg)
	if err != nil {
		cancel()
		p.Close()
		_ = stg.Close()
		return nil, fmt.Errorf("failed to initialize secret vault: %w", err)
	}
	token := ""
	authorizedOrigin := ""
	secretStatus := ""
	vaultLocked := false
	vaultMissing := false
	vaultOriginMismatch := false
	if cfg.ListenBrainzTokenConfigured {
		cred, secretErr := loadBoundCredential(ctx, secretVault, cfg.ListenBrainzAPIURL)
		switch {
		case secretErr == nil:
			token = cred.Token
			authorizedOrigin = cred.Origin
		case errors.Is(secretErr, secrets.ErrLocked):
			vaultLocked = true
			if cfg.ListenBrainzEnabled {
				secretStatus = i18nBundle.Messages().LBVaultLocked
			}
		case errors.Is(secretErr, secrets.ErrOriginMismatch), errors.Is(secretErr, secrets.ErrOriginUnbound):
			vaultOriginMismatch = true
			if cfg.ListenBrainzEnabled {
				secretStatus = i18nBundle.Messages().LBVaultOriginMismatch
			}
		default:
			vaultMissing = true
			if cfg.ListenBrainzEnabled {
				secretStatus = i18nBundle.Messages().LBSecretUnavailable
			}
		}
	}
	var lbService *listenbrainz.Service
	if cfg.ListenBrainzEnabled && vaultLocked {
		lbService = listenbrainz.NewLockedService(stg)
	} else if vaultOriginMismatch {
		// Never send a stored token to an origin that was not explicitly authorized.
		lbService = listenbrainz.NewService(listenbrainz.NewClient("", ""), stg, false)
	} else {
		lbClient := listenbrainz.NewOriginBoundClient(cfg.ListenBrainzAPIURL, token, authorizedOrigin)
		lbService = listenbrainz.NewService(lbClient, stg, cfg.ListenBrainzEnabled)
		lbService.Start()
	}

	var mprisSvc *mpris.Service
	if cfg.MprisEnabled {
		mprisSvc = mpris.NewService(p)
	}

	initialStatus := i18nBundle.Messages().StatusReady
	if playerStartErr != nil {
		initialStatus = fmt.Sprintf(i18nBundle.Messages().PlayerUnavailable, playerStartErr)
	} else if secretStatus != "" {
		initialStatus = secretStatus
	}
	app := &App{
		ctx:                 ctx,
		cancel:              cancel,
		Config:              cfg,
		ConfigRepo:          configRepo,
		Secrets:             secretVault,
		Storage:             stg,
		Scanner:             sc,
		Player:              p,
		ListenBrainz:        lbService,
		MPRIS:               mprisSvc,
		I18n:                i18nBundle,
		StatusMsg:           initialStatus,
		savedConfig:         cloneConfig(cfg),
		vaultLocked:         vaultLocked,
		vaultMissing:        vaultMissing,
		vaultOriginMismatch: vaultOriginMismatch,
	}

	// The unified end event owns history/scrobble finalization for every reason.
	p.SetOnTrackEndCallback(func(track *library.Track, position float64, duration float64, reason string) {
		if service := app.listenBrainzService(); service != nil && track != nil {
			service.OnTrackEnded(track, position, duration, reason)
		}
	})

	// EOF remains useful for transport integrations; persistence is handled above.
	p.SetOnFinishCallback(func(track *library.Track, position float64, duration float64) {
		if app.MPRIS != nil {
			app.MPRIS.UpdateState(p.GetStatus())
		}
	})

	// Wire track start event to ListenBrainz, MPRIS, and StatusMsg
	p.SetOnTrackStartCallback(func(track *library.Track) {
		if track != nil {
			if service := app.listenBrainzService(); service != nil {
				service.OnTrackStarted(track)
			}
			if app.MPRIS != nil {
				app.MPRIS.UpdateTrack(track)
				app.MPRIS.UpdateState(p.GetStatus())
			}
			app.mu.Lock()
			app.StatusMsg = fmt.Sprintf(i18n.T().NowPlaying, track.Title)
			app.mu.Unlock()
		}
	})
	p.SetOnErrorCallback(func(playerErr error) {
		if playerErr == nil {
			return
		}
		app.mu.Lock()
		app.StatusMsg = fmt.Sprintf(i18n.T().PlayerError, playerErr)
		app.mu.Unlock()
		if app.MPRIS != nil {
			app.MPRIS.UpdateState(p.GetStatus())
		}
	})

	// Background startup scan if configured
	if cfg.ScanOnStartup {
		app.StartRescan()
	}

	return app, nil
}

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
	return a.Config != nil && a.Config.ListenBrainzEnabled && a.Config.ListenBrainzTokenConfigured && a.vaultLocked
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
	configured := a.Config != nil && a.Config.ListenBrainzTokenConfigured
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

// UnlockVault decrypts the password-protected vault for this session using a
// mutable passphrase slice (wiped on return), verifies the token's authorized
// origin against the configured API URL, and starts ListenBrainz scrobbling.
func (a *App) UnlockVault(ctx context.Context, passphrase []byte) error {
	defer clear(passphrase)

	a.mu.RLock()
	vault := a.Secrets
	cfg := cloneConfig(a.Config)
	a.mu.RUnlock()
	if vault == nil {
		return settingsError(SettingsErrGeneric, "", nil)
	}
	if err := vault.UnlockWithPassphrase(ctx, passphrase); err != nil {
		if errors.Is(err, secrets.ErrInvalidPassphrase) {
			return settingsError(SettingsErrVaultInvalidPass, "", err)
		}
		return err
	}
	cred, err := loadBoundCredential(ctx, vault, cfg.ListenBrainzAPIURL)
	if err != nil {
		if errors.Is(err, secrets.ErrOriginMismatch) || errors.Is(err, secrets.ErrOriginUnbound) {
			a.mu.Lock()
			oldService := a.ListenBrainz
			a.ListenBrainz = listenbrainz.NewService(listenbrainz.NewClient("", ""), a.Storage, false)
			a.vaultLocked = false
			a.vaultOriginMismatch = true
			a.mu.Unlock()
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
			newService.OnTrackStarted(currentTrack)
		}
	}
	newService.Start()

	a.mu.Lock()
	oldService := a.ListenBrainz
	a.ListenBrainz = newService
	a.vaultLocked = false
	a.vaultMissing = false
	a.vaultOriginMismatch = false
	a.mu.Unlock()
	if oldService != nil {
		oldService.Close()
	}
	return nil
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

// SettingsSnapshot returns persisted values, including values pending restart.
func (a *App) SettingsSnapshot() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.savedConfig != nil {
		return cloneConfig(a.savedConfig)
	}
	return cloneConfig(a.Config)
}

// ActiveConfigSnapshot returns values currently used by running components.
func (a *App) ActiveConfigSnapshot() *config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneConfig(a.Config)
}

// HasPendingRestart reports whether persisted process-level settings differ
// from the values used by the running application.
func (a *App) HasPendingRestart() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.savedConfig == nil || a.Config == nil {
		return false
	}
	return a.savedConfig.DatabasePath != a.Config.DatabasePath ||
		a.savedConfig.MpvPath != a.Config.MpvPath ||
		a.savedConfig.MprisEnabled != a.Config.MprisEnabled
}

func (a *App) listenBrainzService() *listenbrainz.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ListenBrainz
}

// SaveSettings validates and atomically persists non-secret settings and updates
// the password-protected secret vault when changedToken or newPassphrase is set.
// Unrelated settings can always be saved even if the vault is locked or missing.
func (a *App) SaveSettings(next *config.Config, changedToken *string, newPassphrase *string) error {
	if next == nil {
		return settingsError(SettingsErrEmpty, "", nil)
	}
	if len(next.MusicDirs) == 0 {
		return settingsError(SettingsErrRequiredDir, "", nil)
	}
	home, _ := os.UserHomeDir()
	for i, musicDir := range next.MusicDirs {
		musicDir = strings.TrimSpace(musicDir)
		if strings.HasPrefix(musicDir, "~/") {
			musicDir = filepath.Join(home, strings.TrimPrefix(musicDir, "~/"))
		}
		info, statErr := os.Stat(musicDir)
		if statErr != nil || !info.IsDir() {
			return settingsError(SettingsErrInvalidDir, musicDir, statErr)
		}
		next.MusicDirs[i] = filepath.Clean(musicDir)
	}
	if next.DefaultVolume < 0 || next.DefaultVolume > 100 {
		return settingsError(SettingsErrVolumeRange, "", nil)
	}
	parsedURL, err := url.Parse(strings.TrimSpace(next.ListenBrainzAPIURL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" || parsedURL.User != nil {
		return settingsError(SettingsErrLBURL, "", err)
	}
	host := parsedURL.Hostname()
	if parsedURL.Scheme != "https" && !(parsedURL.Scheme == "http" && (host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())) {
		return settingsError(SettingsErrLBHTTPS, "", nil)
	}
	targetOrigin, err := secrets.NormalizeListenBrainzOrigin(next.ListenBrainzAPIURL)
	if err != nil {
		return settingsError(SettingsErrLBURL, "", err)
	}

	a.mu.RLock()
	current := cloneConfig(a.Config)
	sourceVault := a.Secrets
	prevVaultLocked := a.vaultLocked
	prevVaultMissing := a.vaultMissing
	prevVaultOriginMismatch := a.vaultOriginMismatch
	a.mu.RUnlock()

	prevCache := sourceVault.Cache()
	oldVaultID, oldDEKCached := sourceVault.PeekVaultMeta()
	disableCache := current.ListenBrainzKeyringCache && !next.ListenBrainzKeyringCache
	enableCache := !current.ListenBrainzKeyringCache && next.ListenBrainzKeyringCache
	cacheCleanupPending := false
	cacheTemporarilyDetached := false

	restoreCache := func() {
		if cacheTemporarilyDetached {
			sourceVault.SetCache(prevCache)
			cacheTemporarilyDetached = false
		}
	}

	var passBytes []byte
	passProvided := newPassphrase != nil && *newPassphrase != ""
	if passProvided {
		passBytes = []byte(*newPassphrase)
		defer clear(passBytes)
		if err := secrets.ValidatePassphrase(passBytes); err != nil {
			return settingsError(SettingsErrPassphraseWeak, "", err)
		}
	}

	token := ""
	authorizedOrigin := ""
	nextVaultLocked := prevVaultLocked
	nextVaultMissing := prevVaultMissing
	nextVaultOriginMismatch := prevVaultOriginMismatch
	vaultModified := false

	var snap *secrets.VaultSnapshot
	captureSnapshot := func() error {
		if snap != nil {
			return nil
		}
		var snapErr error
		snap, snapErr = sourceVault.Snapshot()
		return snapErr
	}
	defer func() {
		if snap != nil {
			snap.Clear()
		}
	}()

	mapVaultWriteErr := func(writeErr error) error {
		if errors.Is(writeErr, secrets.ErrWeakPassphrase) {
			return settingsError(SettingsErrPassphraseWeak, "", writeErr)
		}
		if errors.Is(writeErr, secrets.ErrInsecureDirectory) || errors.Is(writeErr, secrets.ErrRelativePath) {
			return settingsError(SettingsErrInsecureVaultDir, "", writeErr)
		}
		return settingsError(SettingsErrEncrypt, "", writeErr)
	}

	switch {
	case changedToken != nil:
		token = strings.TrimSpace(*changedToken)
		if token == "" {
			if next.ListenBrainzEnabled {
				return settingsError(SettingsErrLBToken, "", nil)
			}
			if err := captureSnapshot(); err != nil {
				return err
			}
			if err := sourceVault.Reset(a.ctx); err != nil {
				return fmt.Errorf("remover token protegido: %w", err)
			}
			vaultModified = true
			next.ListenBrainzTokenConfigured = false
			nextVaultLocked = false
			nextVaultMissing = false
			nextVaultOriginMismatch = false
		} else {
			credBytes, encErr := secrets.EncodeListenBrainzCredential(token, next.ListenBrainzAPIURL)
			if encErr != nil {
				return settingsError(SettingsErrLBURL, "", encErr)
			}
			defer clear(credBytes)
			authorizedOrigin = targetOrigin
			if passProvided {
				if err := captureSnapshot(); err != nil {
					return err
				}
				if disableCache {
					sourceVault.SetCache(nil)
					cacheTemporarilyDetached = true
				}
				if err := sourceVault.SetWithPassphrase(a.ctx, secrets.ListenBrainzTokenName, credBytes, passBytes); err != nil {
					restoreCache()
					return mapVaultWriteErr(err)
				}
				if cacheTemporarilyDetached {
					// Discard premature warning caused by temporary detach; real
					// cleanup against prevCache runs after ConfigRepo.Save succeeds.
					_ = sourceVault.TakeCacheWarning()
				}
				vaultModified = true
				next.ListenBrainzTokenConfigured = true
				nextVaultLocked = false
				nextVaultMissing = false
				nextVaultOriginMismatch = false
			} else {
				if !sourceVault.IsUnlocked() {
					return settingsError(SettingsErrPassphraseRequired, "", nil)
				}
				if err := captureSnapshot(); err != nil {
					return err
				}
				if err := sourceVault.SetUnlocked(a.ctx, secrets.ListenBrainzTokenName, credBytes); err != nil {
					if errors.Is(err, secrets.ErrLocked) || errors.Is(err, secrets.ErrNotFound) {
						return settingsError(SettingsErrPassphraseRequired, "", err)
					}
					return mapVaultWriteErr(err)
				}
				vaultModified = true
				next.ListenBrainzTokenConfigured = true
				nextVaultLocked = false
				nextVaultMissing = false
				nextVaultOriginMismatch = false
			}
		}

	case passProvided:
		if !current.ListenBrainzTokenConfigured {
			return settingsError(SettingsErrLBToken, "", nil)
		}
		if !sourceVault.IsUnlocked() {
			if unlockErr := sourceVault.TryUnlockFromCache(a.ctx); unlockErr != nil {
				return settingsError(SettingsErrVaultLocked, "", unlockErr)
			}
		}
		cred, credErr := loadBoundCredential(a.ctx, sourceVault, next.ListenBrainzAPIURL)
		if credErr != nil {
			if errors.Is(credErr, secrets.ErrOriginMismatch) || errors.Is(credErr, secrets.ErrOriginUnbound) {
				return settingsError(SettingsErrLBOriginMismatch, "", credErr)
			}
			return settingsError(SettingsErrEncrypt, "", credErr)
		}
		if err := captureSnapshot(); err != nil {
			return err
		}
		if disableCache {
			sourceVault.SetCache(nil)
			cacheTemporarilyDetached = true
		}
		if err := sourceVault.ChangePassphrase(a.ctx, passBytes); err != nil {
			restoreCache()
			if errors.Is(err, secrets.ErrLocked) {
				return settingsError(SettingsErrVaultLocked, "", err)
			}
			return mapVaultWriteErr(err)
		}
		if cacheTemporarilyDetached {
			_ = sourceVault.TakeCacheWarning()
		}
		vaultModified = true
		token = cred.Token
		authorizedOrigin = cred.Origin
		next.ListenBrainzTokenConfigured = true
		nextVaultLocked = false
		nextVaultMissing = false
		nextVaultOriginMismatch = false

	default:
		next.ListenBrainzTokenConfigured = current.ListenBrainzTokenConfigured
		if next.ListenBrainzTokenConfigured {
			cred, getErr := loadBoundCredential(a.ctx, sourceVault, next.ListenBrainzAPIURL)
			switch {
			case getErr == nil:
				token = cred.Token
				authorizedOrigin = cred.Origin
				nextVaultLocked = false
				nextVaultMissing = false
				nextVaultOriginMismatch = false
			case errors.Is(getErr, secrets.ErrLocked):
				prevOrigin, prevErr := secrets.NormalizeListenBrainzOrigin(current.ListenBrainzAPIURL)
				if next.ListenBrainzEnabled && prevErr == nil && targetOrigin != prevOrigin {
					return settingsError(SettingsErrLBOriginMismatch, "", secrets.ErrOriginMismatch)
				}
				nextVaultLocked = true
				nextVaultMissing = false
				nextVaultOriginMismatch = false
			case errors.Is(getErr, secrets.ErrOriginMismatch), errors.Is(getErr, secrets.ErrOriginUnbound):
				nextVaultLocked = false
				nextVaultMissing = false
				nextVaultOriginMismatch = true
				if next.ListenBrainzEnabled {
					return settingsError(SettingsErrLBOriginMismatch, "", getErr)
				}
			default:
				nextVaultLocked = false
				nextVaultMissing = true
				nextVaultOriginMismatch = false
				if next.ListenBrainzEnabled {
					return settingsError(SettingsErrLBToken, "", getErr)
				}
			}
		} else if next.ListenBrainzEnabled {
			return settingsError(SettingsErrLBToken, "", nil)
		}
	}

	next.ConfigPath = a.ConfigRepo.Path()
	next.VaultPath = current.VaultPath
	if err := a.ConfigRepo.Save(config.FileFromRuntime(next)); err != nil {
		restoreCache()
		if vaultModified {
			if rollbackErr := sourceVault.RestoreSnapshot(a.ctx, snap); rollbackErr != nil {
				return fmt.Errorf("salvar configuração: %v; restaurar cofre: %w", err, rollbackErr)
			}
		}
		return err
	}
	if disableCache {
		if err := sourceVault.ClearCacheEntry(a.ctx, prevCache, oldVaultID, oldDEKCached); errors.Is(err, secrets.ErrCacheCleanupPending) {
			cacheCleanupPending = true
		}
		sourceVault.SetCache(nil)
	} else if enableCache {
		sourceVault.SetCache(secrets.NewDefaultDEKCache())
		sourceVault.SyncCacheForUnlocked(a.ctx)
	}
	if sourceVault.TakeCacheWarning() != nil {
		cacheCleanupPending = true
	}

	var newService *listenbrainz.Service
	if next.ListenBrainzEnabled && nextVaultLocked {
		newService = listenbrainz.NewLockedService(a.Storage)
	} else if nextVaultOriginMismatch {
		newService = listenbrainz.NewService(listenbrainz.NewClient("", ""), a.Storage, false)
	} else {
		newService = listenbrainz.NewService(
			listenbrainz.NewOriginBoundClient(next.ListenBrainzAPIURL, token, authorizedOrigin),
			a.Storage,
			next.ListenBrainzEnabled,
		)
		// Settings may enable or replace ListenBrainz while audio is already playing.
		// Seed the current session before validation so playing_now is sent once online.
		if a.Player != nil {
			if currentTrack := a.Player.GetStatus().CurrentTrack; currentTrack != nil {
				newService.OnTrackStarted(currentTrack)
			}
		}
		newService.Start()
	}
	active := cloneConfig(next)
	active.DatabasePath = current.DatabasePath
	active.MpvPath = current.MpvPath
	active.MprisEnabled = current.MprisEnabled
	a.mu.Lock()
	oldService := a.ListenBrainz
	a.ListenBrainz = newService
	a.Config = active
	a.savedConfig = cloneConfig(next)
	a.vaultLocked = nextVaultLocked
	a.vaultMissing = nextVaultMissing
	a.vaultOriginMismatch = nextVaultOriginMismatch
	if cacheCleanupPending {
		a.cacheWarningPending = true
	}
	a.mu.Unlock()
	if oldService != nil {
		oldService.Close()
	}
	resolved := i18n.SetLocale(next.Language)
	a.I18n = i18n.New(resolved)
	return nil
}

// TestListenBrainzConnection validates the current or edited token without
// persisting settings. When reusing a saved token, the target apiURL must match
// the origin cryptographically bound to that token in the vault.
func (a *App) TestListenBrainzConnection(ctx context.Context, apiURL string, changedToken *string) (string, error) {
	targetOrigin, err := secrets.NormalizeListenBrainzOrigin(apiURL)
	if err != nil {
		return "", settingsError(SettingsErrLBURL, "", err)
	}
	token := ""
	authorizedOrigin := targetOrigin
	if changedToken != nil {
		token = strings.TrimSpace(*changedToken)
	} else {
		a.mu.RLock()
		configured := a.Config.ListenBrainzTokenConfigured
		vault := a.Secrets
		a.mu.RUnlock()
		if configured {
			cred, credErr := loadBoundCredential(ctx, vault, apiURL)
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
	username, valid, err := client.ValidateToken(ctx)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", settingsError(SettingsErrLBInvalid, "", nil)
	}
	return username, nil
}

// GetStatusMsg returns the current status message safely.
func (a *App) GetStatusMsg() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.StatusMsg
}

// SetStatusMsg sets the status message safely.
func (a *App) SetStatusMsg(msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.StatusMsg = msg
}

// GetScanState returns whether a scan is active and the current scan progress text.
func (a *App) GetScanState() (bool, string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.IsScanning, a.ScanProgress
}

// GetScanGeneration changes after each completed scan so the TUI can reload
// whichever category is currently visible.
func (a *App) GetScanGeneration() uint64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.scanGeneration
}

func (a *App) GetLastScanResult() *library.ScanResult {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.LastScanResult == nil {
		return nil
	}
	copy := *a.LastScanResult
	copy.Issues = append([]library.ScanIssue(nil), a.LastScanResult.Issues...)
	return &copy
}

// Close gracefully closes all services and processes.
func (a *App) Close() {
	a.lifecycleMu.Lock()
	if a.closed {
		a.lifecycleMu.Unlock()
		return
	}
	a.closed = true
	a.cancel()
	a.lifecycleMu.Unlock()

	if a.Player != nil {
		a.Player.Close()
	}
	if service := a.listenBrainzService(); service != nil {
		service.Close()
	}
	if a.MPRIS != nil {
		a.MPRIS.Close()
	}
	a.wg.Wait()
	if a.Secrets != nil {
		a.Secrets.Lock()
	}
	if a.Storage != nil {
		_ = a.Storage.Close()
	}
}

func (a *App) launch(fn func()) bool {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	if a.closed {
		return false
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		fn()
	}()
	return true
}

// StartRescan starts a lifecycle-managed background scan.
func (a *App) StartRescan() bool {
	return a.launch(a.TriggerRescan)
}

// TriggerRescan scans configured music directories in the background.
func (a *App) TriggerRescan() {
	a.mu.Lock()
	if a.IsScanning {
		a.mu.Unlock()
		return
	}
	a.IsScanning = true
	a.ScanProgress = i18n.T().ManualScanStarted
	a.StatusMsg = i18n.T().StatusScanning
	a.mu.Unlock()

	a.mu.RLock()
	musicDirs := append([]string(nil), a.Config.MusicDirs...)
	a.mu.RUnlock()
	res, err := a.Scanner.ScanContext(a.ctx, musicDirs, func(scanned int, currentPath string) {
		a.mu.Lock()
		a.ScanProgress = fmt.Sprintf(i18n.T().StatusScanCount, scanned)
		a.mu.Unlock()
	})

	a.mu.Lock()
	a.IsScanning = false
	a.LastScanResult = res
	if err == context.Canceled {
		a.StatusMsg = i18n.T().ScanCanceled
	} else if err != nil {
		a.StatusMsg = fmt.Sprintf(i18n.T().ScanFailed, err)
	} else if res != nil {
		a.scanGeneration++
		a.StatusMsg = fmt.Sprintf(i18n.T().ScanComplete,
			res.TotalFilesScanned, res.NewTracksAdded, res.TracksUpdated, res.TracksMoved, res.TracksSkipped, res.ErrorsCount)
	}
	a.mu.Unlock()
}

// PlayTrack plays a single track and notifies ListenBrainz.
func (a *App) PlayTrack(track library.Track) {
	a.PlayQueue([]library.Track{track}, 0)
}

// PlayQueue sets the playback sequence, starts at startIndex, and notifies ListenBrainz and MPRIS.
func (a *App) PlayQueue(tracks []library.Track, startIndex int) {
	if len(tracks) == 0 {
		return
	}
	if !a.Player.Available() {
		status := a.Player.GetStatus()
		msg := i18n.T().PlayerUnavailableSimple
		if status.ErrorMsg != "" {
			msg += ": " + status.ErrorMsg
		}
		a.SetStatusMsg(msg)
		return
	}
	if startIndex >= 0 && startIndex < len(tracks) {
		t := &tracks[startIndex]
		if !t.IsAvailable && t.Path != "" {
			a.SetStatusMsg(fmt.Sprintf(i18n.T().TrackUnavailable, t.Title))
			return
		}
	}
	a.Player.PlayQueue(tracks, startIndex)
}

// PlayAlbum loads all album tracks into the queue and starts at startIndex.
func (a *App) PlayAlbum(albumID string, startIndex int) {
	tracks, err := a.Storage.GetTracksByAlbum(albumID)
	if err != nil || len(tracks) == 0 {
		return
	}
	a.PlayQueue(tracks, startIndex)
}

// EnqueueTrack adds a track to queue.
func (a *App) EnqueueTrack(track library.Track) {
	a.Player.Enqueue(track)
}

// UpdatePlayerTick updates ListenBrainz scrobble eligibility and MPRIS state based on player position.
func (a *App) UpdatePlayerTick() {
	st := a.Player.GetStatus()
	isPlaying := st.State == player.StatePlaying
	service := a.listenBrainzService()
	if service != nil && st.Duration > 0 {
		service.UpdateTrackDuration(st.Duration)
	}
	if service != nil {
		service.OnPositionUpdate(st.Position, isPlaying)
	}
	if a.MPRIS != nil {
		a.MPRIS.UpdateState(st)
	}
}
