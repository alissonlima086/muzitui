package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigLoadDefaults(t *testing.T) {
	tmpDir := t.TempDir()
	envFile := filepath.Join(tmpDir, ".env")
	envContent := `MUSIC_DIRS=/tmp/test_music
SCAN_ON_STARTUP=false
DATABASE_PATH=` + filepath.Join(tmpDir, "test.db") + `
DEFAULT_VOLUME=70
LISTENBRAINZ_ENABLED=true
LISTENBRAINZ_TOKEN=test-token-123
`
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("failed to write env file: %v", err)
	}

	cfg, err := Load(envFile)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if len(cfg.MusicDirs) != 1 || cfg.MusicDirs[0] != "/tmp/test_music" {
		t.Errorf("unexpected music dirs: %+v", cfg.MusicDirs)
	}
	if cfg.ScanOnStartup != false {
		t.Errorf("expected ScanOnStartup false, got true")
	}
	if cfg.DefaultVolume != 70 {
		t.Errorf("expected DefaultVolume 70, got %d", cfg.DefaultVolume)
	}
	if !cfg.ListenBrainzEnabled {
		t.Errorf("expected ListenBrainzEnabled true")
	}
	if cfg.ListenBrainzToken != "test-token-123" {
		t.Errorf("expected ListenBrainzToken test-token-123")
	}
}
