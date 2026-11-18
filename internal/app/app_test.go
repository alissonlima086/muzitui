package app

import (
	"os"
	"path/filepath"
	"testing"

	"music/internal/library"
)

func TestAppInitAndScanning(t *testing.T) {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	dbPath := filepath.Join(tmpDir, "test.db")
	musicDir := filepath.Join(tmpDir, "Music")
	_ = os.MkdirAll(musicDir, 0755)

	envContent := `MUSIC_DIRS=` + musicDir + `
SCAN_ON_STARTUP=false
DATABASE_PATH=` + dbPath + `
DEFAULT_VOLUME=75
LISTENBRAINZ_ENABLED=false
`
	_ = os.WriteFile(envPath, []byte(envContent), 0600)

	application, err := NewApp(envPath)
	if err != nil {
		t.Fatalf("failed to create app: %v", err)
	}
	defer application.Close()

	if application.Config.DefaultVolume != 75 {
		t.Errorf("expected volume 75, got %d", application.Config.DefaultVolume)
	}

	track := library.Track{ID: "t1", Title: "Test Track", Duration: 120}
	application.PlayTrack(track)

	st := application.Player.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t1" {
		t.Errorf("expected playing track t1, got %+v", st)
	}
}
