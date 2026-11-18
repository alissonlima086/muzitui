package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigLoadAndSave(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.toml")

	cfg := DefaultConfig()
	cfg.Server.URL = "http://testserver.local:4533"
	cfg.Server.Username = "user"
	cfg.Server.Token = "token123"
	cfg.Server.Salt = "salt123"
	cfg.Player.Volume = 65

	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("failed to save config: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if loaded.Server.URL != cfg.Server.URL {
		t.Errorf("expected URL %s, got %s", cfg.Server.URL, loaded.Server.URL)
	}
	if loaded.Player.Volume != 65 {
		t.Errorf("expected volume 65, got %d", loaded.Player.Volume)
	}
}

func TestLoadNonExistentUsesDefault(t *testing.T) {
	loaded, err := Load(filepath.Join(os.TempDir(), "non-existent-music-config.toml"))
	if err != nil {
		t.Fatalf("expected no error for missing config, got %v", err)
	}
	if loaded.Player.Volume != 80 {
		t.Errorf("expected default volume 80, got %d", loaded.Player.Volume)
	}
}
