package library_test

import (
	"os"
	"path/filepath"
	"testing"

	"music/internal/library"
	"music/internal/storage"
)

func TestScanBatchPreservesIdentityWhenFileMoves(t *testing.T) {
	root := t.TempDir()
	musicDir := filepath.Join(root, "Music", "Artist", "Album")
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(musicDir, "01 Song.mp3")
	if err := os.WriteFile(original, []byte("same fake audio bytes used to identify a move"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(filepath.Join(root, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	scanner := library.NewScanner(store, filepath.Join(root, "covers"))

	first, err := scanner.Scan([]string{filepath.Join(root, "Music")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.BatchesCommitted != 1 || first.NewTracksAdded != 1 {
		t.Fatalf("first scan = %+v", first)
	}
	track, err := store.GetTrackByPath(original)
	if err != nil {
		t.Fatal(err)
	}
	if track.Fingerprint == "" {
		t.Fatal("fingerprint was not persisted")
	}
	if _, err := store.ToggleFavorite(track.ID); err != nil {
		t.Fatal(err)
	}

	moved := filepath.Join(musicDir, "02 Renamed Song.mp3")
	if err := os.Rename(original, moved); err != nil {
		t.Fatal(err)
	}
	second, err := scanner.Scan([]string{filepath.Join(root, "Music")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.TracksMoved != 1 || second.NewTracksAdded != 0 {
		t.Fatalf("move scan = %+v", second)
	}
	movedTrack, err := store.GetTrackByPath(moved)
	if err != nil {
		t.Fatal(err)
	}
	if movedTrack.ID != track.ID {
		t.Fatalf("track id changed across move: %s -> %s", track.ID, movedTrack.ID)
	}
	if favorites, err := store.GetFavoriteIDs(); err != nil || !favorites[track.ID] {
		t.Fatalf("favorite was not preserved: %v, %v", favorites, err)
	}
}

func TestScanReportIncludesRootFailure(t *testing.T) {
	root := t.TempDir()
	store, err := storage.Open(filepath.Join(root, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	result, err := library.NewScanner(store, "").Scan([]string{filepath.Join(root, "missing")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ErrorsCount != 1 || len(result.Issues) != 1 || result.Issues[0].Stage != "root" {
		t.Fatalf("unexpected report: %+v", result)
	}
}
