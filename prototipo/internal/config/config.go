package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Config represents the application configuration.
type Config struct {
	Server  ServerConfig  `toml:"server"`
	Player  PlayerConfig  `toml:"player"`
	Storage StorageConfig `toml:"storage"`
}

// ServerConfig holds the Subsonic connection parameters.
type ServerConfig struct {
	URL      string `toml:"url"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	Token    string `toml:"token"`
	Salt     string `toml:"salt"`
}

// PlayerConfig holds mpv and playback settings.
type PlayerConfig struct {
	MpvSocket string `toml:"mpv_socket"`
	Volume    int    `toml:"volume"`
}

// StorageConfig holds local cache and database paths.
type StorageConfig struct {
	DBPath       string `toml:"db_path"`
	CoverCacheDir string `toml:"cover_cache_dir"`
}

// DefaultConfig returns a configuration with sensible defaults.
func DefaultConfig() *Config {
	home, _ := os.UserHomeDir()
	configDir, _ := os.UserConfigDir()
	cacheDir, _ := os.UserCacheDir()

	if configDir == "" {
		configDir = filepath.Join(home, ".config")
	}
	if cacheDir == "" {
		cacheDir = filepath.Join(home, ".cache")
	}

	dataDir := filepath.Join(home, ".local", "share", "music")

	return &Config{
		Server: ServerConfig{
			URL:      "",
			Username: "",
			Password: "",
			Token:    "",
			Salt:     "",
		},
		Player: PlayerConfig{
			MpvSocket: filepath.Join(os.TempDir(), fmt.Sprintf("music-mpv-%d.sock", os.Getuid())),
			Volume:    80,
		},
		Storage: StorageConfig{
			DBPath:       filepath.Join(dataDir, "music.db"),
			CoverCacheDir: filepath.Join(cacheDir, "music", "covers"),
		},
	}
}

// DefaultConfigPath returns standard config file location.
func DefaultConfigPath() string {
	// First check local directory
	if _, err := os.Stat("config.toml"); err == nil {
		return "config.toml"
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		configDir = filepath.Join(home, ".config")
	}
	return filepath.Join(configDir, "music", "config.toml")
}

// Load loads configuration from the given path or default location.
// If the file does not exist, it creates default dirs and returns DefaultConfig.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	if path == "" {
		path = DefaultConfigPath()
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default config if file doesn't exist
			return cfg, nil
		}
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}

	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config toml %s: %w", path, err)
	}

	return cfg, nil
}

// Save writes the configuration to the specified path.
func (c *Config) Save(path string) error {
	if path == "" {
		path = DefaultConfigPath()
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory %s: %w", dir, err)
	}

	data, err := toml.Marshal(c)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("failed to write config file %s: %w", path, err)
	}

	return nil
}
