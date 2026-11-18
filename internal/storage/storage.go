package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"music/internal/library"
)

// Storage handles local SQLite persistence, migrations, and full-text search.
type Storage struct {
	db       *sql.DB
	hasFTS5  bool
}

// Open initializes the SQLite database at dbPath, enabling WAL mode and foreign keys.
func Open(dbPath string) (*Storage, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	// Max idle and open connections for SQLite
	db.SetMaxOpenConns(1)

	s := &Storage{db: db}

	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("database migration failed: %w", err)
	}

	return s, nil
}

// Close closes the database connection.
func (s *Storage) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Storage) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at DATETIME NOT NULL
		);
	`)
	if err != nil {
		return err
	}

	var currentVersion int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&currentVersion)

	if currentVersion < 1 {
		if err := s.applyMigration1(); err != nil {
			return err
		}
	}

	// Test if FTS5 is available
	_, err = s.db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS _fts5_test USING fts5(col); DROP TABLE IF EXISTS _fts5_test;`)
	s.hasFTS5 = (err == nil)

	return nil
}

func (s *Storage) applyMigration1() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	queries := []string{
		`CREATE TABLE IF NOT EXISTS artists (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			album_count INTEGER DEFAULT 0,
			track_count INTEGER DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS albums (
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
		);`,
		`CREATE TABLE IF NOT EXISTS tracks (
			id TEXT PRIMARY KEY,
			path TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL,
			artist_id TEXT REFERENCES artists(id) ON DELETE SET NULL,
			artist_name TEXT,
			album_id TEXT REFERENCES albums(id) ON DELETE SET NULL,
			album_title TEXT,
			album_artist TEXT,
			track_number INTEGER DEFAULT 0,
			disc_number INTEGER DEFAULT 1,
			year INTEGER DEFAULT 0,
			duration REAL DEFAULT 0,
			format TEXT,
			size INTEGER DEFAULT 0,
			mod_time INTEGER DEFAULT 0,
			cover_art_path TEXT,
			mb_track_id TEXT,
			mb_artist_id TEXT,
			mb_album_id TEXT,
			mb_release_group_id TEXT,
			is_single BOOLEAN DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS playlists (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS playlist_tracks (
			id TEXT PRIMARY KEY,
			playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
			track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			added_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS favorites (
			track_id TEXT PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
			added_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS playback_history (
			id TEXT PRIMARY KEY,
			track_id TEXT REFERENCES tracks(id) ON DELETE CASCADE,
			track_title TEXT NOT NULL,
			artist_name TEXT NOT NULL,
			album_title TEXT,
			played_at DATETIME NOT NULL,
			duration_listened REAL DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS scrobble_queue (
			id TEXT PRIMARY KEY,
			track_id TEXT,
			track_title TEXT NOT NULL,
			artist_name TEXT NOT NULL,
			album_title TEXT,
			duration REAL DEFAULT 0,
			mb_track_id TEXT,
			mb_artist_id TEXT,
			mb_album_id TEXT,
			listened_at INTEGER NOT NULL,
			status TEXT NOT NULL,
			retry_count INTEGER DEFAULT 0,
			last_error TEXT,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_tracks_album ON tracks(album_id);`,
		`CREATE INDEX IF NOT EXISTS idx_tracks_artist ON tracks(artist_id);`,
		`CREATE INDEX IF NOT EXISTS idx_albums_artist ON albums(artist_id);`,
		`CREATE INDEX IF NOT EXISTS idx_scrobble_status ON scrobble_queue(status);`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (1, CURRENT_TIMESTAMP);`,
	}

	for _, q := range queries {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migration query failed: %s: %w", q, err)
		}
	}

	return tx.Commit()
}

func hashID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(strings.ToLower(strings.TrimSpace(p))))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// UpsertArtist creates or retrieves an artist by name.
func (s *Storage) UpsertArtist(name string) (*library.Artist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Desconhecido"
	}
	id := hashID("artist", name)
	now := time.Now()

	_, err := s.db.Exec(`
		INSERT INTO artists (id, name, created_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET updated_at = excluded.updated_at
	`, id, name, now, now)
	if err != nil {
		return nil, err
	}

	return s.GetArtist(id)
}

// GetArtist retrieves an artist by ID.
func (s *Storage) GetArtist(id string) (*library.Artist, error) {
	var a library.Artist
	err := s.db.QueryRow(`SELECT id, name, album_count, track_count FROM artists WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.AlbumCount, &a.TrackCount)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// GetArtists retrieves all artists sorted alphabetically.
func (s *Storage) GetArtists() ([]library.Artist, error) {
	rows, err := s.db.Query(`SELECT id, name, album_count, track_count FROM artists ORDER BY name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Artist
	for rows.Next() {
		var a library.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount, &a.TrackCount); err != nil {
			return nil, err
		}
		res = append(res, a)
	}
	return res, rows.Err()
}

// UpsertAlbum creates or retrieves an album.
func (s *Storage) UpsertAlbum(title, artistID, artistName string, year int, coverPath string, isSingle bool) (*library.Album, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Sem Álbum"
	}
	id := hashID("album", artistID, title)
	now := time.Now()

	_, err := s.db.Exec(`
		INSERT INTO albums (id, title, artist_id, artist_name, year, cover_art_path, is_single, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(title, artist_id) DO UPDATE SET
			year = CASE WHEN excluded.year > 0 THEN excluded.year ELSE albums.year END,
			cover_art_path = CASE WHEN excluded.cover_art_path != '' THEN excluded.cover_art_path ELSE albums.cover_art_path END,
			is_single = excluded.is_single,
			updated_at = excluded.updated_at
	`, id, title, artistID, artistName, year, coverPath, isSingle, now, now)
	if err != nil {
		return nil, err
	}

	return s.GetAlbum(id)
}

// GetAlbum retrieves an album by ID.
func (s *Storage) GetAlbum(id string) (*library.Album, error) {
	var a library.Album
	err := s.db.QueryRow(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE id = ?`, id).
		Scan(&a.ID, &a.Title, &a.ArtistID, &a.ArtistName, &a.Year, &a.CoverArtPath, &a.TrackCount, &a.Duration, &a.DiscCount, &a.IsSingle)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// GetAlbums retrieves all albums ordered by title.
func (s *Storage) GetAlbums() ([]library.Album, error) {
	rows, err := s.db.Query(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE is_single = 0 ORDER BY title COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Album
	for rows.Next() {
		var a library.Album
		if err := rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.ArtistName, &a.Year, &a.CoverArtPath, &a.TrackCount, &a.Duration, &a.DiscCount, &a.IsSingle); err != nil {
			return nil, err
		}
		res = append(res, a)
	}
	return res, rows.Err()
}

// GetSingles retrieves all single releases.
func (s *Storage) GetSingles() ([]library.Album, error) {
	rows, err := s.db.Query(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE is_single = 1 ORDER BY title COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Album
	for rows.Next() {
		var a library.Album
		if err := rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.ArtistName, &a.Year, &a.CoverArtPath, &a.TrackCount, &a.Duration, &a.DiscCount, &a.IsSingle); err != nil {
			return nil, err
		}
		res = append(res, a)
	}
	return res, rows.Err()
}

// GetAlbumsByArtist retrieves albums for a specific artist.
func (s *Storage) GetAlbumsByArtist(artistID string) ([]library.Album, error) {
	rows, err := s.db.Query(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE artist_id = ? ORDER BY year DESC, title COLLATE NOCASE ASC`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Album
	for rows.Next() {
		var a library.Album
		if err := rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.ArtistName, &a.Year, &a.CoverArtPath, &a.TrackCount, &a.Duration, &a.DiscCount, &a.IsSingle); err != nil {
			return nil, err
		}
		res = append(res, a)
	}
	return res, rows.Err()
}

// UpsertTrack inserts or updates a track in the database.
func (s *Storage) UpsertTrack(t *library.Track) error {
	if t.ID == "" {
		t.ID = hashID("track", t.Path)
	}
	now := time.Now()

	_, err := s.db.Exec(`
		INSERT INTO tracks (
			id, path, title, artist_id, artist_name, album_id, album_title, album_artist,
			track_number, disc_number, year, duration, format, size, mod_time,
			cover_art_path, mb_track_id, mb_artist_id, mb_album_id, mb_release_group_id,
			is_single, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?
		) ON CONFLICT(path) DO UPDATE SET
			title = excluded.title,
			artist_id = excluded.artist_id,
			artist_name = excluded.artist_name,
			album_id = excluded.album_id,
			album_title = excluded.album_title,
			album_artist = excluded.album_artist,
			track_number = excluded.track_number,
			disc_number = excluded.disc_number,
			year = excluded.year,
			duration = excluded.duration,
			format = excluded.format,
			size = excluded.size,
			mod_time = excluded.mod_time,
			cover_art_path = excluded.cover_art_path,
			mb_track_id = excluded.mb_track_id,
			mb_artist_id = excluded.mb_artist_id,
			mb_album_id = excluded.mb_album_id,
			mb_release_group_id = excluded.mb_release_group_id,
			is_single = excluded.is_single,
			updated_at = excluded.updated_at
	`,
		t.ID, t.Path, t.Title, t.ArtistID, t.ArtistName, t.AlbumID, t.AlbumTitle, t.AlbumArtist,
		t.TrackNumber, t.DiscNumber, t.Year, t.Duration, t.Format, t.Size, t.ModTime,
		t.CoverArtPath, t.MusicBrainzTrackID, t.MusicBrainzArtistID, t.MusicBrainzAlbumID, t.MusicBrainzReleaseGroupID,
		t.IsSingle, now, now,
	)
	return err
}

// GetTrack retrieves a track by its ID.
func (s *Storage) GetTrack(id string) (*library.Track, error) {
	row := s.db.QueryRow(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks WHERE id = ?
	`, id)
	return scanTrack(row)
}

// GetTrackByPath retrieves a track by file path.
func (s *Storage) GetTrackByPath(path string) (*library.Track, error) {
	row := s.db.QueryRow(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks WHERE path = ?
	`, path)
	return scanTrack(row)
}

// GetTracks retrieves all tracks ordered by title.
func (s *Storage) GetTracks() ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks ORDER BY title COLLATE NOCASE ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetTracksByAlbum retrieves tracks belonging to an album sorted by disc and track number.
func (s *Storage) GetTracksByAlbum(albumID string) ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks WHERE album_id = ? ORDER BY disc_number ASC, track_number ASC, title ASC
	`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetTracksByArtist retrieves all tracks for an artist.
func (s *Storage) GetTracksByArtist(artistID string) ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks WHERE artist_id = ? ORDER BY year DESC, album_title ASC, track_number ASC
	`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetAllTrackPaths returns a map of file path -> mod_time for incremental scanning.
func (s *Storage) GetAllTrackPaths() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT path, mod_time FROM tracks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	m := make(map[string]int64)
	for rows.Next() {
		var p string
		var mt int64
		if err := rows.Scan(&p, &mt); err != nil {
			return nil, err
		}
		m[p] = mt
	}
	return m, rows.Err()
}

// DeleteTracksNotIn safely removes tracks that no longer exist on disk.
func (s *Storage) DeleteTracksNotIn(validPaths []string) error {
	if len(validPaths) == 0 {
		return nil
	}
	// Temporary table approach for safe parameterized deletion
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`CREATE TEMP TABLE temp_valid_paths (path TEXT PRIMARY KEY)`)
	if err != nil {
		return err
	}
	defer func() { _, _ = s.db.Exec(`DROP TABLE IF EXISTS temp_valid_paths`) }()

	stmt, err := tx.Prepare(`INSERT INTO temp_valid_paths (path) VALUES (?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, p := range validPaths {
		if _, err := stmt.Exec(p); err != nil {
			return err
		}
	}

	_, err = tx.Exec(`DELETE FROM tracks WHERE path NOT IN (SELECT path FROM temp_valid_paths)`)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// UpdateAlbumAndArtistCounts recomputes aggregated stats (tracks count, album count, duration).
func (s *Storage) UpdateAlbumAndArtistCounts() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Update albums stats
	_, err = tx.Exec(`
		UPDATE albums SET
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.album_id = albums.id),
			duration = (SELECT COALESCE(SUM(duration), 0) FROM tracks WHERE tracks.album_id = albums.id)
	`)
	if err != nil {
		return err
	}

	// Update artists stats
	_, err = tx.Exec(`
		UPDATE artists SET
			album_count = (SELECT COUNT(*) FROM albums WHERE albums.artist_id = artists.id),
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.artist_id = artists.id)
	`)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// Favorites management
func (s *Storage) ToggleFavorite(trackID string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT 1 FROM favorites WHERE track_id = ?`, trackID).Scan(&exists)
	if err == nil {
		_, err := s.db.Exec(`DELETE FROM favorites WHERE track_id = ?`, trackID)
		return false, err
	}
	_, err = s.db.Exec(`INSERT INTO favorites (track_id, added_at) VALUES (?, CURRENT_TIMESTAMP)`, trackID)
	return true, err
}

func (s *Storage) IsFavorite(trackID string) bool {
	var dummy int
	err := s.db.QueryRow(`SELECT 1 FROM favorites WHERE track_id = ?`, trackID).Scan(&dummy)
	return err == nil
}

func (s *Storage) GetFavorites() ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single
		FROM favorites f JOIN tracks t ON f.track_id = t.id
		ORDER BY f.added_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// Playlists
func (s *Storage) CreatePlaylist(name, description string) (*library.Playlist, error) {
	id := hashID("playlist", name)
	now := time.Now()
	_, err := s.db.Exec(`INSERT INTO playlists (id, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, id, name, description, now, now)
	if err != nil {
		return nil, err
	}
	return &library.Playlist{ID: id, Name: name, Description: description}, nil
}

func (s *Storage) GetPlaylists() ([]library.Playlist, error) {
	rows, err := s.db.Query(`
		SELECT p.id, p.name, COALESCE(p.description, ''), COUNT(pt.track_id)
		FROM playlists p LEFT JOIN playlist_tracks pt ON p.id = pt.playlist_id
		GROUP BY p.id ORDER BY p.name COLLATE NOCASE ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Playlist
	for rows.Next() {
		var p library.Playlist
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.TrackCount); err != nil {
			return nil, err
		}
		res = append(res, p)
	}
	return res, rows.Err()
}

func (s *Storage) AddTrackToPlaylist(playlistID, trackID string) error {
	var maxPos int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(position), 0) FROM playlist_tracks WHERE playlist_id = ?`, playlistID).Scan(&maxPos)
	id := hashID("pt", playlistID, trackID, fmt.Sprintf("%d", maxPos+1))
	_, err := s.db.Exec(`INSERT INTO playlist_tracks (id, playlist_id, track_id, position, added_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)`, id, playlistID, trackID, maxPos+1)
	return err
}

func (s *Storage) GetPlaylistTracks(playlistID string) ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single
		FROM playlist_tracks pt JOIN tracks t ON pt.track_id = t.id
		WHERE pt.playlist_id = ? ORDER BY pt.position ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// Scrobble Queue
func (s *Storage) EnqueueScrobble(entry *library.ScrobbleEntry) error {
	if entry.ID == "" {
		entry.ID = hashID("scrobble", entry.TrackID, fmt.Sprintf("%d", entry.ListenedAt))
	}
	now := time.Now()
	_, err := s.db.Exec(`
		INSERT INTO scrobble_queue (
			id, track_id, track_title, artist_name, album_title, duration,
			mb_track_id, mb_artist_id, mb_album_id, listened_at, status, retry_count, last_error, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, entry.TrackID, entry.TrackTitle, entry.ArtistName, entry.AlbumTitle, entry.Duration,
		entry.MusicBrainzTrackID, entry.MusicBrainzArtistID, entry.MusicBrainzAlbumID, entry.ListenedAt,
		string(entry.Status), entry.RetryCount, entry.LastError, now)
	return err
}

func (s *Storage) GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error) {
	rows, err := s.db.Query(`
		SELECT id, COALESCE(track_id, ''), track_title, artist_name, COALESCE(album_title, ''),
		       duration, COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''), COALESCE(mb_album_id, ''),
		       listened_at, status, retry_count, COALESCE(last_error, '')
		FROM scrobble_queue WHERE status IN ('pending', 'failed') AND retry_count < 10
		ORDER BY listened_at ASC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.ScrobbleEntry
	for rows.Next() {
		var e library.ScrobbleEntry
		var st string
		if err := rows.Scan(
			&e.ID, &e.TrackID, &e.TrackTitle, &e.ArtistName, &e.AlbumTitle,
			&e.Duration, &e.MusicBrainzTrackID, &e.MusicBrainzArtistID, &e.MusicBrainzAlbumID,
			&e.ListenedAt, &st, &e.RetryCount, &e.LastError,
		); err != nil {
			return nil, err
		}
		e.Status = library.ScrobbleStatus(st)
		res = append(res, e)
	}
	return res, rows.Err()
}

func (s *Storage) UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error {
	_, err := s.db.Exec(`
		UPDATE scrobble_queue SET
			status = ?,
			last_error = ?,
			retry_count = retry_count + CASE WHEN ? = 'failed' THEN 1 ELSE 0 END,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, string(status), lastErr, string(status), id)
	return err
}

// History
func (s *Storage) RecordPlayback(t *library.Track, durationListened float64) error {
	id := hashID("history", t.ID, fmt.Sprintf("%d", time.Now().UnixNano()))
	_, err := s.db.Exec(`
		INSERT INTO playback_history (id, track_id, track_title, artist_name, album_title, played_at, duration_listened)
		VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?)
	`, id, t.ID, t.Title, t.ArtistName, t.AlbumTitle, durationListened)
	return err
}

// Search performs a cross-entity search for artists, albums, tracks, and playlists.
func (s *Storage) Search(query string, limit int) ([]library.SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	pattern := "%" + query + "%"
	var results []library.SearchResult

	// 1. Search Artists
	artRows, err := s.db.Query(`SELECT id, name, album_count, track_count FROM artists WHERE name LIKE ? ORDER BY name ASC LIMIT ?`, pattern, limit)
	if err == nil {
		defer artRows.Close()
		for artRows.Next() {
			var a library.Artist
			if err := artRows.Scan(&a.ID, &a.Name, &a.AlbumCount, &a.TrackCount); err == nil {
				results = append(results, library.SearchResult{
					EntityType: "artist",
					EntityID:   a.ID,
					Title:      a.Name,
					Subtitle:   fmt.Sprintf("Artista • %d álbuns, %d faixas", a.AlbumCount, a.TrackCount),
					Artist:     &a,
				})
			}
		}
	}

	// 2. Search Albums
	albRows, err := s.db.Query(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE title LIKE ? OR artist_name LIKE ? ORDER BY title ASC LIMIT ?`, pattern, pattern, limit)
	if err == nil {
		defer albRows.Close()
		for albRows.Next() {
			var alb library.Album
			if err := albRows.Scan(&alb.ID, &alb.Title, &alb.ArtistID, &alb.ArtistName, &alb.Year, &alb.CoverArtPath, &alb.TrackCount, &alb.Duration, &alb.DiscCount, &alb.IsSingle); err == nil {
				results = append(results, library.SearchResult{
					EntityType: "album",
					EntityID:   alb.ID,
					Title:      alb.Title,
					Subtitle:   fmt.Sprintf("Álbum • %s (%d)", alb.ArtistName, alb.Year),
					Album:      &alb,
				})
			}
		}
	}

	// 3. Search Tracks
	trRows, err := s.db.Query(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single
		FROM tracks WHERE title LIKE ? OR artist_name LIKE ? OR album_title LIKE ? ORDER BY title ASC LIMIT ?
	`, pattern, pattern, pattern, limit)
	if err == nil {
		defer trRows.Close()
		tracks, _ := scanTracks(trRows)
		for _, t := range tracks {
			trackCopy := t
			results = append(results, library.SearchResult{
				EntityType: "track",
				EntityID:   t.ID,
				Title:      t.Title,
				Subtitle:   fmt.Sprintf("Faixa • %s — %s (%s)", t.ArtistName, t.AlbumTitle, library.FormatDuration(t.Duration)),
				Track:      &trackCopy,
			})
		}
	}

	return results, nil
}

func scanTrack(row interface{ Scan(...any) error }) (*library.Track, error) {
	var t library.Track
	err := row.Scan(
		&t.ID, &t.Path, &t.Title, &t.ArtistID, &t.ArtistName,
		&t.AlbumID, &t.AlbumTitle, &t.AlbumArtist,
		&t.TrackNumber, &t.DiscNumber, &t.Year, &t.Duration, &t.Format, &t.Size, &t.ModTime,
		&t.CoverArtPath, &t.MusicBrainzTrackID, &t.MusicBrainzArtistID,
		&t.MusicBrainzAlbumID, &t.MusicBrainzReleaseGroupID, &t.IsSingle,
	)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func scanTracks(rows *sql.Rows) ([]library.Track, error) {
	var res []library.Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		res = append(res, *t)
	}
	return res, rows.Err()
}
