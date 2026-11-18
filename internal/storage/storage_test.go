package storage

import (
	"path/filepath"
	"testing"

	"music/internal/library"
)

func TestStorageMigrationsAndCRUD(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	// 1. Artist
	artist, err := s.UpsertArtist("Xandria")
	if err != nil {
		t.Fatalf("failed to upsert artist: %v", err)
	}
	if artist.Name != "Xandria" {
		t.Errorf("expected artist name Xandria, got %s", artist.Name)
	}

	// 2. Album
	album, err := s.UpsertAlbum("Kill the Sun", artist.ID, artist.Name, 2003, "/path/to/cover.jpg", false)
	if err != nil {
		t.Fatalf("failed to upsert album: %v", err)
	}
	if album.Title != "Kill the Sun" || album.Year != 2003 {
		t.Errorf("unexpected album: %+v", album)
	}

	// 3. Track
	track := &library.Track{
		Path:        "/mnt/hd/Music/Xandria/2003 - Kill the sun/01. Kill The Sun.flac",
		Title:       "Kill the Sun",
		ArtistID:    artist.ID,
		ArtistName:  artist.Name,
		AlbumID:     album.ID,
		AlbumTitle:  album.Title,
		TrackNumber: 1,
		DiscNumber:  1,
		Year:        2003,
		Duration:    203.2,
		Format:      "flac",
	}
	if err := s.UpsertTrack(track); err != nil {
		t.Fatalf("failed to upsert track: %v", err)
	}

	loadedTrack, err := s.GetTrackByPath(track.Path)
	if err != nil {
		t.Fatalf("failed to get track: %v", err)
	}
	if loadedTrack.Title != "Kill the Sun" {
		t.Errorf("expected track title Kill the Sun, got %s", loadedTrack.Title)
	}

	// Update counts
	if err := s.UpdateAlbumAndArtistCounts(); err != nil {
		t.Fatalf("failed to update counts: %v", err)
	}

	updatedArtist, _ := s.GetArtist(artist.ID)
	if updatedArtist.TrackCount != 1 || updatedArtist.AlbumCount != 1 {
		t.Errorf("expected 1 album and 1 track for artist, got albums=%d, tracks=%d", updatedArtist.AlbumCount, updatedArtist.TrackCount)
	}

	// 4. Favorites
	isFav, err := s.ToggleFavorite(loadedTrack.ID)
	if err != nil || !isFav {
		t.Errorf("expected favorite true, got %v, err=%v", isFav, err)
	}
	if !s.IsFavorite(loadedTrack.ID) {
		t.Errorf("expected IsFavorite true")
	}
	favs, err := s.GetFavorites()
	if err != nil || len(favs) != 1 {
		t.Errorf("expected 1 favorite, got %d", len(favs))
	}

	// 5. Playlist
	pl, err := s.CreatePlaylist("Metal Favorites", "Best tracks")
	if err != nil {
		t.Fatalf("failed to create playlist: %v", err)
	}
	if err := s.AddTrackToPlaylist(pl.ID, loadedTrack.ID); err != nil {
		t.Fatalf("failed to add track to playlist: %v", err)
	}
	plTracks, err := s.GetPlaylistTracks(pl.ID)
	if err != nil || len(plTracks) != 1 {
		t.Fatalf("expected 1 playlist track, got %d", len(plTracks))
	}

	// 6. Search
	results, err := s.Search("Xandria", 10)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("expected search results for Xandria, got 0")
	}

	// 7. Scrobble queue
	scrobble := &library.ScrobbleEntry{
		TrackID:    loadedTrack.ID,
		TrackTitle: loadedTrack.Title,
		ArtistName: loadedTrack.ArtistName,
		AlbumTitle: loadedTrack.AlbumTitle,
		Duration:   loadedTrack.Duration,
		ListenedAt: 1700000000,
		Status:     library.ScrobbleStatusPending,
	}
	if err := s.EnqueueScrobble(scrobble); err != nil {
		t.Fatalf("failed to enqueue scrobble: %v", err)
	}
	pending, err := s.GetPendingScrobbles(10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 pending scrobble, got %d", len(pending))
	}
}
