package app

import (
	"context"
	"path/filepath"
	"testing"

	"music/internal/config"
)

func TestAppInitAndFallbackMock(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.toml")

	cfg := config.DefaultConfig()
	cfg.Storage.DBPath = filepath.Join(tmpDir, "test.db")
	cfg.Storage.CoverCacheDir = filepath.Join(tmpDir, "covers")
	cfg.Player.MpvSocket = filepath.Join(tmpDir, "mpv.sock")
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("failed to save config: %v", err)
	}

	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatalf("failed to init app: %v", err)
	}
	defer app.Close()

	if app.IsServerConnected {
		t.Errorf("expected server not connected without config")
	}

	artists, err := app.GetArtists(context.Background())
	if err != nil {
		t.Fatalf("failed to get artists: %v", err)
	}
	if len(artists) == 0 {
		t.Fatalf("expected mock artists, got 0")
	}

	albums, err := app.GetArtistAlbums(context.Background(), artists[0].ID)
	if err != nil {
		t.Fatalf("failed to get albums: %v", err)
	}
	if len(albums) == 0 {
		t.Fatalf("expected mock albums, got 0")
	}

	songs, err := app.GetAlbumSongs(context.Background(), albums[0].ID)
	if err != nil {
		t.Fatalf("failed to get songs: %v", err)
	}
	if len(songs) == 0 {
		t.Fatalf("expected mock songs, got 0")
	}

	app.PlaySong(songs[0])
	st := app.Player.GetStatus()
	if st.CurrentItem == nil || st.CurrentItem.Song.ID != songs[0].ID {
		t.Errorf("expected song playing, got %+v", st.CurrentItem)
	}
}
