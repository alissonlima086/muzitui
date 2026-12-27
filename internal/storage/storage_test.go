package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"music/internal/library"
)

func TestMigratePrototypeSchemaRemovesRemoteMockMetadata(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE artists (
			id TEXT PRIMARY KEY, name TEXT NOT NULL, album_count INTEGER DEFAULT 0,
			cover_art TEXT, updated_at DATETIME NOT NULL
		);
		CREATE TABLE albums (
			id TEXT PRIMARY KEY, title TEXT NOT NULL, artist_id TEXT, artist_name TEXT,
			year INTEGER, cover_art TEXT, song_count INTEGER DEFAULT 0,
			duration INTEGER DEFAULT 0, updated_at DATETIME NOT NULL
		);
		CREATE TABLE songs (id TEXT PRIMARY KEY, album_id TEXT NOT NULL, title TEXT NOT NULL, updated_at DATETIME NOT NULL);
		CREATE TABLE covers (id TEXT PRIMARY KEY, local_path TEXT NOT NULL, updated_at DATETIME NOT NULL);
		INSERT INTO artists (id, name, album_count, updated_at)
		VALUES ('legacy-artist', 'Legacy Artist', 1, CURRENT_TIMESTAMP);
		INSERT INTO albums (id, title, artist_id, artist_name, year, cover_art, song_count, duration, updated_at)
		VALUES ('legacy-album', 'Legacy Album', 'legacy-artist', 'Legacy Artist', 2001, '/legacy/cover.jpg', 9, 3600, CURRENT_TIMESTAMP);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	storage, err := Open(dbPath)
	if err != nil {
		t.Fatalf("legacy migration failed: %v", err)
	}
	defer storage.Close()

	artists, err := storage.GetArtists()
	if err != nil || len(artists) != 0 {
		t.Fatalf("prototype artists should not appear in the local library: %+v, %v", artists, err)
	}
	albums, err := storage.GetAlbums()
	if err != nil || len(albums) != 0 {
		t.Fatalf("prototype albums should not appear in the local library: %+v, %v", albums, err)
	}
	for _, table := range []string{"songs", "covers"} {
		var count int
		if err := storage.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("obsolete table %s still exists", table)
		}
	}
	var version int
	if err := storage.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != 10 {
		t.Fatalf("migration version = %d, err = %v", version, err)
	}
}

func TestMigration7PreservesEntitiesReferencedByLocalTracks(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "library.db")
	storage, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	artist, err := storage.UpsertArtist("Local Artist")
	if err != nil {
		t.Fatal(err)
	}
	album, err := storage.UpsertAlbum("Local Album", artist.ID, artist.Name, 2026, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertTrack(&library.Track{Path: "/music/local.flac", Title: "Local", ArtistID: artist.ID, ArtistName: artist.Name, AlbumID: album.ID, AlbumTitle: album.Title}); err != nil {
		t.Fatal(err)
	}
	_, _ = storage.db.Exec(`INSERT INTO artists (id, name, created_at, updated_at) VALUES ('orphan-artist', 'Prototype Artist', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	_, _ = storage.db.Exec(`INSERT INTO albums (id, title, artist_id, artist_name, created_at, updated_at) VALUES ('orphan-album', 'Prototype Album', 'orphan-artist', 'Prototype Artist', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	_, _ = storage.db.Exec(`DELETE FROM schema_migrations WHERE version = 7`)
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}

	storage, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	if _, err := storage.GetArtist(artist.ID); err != nil {
		t.Fatalf("referenced local artist was removed: %v", err)
	}
	if _, err := storage.GetAlbum(album.ID); err != nil {
		t.Fatalf("referenced local album was removed: %v", err)
	}
	if _, err := storage.GetArtist("orphan-artist"); err == nil {
		t.Fatal("orphan prototype artist was not removed")
	}
}

func TestApplyScanBatchSupportsLegacyArtistsWithoutUniqueName(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE artists (
			id TEXT PRIMARY KEY, name TEXT NOT NULL, album_count INTEGER DEFAULT 0,
			cover_art TEXT, updated_at DATETIME NOT NULL
		);
		CREATE TABLE albums (
			id TEXT PRIMARY KEY, title TEXT NOT NULL, artist_id TEXT, artist_name TEXT,
			year INTEGER, cover_art TEXT, song_count INTEGER DEFAULT 0,
			duration INTEGER DEFAULT 0, updated_at DATETIME NOT NULL
		);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	track := &library.Track{
		Path:        "/music/artist/album/track.flac",
		Title:       "Track",
		ArtistName:  "Legacy Artist",
		AlbumTitle:  "Legacy Album",
		AlbumArtist: "Legacy Artist",
		Format:      "flac",
	}
	if err := s.ApplyScanBatch([]*library.Track{track}); err != nil {
		t.Fatalf("scan batch failed against legacy artists schema: %v", err)
	}
	if _, err := s.GetTrackByPath(track.Path); err != nil {
		t.Fatalf("scanned track was not persisted: %v", err)
	}
}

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
		Path:        "/music/Artist/Album/01. Track.flac",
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
	if err := s.AddTrackToPlaylist(pl.ID, loadedTrack.ID); err != nil {
		t.Fatalf("idempotent playlist add failed: %v", err)
	}
	plTracks, _ = s.GetPlaylistTracks(pl.ID)
	if len(plTracks) != 1 {
		t.Fatalf("duplicate playlist add produced %d tracks", len(plTracks))
	}
	if err := s.RenamePlaylist(pl.ID, "Metal Essentials"); err != nil {
		t.Fatalf("rename playlist: %v", err)
	}
	foundPlaylist, err := s.FindPlaylistByName("metal essentials")
	if err != nil || foundPlaylist.ID != pl.ID {
		t.Fatalf("find renamed playlist: %+v, %v", foundPlaylist, err)
	}
	if err := s.RemoveTrackFromPlaylist(pl.ID, loadedTrack.ID); err != nil {
		t.Fatalf("remove playlist track: %v", err)
	}
	plTracks, _ = s.GetPlaylistTracks(pl.ID)
	if len(plTracks) != 0 {
		t.Fatalf("expected empty playlist after removal, got %d", len(plTracks))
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

	// Update to failed
	if err := s.UpdateScrobbleStatus(pending[0].ID, library.ScrobbleStatusFailed, "timeout"); err != nil {
		t.Fatalf("failed to update scrobble status: %v", err)
	}

	// Because retry_count=1 and updated_at was just now, backoff (60s) excludes it from pending
	retriedPending, err := s.GetPendingScrobbles(10)
	if err != nil {
		t.Fatalf("failed to get pending scrobbles: %v", err)
	}
	if len(retriedPending) != 0 {
		t.Fatalf("expected 0 pending due to backoff, got %d", len(retriedPending))
	}

	// ResetFailedScrobbles resets it to pending and retry_count=0
	resetCount, err := s.ResetFailedScrobbles()
	if err != nil || resetCount != 1 {
		t.Fatalf("expected 1 reset scrobble, got count=%d, err=%v", resetCount, err)
	}

	// Now it is pending and immediately available again
	afterReset, err := s.GetPendingScrobbles(10)
	if err != nil || len(afterReset) != 1 {
		t.Fatalf("expected 1 pending scrobble after reset, got %d", len(afterReset))
	}
}

func TestPlaybackSessionAndDiagnosticsArePersistentAndIdempotent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	track := library.Track{ID: "track-1", Path: "/music/one.flac", Title: "One", ArtistName: "Artist"}
	if err := s.RecordPlaybackSession(library.PlaybackSession{
		ID: "session-1", Track: track, StartedAt: 1700000000, DurationListened: 12, EndReason: "skip",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlaybackSession(library.PlaybackSession{
		ID: "session-1", Track: track, StartedAt: 1700000000, DurationListened: 18, EndReason: "stop",
	}); err != nil {
		t.Fatal(err)
	}
	var count int
	var listened float64
	var reason string
	if err := s.db.QueryRow(`SELECT COUNT(*), MAX(duration_listened), MAX(end_reason) FROM playback_history WHERE session_id = 'session-1'`).Scan(&count, &listened, &reason); err != nil {
		t.Fatal(err)
	}
	if count != 1 || listened != 18 || reason != "stop" {
		t.Fatalf("history count=%d listened=%v reason=%q", count, listened, reason)
	}

	if err := s.RecordListenBrainzDiagnostic("warning", "offline", "temporary failure"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM listenbrainz_diagnostics WHERE event = 'offline'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("diagnostic count=%d err=%v", count, err)
	}
}

func TestSearchUsesGlobalLimitAndReturnsDatabaseErrors(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	artist, _ := s.UpsertArtist("Match Artist")
	album, _ := s.UpsertAlbum("Match Album", artist.ID, artist.Name, 2026, "", false)
	_ = s.UpsertTrack(&library.Track{Path: "/music/match.mp3", Title: "Match Track", ArtistID: artist.ID, ArtistName: artist.Name, AlbumID: album.ID, AlbumTitle: album.Title})
	_, _ = s.CreatePlaylist("Match Playlist", "")
	results, err := s.Search("Match", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("global limit not respected: %d", len(results))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search("Match", 2); err == nil {
		t.Fatal("search swallowed closed database error")
	}
}

func TestSchemaVerificationDetectsMissingRequiredColumn(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "schema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`ALTER TABLE tracks RENAME TO tracks_old`); err != nil {
		t.Fatal(err)
	}
	if err := s.verifySchema(); err == nil {
		t.Fatal("schema verification accepted a missing tracks table")
	}
}

func TestMigrationMatrixRejectsGapsAndNewerDatabases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate string
	}{
		{name: "gap", mutate: `DELETE FROM schema_migrations WHERE version = 2`},
		{name: "newer", mutate: `INSERT INTO schema_migrations(version, applied_at) VALUES (11, CURRENT_TIMESTAMP)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "matrix.db")
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(tc.mutate); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(path); err == nil {
				reopened.Close()
				t.Fatal("incompatible migration history was accepted")
			}
		})
	}
}

func TestApplyScanBatchRollsBackAllTracksOnConflict(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	artist, _ := s.UpsertArtist("Artist")
	album, _ := s.UpsertAlbum("Album", artist.ID, artist.Name, 2026, "", false)
	a := &library.Track{ID: "a", Path: "/a.mp3", Title: "A", ArtistID: artist.ID, ArtistName: artist.Name, AlbumID: album.ID, AlbumTitle: album.Title}
	b := &library.Track{ID: "b", Path: "/b.mp3", Title: "B", ArtistID: artist.ID, ArtistName: artist.Name, AlbumID: album.ID, AlbumTitle: album.Title}
	if err := s.UpsertTrack(a); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTrack(b); err != nil {
		t.Fatal(err)
	}
	first := &library.Track{ID: "a", Path: "/c.mp3", Title: "A moved", ArtistName: "Artist", AlbumTitle: "Album"}
	conflicting := &library.Track{ID: "b", Path: "/c.mp3", Title: "B collision", ArtistName: "Artist", AlbumTitle: "Album"}
	if err := s.ApplyScanBatch([]*library.Track{first, conflicting}); err == nil {
		t.Fatal("expected path collision to roll back the batch")
	}
	unchanged, err := s.GetTrack("a")
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Path != "/a.mp3" || unchanged.Title != "A" {
		t.Fatalf("first batch item was not rolled back: %+v", unchanged)
	}
}

func TestStorageArtistConsolidationAndInvertedNames(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_artists.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	// 1. Inverted names matching in UpsertArtist
	mori, err := s.UpsertArtist("Mori Calliope")
	if err != nil {
		t.Fatalf("upsert Mori Calliope failed: %v", err)
	}
	calliope, err := s.UpsertArtist("Calliope Mori")
	if err != nil {
		t.Fatalf("upsert Calliope Mori failed: %v", err)
	}
	if mori.ID != calliope.ID {
		t.Errorf("expected inverted name to match ID %s, got %s", mori.ID, calliope.ID)
	}

	// 2. Insert fragmented artists directly to simulate previous legacy scans
	_, _ = s.UpsertArtist("Dianne")
	dianneFeat, _ := s.UpsertArtist("Dianne feat. Arjen Lucassen")
	moriCollab, _ := s.UpsertArtist("Mori Calliope feat. Gawr Gura")
	ewf, _ := s.UpsertArtist("Earth, Wind & Fire")

	// Insert duplicate album "UnAlive" under both mori and moriCollab
	alb1, _ := s.UpsertAlbum("UnAlive", mori.ID, mori.Name, 2022, "", false)
	alb2, _ := s.UpsertAlbum("UnAlive", moriCollab.ID, moriCollab.Name, 2022, "", false)

	// Insert tracks
	track1 := &library.Track{
		Path:       "/music/mori/unalive/01.flac",
		Title:      "UnAlive",
		ArtistID:   mori.ID,
		ArtistName: "Mori Calliope",
		AlbumID:    alb1.ID,
		AlbumTitle: "UnAlive",
	}
	_ = s.UpsertTrack(track1)

	track2 := &library.Track{
		Path:       "/music/mori/unalive/02.flac",
		Title:      "Q",
		ArtistID:   moriCollab.ID,
		ArtistName: "Mori Calliope feat. Gawr Gura",
		AlbumID:    alb2.ID,
		AlbumTitle: "UnAlive",
	}
	_ = s.UpsertTrack(track2)

	track3 := &library.Track{
		Path:       "/music/dianne/01.flac",
		Title:      "Song",
		ArtistID:   dianneFeat.ID,
		ArtistName: "Dianne feat. Arjen Lucassen",
		AlbumID:    "temp_alb",
		AlbumTitle: "Single",
	}
	_ = s.UpsertTrack(track3)

	// Run ConsolidateArtists
	if err := s.ConsolidateArtists(); err != nil {
		t.Fatalf("ConsolidateArtists failed: %v", err)
	}

	// Verify fragmented artists were removed, but legitimate bands with & were preserved
	artists, err := s.GetArtists()
	if err != nil {
		t.Fatalf("GetArtists failed: %v", err)
	}

	foundEWF := false
	for _, a := range artists {
		if a.Name == "Dianne feat. Arjen Lucassen" || a.Name == "Mori Calliope feat. Gawr Gura" {
			t.Errorf("fragmented artist %q should have been consolidated and deleted", a.Name)
		}
		if a.ID == ewf.ID && a.Name == "Earth, Wind & Fire" {
			foundEWF = true
		}
	}
	if !foundEWF {
		t.Errorf("Earth, Wind & Fire should have been preserved without alteration")
	}

	// Verify track2 album reassigned to alb1 and alb2 deleted
	t2Loaded, _ := s.GetTrackByPath(track2.Path)
	if t2Loaded.ArtistID != mori.ID {
		t.Errorf("expected track2 artistID to be %s, got %s", mori.ID, t2Loaded.ArtistID)
	}
	if t2Loaded.AlbumID != alb1.ID {
		t.Errorf("expected track2 albumID to be merged into %s, got %s", alb1.ID, t2Loaded.AlbumID)
	}

	_, err = s.GetAlbum(alb2.ID)
	if err == nil {
		t.Errorf("expected duplicate album %s to be deleted", alb2.ID)
	}
}

func TestStorage_GetMostPlayedTracks(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_most_played.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	// Initially empty
	empty, err := s.GetMostPlayedTracks(30)
	if err != nil {
		t.Fatalf("unexpected error on empty most played: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected 0 tracks, got %d", len(empty))
	}

	// Insert tracks
	art, _ := s.UpsertArtist("Artist A")
	alb, _ := s.UpsertAlbum("Album A", art.ID, "Artist A", 2020, "", false)
	t1 := &library.Track{Path: "/m/t1.mp3", Title: "Track 1", ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title}
	t2 := &library.Track{Path: "/m/t2.mp3", Title: "Track 2", ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title}
	t3 := &library.Track{Path: "/m/t3.mp3", Title: "Track 3", ArtistID: art.ID, ArtistName: art.Name, AlbumID: alb.ID, AlbumTitle: alb.Title}
	_ = s.UpsertTrack(t1)
	_ = s.UpsertTrack(t2)
	_ = s.UpsertTrack(t3)

	t1Saved, _ := s.GetTrackByPath(t1.Path)
	t2Saved, _ := s.GetTrackByPath(t2.Path)
	_ = t3

	// Simulate playback counts: t2 played 3 times, t1 played 1 time, t3 played 0 times
	_ = s.RecordPlayback(t2Saved, 100)
	_ = s.RecordPlayback(t2Saved, 100)
	_ = s.RecordPlayback(t2Saved, 100)
	_ = s.RecordPlayback(t1Saved, 80)

	top, err := s.GetMostPlayedTracks(10)
	if err != nil {
		t.Fatalf("failed to get most played tracks: %v", err)
	}
	if len(top) != 2 {
		t.Fatalf("expected 2 most played tracks, got %d", len(top))
	}
	if top[0].ID != t2Saved.ID || top[0].PlayCount != 3 {
		t.Errorf("expected top track to be t2 with play count 3, got ID=%s, count=%d", top[0].ID, top[0].PlayCount)
	}
	if top[1].ID != t1Saved.ID || top[1].PlayCount != 1 {
		t.Errorf("expected 2nd track to be t1 with play count 1, got ID=%s, count=%d", top[1].ID, top[1].PlayCount)
	}
}

func TestStorageCascadeProtectionAndAvailability(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_availability.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	art, _ := s.UpsertArtist("Nightwish")
	alb, _ := s.UpsertAlbum("Once", art.ID, "Nightwish", 2004, "", false)
	track := &library.Track{
		Path:       "/music/nightwish/once/01_nemo.ogg",
		Title:      "Nemo",
		ArtistID:   art.ID,
		ArtistName: art.Name,
		AlbumID:    alb.ID,
		AlbumTitle: alb.Title,
		Duration:   0, // zero duration to test non-MP3/FLAC
		Format:     "ogg",
		Size:       123456,
		ModTime:    1700000000,
	}
	if err := s.UpsertTrack(track); err != nil {
		t.Fatalf("failed to upsert track: %v", err)
	}

	saved, err := s.GetTrackByPath(track.Path)
	if err != nil {
		t.Fatalf("failed to get track: %v", err)
	}
	if !saved.IsAvailable {
		t.Errorf("expected track to be available after upsert")
	}

	// 1. Check GetAllTrackPaths returns the track despite duration == 0
	paths, err := s.GetAllTrackPaths()
	if err != nil {
		t.Fatalf("GetAllTrackPaths failed: %v", err)
	}
	info, exists := paths[track.Path]
	if !exists {
		t.Fatalf("track with duration 0 was omitted from GetAllTrackPaths!")
	}
	if info.Size != track.Size || info.ModTime != track.ModTime {
		t.Errorf("expected size %d and modTime %d, got %+v", track.Size, track.ModTime, info)
	}

	// 2. Add to favorites, playlist, and playback history
	_, _ = s.ToggleFavorite(saved.ID)
	pl, _ := s.CreatePlaylist("Symphonic", "Best metal")
	_ = s.AddTrackToPlaylist(pl.ID, saved.ID)
	_ = s.RecordPlayback(saved, 120)

	// Verify all exist
	favs, _ := s.GetFavorites()
	if len(favs) != 1 {
		t.Fatalf("expected 1 favorite, got %d", len(favs))
	}
	plTracks, _ := s.GetPlaylistTracks(pl.ID)
	if len(plTracks) != 1 {
		t.Fatalf("expected 1 playlist track, got %d", len(plTracks))
	}

	// 3. Simulate missing file during scan (external drive unplugged)
	if err := s.SyncTrackAvailability([]string{}); err != nil {
		t.Fatalf("SyncTrackAvailability failed: %v", err)
	}

	// Verify track is NOT deleted, but marked unavailable
	offlineTrack, err := s.GetTrack(saved.ID)
	if err != nil {
		t.Fatalf("track was deleted from db!")
	}
	if offlineTrack.IsAvailable {
		t.Errorf("expected track to be marked unavailable (false)")
	}

	// Verify favorites, playlist tracks, and history are completely preserved
	favsAfter, _ := s.GetFavorites()
	if len(favsAfter) != 1 {
		t.Errorf("expected favorites preserved, got %d", len(favsAfter))
	}
	plTracksAfter, _ := s.GetPlaylistTracks(pl.ID)
	if len(plTracksAfter) != 1 {
		t.Errorf("expected playlist tracks preserved, got %d", len(plTracksAfter))
	}
	mostPlayed, _ := s.GetMostPlayedTracks(10)
	if len(mostPlayed) != 1 {
		t.Errorf("expected playback history preserved, got %d", len(mostPlayed))
	}

	// 4. Reconnect drive (file present again)
	if err := s.SyncTrackAvailability([]string{track.Path}); err != nil {
		t.Fatalf("SyncTrackAvailability failed on reconnect: %v", err)
	}
	onlineTrack, _ := s.GetTrack(saved.ID)
	if !onlineTrack.IsAvailable {
		t.Errorf("expected track to be available again after reconnect")
	}
}

func TestStorageFTS5AndPlaylistSearch(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_search.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open storage: %v", err)
	}
	defer s.Close()

	// Seed artist, album, track, playlist
	art, _ := s.UpsertArtist("Radiohead")
	alb, _ := s.UpsertAlbum("OK Computer", art.ID, art.Name, 1997, "", false)
	track1 := &library.Track{
		Path:       "/music/radiohead/01_airbag.flac",
		Title:      "Airbag",
		ArtistID:   art.ID,
		ArtistName: art.Name,
		AlbumID:    alb.ID,
		AlbumTitle: alb.Title,
		Duration:   284,
	}
	track2 := &library.Track{
		Path:       "/music/radiohead/02_paranoid_android.flac",
		Title:      "Paranoid Android",
		ArtistID:   art.ID,
		ArtistName: art.Name,
		AlbumID:    alb.ID,
		AlbumTitle: alb.Title,
		Duration:   383,
	}
	_ = s.UpsertTrack(track1)
	_ = s.UpsertTrack(track2)

	pl, _ := s.CreatePlaylist("Radiohead Essentials", "Top tracks")
	savedT1, _ := s.GetTrackByPath(track1.Path)
	_ = s.AddTrackToPlaylist(pl.ID, savedT1.ID)

	// 1. Search for playlist
	plRes, err := s.Search("Essentials", 10)
	if err != nil {
		t.Fatalf("Search for playlist failed: %v", err)
	}
	foundPl := false
	for _, r := range plRes {
		if r.EntityType == "playlist" && r.Playlist != nil && r.Playlist.Name == "Radiohead Essentials" {
			foundPl = true
			if r.Playlist.TrackCount != 1 {
				t.Errorf("expected playlist track count 1, got %d", r.Playlist.TrackCount)
			}
		}
	}
	if !foundPl {
		t.Errorf("expected to find playlist 'Radiohead Essentials' in search results")
	}

	// 2. Search for track using prefix / FTS5 (e.g. "Paranoid")
	trRes, err := s.Search("Paranoid", 10)
	if err != nil {
		t.Fatalf("Search for 'Paranoid' failed: %v", err)
	}
	foundTrack := false
	for _, r := range trRes {
		if r.EntityType == "track" && r.Track != nil && r.Track.Title == "Paranoid Android" {
			foundTrack = true
		}
	}
	if !foundTrack {
		t.Errorf("expected to find track 'Paranoid Android' via FTS5 search")
	}

	// 3. Search with special characters (must not crash FTS5)
	specialRes, err := s.Search("\"Radio*head\" - [OK]", 10)
	if err != nil {
		t.Fatalf("Search with special characters failed: %v", err)
	}
	if len(specialRes) == 0 {
		t.Errorf("expected results for special char query, got none")
	}
}

func TestOpenCreatesPrivateSQLiteFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library ?#%.db")
	storage, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()

	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Errorf("%s has permissions %04o, want 0600", filepath.Base(name), perm)
		}
	}
}

func TestApplyScanBatchAfterConsolidateArtistsPreservesLegacyAlbumID(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "consolidate_batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed a fragmented artist and album whose ID is derived from the fragmented artist ID.
	featArtist, err := s.UpsertArtist("Dianne feat. Arjen Lucassen")
	if err != nil {
		t.Fatal(err)
	}
	legacyAlbum, err := s.UpsertAlbum("Afterglow", featArtist.ID, featArtist.Name, 2025, "", false)
	if err != nil {
		t.Fatal(err)
	}
	firstTrack := &library.Track{
		Path:       "/music/dianne/afterglow/01.flac",
		Title:      "Afterglow",
		ArtistID:   featArtist.ID,
		ArtistName: featArtist.Name,
		AlbumID:    legacyAlbum.ID,
		AlbumTitle: legacyAlbum.Title,
		Duration:   240,
	}
	if err := s.UpsertTrack(firstTrack); err != nil {
		t.Fatal(err)
	}

	// ConsolidateArtists reassigns the album to canonical "Dianne" while preserving legacyAlbum.ID.
	if err := s.ConsolidateArtists(); err != nil {
		t.Fatalf("ConsolidateArtists failed: %v", err)
	}
	canonicalArtist, err := s.UpsertArtist("Dianne")
	if err != nil {
		t.Fatal(err)
	}
	expectedNewHash := hashID("album", canonicalArtist.ID, "Afterglow")
	if legacyAlbum.ID == expectedNewHash {
		t.Fatalf("test setup expected legacy album ID %q to differ from canonical hash %q", legacyAlbum.ID, expectedNewHash)
	}

	// Subsequent ApplyScanBatch for the same (title, artist_id) must not hit UNIQUE(title, artist_id)
	// and must reuse legacyAlbum.ID.
	secondTrack := &library.Track{
		Path:       "/music/dianne/afterglow/02.flac",
		Title:      "Echoes",
		ArtistName: "Dianne",
		AlbumTitle: "Afterglow",
		Year:       2025,
		Duration:   210,
	}
	if err := s.ApplyScanBatch([]*library.Track{secondTrack}); err != nil {
		t.Fatalf("ApplyScanBatch failed after ConsolidateArtists: %v", err)
	}
	if secondTrack.ArtistID != canonicalArtist.ID {
		t.Fatalf("expected secondTrack ArtistID=%s, got %s", canonicalArtist.ID, secondTrack.ArtistID)
	}
	if secondTrack.AlbumID != legacyAlbum.ID {
		t.Fatalf("expected secondTrack AlbumID=%s (legacy ID preserved), got %s", legacyAlbum.ID, secondTrack.AlbumID)
	}

	if err := s.FinalizeScan([]string{firstTrack.Path, secondTrack.Path}); err != nil {
		t.Fatalf("FinalizeScan failed: %v", err)
	}
	alb, err := s.GetAlbum(legacyAlbum.ID)
	if err != nil {
		t.Fatalf("GetAlbum failed: %v", err)
	}
	if alb.TrackCount != 2 || alb.Duration != 450 {
		t.Fatalf("unexpected album counts after FinalizeScan: track_count=%d duration=%v", alb.TrackCount, alb.Duration)
	}
	art, err := s.GetArtist(canonicalArtist.ID)
	if err != nil {
		t.Fatalf("GetArtist failed: %v", err)
	}
	if art.AlbumCount != 1 || art.TrackCount != 2 {
		t.Fatalf("unexpected artist counts after FinalizeScan: album_count=%d track_count=%d", art.AlbumCount, art.TrackCount)
	}
}

func TestMarkScrobbleFailureRespectsBackoffRegardlessOfTimezone(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "scrobble_tz.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	entry := &library.ScrobbleEntry{
		ID:         "scrobble-tz-1",
		TrackID:    "track-tz-1",
		TrackTitle: "TZ Song",
		ArtistName: "TZ Artist",
		AlbumTitle: "TZ Album",
		Duration:   180,
		ListenedAt: 1700000000,
		Status:     library.ScrobbleStatusPending,
	}
	if err := s.EnqueueScrobble(entry); err != nil {
		t.Fatalf("EnqueueScrobble failed: %v", err)
	}
	if err := s.MarkScrobbleSubmitting(entry.ID); err != nil {
		t.Fatalf("MarkScrobbleSubmitting failed: %v", err)
	}

	// Future retry timestamp in a negative UTC offset (e.g. -03:00) must still be
	// normalized to UTC so GetPendingScrobbles respects the backoff window.
	brt := time.FixedZone("BRT", -3*3600)
	futureBRT := time.Now().In(brt).Add(10 * time.Minute)
	if err := s.MarkScrobbleFailure(entry.ID, "transient", "network timeout", futureBRT, false); err != nil {
		t.Fatalf("MarkScrobbleFailure (future) failed: %v", err)
	}
	pending, err := s.GetPendingScrobbles(10)
	if err != nil {
		t.Fatalf("GetPendingScrobbles failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected 0 pending scrobbles during future BRT backoff, got %d", len(pending))
	}

	// Past retry timestamp in a positive UTC offset (e.g. +09:00) must be eligible immediately.
	if _, err := s.db.Exec(`UPDATE scrobble_queue SET status = 'submitting' WHERE id = ?`, entry.ID); err != nil {
		t.Fatalf("reset status to submitting failed: %v", err)
	}
	jst := time.FixedZone("JST", 9*3600)
	pastJST := time.Now().In(jst).Add(-10 * time.Second)
	if err := s.MarkScrobbleFailure(entry.ID, "transient", "network timeout", pastJST, false); err != nil {
		t.Fatalf("MarkScrobbleFailure (past) failed: %v", err)
	}
	pending, err = s.GetPendingScrobbles(10)
	if err != nil {
		t.Fatalf("GetPendingScrobbles failed: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != entry.ID {
		t.Fatalf("expected 1 eligible scrobble after past JST retry time, got %+v", pending)
	}
}

func TestMigration10ConsolidatesMultiArtistAlbumsAndChecksFK(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v9_migrate.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	// Downgrade schema state to simulate a pre-v10 database with duplicate multi-artist albums.
	_, err = s.db.Exec(`PRAGMA foreign_keys = OFF`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`
		DROP INDEX IF EXISTS idx_albums_canonical_key;
		DROP TABLE IF EXISTS favorite_albums;
		DROP TABLE IF EXISTS favorite_artists;
		DROP TABLE albums;
		CREATE TABLE albums (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			artist_id TEXT REFERENCES artists(id) ON DELETE CASCADE,
			artist_name TEXT,
			year INTEGER DEFAULT 0,
			cover_art_path TEXT,
			track_count INTEGER DEFAULT 0,
			duration REAL DEFAULT 0,
			disc_count INTEGER DEFAULT 1,
			is_single BOOLEAN DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			UNIQUE(title, artist_id)
		);
		DELETE FROM schema_migrations WHERE version = 10;

		INSERT INTO artists (id, name, album_count, track_count, created_at, updated_at) VALUES
			('art-1', 'Basta', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('art-2', 'Geoffplaysguitar', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('art-3', 'Queen', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('art-4', 'Foo Fighters', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);

		-- Duplicate album rows for same OST folder: one has year=0/cover='', is_single=1; other has year=2023/cover, is_single=0.
		INSERT INTO albums (id, title, artist_id, artist_name, year, cover_art_path, track_count, duration, disc_count, is_single, created_at, updated_at) VALUES
			('alb-ost-1', 'Atomic Heart, Vol. 1', 'art-1', 'Basta', 0, '', 1, 180, 1, 1, '2025-01-01 00:00:00', CURRENT_TIMESTAMP),
			('alb-ost-2', 'Atomic Heart, Vol. 1', 'art-2', 'Geoffplaysguitar', 2023, '/covers/atomic.jpg', 1, 220, 2, 0, '2025-01-02 00:00:00', CURRENT_TIMESTAMP),
			('alb-gh-queen', 'Greatest Hits', 'art-3', 'Queen', 1981, '', 1, 200, 1, 0, '2025-01-03 00:00:00', CURRENT_TIMESTAMP),
			('alb-gh-ff', 'Greatest Hits', 'art-4', 'Foo Fighters', 2009, '', 1, 210, 1, 0, '2025-01-04 00:00:00', CURRENT_TIMESTAMP);

		INSERT INTO tracks (id, path, title, artist_id, artist_name, album_id, album_title, track_number, disc_number, year, duration, format, is_single, is_available, created_at, updated_at) VALUES
			('trk-ost-1', '/music/OST/Atomic Heart, Vol. 1/01.flac', 'Track 1', 'art-1', 'Basta', 'alb-ost-1', 'Atomic Heart, Vol. 1', 1, 1, 2023, 180, 'flac', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('trk-ost-2', '/music/OST/Atomic Heart, Vol. 1/02.flac', 'Track 2', 'art-2', 'Geoffplaysguitar', 'alb-ost-2', 'Atomic Heart, Vol. 1', 2, 1, 2023, 220, 'flac', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('trk-gh-q', '/music/Queen/Greatest Hits/01.flac', 'Bohemian Rhapsody', 'art-3', 'Queen', 'alb-gh-queen', 'Greatest Hits', 1, 1, 1981, 200, 'flac', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('trk-gh-ff', '/music/Foo Fighters/Greatest Hits/01.flac', 'Everlong', 'art-4', 'Foo Fighters', 'alb-gh-ff', 'Greatest Hits', 1, 1, 2009, 210, 'flac', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen triggers migration 10 + verifySchema (including PRAGMA foreign_key_check).
	migrated, err := Open(dbPath)
	if err != nil {
		t.Fatalf("migration 10 failed: %v", err)
	}
	defer migrated.Close()

	// Reopening a second time must be idempotent.
	if err := migrated.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err = Open(dbPath)
	if err != nil {
		t.Fatalf("idempotent reopen after migration 10 failed: %v", err)
	}

	albums, err := migrated.GetAlbums()
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 3 {
		t.Fatalf("expected 3 albums (1 consolidated OST + 2 distinct Greatest Hits), got %d: %+v", len(albums), albums)
	}

	singles, err := migrated.GetSingles()
	if err != nil {
		t.Fatal(err)
	}
	if len(singles) != 0 {
		t.Fatalf("expected 0 singles (is_single=0 must win over 1), got %+v", singles)
	}

	var ost *library.Album
	for i := range albums {
		if albums[i].Title == "Atomic Heart, Vol. 1" {
			ost = &albums[i]
		}
	}
	if ost == nil {
		t.Fatal("consolidated Atomic Heart album not found")
	}
	if ost.TrackCount != 2 || ost.Duration != 400 {
		t.Fatalf("unexpected consolidated OST stats: track_count=%d duration=%v", ost.TrackCount, ost.Duration)
	}
	if ost.Year != 2023 || ost.CoverArtPath != "/covers/atomic.jpg" || ost.IsSingle {
		t.Fatalf("expected merged metadata (year=2023, cover, isSingle=false), got %+v", ost)
	}
	if ost.ArtistID != "" {
		t.Fatalf("expected consolidated multi-artist album to have empty ArtistID (NULL), got %q", ost.ArtistID)
	}

	// Both participating artists see the consolidated album in GetAlbumsByArtist and album_count.
	for _, artID := range []string{"art-1", "art-2"} {
		artAlbs, err := migrated.GetAlbumsByArtist(artID)
		if err != nil || len(artAlbs) != 1 || artAlbs[0].ID != ost.ID {
			t.Fatalf("GetAlbumsByArtist(%s) = %+v, err=%v", artID, artAlbs, err)
		}
		art, err := migrated.GetArtist(artID)
		if err != nil || art.AlbumCount != 1 {
			t.Fatalf("expected artist %s album_count=1, got %+v, err=%v", artID, art, err)
		}
	}

	// Tracks keep their individual artist IDs and names.
	ostTracks, err := migrated.GetTracksByAlbum(ost.ID)
	if err != nil || len(ostTracks) != 2 {
		t.Fatalf("GetTracksByAlbum = %+v, err=%v", ostTracks, err)
	}
	if ostTracks[0].ArtistName == ostTracks[1].ArtistName {
		t.Fatalf("expected individual track artists preserved, got %+v", ostTracks)
	}

	// Search returns Atomic Heart only once.
	searchRes, err := migrated.Search("Atomic Heart", 20)
	if err != nil {
		t.Fatal(err)
	}
	albumHits := 0
	for _, r := range searchRes {
		if r.EntityType == "album" {
			albumHits++
		}
	}
	if albumHits != 1 {
		t.Fatalf("expected 1 album hit in Search, got %d", albumHits)
	}

	// Ensure UNIQUE index on canonical_key blocks NULL-artist_id duplicates.
	_, err = migrated.db.Exec(`
		INSERT INTO albums (id, title, artist_id, artist_name, canonical_key, created_at, updated_at)
		VALUES ('dup-test', 'Atomic Heart, Vol. 1', NULL, 'Various Artists', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, "dir:/music/OST/Atomic Heart, Vol. 1\x00atomic heart, vol. 1")
	if err == nil {
		t.Fatal("expected UNIQUE index on albums.canonical_key to reject duplicate NULL-artist_id album")
	}
}

func TestApplyScanBatchMultiArtistConsolidation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "multi_artist_batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	tracks := []*library.Track{
		{
			Path:         "/music/OST/Atomic Heart, Vol. 1/01.flac",
			Title:        "Komarovo",
			ArtistName:   "Igor Sklyar",
			AlbumTitle:   "Atomic Heart, Vol. 1",
			AlbumArtist:  "",
			TrackNumber:  1,
			DiscNumber:   1,
			Year:         2023,
			Duration:     195,
			CoverArtPath: "/covers/ah1.jpg",
			Format:       "flac",
			IsSingle:     false,
		},
		{
			Path:        "/music/OST/Atomic Heart, Vol. 1/02.flac",
			Title:       "Trava u Doma",
			ArtistName:  "Zemlyane",
			AlbumTitle:  "Atomic Heart, Vol. 1",
			AlbumArtist: "Various Artists",
			TrackNumber: 2,
			DiscNumber:  1,
			Year:        2023,
			Duration:    215,
			Format:      "flac",
			IsSingle:    true, // must not overwrite is_single=0
		},
	}
	if err := s.ApplyScanBatch(tracks); err != nil {
		t.Fatalf("ApplyScanBatch failed: %v", err)
	}
	if err := s.FinalizeScan([]string{tracks[0].Path, tracks[1].Path}); err != nil {
		t.Fatalf("FinalizeScan failed: %v", err)
	}

	albums, err := s.GetAlbums()
	if err != nil || len(albums) != 1 {
		t.Fatalf("expected 1 consolidated album, got %d (%+v), err=%v", len(albums), albums, err)
	}
	alb := albums[0]
	if alb.TrackCount != 2 || alb.Duration != 410 || alb.ArtistID != "" || alb.IsSingle {
		t.Fatalf("unexpected consolidated album: %+v", alb)
	}

	singles, err := s.GetSingles()
	if err != nil || len(singles) != 0 {
		t.Fatalf("expected 0 singles, got %+v, err=%v", singles, err)
	}

	artists, err := s.GetArtists()
	if err != nil || len(artists) != 2 {
		t.Fatalf("expected 2 real artists (no synthetic Various Artists), got %+v, err=%v", artists, err)
	}
	for _, a := range artists {
		if library.IsVariousArtists(a.Name) {
			t.Fatalf("unexpected synthetic Various Artists entry in artists table: %+v", a)
		}
		if a.AlbumCount != 1 {
			t.Fatalf("expected artist %s album_count=1, got %d", a.Name, a.AlbumCount)
		}
		byArt, err := s.GetAlbumsByArtist(a.ID)
		if err != nil || len(byArt) != 1 || byArt[0].ID != alb.ID {
			t.Fatalf("GetAlbumsByArtist(%s) = %+v, err=%v", a.Name, byArt, err)
		}
	}
}

func TestFavoriteAlbumsAndArtistsCRUDMigrationAndOfflinePreservation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fav_entities.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	artCanon, err := s.UpsertArtist("Dianne")
	if err != nil {
		t.Fatal(err)
	}
	artFeat, err := s.UpsertArtist("Dianne feat. Arjen")
	if err != nil {
		t.Fatal(err)
	}
	alb1, err := s.UpsertAlbum("Soul Collector", artCanon.ID, artCanon.Name, 2024, "", false)
	if err != nil {
		t.Fatal(err)
	}
	alb2, err := s.UpsertAlbum("Soul Collector", artFeat.ID, artFeat.Name, 2024, "", false)
	if err != nil {
		t.Fatal(err)
	}
	trk := &library.Track{
		Path:       "/music/dianne/soul/01.flac",
		Title:      "Soul Collector",
		ArtistID:   artFeat.ID,
		ArtistName: artFeat.Name,
		AlbumID:    alb2.ID,
		AlbumTitle: alb2.Title,
		Duration:   240,
	}
	if err := s.UpsertTrack(trk); err != nil {
		t.Fatal(err)
	}

	// Favorite fragmented album and artist, then run ConsolidateArtists.
	if added, err := s.ToggleFavoriteAlbum(alb2.ID); err != nil || !added {
		t.Fatalf("ToggleFavoriteAlbum add failed: %v, %v", added, err)
	}
	if added, err := s.ToggleFavoriteArtist(artFeat.ID); err != nil || !added {
		t.Fatalf("ToggleFavoriteArtist add failed: %v, %v", added, err)
	}

	if err := s.ConsolidateArtists(); err != nil {
		t.Fatalf("ConsolidateArtists with favorite albums/artists failed: %v", err)
	}

	// Favorite references must have migrated to canonical IDs without FK errors.
	if !s.IsFavoriteAlbum(alb1.ID) {
		t.Fatalf("expected favorite album to migrate from %s to %s", alb2.ID, alb1.ID)
	}
	if !s.IsFavoriteArtist(artCanon.ID) {
		t.Fatalf("expected favorite artist to migrate from %s to %s", artFeat.ID, artCanon.ID)
	}

	favAlbs, err := s.GetFavoriteAlbums()
	if err != nil || len(favAlbs) != 1 || favAlbs[0].ID != alb1.ID {
		t.Fatalf("GetFavoriteAlbums = %+v, err=%v", favAlbs, err)
	}
	favArts, err := s.GetFavoriteArtists()
	if err != nil || len(favArts) != 1 || favArts[0].ID != artCanon.ID {
		t.Fatalf("GetFavoriteArtists = %+v, err=%v", favArts, err)
	}

	// Offline preservation: tracks become unavailable, favorite albums & artists remain intact.
	if err := s.SyncTrackAvailability([]string{}); err != nil {
		t.Fatal(err)
	}
	favAlbIDs, err := s.GetFavoriteAlbumIDs()
	if err != nil || !favAlbIDs[alb1.ID] {
		t.Fatalf("favorite albums lost when tracks went offline: %v, %v", favAlbIDs, err)
	}
	favArtIDs, err := s.GetFavoriteArtistIDs()
	if err != nil || !favArtIDs[artCanon.ID] {
		t.Fatalf("favorite artists lost when tracks went offline: %v, %v", favArtIDs, err)
	}

	// Toggle off removes cleanly.
	if added, err := s.ToggleFavoriteAlbum(alb1.ID); err != nil || added {
		t.Fatalf("ToggleFavoriteAlbum remove failed: %v, %v", added, err)
	}
	if added, err := s.ToggleFavoriteArtist(artCanon.ID); err != nil || added {
		t.Fatalf("ToggleFavoriteArtist remove failed: %v, %v", added, err)
	}
	if s.IsFavoriteAlbum(alb1.ID) || s.IsFavoriteArtist(artCanon.ID) {
		t.Fatal("expected favorite album and artist to be removed after toggle off")
	}

	// Verify FK integrity.
	rows, err := s.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check reported violations")
	}
}

func TestUpdateAlbumAndArtistCountsSingleArtistAlignmentAndCompPreservation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "counts_align.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 1. Compilation album (comp:...) with only 1 track must keep artist_id=NULL and 'Various Artists'.
	guestArt, err := s.UpsertArtist("Guest Artist")
	if err != nil {
		t.Fatal(err)
	}
	compAlb, err := s.UpsertAlbum("Summer Hits", "", "Various Artists", 2024, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTrack(&library.Track{
		ID:          "trk-comp-1",
		Path:        "/music/comp/01.flac",
		Title:       "Single Comp Track",
		ArtistID:    guestArt.ID,
		ArtistName:  guestArt.Name,
		AlbumID:     compAlb.ID,
		AlbumTitle:  compAlb.Title,
		AlbumArtist: "Various Artists",
		TrackNumber: 1,
		Duration:    180,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Non-compilation album whose artist_id is stale/out-of-sync with its single track's artist_id.
	oldArt, err := s.UpsertArtist("Old Artist")
	if err != nil {
		t.Fatal(err)
	}
	newArt, err := s.UpsertArtist("New Artist")
	if err != nil {
		t.Fatal(err)
	}
	nonCompAlb, err := s.UpsertAlbum("Reattributed Album", oldArt.ID, oldArt.Name, 2024, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTrack(&library.Track{
		ID:          "trk-reattrib",
		Path:        "/music/new/01.flac",
		Title:       "Reattributed Track",
		ArtistID:    newArt.ID,
		ArtistName:  newArt.Name,
		AlbumID:     nonCompAlb.ID,
		AlbumTitle:  nonCompAlb.Title,
		TrackNumber: 1,
		Duration:    200,
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateAlbumAndArtistCounts(); err != nil {
		t.Fatal(err)
	}

	albums, err := s.GetAlbums()
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]library.Album, len(albums))
	for _, a := range albums {
		byID[a.ID] = a
	}

	compGot, ok := byID[compAlb.ID]
	if !ok {
		t.Fatalf("missing compilation album %q", compAlb.ID)
	}
	if compGot.ArtistID != "" || compGot.ArtistName != "Various Artists" {
		t.Fatalf("comp album with 1 track lost Various Artists invariant: %+v", compGot)
	}

	reattribGot, ok := byID[nonCompAlb.ID]
	if !ok {
		t.Fatalf("missing non-comp album %q", nonCompAlb.ID)
	}
	if reattribGot.ArtistID != newArt.ID || reattribGot.ArtistName != newArt.Name {
		t.Fatalf("non-comp album artist_id/artist_name out of sync: got (%q, %q), want (%q, %q)",
			reattribGot.ArtistID, reattribGot.ArtistName, newArt.ID, newArt.Name)
	}
}
