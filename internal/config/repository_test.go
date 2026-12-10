package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryRoundTripWithoutSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "music", "config.toml")
	repo := NewRepository(path)
	want := &FileConfig{
		Version:      CurrentVersion,
		Library:      LibrarySettings{MusicDirs: []string{"/music/a", "/music/b"}, ScanOnStartup: true, DatabasePath: "/data/music.db"},
		Player:       PlayerSettings{MpvPath: "mpv", DefaultVolume: 75, MprisEnabled: true},
		Interface:    InterfaceSettings{Language: "pt", LyricsOffsetMs: 250, NoColor: true, Shortcuts: map[string]string{"favorite": "F"}},
		ListenBrainz: ListenSettings{Enabled: true, APIURL: "https://api.listenbrainz.org", TokenConfigured: true},
	}
	if err := repo.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config permission = %o, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(data), "token-value") {
		t.Fatal("config unexpectedly contains secret material")
	}
	got, err := repo.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Player.DefaultVolume != 75 || len(got.Library.MusicDirs) != 2 || !got.ListenBrainz.TokenConfigured {
		t.Fatalf("unexpected round trip: %+v", got)
	}
	if !got.Interface.NoColor || got.Interface.Shortcuts["favorite"] != "F" {
		t.Fatalf("interface accessibility settings did not round trip: %+v", got.Interface)
	}
}

func TestRepositoryRejectsUnknownVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("version = 999\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRepository(path).Load(); err == nil {
		t.Fatal("expected unsupported version error")
	}
}

func TestRepositoryPreservesPreexistingDirectoryPermissions(t *testing.T) {
	sharedDir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(sharedDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sharedDir, 0755); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(sharedDir, "config.toml")
	if err := NewRepository(path).Save(&FileConfig{}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	dirInfo, err := os.Stat(sharedDir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0755 {
		t.Fatalf("preexisting directory permissions mutated to %o; want 0755", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0600 {
		t.Fatalf("config file permissions = %o; want 0600", fileInfo.Mode().Perm())
	}
}
