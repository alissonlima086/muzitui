package app

import (
	"context"
	"errors"
	"fmt"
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
	config              *config.Config
	ConfigRepo          *config.Repository
	Secrets             *secrets.Vault
	Storage             *storage.Storage
	Scanner             *library.Scanner
	Player              *player.Player
	session             *playbackSessionTracker
	listenBrainz        *listenbrainz.Service
	MPRIS               *mpris.Service
	i18n                *i18n.Bundle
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
		config:              cfg,
		ConfigRepo:          configRepo,
		Secrets:             secretVault,
		Storage:             stg,
		Scanner:             sc,
		Player:              p,
		session:             newPlaybackSessionTracker(),
		listenBrainz:        lbService,
		MPRIS:               mprisSvc,
		i18n:                i18nBundle,
		StatusMsg:           initialStatus,
		savedConfig:         cloneConfig(cfg),
		vaultLocked:         vaultLocked,
		vaultMissing:        vaultMissing,
		vaultOriginMismatch: vaultOriginMismatch,
	}

	// The unified end event owns history/scrobble finalization for every reason.
	p.SetOnTrackEndCallback(func(track *library.Track, position float64, duration float64, reason string) {
		if track == nil {
			return
		}
		session, fallbackScrobble := app.session.Finish(track, position, duration, reason)
		if session != nil && app.Storage != nil {
			if err := app.Storage.RecordPlaybackSession(*session); err != nil {
				_ = app.Storage.RecordListenBrainzDiagnostic("error", "history_commit_failed", err.Error())
			}
		}
		if service := app.listenBrainzService(); service != nil {
			service.ClearPlayingNow()
			if fallbackScrobble != nil {
				if enqueued, err := service.EnqueueScrobble(fallbackScrobble); err == nil && enqueued {
					app.session.MarkScrobbled(fallbackScrobble.SessionID)
				}
			}
		}
	})

	// EOF remains useful for transport integrations; persistence is handled above.
	p.SetOnFinishCallback(func(track *library.Track, position float64, duration float64) {
		if app.MPRIS != nil {
			app.MPRIS.UpdateState(p.GetStatus())
		}
	})

	// Wire track start event to session tracker, ListenBrainz, MPRIS, and StatusMsg.
	p.SetOnTrackStartCallback(func(track *library.Track) {
		if track != nil {
			app.session.Start(track)
			if service := app.listenBrainzService(); service != nil {
				service.NotifyPlayingNow(track)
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

func (a *App) deriveOpContext(ctx context.Context) (context.Context, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := context.WithCancel(ctx)
	if a.ctx == nil {
		return opCtx, cancel
	}
	if a.ctx.Err() != nil {
		cancel()
		return opCtx, cancel
	}
	stopAfter := context.AfterFunc(a.ctx, cancel)
	return opCtx, func() {
		stopAfter()
		cancel()
	}
}

// NoColor reports whether ANSI color output is disabled in the active configuration.
func (a *App) NoColor() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config != nil && a.config.NoColor
}

// Shortcut returns the configured key binding for the given action, if any.
func (a *App) Shortcut(action string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.config == nil || a.config.Shortcuts == nil {
		return ""
	}
	return a.config.Shortcuts[action]
}

// LyricsOffsetMs returns the active lyrics synchronization offset in milliseconds.
func (a *App) LyricsOffsetMs() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.config == nil {
		return 0
	}
	return a.config.LyricsOffsetMs
}

// CoverCacheDir returns the configured album cover cache directory.
func (a *App) CoverCacheDir() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.config == nil {
		return ""
	}
	return a.config.CoverCacheDir
}

// Messages returns the active localized message catalog.
func (a *App) Messages() *i18n.Messages {
	a.mu.RLock()
	bundle := a.i18n
	a.mu.RUnlock()
	if bundle == nil {
		return i18n.T()
	}
	return bundle.Messages()
}

// IsCurrentTrackScrobbled reports whether the currently playing track has been scrobbled.
func (a *App) IsCurrentTrackScrobbled() bool {
	return a.session != nil && a.session.IsScrobbled()
}

// ListenBrainzDiagnostics returns the current ListenBrainz diagnostic snapshot.
func (a *App) ListenBrainzDiagnostics() (listenbrainz.Diagnostic, bool) {
	service := a.listenBrainzService()
	if service == nil {
		return listenbrainz.Diagnostic{}, false
	}
	return service.Diagnostics(), true
}

// SyncListenBrainz triggers an asynchronous ListenBrainz queue sync if available.
func (a *App) SyncListenBrainz() bool {
	service := a.listenBrainzService()
	if service == nil {
		return false
	}
	service.SyncAsync()
	return true
}

// RetryFailedScrobbles resets failed scrobbles for immediate retry if ListenBrainz is available.
func (a *App) RetryFailedScrobbles() (int64, bool, error) {
	service := a.listenBrainzService()
	if service == nil {
		return 0, false, nil
	}
	count, err := service.RetryFailed()
	return count, true, err
}

func (a *App) listenBrainzService() *listenbrainz.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.listenBrainz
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
	musicDirs := append([]string(nil), a.config.MusicDirs...)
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

// UpdatePlayerTick updates playback session tracking, ListenBrainz scrobble eligibility, and MPRIS state.
func (a *App) UpdatePlayerTick() {
	st := a.Player.GetStatus()
	isPlaying := st.State == player.StatePlaying
	if a.session != nil {
		if st.Duration > 0 {
			a.session.UpdateDuration(st.Duration)
		}
		if entry := a.session.OnPosition(st.Position, isPlaying); entry != nil {
			if service := a.listenBrainzService(); service != nil {
				if enqueued, err := service.EnqueueScrobble(entry); err == nil && enqueued {
					a.session.MarkScrobbled(entry.SessionID)
				}
			}
		}
	}
	if a.MPRIS != nil {
		a.MPRIS.UpdateState(st)
	}
}
