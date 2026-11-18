package app

import (
	"fmt"
	"sync"

	"music/internal/config"
	"music/internal/library"
	"music/internal/listenbrainz"
	"music/internal/player"
	"music/internal/storage"
)

// App is the root coordinator orchestrating storage, scanner, player, and scrobbling.
type App struct {
	mu           sync.RWMutex
	Config       *config.Config
	Storage      *storage.Storage
	Scanner      *library.Scanner
	Player       *player.Player
	ListenBrainz *listenbrainz.Service
	IsScanning   bool
	ScanProgress string
	StatusMsg    string
}

// NewApp initializes all core subsystems.
func NewApp(envPath string) (*App, error) {
	cfg, err := config.Load(envPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	stg, err := storage.Open(cfg.DatabasePath)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize storage: %w", err)
	}

	sc := library.NewScanner(stg, cfg.CoverCacheDir)
	p := player.New(cfg.MpvPath, cfg.MpvSocket, cfg.DefaultVolume)
	if err := p.Start(); err != nil {
		// Player handles fallback internally
	}

	lbClient := listenbrainz.NewClient(cfg.ListenBrainzAPIURL, cfg.ListenBrainzToken)
	lbService := listenbrainz.NewService(lbClient, stg, cfg.ListenBrainzEnabled)
	lbService.Start()

	app := &App{
		Config:       cfg,
		Storage:      stg,
		Scanner:      sc,
		Player:       p,
		ListenBrainz: lbService,
		StatusMsg:    "Pronto",
	}

	// Wire track finish event to record history
	p.SetOnFinishCallback(func(track *library.Track, position float64, duration float64) {
		if track != nil {
			_ = stg.RecordPlayback(track, position)
		}
	})

	// Background startup scan if configured
	if cfg.ScanOnStartup {
		go app.TriggerRescan()
	}

	return app, nil
}

// Close gracefully closes all services and processes.
func (a *App) Close() {
	if a.Player != nil {
		a.Player.Close()
	}
	if a.ListenBrainz != nil {
		a.ListenBrainz.Close()
	}
	if a.Storage != nil {
		_ = a.Storage.Close()
	}
}

// TriggerRescan scans configured music directories in the background.
func (a *App) TriggerRescan() {
	a.mu.Lock()
	if a.IsScanning {
		a.mu.Unlock()
		return
	}
	a.IsScanning = true
	a.ScanProgress = "Iniciando varredura..."
	a.StatusMsg = "Varrendo biblioteca..."
	a.mu.Unlock()

	res, err := a.Scanner.Scan(a.Config.MusicDirs, func(scanned int, currentPath string) {
		a.mu.Lock()
		a.ScanProgress = fmt.Sprintf("Indexando (%d arquivos)...", scanned)
		a.mu.Unlock()
	})

	a.mu.Lock()
	a.IsScanning = false
	if err != nil {
		a.StatusMsg = fmt.Sprintf("Erro na varredura: %v", err)
	} else if res != nil {
		a.StatusMsg = fmt.Sprintf("Varredura concluída: %d arquivos (+%d novos)", res.TotalFilesScanned, res.NewTracksAdded)
	}
	a.mu.Unlock()
}

// PlayTrack plays a track and notifies ListenBrainz.
func (a *App) PlayTrack(track library.Track) {
	a.Player.Play(track)
	a.ListenBrainz.OnTrackStarted(&track)
}

// PlayAlbum loads all album tracks into the queue and starts at startIndex.
func (a *App) PlayAlbum(albumID string, startIndex int) {
	tracks, err := a.Storage.GetTracksByAlbum(albumID)
	if err != nil || len(tracks) == 0 {
		return
	}
	a.Player.PlayQueue(tracks, startIndex)
	if startIndex >= 0 && startIndex < len(tracks) {
		a.ListenBrainz.OnTrackStarted(&tracks[startIndex])
	}
}

// EnqueueTrack adds a track to queue.
func (a *App) EnqueueTrack(track library.Track) {
	a.Player.Enqueue(track)
}

// UpdatePlayerTick updates ListenBrainz scrobble eligibility based on player position.
func (a *App) UpdatePlayerTick() {
	st := a.Player.GetStatus()
	if st.State == player.StatePlaying {
		a.ListenBrainz.OnPositionUpdate(st.Position)
	}
}
