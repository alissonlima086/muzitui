package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

const CurrentVersion = 1

// FileConfig is the versioned, non-secret configuration persisted on disk.
// Secrets are deliberately represented only by status/backend metadata.
type FileConfig struct {
	Version      int               `toml:"version"`
	Library      LibrarySettings   `toml:"library"`
	Player       PlayerSettings    `toml:"player"`
	Interface    InterfaceSettings `toml:"interface"`
	ListenBrainz ListenSettings    `toml:"listenbrainz"`
}

type LibrarySettings struct {
	MusicDirs     []string `toml:"music_dirs"`
	ScanOnStartup bool     `toml:"scan_on_startup"`
	DatabasePath  string   `toml:"database_path"`
}

type PlayerSettings struct {
	MpvPath       string `toml:"mpv_path"`
	DefaultVolume int    `toml:"default_volume"`
	MprisEnabled  bool   `toml:"mpris_enabled"`
}

type InterfaceSettings struct {
	Language       string            `toml:"language"`
	LyricsOffsetMs int               `toml:"lyrics_offset_ms"`
	NoColor        bool              `toml:"no_color"`
	Shortcuts      map[string]string `toml:"shortcuts"`
}

type ListenSettings struct {
	Enabled         bool   `toml:"enabled"`
	APIURL          string `toml:"api_url"`
	TokenConfigured bool   `toml:"token_configured"`
	KeyringCache    *bool  `toml:"keyring_cache,omitempty"`
}

type Repository struct {
	path string
}

func NewRepository(path string) *Repository {
	if path == "" {
		path = DefaultConfigPath()
	}
	return &Repository{path: path}
}

func DefaultConfigPath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "music", "config.toml")
}

// ResolveDefaultDataDir returns the XDG data directory for music, enforcing
// absolute paths per the XDG Base Directory Specification.
func ResolveDefaultDataDir() (string, error) {
	if base := os.Getenv("XDG_DATA_HOME"); base != "" && filepath.IsAbs(base) {
		return filepath.Join(base, "music"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" || !filepath.IsAbs(home) {
		return "", fmt.Errorf("resolve home directory for data dir: %w", err)
	}
	return filepath.Join(home, ".local", "share", "music"), nil
}

func DefaultDataDir() string {
	dir, err := ResolveDefaultDataDir()
	if err != nil {
		return ""
	}
	return dir
}

func (r *Repository) Path() string { return r.path }

func (r *Repository) Exists() bool {
	_, err := os.Stat(r.path)
	return err == nil
}

func (r *Repository) Load() (*FileConfig, error) {
	var cfg FileConfig
	if _, err := toml.DecodeFile(r.path, &cfg); err != nil {
		return nil, fmt.Errorf("read config %s: %w", r.path, err)
	}
	if cfg.Version != CurrentVersion {
		return nil, fmt.Errorf("unsupported config version %d", cfg.Version)
	}
	return &cfg, nil
}

func (r *Repository) Save(cfg *FileConfig) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	cfg.Version = CurrentVersion
	dir := filepath.Dir(r.path)
	dirInfo, statErr := os.Stat(dir)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create config directory: %w", err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return fmt.Errorf("protect config directory: %w", err)
		}
	} else if statErr != nil {
		return fmt.Errorf("inspect config directory: %w", statErr)
	} else if !dirInfo.IsDir() {
		return fmt.Errorf("config directory path is not a directory")
	}

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		return fmt.Errorf("protect temporary config: %w", err)
	}
	if err := toml.NewEncoder(tmp).Encode(cfg); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close config: %w", err)
	}
	if err := os.Rename(tmpPath, r.path); err != nil {
		return fmt.Errorf("commit config: %w", err)
	}
	committed = true
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}

func FileFromRuntime(cfg *Config) *FileConfig {
	return &FileConfig{
		Version: CurrentVersion,
		Library: LibrarySettings{
			MusicDirs: append([]string(nil), cfg.MusicDirs...), ScanOnStartup: cfg.ScanOnStartup, DatabasePath: cfg.DatabasePath,
		},
		Player:    PlayerSettings{MpvPath: cfg.MpvPath, DefaultVolume: cfg.DefaultVolume, MprisEnabled: cfg.MprisEnabled},
		Interface: InterfaceSettings{Language: cfg.Language, LyricsOffsetMs: cfg.LyricsOffsetMs, NoColor: cfg.NoColor, Shortcuts: cloneStrings(cfg.Shortcuts)},
		ListenBrainz: ListenSettings{
			Enabled: cfg.ListenBrainzEnabled, APIURL: cfg.ListenBrainzAPIURL,
			TokenConfigured: cfg.ListenBrainzTokenConfigured,
			KeyringCache:    boolPtr(cfg.ListenBrainzKeyringCache),
		},
	}
}

func ApplyFile(cfg *Config, file *FileConfig) {
	if len(file.Library.MusicDirs) > 0 {
		cfg.MusicDirs = append([]string(nil), file.Library.MusicDirs...)
	}
	cfg.ScanOnStartup = file.Library.ScanOnStartup
	if file.Library.DatabasePath != "" {
		cfg.DatabasePath = file.Library.DatabasePath
	}
	if file.Player.MpvPath != "" {
		cfg.MpvPath = file.Player.MpvPath
	}
	cfg.DefaultVolume = file.Player.DefaultVolume
	cfg.MprisEnabled = file.Player.MprisEnabled
	if file.Interface.Language != "" {
		cfg.Language = file.Interface.Language
	}
	cfg.LyricsOffsetMs = file.Interface.LyricsOffsetMs
	cfg.NoColor = cfg.NoColor || file.Interface.NoColor
	for action, key := range file.Interface.Shortcuts {
		if key != "" {
			cfg.Shortcuts[action] = key
		}
	}
	cfg.ListenBrainzEnabled = file.ListenBrainz.Enabled
	if file.ListenBrainz.APIURL != "" {
		cfg.ListenBrainzAPIURL = file.ListenBrainz.APIURL
	}
	cfg.ListenBrainzTokenConfigured = file.ListenBrainz.TokenConfigured
	if file.ListenBrainz.KeyringCache != nil {
		cfg.ListenBrainzKeyringCache = *file.ListenBrainz.KeyringCache
	}
}

func boolPtr(v bool) *bool { return &v }

func cloneStrings(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}
