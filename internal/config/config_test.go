package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadUsesXDGConfigAndPrefersExplicitPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	musicDir := filepath.Join(t.TempDir(), "Music")
	config := &FileConfig{
		Library:      LibrarySettings{MusicDirs: []string{musicDir}},
		Player:       PlayerSettings{DefaultVolume: 55},
		ListenBrainz: ListenSettings{Enabled: true},
	}
	if err := NewRepository("").Save(config); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != DefaultConfigPath() || cfg.DefaultVolume != 55 ||
		len(cfg.MusicDirs) != 1 || cfg.MusicDirs[0] != musicDir || !cfg.ListenBrainzEnabled {
		t.Fatalf("unexpected default configuration: %+v", cfg)
	}

	customPath := filepath.Join(t.TempDir(), "custom.toml")
	config.Player.DefaultVolume = 90
	if err := NewRepository(customPath).Save(config); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(customPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != customPath || cfg.DefaultVolume != 90 {
		t.Fatalf("unexpected explicit configuration: %+v", cfg)
	}

	if _, err := Load(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Fatal("expected an explicitly selected missing file to fail")
	}
}

func TestLoadIgnoresDotenvFiles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MUSIC_DEV", "1")

	workDir := t.TempDir()
	t.Chdir(workDir)
	legacyConfigDir := filepath.Dir(DefaultConfigPath())
	if err := os.MkdirAll(legacyConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	dotenvPath := filepath.Join(workDir, ".env")
	for _, path := range []string{dotenvPath, filepath.Join(legacyConfigDir, "config.env")} {
		if err := os.WriteFile(path, []byte("DEFAULT_VOLUME=1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultVolume != 80 || cfg.ConfigPath != DefaultConfigPath() {
		t.Fatalf("unexpected configuration from a legacy file: %+v", cfg)
	}
	if _, err := Load(dotenvPath); err == nil {
		t.Fatal("expected an explicit dotenv file to fail")
	}
}

func TestConfigRestrictedPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "db_dir")
	dbPath := filepath.Join(dbDir, "music.db")
	cacheDir := filepath.Join(tmpDir, "cache_dir")

	configPath := filepath.Join(tmpDir, "permissions.toml")
	settings := &FileConfig{Library: LibrarySettings{DatabasePath: dbPath}}
	if err := NewRepository(configPath).Save(settings); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", cacheDir)

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	info, err := os.Stat(filepath.Dir(cfg.DatabasePath))
	if err != nil {
		t.Fatalf("failed to stat database dir: %v", err)
	}
	if info.Mode().Perm() != 0700 {
		t.Errorf("expected database dir permission 0700, got %o", info.Mode().Perm())
	}

	cacheInfo, err := os.Stat(cfg.CoverCacheDir)
	if err != nil {
		t.Fatalf("failed to stat cover cache dir: %v", err)
	}
	if cacheInfo.Mode().Perm() != 0700 {
		t.Errorf("expected cover cache dir permission 0700, got %o", cacheInfo.Mode().Perm())
	}
}

func TestProductionLoadDoesNotDependOnApplicationEnvironment(t *testing.T) {
	t.Setenv("MUSIC_DIRS", "/should/not/be/used")
	t.Setenv("LISTENBRAINZ_TOKEN", "must-not-enter-runtime-config")
	t.Setenv("DEFAULT_VOLUME", "1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultVolume != 80 || cfg.ListenBrainzTokenConfigured {
		t.Fatalf("production config unexpectedly consumed application env: %+v", cfg)
	}
	if len(cfg.MusicDirs) == 1 && cfg.MusicDirs[0] == "/should/not/be/used" {
		t.Fatal("MUSIC_DIRS environment variable was used in product mode")
	}
}

func TestConfigIgnoresRelativeXDGDataHomeAndResolvesAbsoluteVaultPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "relative/data/dir")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !filepath.IsAbs(cfg.VaultPath) {
		t.Fatalf("VaultPath must be absolute, got %q", cfg.VaultPath)
	}
	if !cfg.ListenBrainzKeyringCache {
		t.Fatal("expected ListenBrainzKeyringCache to default to true")
	}

	// Explicit relative --config path must still produce an absolute VaultPath.
	work := t.TempDir()
	t.Chdir(work)
	falseVal := false
	if err := NewRepository("local.toml").Save(&FileConfig{
		ListenBrainz: ListenSettings{KeyringCache: &falseVal},
	}); err != nil {
		t.Fatal(err)
	}
	relCfg, err := Load("local.toml")
	if err != nil {
		t.Fatalf("Load relative config: %v", err)
	}
	if !filepath.IsAbs(relCfg.VaultPath) {
		t.Fatalf("relative --config produced relative VaultPath %q", relCfg.VaultPath)
	}
	if relCfg.ListenBrainzKeyringCache {
		t.Fatal("expected explicit keyring_cache = false to persist")
	}
}
