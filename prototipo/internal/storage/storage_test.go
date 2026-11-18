package storage

import (
	"path/filepath"
	"testing"

	"music/internal/subsonic"
)

func TestStorageCRUD(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	coverDir := filepath.Join(tmpDir, "covers")

	s, err := Open(dbPath, coverDir)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	// Test Artists
	artists := []subsonic.Artist{
		{ID: "art-1", Name: "Daft Punk", AlbumCount: 2, CoverArt: "cov-1"},
		{ID: "art-2", Name: "Radiohead", AlbumCount: 3, CoverArt: "cov-2"},
	}
	if err := s.SaveArtists(artists); err != nil {
		t.Fatalf("failed to save artists: %v", err)
	}

	loadedArtists, err := s.GetArtists()
	if err != nil {
		t.Fatalf("failed to get artists: %v", err)
	}
	if len(loadedArtists) != 2 {
		t.Fatalf("expected 2 artists, got %d", len(loadedArtists))
	}

	// Test Albums
	albums := []subsonic.Album{
		{ID: "alb-1", Title: "Discovery", ArtistID: "art-1", Artist: "Daft Punk", Year: 2001, SongCount: 14},
		{ID: "alb-2", Title: "Homework", ArtistID: "art-1", Artist: "Daft Punk", Year: 1997, SongCount: 16},
	}
	if err := s.SaveAlbums("art-1", albums); err != nil {
		t.Fatalf("failed to save albums: %v", err)
	}

	loadedAlbums, err := s.GetAlbumsByArtist("art-1")
	if err != nil {
		t.Fatalf("failed to get albums: %v", err)
	}
	if len(loadedAlbums) != 2 {
		t.Fatalf("expected 2 albums, got %d", len(loadedAlbums))
	}

	// Test Songs
	songs := []subsonic.Song{
		{ID: "s-1", AlbumID: "alb-1", Title: "One More Time", Artist: "Daft Punk", Album: "Discovery", Track: 1, Duration: 320},
		{ID: "s-2", AlbumID: "alb-1", Title: "Aerodynamic", Artist: "Daft Punk", Album: "Discovery", Track: 2, Duration: 207},
	}
	if err := s.SaveSongs("alb-1", songs); err != nil {
		t.Fatalf("failed to save songs: %v", err)
	}

	loadedSongs, err := s.GetSongsByAlbum("alb-1")
	if err != nil {
		t.Fatalf("failed to get songs: %v", err)
	}
	if len(loadedSongs) != 2 {
		t.Fatalf("expected 2 songs, got %d", len(loadedSongs))
	}

	// Test Cover Cache
	coverData := []byte("fake-png-content")
	coverPath, err := s.SaveCoverFile("cov-1", coverData)
	if err != nil {
		t.Fatalf("failed to save cover file: %v", err)
	}

	retrievedPath, ok := s.GetCoverPath("cov-1")
	if !ok || retrievedPath != coverPath {
		t.Fatalf("expected cover path %s, got %s (ok=%v)", coverPath, retrievedPath, ok)
	}
}
