package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config is the runtime representation of the persisted application settings.
type Config struct {
	ConfigPath                  string
	VaultPath                   string
	MusicDirs                   []string
	ScanOnStartup               bool
	DatabasePath                string
	CoverCacheDir               string
	MpvPath                     string
	DefaultVolume               int
	ListenBrainzEnabled         bool
	ListenBrainzAPIURL          string
	ListenBrainzTokenConfigured bool
	ListenBrainzKeyringCache    bool
	LyricsOffsetMs              int
	Language                    string
	MprisEnabled                bool
	NoColor                     bool
	Shortcuts                   map[string]string
}

// Load reads the selected TOML file or the default XDG configuration.
func Load(configPath string) (*Config, error) {
	repo := NewRepository(configPath)
	fileCfg, err := repo.Load()
	if err != nil && (configPath != "" || !errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}

	home, _ := os.UserHomeDir()
	cacheDir, _ := os.UserCacheDir()
	if cacheDir == "" {
		cacheDir = filepath.Join(home, ".cache")
	}

	dataDir, err := ResolveDefaultDataDir()
	if err != nil {
		return nil, fmt.Errorf("failed to resolve data directory: %w", err)
	}
	vaultPath := filepath.Join(dataDir, "secrets.v2")
	if configPath != "" {
		absConfig, absErr := filepath.Abs(repo.Path())
		if absErr != nil {
			return nil, fmt.Errorf("failed to resolve absolute config path: %w", absErr)
		}
		vaultPath = filepath.Join(filepath.Dir(absConfig), "secrets.v2")
	}

	cfg := &Config{
		ConfigPath:               repo.Path(),
		VaultPath:                vaultPath,
		MusicDirs:                []string{filepath.Join(home, "Music")},
		ScanOnStartup:            true,
		DatabasePath:             filepath.Join(dataDir, "music.db"),
		CoverCacheDir:            filepath.Join(cacheDir, "music", "covers"),
		MpvPath:                  "mpv",
		DefaultVolume:            80,
		ListenBrainzEnabled:      false,
		ListenBrainzAPIURL:       "https://api.listenbrainz.org",
		ListenBrainzKeyringCache: true,
		LyricsOffsetMs:           300,
		Language:                 detectSystemLanguage(),
		MprisEnabled:             true,
		NoColor:                  os.Getenv("NO_COLOR") != "",
		Shortcuts: map[string]string{
			"play_pause": "p", "favorite": "f", "add_queue": "a", "next": "n", "previous": "N",
		},
	}
	if fileCfg != nil {
		ApplyFile(cfg, fileCfg)
	}

	// Expand home directory in paths if needed
	cfg.DatabasePath = expandPath(cfg.DatabasePath, home)
	for i, dir := range cfg.MusicDirs {
		cfg.MusicDirs[i] = expandPath(dir, home)
	}

	// Ensure directories exist with restricted permissions (0700)
	if err := os.MkdirAll(filepath.Dir(cfg.DatabasePath), 0700); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}
	if err := os.MkdirAll(cfg.CoverCacheDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create cover cache directory: %w", err)
	}

	return cfg, nil
}

func detectSystemLanguage() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		locale := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if locale == "" {
			continue
		}
		if strings.HasPrefix(locale, "pt") {
			return "pt"
		}
		return "en"
	}
	return "en"
}

func expandPath(path, home string) string {
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}
