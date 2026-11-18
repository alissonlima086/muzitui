package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds the application configuration loaded from environment or .env.
type Config struct {
	MusicDirs            []string
	ScanOnStartup        bool
	DatabasePath         string
	CoverCacheDir        string
	MpvPath              string
	MpvSocket            string
	DefaultVolume        int
	ListenBrainzEnabled  bool
	ListenBrainzAPIURL   string
	ListenBrainzToken    string
}

// Load reads configuration from .env and environment variables.
func Load(envPath string) (*Config, error) {
	// Try loading .env if specified or present
	if envPath != "" {
		_ = godotenv.Load(envPath)
	} else {
		// Look for .env in current directory
		if _, err := os.Stat(".env"); err == nil {
			_ = godotenv.Load(".env")
		}
	}

	home, _ := os.UserHomeDir()
	cacheDir, _ := os.UserCacheDir()
	if cacheDir == "" {
		cacheDir = filepath.Join(home, ".cache")
	}

	cfg := &Config{
		MusicDirs:           parseMusicDirs(os.Getenv("MUSIC_DIRS")),
		ScanOnStartup:       getEnvBool("SCAN_ON_STARTUP", true),
		DatabasePath:        getEnvString("DATABASE_PATH", "./data/music.db"),
		CoverCacheDir:       filepath.Join(cacheDir, "music", "covers"),
		MpvPath:             getEnvString("MPV_PATH", "mpv"),
		MpvSocket:           filepath.Join(os.TempDir(), fmt.Sprintf("music-mpv-%d.sock", os.Getuid())),
		DefaultVolume:       getEnvInt("DEFAULT_VOLUME", 80),
		ListenBrainzEnabled: getEnvBool("LISTENBRAINZ_ENABLED", false),
		ListenBrainzAPIURL:  getEnvString("LISTENBRAINZ_API_URL", "https://api.listenbrainz.org"),
		ListenBrainzToken:    strings.TrimSpace(os.Getenv("LISTENBRAINZ_TOKEN")),
	}

	// Expand home directory in paths if needed
	cfg.DatabasePath = expandPath(cfg.DatabasePath, home)
	for i, dir := range cfg.MusicDirs {
		cfg.MusicDirs[i] = expandPath(dir, home)
	}

	// Ensure directories exist
	if err := os.MkdirAll(filepath.Dir(cfg.DatabasePath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}
	if err := os.MkdirAll(cfg.CoverCacheDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create cover cache directory: %w", err)
	}

	return cfg, nil
}

func parseMusicDirs(val string) []string {
	if strings.TrimSpace(val) == "" {
		return []string{"/mnt/hd/Music/"}
	}
	parts := strings.Split(val, ";")
	if len(parts) == 1 && !strings.Contains(val, ";") {
		// Fallback for single path or newline-separated
		parts = strings.FieldsFunc(val, func(r rune) bool {
			return r == '\n' || r == ';'
		})
	}

	var res []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			res = append(res, trimmed)
		}
	}
	if len(res) == 0 {
		return []string{"/mnt/hd/Music/"}
	}
	return res
}

func getEnvString(key, defaultVal string) string {
	val := os.Getenv(key)
	if strings.TrimSpace(val) == "" {
		return defaultVal
	}
	return strings.TrimSpace(val)
}

func getEnvInt(key string, defaultVal int) int {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		return defaultVal
	}
	return n
}

func getEnvBool(key string, defaultVal bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	b, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return defaultVal
	}
	return b
}

func expandPath(path, home string) string {
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}
