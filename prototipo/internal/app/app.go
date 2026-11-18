package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"music/internal/config"
	"music/internal/player"
	"music/internal/storage"
	"music/internal/subsonic"
)

// App is the central coordinator for business logic and services.
type App struct {
	mu                sync.RWMutex
	Config            *config.Config
	Storage           *storage.Storage
	Subsonic          *subsonic.Client
	Player            *player.Player
	IsServerConnected bool
	ServerStatusMsg   string
}

// NewApp initializes all underlying services.
func NewApp(configPath string) (*App, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	stg, err := storage.Open(cfg.Storage.DBPath, cfg.Storage.CoverCacheDir)
	if err != nil {
		return nil, fmt.Errorf("failed to open storage: %w", err)
	}

	subClient := subsonic.NewClient(cfg.Server)

	p := player.New(cfg.Player.MpvSocket, cfg.Player.Volume)
	if err := p.Start(); err != nil {
		// Player handles fallback internally, won't block app
	}

	app := &App{
		Config:   cfg,
		Storage:  stg,
		Subsonic: subClient,
		Player:   p,
	}

	// Verify server connection
	if subClient.IsConfigured() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := subClient.Ping(ctx); err == nil {
			app.IsServerConnected = true
			app.ServerStatusMsg = fmt.Sprintf("Conectado: %s", cfg.Server.URL)
		} else {
			app.IsServerConnected = false
			app.ServerStatusMsg = fmt.Sprintf("Servidor offline: %v", err)
		}
	} else {
		app.IsServerConnected = false
		app.ServerStatusMsg = "Modo demonstração (servidor não configurado)"
	}

	return app, nil
}

// Close gracefully closes player and storage.
func (a *App) Close() {
	if a.Player != nil {
		a.Player.Close()
	}
	if a.Storage != nil {
		_ = a.Storage.Close()
	}
}

// GetArtists loads artists from server (if connected) or cache/mock.
func (a *App) GetArtists(ctx context.Context) ([]subsonic.Artist, error) {
	if a.IsServerConnected {
		artists, err := a.Subsonic.GetArtists(ctx)
		if err == nil && len(artists) > 0 {
			_ = a.Storage.SaveArtists(artists)
			return artists, nil
		}
	}

	// Try local storage cache
	cached, err := a.Storage.GetArtists()
	if err == nil && len(cached) > 0 {
		return cached, nil
	}

	// Fallback to mock data
	_ = a.Storage.SaveArtists(subsonic.MockArtists)
	return subsonic.MockArtists, nil
}

// GetArtistAlbums loads albums for an artist from server or cache/mock.
func (a *App) GetArtistAlbums(ctx context.Context, artistID string) ([]subsonic.Album, error) {
	if a.IsServerConnected {
		_, albums, err := a.Subsonic.GetArtist(ctx, artistID)
		if err == nil && len(albums) > 0 {
			_ = a.Storage.SaveAlbums(artistID, albums)
			return albums, nil
		}
	}

	// Try local storage cache
	cached, err := a.Storage.GetAlbumsByArtist(artistID)
	if err == nil && len(cached) > 0 {
		return cached, nil
	}

	// Fallback to mock
	if mock, ok := subsonic.MockAlbums[artistID]; ok {
		_ = a.Storage.SaveAlbums(artistID, mock)
		return mock, nil
	}

	return nil, nil
}

// GetAlbumSongs loads songs for an album from server or cache/mock.
func (a *App) GetAlbumSongs(ctx context.Context, albumID string) ([]subsonic.Song, error) {
	if a.IsServerConnected {
		_, songs, err := a.Subsonic.GetAlbum(ctx, albumID)
		if err == nil && len(songs) > 0 {
			_ = a.Storage.SaveSongs(albumID, songs)
			return songs, nil
		}
	}

	// Try local storage cache
	cached, err := a.Storage.GetSongsByAlbum(albumID)
	if err == nil && len(cached) > 0 {
		return cached, nil
	}

	// Fallback to mock
	if mock, ok := subsonic.MockSongs[albumID]; ok {
		_ = a.Storage.SaveSongs(albumID, mock)
		return mock, nil
	}

	return nil, nil
}

// PlaySong plays the song immediately in the player.
func (a *App) PlaySong(song subsonic.Song) {
	var streamURL string
	if a.IsServerConnected {
		streamURL = a.Subsonic.StreamURL(song.ID)
	}
	a.Player.Play(song, streamURL)
}

// EnqueueSong adds the song to the playback queue.
func (a *App) EnqueueSong(song subsonic.Song) {
	var streamURL string
	if a.IsServerConnected {
		streamURL = a.Subsonic.StreamURL(song.ID)
	}
	a.Player.Enqueue(song, streamURL)
}

// GetCoverArtPath retrieves the local path for an album cover art image.
func (a *App) GetCoverArtPath(ctx context.Context, coverID string) (string, error) {
	if coverID == "" {
		return "", nil
	}

	// Check local storage cache
	if path, ok := a.Storage.GetCoverPath(coverID); ok {
		return path, nil
	}

	// If connected, fetch from server
	if a.IsServerConnected {
		data, err := a.Subsonic.GetCoverArt(ctx, coverID, 300)
		if err == nil && len(data) > 0 {
			path, err := a.Storage.SaveCoverFile(coverID, data)
			if err == nil {
				return path, nil
			}
		}
	}

	return "", nil
}
