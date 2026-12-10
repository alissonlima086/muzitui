package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"music/internal/library"
	"music/internal/localfile"
)

// Storage handles local SQLite persistence, migrations, and full-text search.
type Storage struct {
	db      *sql.DB
	hasFTS5 bool
}

// Open initializes the SQLite database at dbPath, enabling WAL mode and foreign keys.
func Open(dbPath string) (*Storage, error) {
	dbPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve sqlite database path: %w", err)
	}
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect sqlite directory: %w", err)
	}
	if info.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("sqlite directory is writable by other users: %s", dir)
	}
	if err := prepareDatabaseFiles(dbPath); err != nil {
		return nil, err
	}

	dsn := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)",
	}).String()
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

// prepareDatabaseFiles establishes permissions before SQLite opens the database
// or recovers a journal left by an earlier process.
func prepareDatabaseFiles(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return fmt.Errorf("close new sqlite database: %w", err)
		}
	case !errors.Is(err, os.ErrExist):
		return fmt.Errorf("prepare sqlite database: %w", err)
	}
	for _, name := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if err := protectDatabaseFile(name); err != nil {
			return fmt.Errorf("protect sqlite file: %w", err)
		}
	}
	return nil
}

func protectDatabaseFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", path)
	}
	// Opening and closing a second descriptor can release SQLite's POSIX locks.
	if info.Mode().Perm() == 0600 {
		return nil
	}
	f, err := localfile.OpenRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chmod(0600)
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
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&currentVersion); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	if currentVersion < 1 {
		if err := s.applyMigration1(); err != nil {
			return err
		}
	}
	// Migration 1 originally used CREATE TABLE IF NOT EXISTS. Databases from
	// the pre-local-player prototype may therefore have version 1 recorded
	// while artists/albums still use the older, narrower schema.
	if err := s.ensureMigration1Compatibility(); err != nil {
		return err
	}
	if currentVersion < 2 {
		if err := s.applyMigration2(); err != nil {
			return err
		}
	}
	if currentVersion < 3 {
		if err := s.applyMigration3(); err != nil {
			return err
		}
	}
	if currentVersion < 4 {
		if err := s.applyMigration4(); err != nil {
			return err
		}
	}
	if currentVersion < 5 {
		if err := s.applyMigration5(); err != nil {
			return err
		}
	}

	// Test if FTS5 is available
	_, err = s.db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS _fts5_test USING fts5(col); DROP TABLE IF EXISTS _fts5_test;`)
	s.hasFTS5 = (err == nil)

	if currentVersion < 6 {
		if err := s.applyMigration6(); err != nil {
			return err
		}
	}
	var migration7Applied int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 7`).Scan(&migration7Applied)
	if migration7Applied == 0 {
		if err := s.applyMigration7(); err != nil {
			return err
		}
	}
	var migration8Applied int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 8`).Scan(&migration8Applied)
	if migration8Applied == 0 {
		if err := s.applyMigration8(); err != nil {
			return err
		}
	}
	var migration9Applied int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 9`).Scan(&migration9Applied)
	if migration9Applied == 0 {
		if err := s.applyMigration9(); err != nil {
			return err
		}
	}
	if err := s.verifySchema(); err != nil {
		return err
	}

	return nil
}

func (s *Storage) applyMigration9() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	queries := []string{
		`ALTER TABLE tracks ADD COLUMN fingerprint TEXT;`,
		`CREATE INDEX IF NOT EXISTS idx_tracks_fingerprint ON tracks(fingerprint);`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (9, CURRENT_TIMESTAMP);`,
	}
	for _, query := range queries {
		if _, err := tx.Exec(query); err != nil {
			return fmt.Errorf("migration 9 failed on %q: %w", query, err)
		}
	}
	return tx.Commit()
}

func (s *Storage) verifySchema() error {
	const currentSchemaVersion = 9
	rows, err := s.db.Query(`SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("schema verification failed: migration history: %w", err)
	}
	seenVersions := make(map[int]bool, currentSchemaVersion)
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			return fmt.Errorf("schema verification failed: migration version: %w", err)
		}
		seenVersions[version] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("schema verification failed: iterate migration history: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("schema verification failed: close migration history: %w", err)
	}
	for version := 1; version <= currentSchemaVersion; version++ {
		if !seenVersions[version] {
			return fmt.Errorf("schema verification failed: migration %d is missing", version)
		}
	}
	for version := range seenVersions {
		if version > currentSchemaVersion {
			return fmt.Errorf("database schema version %d is newer than supported version %d", version, currentSchemaVersion)
		}
	}

	required := map[string][]string{
		"tracks":            {"id", "path", "fingerprint", "duration", "is_available"},
		"artists":           {"id", "name", "track_count"},
		"albums":            {"id", "title", "artist_id", "duration"},
		"playback_history":  {"id", "session_id", "end_reason"},
		"scrobble_queue":    {"id", "status", "next_attempt_at", "session_id"},
		"schema_migrations": {"version", "applied_at"},
	}
	for table, columns := range required {
		for _, column := range columns {
			var count int
			query := fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name = ?", table)
			if err := s.db.QueryRow(query, column).Scan(&count); err != nil || count != 1 {
				return fmt.Errorf("schema verification failed: missing %s.%s", table, column)
			}
		}
	}
	var quickCheck string
	if err := s.db.QueryRow(`PRAGMA quick_check`).Scan(&quickCheck); err != nil {
		return fmt.Errorf("schema verification failed: quick_check: %w", err)
	}
	if quickCheck != "ok" {
		return fmt.Errorf("schema verification failed: quick_check=%q", quickCheck)
	}
	for _, index := range []string{"idx_tracks_fingerprint", "idx_scrobble_status", "idx_playback_history_track"} {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&count); err != nil || count != 1 {
			return fmt.Errorf("schema verification failed: missing index %s", index)
		}
	}
	rows, err = s.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("schema verification failed: foreign_key_check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("schema verification failed: foreign key violation detected")
	}
	return rows.Err()
}

func (s *Storage) applyMigration8() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	queries := []string{
		`ALTER TABLE scrobble_queue ADD COLUMN next_attempt_at DATETIME;`,
		`ALTER TABLE scrobble_queue ADD COLUMN error_kind TEXT;`,
		`ALTER TABLE scrobble_queue ADD COLUMN session_id TEXT;`,
		`ALTER TABLE playback_history ADD COLUMN session_id TEXT;`,
		`ALTER TABLE playback_history ADD COLUMN end_reason TEXT;`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_scrobble_session ON scrobble_queue(session_id) WHERE session_id IS NOT NULL;`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_history_session ON playback_history(session_id) WHERE session_id IS NOT NULL;`,
		`CREATE TABLE IF NOT EXISTS listenbrainz_diagnostics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME NOT NULL,
			level TEXT NOT NULL,
			event TEXT NOT NULL,
			message TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_lb_diagnostics_created ON listenbrainz_diagnostics(created_at DESC);`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (8, CURRENT_TIMESTAMP);`,
	}
	for _, query := range queries {
		if _, err := tx.Exec(query); err != nil {
			return fmt.Errorf("migration 8 failed on %q: %w", query, err)
		}
	}
	return tx.Commit()
}

// applyMigration7 removes metadata left by the former remote/Subsonic
// prototype. Only albums and artists with no indexed local tracks are removed;
// real library rows, including unavailable tracks, remain referenced and safe.
func (s *Storage) applyMigration7() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	queries := []string{
		`DELETE FROM albums WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.album_id = albums.id);`,
		`DELETE FROM artists
		 WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.artist_id = artists.id)
		   AND NOT EXISTS (SELECT 1 FROM albums WHERE albums.artist_id = artists.id);`,
		`DROP TABLE IF EXISTS songs;`,
		`DROP TABLE IF EXISTS covers;`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (7, CURRENT_TIMESTAMP);`,
	}
	for _, query := range queries {
		if _, err := tx.Exec(query); err != nil {
			return fmt.Errorf("migration 7 failed on %q: %w", query, err)
		}
	}
	return tx.Commit()
}

func (s *Storage) ensureMigration1Compatibility() error {
	columns := []struct {
		table      string
		name       string
		definition string
	}{
		{"artists", "track_count", "INTEGER DEFAULT 0"},
		{"artists", "created_at", "DATETIME"},
		{"albums", "cover_art_path", "TEXT"},
		{"albums", "track_count", "INTEGER DEFAULT 0"},
		{"albums", "disc_count", "INTEGER DEFAULT 1"},
		{"albums", "is_single", "BOOLEAN DEFAULT 0"},
		{"albums", "created_at", "DATETIME"},
	}
	for _, column := range columns {
		var count int
		query := fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name = ?", column.table)
		if err := s.db.QueryRow(query, column.name).Scan(&count); err != nil {
			return fmt.Errorf("inspect legacy %s schema: %w", column.table, err)
		}
		if count == 0 {
			alter := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", column.table, column.name, column.definition)
			if _, err := s.db.Exec(alter); err != nil {
				return fmt.Errorf("upgrade legacy %s.%s: %w", column.table, column.name, err)
			}
		}
	}

	// Preserve useful metadata from the former column names.
	var hasLegacyCover, hasLegacyCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('albums') WHERE name = 'cover_art'`).Scan(&hasLegacyCover)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('albums') WHERE name = 'song_count'`).Scan(&hasLegacyCount)
	if hasLegacyCover > 0 {
		_, _ = s.db.Exec(`UPDATE albums SET cover_art_path = COALESCE(cover_art_path, cover_art)`)
	}
	if hasLegacyCount > 0 {
		_, _ = s.db.Exec(`UPDATE albums SET track_count = CASE WHEN track_count = 0 THEN COALESCE(song_count, 0) ELSE track_count END`)
	}
	_, _ = s.db.Exec(`UPDATE artists SET created_at = COALESCE(created_at, updated_at, CURRENT_TIMESTAMP)`)
	_, _ = s.db.Exec(`UPDATE albums SET created_at = COALESCE(created_at, updated_at, CURRENT_TIMESTAMP)`)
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
			is_available BOOLEAN DEFAULT 1,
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
			track_id TEXT NOT NULL REFERENCES tracks(id),
			position INTEGER NOT NULL,
			added_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS favorites (
			track_id TEXT PRIMARY KEY REFERENCES tracks(id),
			added_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS playback_history (
			id TEXT PRIMARY KEY,
			track_id TEXT REFERENCES tracks(id) ON DELETE SET NULL,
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
		`CREATE INDEX IF NOT EXISTS idx_playback_history_track ON playback_history(track_id);`,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (1, CURRENT_TIMESTAMP);`,
	}

	for _, q := range queries {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migration query failed: %s: %w", q, err)
		}
	}

	return tx.Commit()
}

func (s *Storage) applyMigration2() error {
	if err := s.ConsolidateArtists(); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (2, CURRENT_TIMESTAMP);`)
	return err
}

func (s *Storage) applyMigration3() error {
	// Re-calculates and ensures album durations match tracks sum
	_, err := s.db.Exec(`
		UPDATE albums SET
			duration = (SELECT COALESCE(SUM(duration), 0) FROM tracks WHERE tracks.album_id = albums.id)
	`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (3, CURRENT_TIMESTAMP);`)
	return err
}

func (s *Storage) applyMigration4() error {
	_, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_playback_history_track ON playback_history(track_id);
		INSERT INTO schema_migrations (version, applied_at) VALUES (4, CURRENT_TIMESTAMP);
	`)
	return err
}

func (s *Storage) applyMigration5() error {
	// 1. Add is_available column to tracks if not present
	var hasCol int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tracks') WHERE name = 'is_available'`).Scan(&hasCol)
	if hasCol == 0 {
		_, err := s.db.Exec(`ALTER TABLE tracks ADD COLUMN is_available BOOLEAN DEFAULT 1`)
		if err != nil {
			return fmt.Errorf("migration 5: failed to add is_available column: %w", err)
		}
		_, _ = s.db.Exec(`UPDATE tracks SET is_available = 1 WHERE is_available IS NULL`)
	}

	// 2. Recreate tables to eliminate ON DELETE CASCADE referencing tracks(id)
	_, _ = s.db.Exec(`PRAGMA foreign_keys = OFF`)
	defer func() {
		_, _ = s.db.Exec(`PRAGMA foreign_keys = ON`)
	}()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	queries := []string{
		// favorites: no ON DELETE CASCADE
		`CREATE TABLE IF NOT EXISTS favorites_new (
			track_id TEXT PRIMARY KEY REFERENCES tracks(id),
			added_at DATETIME NOT NULL
		);`,
		`INSERT OR IGNORE INTO favorites_new SELECT track_id, added_at FROM favorites;`,
		`DROP TABLE favorites;`,
		`ALTER TABLE favorites_new RENAME TO favorites;`,

		// playlist_tracks: no ON DELETE CASCADE on track_id
		`CREATE TABLE IF NOT EXISTS playlist_tracks_new (
			id TEXT PRIMARY KEY,
			playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
			track_id TEXT NOT NULL REFERENCES tracks(id),
			position INTEGER NOT NULL,
			added_at DATETIME NOT NULL
		);`,
		`INSERT OR IGNORE INTO playlist_tracks_new SELECT id, playlist_id, track_id, position, added_at FROM playlist_tracks;`,
		`DROP TABLE playlist_tracks;`,
		`ALTER TABLE playlist_tracks_new RENAME TO playlist_tracks;`,

		// playback_history: ON DELETE SET NULL instead of ON DELETE CASCADE
		`CREATE TABLE IF NOT EXISTS playback_history_new (
			id TEXT PRIMARY KEY,
			track_id TEXT REFERENCES tracks(id) ON DELETE SET NULL,
			track_title TEXT NOT NULL,
			artist_name TEXT NOT NULL,
			album_title TEXT,
			played_at DATETIME NOT NULL,
			duration_listened REAL DEFAULT 0
		);`,
		`INSERT OR IGNORE INTO playback_history_new SELECT id, track_id, track_title, artist_name, album_title, played_at, duration_listened FROM playback_history;`,
		`DROP TABLE playback_history;`,
		`ALTER TABLE playback_history_new RENAME TO playback_history;`,
		`CREATE INDEX IF NOT EXISTS idx_playback_history_track ON playback_history(track_id);`,

		`INSERT INTO schema_migrations (version, applied_at) VALUES (5, CURRENT_TIMESTAMP);`,
	}

	for _, q := range queries {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migration 5 failed on %q: %w", q, err)
		}
	}

	return tx.Commit()
}

func (s *Storage) applyMigration6() error {
	if s.hasFTS5 {
		queries := []string{
			`CREATE VIRTUAL TABLE IF NOT EXISTS tracks_fts USING fts5(
				title,
				artist_name,
				album_title,
				content='tracks',
				content_rowid='rowid'
			);`,
			`CREATE TRIGGER IF NOT EXISTS tracks_ai AFTER INSERT ON tracks BEGIN
				INSERT INTO tracks_fts(rowid, title, artist_name, album_title) VALUES (new.rowid, new.title, new.artist_name, new.album_title);
			END;`,
			`CREATE TRIGGER IF NOT EXISTS tracks_ad AFTER DELETE ON tracks BEGIN
				INSERT INTO tracks_fts(tracks_fts, rowid, title, artist_name, album_title) VALUES('delete', old.rowid, old.title, old.artist_name, old.album_title);
			END;`,
			`CREATE TRIGGER IF NOT EXISTS tracks_au AFTER UPDATE ON tracks BEGIN
				INSERT INTO tracks_fts(tracks_fts, rowid, title, artist_name, album_title) VALUES('delete', old.rowid, old.title, old.artist_name, old.album_title);
				INSERT INTO tracks_fts(rowid, title, artist_name, album_title) VALUES (new.rowid, new.title, new.artist_name, new.album_title);
			END;`,
			`INSERT INTO tracks_fts(tracks_fts) VALUES('rebuild');`,
		}
		for _, q := range queries {
			if _, err := s.db.Exec(q); err != nil {
				return fmt.Errorf("migration 6 failed on %q: %w", q, err)
			}
		}
	}
	_, err := s.db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (6, CURRENT_TIMESTAMP);`)
	return err
}

func buildFTS5Query(query string) string {
	parts := strings.Fields(query)
	if len(parts) == 0 {
		return ""
	}
	var ftsTokens []string
	for _, p := range parts {
		cleaned := strings.Map(func(r rune) rune {
			if r == '"' || r == '*' || r == ':' || r == '(' || r == ')' || r == '^' || r == '{' || r == '}' {
				return -1
			}
			return r
		}, p)
		cleaned = strings.TrimSpace(cleaned)
		if cleaned != "" {
			ftsTokens = append(ftsTokens, `"`+cleaned+`"*`)
		}
	}
	return strings.Join(ftsTokens, " ")
}

func hashID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(strings.ToLower(strings.TrimSpace(p))))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// UpsertArtist creates or retrieves an artist by name, with support for inverted 2-word names.
func (s *Storage) UpsertArtist(name string) (*library.Artist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Desconhecido"
	}

	// 1. Direct case-insensitive match
	var existing library.Artist
	err := s.db.QueryRow(`SELECT id, name, album_count, track_count FROM artists WHERE name = ? COLLATE NOCASE`, name).
		Scan(&existing.ID, &existing.Name, &existing.AlbumCount, &existing.TrackCount)
	if err == nil {
		return &existing, nil
	}

	// 2. Inverted 2-word name match ("Calliope Mori" <-> "Mori Calliope")
	words := strings.Fields(name)
	if len(words) == 2 {
		reversed := words[1] + " " + words[0]
		err = s.db.QueryRow(`SELECT id, name, album_count, track_count FROM artists WHERE name = ? COLLATE NOCASE`, reversed).
			Scan(&existing.ID, &existing.Name, &existing.AlbumCount, &existing.TrackCount)
		if err == nil {
			return &existing, nil
		}
	}

	id := hashID("artist", name)
	now := time.Now()

	_, err = s.db.Exec(`
		INSERT INTO artists (id, name, created_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET updated_at = excluded.updated_at
	`, id, name, now, now)
	if err != nil {
		return nil, err
	}

	return s.GetArtist(id)
}

// ConsolidateArtists cleans up fragmented artists (features/collaborations and inverted names)
// by re-associating tracks and albums with their primary canonical artist and merging duplicate albums.
func (s *Storage) ConsolidateArtists() error {
	type ArtistEntry struct {
		ID   string
		Name string
	}

	rows, err := s.db.Query("SELECT id, name FROM artists ORDER BY name")
	if err != nil {
		return err
	}
	var artists []ArtistEntry
	for rows.Next() {
		var a ArtistEntry
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			rows.Close()
			return err
		}
		artists = append(artists, a)
	}
	rows.Close()

	for _, a := range artists {
		canonicalName := s.getCanonicalArtistName(a.Name)
		if canonicalName == a.Name {
			continue
		}

		canonicalArtist, err := s.UpsertArtist(canonicalName)
		if err != nil {
			continue
		}
		targetID := canonicalArtist.ID
		if targetID == a.ID {
			continue
		}

		// 1. Reassign tracks to canonical artist
		_, _ = s.db.Exec("UPDATE tracks SET artist_id = ? WHERE artist_id = ?", targetID, a.ID)

		// 2. Reassign albums or merge duplicates
		albumRows, err := s.db.Query("SELECT id, title FROM albums WHERE artist_id = ?", a.ID)
		if err == nil {
			type Alb struct{ id, title string }
			var toMove []Alb
			for albumRows.Next() {
				var alb Alb
				_ = albumRows.Scan(&alb.id, &alb.title)
				toMove = append(toMove, alb)
			}
			albumRows.Close()

			for _, alb := range toMove {
				var existingAlbumID string
				err := s.db.QueryRow("SELECT id FROM albums WHERE artist_id = ? AND title = ?", targetID, alb.title).Scan(&existingAlbumID)
				if err == nil && existingAlbumID != alb.id {
					// Duplicate album exists! Point tracks to existingAlbumID and delete alb.id
					_, _ = s.db.Exec("UPDATE tracks SET album_id = ? WHERE album_id = ?", existingAlbumID, alb.id)
					_, _ = s.db.Exec("DELETE FROM albums WHERE id = ?", alb.id)
				} else {
					_, _ = s.db.Exec("UPDATE albums SET artist_id = ?, artist_name = ? WHERE id = ?", targetID, canonicalName, alb.id)
				}
			}
		}

		// 3. Delete old fragmented artist
		_, _ = s.db.Exec("DELETE FROM artists WHERE id = ?", a.ID)
	}

	return s.UpdateAlbumAndArtistCounts()
}

func (s *Storage) getCanonicalArtistName(raw string) string {
	primary := library.DeterminePrimaryArtist("", raw)
	words := strings.Fields(primary)
	if len(words) == 2 {
		reversed := words[1] + " " + words[0]
		var revID string
		err := s.db.QueryRow("SELECT id FROM artists WHERE name = ? COLLATE NOCASE", reversed).Scan(&revID)
		if err == nil {
			var cPrimary, cReversed int
			_ = s.db.QueryRow("SELECT COUNT(*) FROM tracks WHERE artist_name = ?", primary).Scan(&cPrimary)
			_ = s.db.QueryRow("SELECT COUNT(*) FROM tracks WHERE artist_name = ?", reversed).Scan(&cReversed)
			if cReversed > cPrimary {
				return reversed
			}
		}
	}
	return primary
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
	var existingID string
	if err := s.db.QueryRow(`SELECT id FROM albums WHERE title = ? AND artist_id = ? LIMIT 1`, title, artistID).Scan(&existingID); err == nil {
		_, err = s.db.Exec(`UPDATE albums SET artist_name = ?, year = CASE WHEN ? > 0 THEN ? ELSE year END,
			cover_art_path = CASE WHEN ? != '' THEN ? ELSE cover_art_path END, is_single = ?, updated_at = ? WHERE id = ?`,
			artistName, year, year, coverPath, coverPath, isSingle, now, existingID)
		if err != nil {
			return nil, err
		}
		return s.GetAlbum(existingID)
	}

	_, err := s.db.Exec(`
		INSERT INTO albums (id, title, artist_id, artist_name, year, cover_art_path, is_single, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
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
	return upsertTrack(s.db, t)
}

type sqlExecer interface {
	Exec(query string, args ...interface{}) (sql.Result, error)
}

func upsertTrack(exec sqlExecer, t *library.Track) error {
	if t.ID == "" {
		switch {
		case t.MusicBrainzTrackID != "":
			t.ID = hashID("track-mbid", t.MusicBrainzTrackID)
		case t.Fingerprint != "":
			t.ID = hashID("track-content", t.Fingerprint)
		default:
			t.ID = hashID("track", t.Path)
		}
	}
	now := time.Now()

	_, err := exec.Exec(`
		INSERT INTO tracks (
			id, path, fingerprint, title, artist_id, artist_name, album_id, album_title, album_artist,
			track_number, disc_number, year, duration, format, size, mod_time,
			cover_art_path, mb_track_id, mb_artist_id, mb_album_id, mb_release_group_id,
			is_single, is_available, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, 1, ?, ?
		) ON CONFLICT(id) DO UPDATE SET
			path = excluded.path,
			fingerprint = excluded.fingerprint,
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
			is_available = 1,
			updated_at = excluded.updated_at
		ON CONFLICT(path) DO UPDATE SET
			fingerprint = excluded.fingerprint,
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
			is_available = 1,
			updated_at = excluded.updated_at
	`,
		t.ID, t.Path, nullableString(t.Fingerprint), t.Title, t.ArtistID, t.ArtistName, t.AlbumID, t.AlbumTitle, t.AlbumArtist,
		t.TrackNumber, t.DiscNumber, t.Year, t.Duration, t.Format, t.Size, t.ModTime,
		t.CoverArtPath, t.MusicBrainzTrackID, t.MusicBrainzArtistID, t.MusicBrainzAlbumID, t.MusicBrainzReleaseGroupID,
		t.IsSingle, now, now,
	)
	return err
}

// ApplyScanBatch atomically applies a bounded set of parsed tracks. A failed
// item rolls back its whole batch instead of leaving artist/album counters and
// track metadata in a partially related state.
func (s *Storage) ApplyScanBatch(tracks []*library.Track) error {
	if len(tracks) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	for _, track := range tracks {
		if track == nil {
			continue
		}
		primaryArtist := library.DeterminePrimaryArtist(track.AlbumArtist, track.ArtistName)
		artistID := ""
		canonicalArtist := primaryArtist
		err := tx.QueryRow(`SELECT id, name FROM artists WHERE name = ? COLLATE NOCASE`, primaryArtist).Scan(&artistID, &canonicalArtist)
		if err == sql.ErrNoRows {
			words := strings.Fields(primaryArtist)
			if len(words) == 2 {
				reversed := words[1] + " " + words[0]
				err = tx.QueryRow(`SELECT id, name FROM artists WHERE name = ? COLLATE NOCASE`, reversed).Scan(&artistID, &canonicalArtist)
			}
		}
		if err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("find artist %q: %w", primaryArtist, err)
		}
		if artistID == "" {
			artistID = hashID("artist", primaryArtist)
			canonicalArtist = primaryArtist
		}
		if _, err := tx.Exec(`
			INSERT INTO artists (id, name, album_count, track_count, created_at, updated_at)
			VALUES (?, ?, 0, 0, ?, ?)
			ON CONFLICT(id) DO UPDATE SET updated_at = excluded.updated_at
		`, artistID, canonicalArtist, now, now); err != nil {
			return fmt.Errorf("upsert artist %q: %w", primaryArtist, err)
		}
		track.ArtistID = artistID
		albumID := hashID("album", artistID, track.AlbumTitle)
		if _, err := tx.Exec(`
			INSERT INTO albums (
				id, title, artist_id, artist_name, year, cover_art_path,
				track_count, duration, disc_count, is_single, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, 0, 0, 1, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				year = CASE WHEN excluded.year > 0 THEN excluded.year ELSE albums.year END,
				cover_art_path = CASE WHEN excluded.cover_art_path != '' THEN excluded.cover_art_path ELSE albums.cover_art_path END,
				is_single = excluded.is_single,
				updated_at = excluded.updated_at
		`, albumID, track.AlbumTitle, artistID, canonicalArtist, track.Year, track.CoverArtPath, track.IsSingle, now, now); err != nil {
			return fmt.Errorf("upsert album %q: %w", track.AlbumTitle, err)
		}
		track.AlbumID = albumID
		if err := upsertTrack(tx, track); err != nil {
			return fmt.Errorf("upsert track %q: %w", track.Path, err)
		}
	}
	return tx.Commit()
}

// GetTrack retrieves a track by its ID.
func (s *Storage) GetTrack(id string) (*library.Track, error) {
	row := s.db.QueryRow(`
		SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		       track_number, disc_number, year, duration, format, size, mod_time,
		       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		       COALESCE(is_available, 1), COALESCE(fingerprint, '')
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
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		       COALESCE(is_available, 1), COALESCE(fingerprint, '')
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
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		       COALESCE(is_available, 1), COALESCE(fingerprint, '')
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
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		       COALESCE(is_available, 1), COALESCE(fingerprint, '')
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
		       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		       COALESCE(is_available, 1), COALESCE(fingerprint, '')
		FROM tracks WHERE artist_id = ? ORDER BY year DESC, album_title ASC, track_number ASC
	`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetAllTrackPaths returns a map of file path -> TrackFileInfo for incremental scanning.
func (s *Storage) GetAllTrackPaths() (map[string]library.TrackFileInfo, error) {
	rows, err := s.db.Query(`SELECT id, path, COALESCE(fingerprint, ''), COALESCE(mb_track_id, ''), mod_time, size FROM tracks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	m := make(map[string]library.TrackFileInfo)
	for rows.Next() {
		var p string
		var info library.TrackFileInfo
		if err := rows.Scan(&info.ID, &p, &info.Fingerprint, &info.MusicBrainzTrackID, &info.ModTime, &info.Size); err != nil {
			return nil, err
		}
		m[p] = info
	}
	return m, rows.Err()
}

// SyncTrackAvailability safely updates the is_available status for tracks.
// Tracks in validPaths are marked as available (1).
// Tracks whose paths are not in validPaths are marked as unavailable (0).
// User data (playlists, favorites, playback history) is preserved.
func (s *Storage) SyncTrackAvailability(validPaths []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`CREATE TEMP TABLE temp_valid_paths (path TEXT PRIMARY KEY)`)
	if err != nil {
		return err
	}

	if len(validPaths) > 0 {
		stmt, err := tx.Prepare(`INSERT OR IGNORE INTO temp_valid_paths (path) VALUES (?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, p := range validPaths {
			if _, err := stmt.Exec(p); err != nil {
				return err
			}
		}

		// 1. Mark found tracks as available
		_, err = tx.Exec(`UPDATE tracks SET is_available = 1 WHERE path IN (SELECT path FROM temp_valid_paths) AND is_available != 1`)
		if err != nil {
			return err
		}
	}

	// 2. Mark missing tracks as unavailable
	_, err = tx.Exec(`UPDATE tracks SET is_available = 0 WHERE path NOT IN (SELECT path FROM temp_valid_paths) AND is_available != 0`)
	if err != nil {
		return err
	}

	if _, err := tx.Exec(`DROP TABLE temp_valid_paths`); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteTracksNotIn delegates to SyncTrackAvailability to avoid permanent data loss.
func (s *Storage) DeleteTracksNotIn(validPaths []string) error {
	return s.SyncTrackAvailability(validPaths)
}

// FinalizeScan atomically reconciles availability and all aggregate counters.
func (s *Storage) FinalizeScan(validPaths []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`CREATE TEMP TABLE temp_scan_valid_paths (path TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO temp_scan_valid_paths (path) VALUES (?)`)
	if err != nil {
		return err
	}
	for _, path := range validPaths {
		if _, err := stmt.Exec(path); err != nil {
			stmt.Close()
			return err
		}
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tracks SET is_available = CASE WHEN path IN (SELECT path FROM temp_scan_valid_paths) THEN 1 ELSE 0 END`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE albums SET
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.album_id = albums.id),
			duration = (SELECT COALESCE(SUM(duration), 0) FROM tracks WHERE tracks.album_id = albums.id)
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE artists SET
			album_count = (SELECT COUNT(*) FROM albums WHERE albums.artist_id = artists.id),
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.artist_id = artists.id)
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE temp_scan_valid_paths`); err != nil {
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

// GetFavoriteIDs returns a map set of all track IDs currently marked as favorites.
func (s *Storage) GetFavoriteIDs() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT track_id FROM favorites`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	favs := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			favs[id] = true
		}
	}
	return favs, nil
}

func (s *Storage) GetFavorites() ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single,
		       COALESCE(t.is_available, 1), COALESCE(t.fingerprint, '')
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
	var exists int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, playlistID, trackID).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	var maxPos int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(position), 0) FROM playlist_tracks WHERE playlist_id = ?`, playlistID).Scan(&maxPos)
	id := hashID("pt", playlistID, trackID, fmt.Sprintf("%d", maxPos+1))
	_, err := s.db.Exec(`INSERT INTO playlist_tracks (id, playlist_id, track_id, position, added_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)`, id, playlistID, trackID, maxPos+1)
	return err
}

func (s *Storage) FindPlaylistByName(name string) (*library.Playlist, error) {
	var p library.Playlist
	err := s.db.QueryRow(`
		SELECT p.id, p.name, COALESCE(p.description, ''), COUNT(pt.track_id)
		FROM playlists p LEFT JOIN playlist_tracks pt ON p.id = pt.playlist_id
		WHERE p.name = ? COLLATE NOCASE GROUP BY p.id
	`, strings.TrimSpace(name)).Scan(&p.ID, &p.Name, &p.Description, &p.TrackCount)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Storage) RenamePlaylist(playlistID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("playlist name is required")
	}
	result, err := s.db.Exec(`UPDATE playlists SET name = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, name, playlistID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Storage) DeletePlaylist(playlistID string) error {
	result, err := s.db.Exec(`DELETE FROM playlists WHERE id = ?`, playlistID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Storage) RemoveTrackFromPlaylist(playlistID, trackID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, playlistID, trackID); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id FROM playlist_tracks WHERE playlist_id = ? ORDER BY position, added_at`, playlistID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE playlist_tracks SET position = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE playlists SET updated_at = CURRENT_TIMESTAMP WHERE id = ?`, playlistID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Storage) GetPlaylistTracks(playlistID string) ([]library.Track, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single,
		       COALESCE(t.is_available, 1), COALESCE(t.fingerprint, '')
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
			mb_track_id, mb_artist_id, mb_album_id, listened_at, status, retry_count, last_error, updated_at, session_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, entry.TrackID, entry.TrackTitle, entry.ArtistName, entry.AlbumTitle, entry.Duration,
		entry.MusicBrainzTrackID, entry.MusicBrainzArtistID, entry.MusicBrainzAlbumID, entry.ListenedAt,
		string(entry.Status), entry.RetryCount, entry.LastError, now, nullableString(entry.SessionID))
	return err
}

func (s *Storage) GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error) {
	rows, err := s.db.Query(`
		SELECT id, COALESCE(track_id, ''), track_title, artist_name, COALESCE(album_title, ''),
		       duration, COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''), COALESCE(mb_album_id, ''),
		       listened_at, status, retry_count, COALESCE(last_error, ''), COALESCE(session_id, '')
		FROM scrobble_queue
		WHERE status = 'pending'
		   OR (status = 'failed' AND retry_count < 15 AND
		       ((next_attempt_at IS NOT NULL AND next_attempt_at <= CURRENT_TIMESTAMP) OR
		       (next_attempt_at IS NULL AND (strftime('%s', 'now') - strftime('%s', updated_at)) >= CASE
		           WHEN retry_count <= 1 THEN 60
		           WHEN retry_count = 2 THEN 300
		           WHEN retry_count = 3 THEN 900
		           WHEN retry_count = 4 THEN 1800
		           WHEN retry_count = 5 THEN 3600
		           WHEN retry_count = 6 THEN 7200
		           WHEN retry_count = 7 THEN 14400
		           ELSE 28800
		       END)
		       )
		   )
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
			&e.ListenedAt, &st, &e.RetryCount, &e.LastError, &e.SessionID,
		); err != nil {
			return nil, err
		}
		e.Status = library.ScrobbleStatus(st)
		res = append(res, e)
	}
	return res, rows.Err()
}

func nullableString(value string) interface{} {
	if value == "" {
		return nil
	}
	return value
}

// MarkScrobbleSubmitting claims an entry before the remote request. A process
// crash after acceptance therefore cannot silently turn into an automatic duplicate.
func (s *Storage) MarkScrobbleSubmitting(id string) error {
	res, err := s.db.Exec(`UPDATE scrobble_queue SET status = 'submitting', updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status IN ('pending', 'failed')`, id)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fmt.Errorf("scrobble %s could not be claimed", id)
	}
	return nil
}

func (s *Storage) MarkScrobbleFailure(id string, kind string, lastErr string, nextAttempt time.Time, permanent bool) error {
	status := library.ScrobbleStatusFailed
	if permanent {
		status = library.ScrobbleStatusPermanent
	}
	_, err := s.db.Exec(`
		UPDATE scrobble_queue SET status = ?, last_error = ?, error_kind = ?,
			retry_count = retry_count + 1, next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = 'submitting'
	`, string(status), lastErr, kind, nextAttempt, id)
	return err
}

func (s *Storage) UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error {
	_, err := s.db.Exec(`
		UPDATE scrobble_queue SET
			status = ?,
			last_error = ?,
			retry_count = retry_count + CASE WHEN ? = 'failed' THEN 1 ELSE 0 END,
			next_attempt_at = CASE WHEN ? = 'sent' THEN NULL ELSE next_attempt_at END,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, string(status), lastErr, string(status), string(status), id)
	return err
}

func (s *Storage) GetPendingScrobblesCount() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM scrobble_queue WHERE status IN ('pending', 'failed') AND retry_count < 15`).Scan(&count)
	return count, err
}

// ResetFailedScrobbles resets all failed scrobbles back to pending so they can be retried immediately.
func (s *Storage) ResetFailedScrobbles() (int64, error) {
	res, err := s.db.Exec(`
		UPDATE scrobble_queue SET
			status = 'pending',
			retry_count = 0,
			last_error = '',
			updated_at = CURRENT_TIMESTAMP
		WHERE status IN ('failed', 'permanent')
	`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RecordPlaybackSession persists the terminal state of a playback exactly once.
func (s *Storage) RecordPlaybackSession(session library.PlaybackSession) error {
	if session.ID == "" {
		return fmt.Errorf("playback session id is required")
	}
	playedAt := time.Unix(session.StartedAt, 0)
	if session.StartedAt <= 0 {
		playedAt = time.Now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO playback_history (
			id, track_id, track_title, artist_name, album_title, played_at,
			duration_listened, session_id, end_reason
		) VALUES (?, (SELECT id FROM tracks WHERE id = ?), ?, ?, ?, ?, ?, ?, ?)
	`, hashID("history-session", session.ID), session.Track.ID, session.Track.Title,
		session.Track.ArtistName, session.Track.AlbumTitle, playedAt,
		session.DurationListened, session.ID, session.EndReason); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playback_history SET duration_listened = MAX(duration_listened, ?), end_reason = ? WHERE session_id = ?`, session.DurationListened, session.EndReason, session.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordListenBrainzDiagnostic retains a bounded, token-free operational trail.
func (s *Storage) RecordListenBrainzDiagnostic(level, event, message string) error {
	if len(message) > 4096 {
		message = message[:4096]
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO listenbrainz_diagnostics (created_at, level, event, message) VALUES (CURRENT_TIMESTAMP, ?, ?, ?)`, level, event, message); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM listenbrainz_diagnostics WHERE id NOT IN (SELECT id FROM listenbrainz_diagnostics ORDER BY id DESC LIMIT 200)`); err != nil {
		return err
	}
	return tx.Commit()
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

// GetMostPlayedTracks returns the top played tracks ordered by playback count and recency.
func (s *Storage) GetMostPlayedTracks(limit int) ([]library.Track, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := s.db.Query(`
		SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single,
		       COALESCE(t.is_available, 1), COALESCE(t.fingerprint, ''),
		       COUNT(ph.id) AS play_count
		FROM playback_history ph
		JOIN tracks t ON ph.track_id = t.id
		GROUP BY ph.track_id
		ORDER BY play_count DESC, MAX(ph.played_at) DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []library.Track
	for rows.Next() {
		var t library.Track
		err := rows.Scan(
			&t.ID, &t.Path, &t.Title, &t.ArtistID, &t.ArtistName,
			&t.AlbumID, &t.AlbumTitle, &t.AlbumArtist,
			&t.TrackNumber, &t.DiscNumber, &t.Year, &t.Duration, &t.Format, &t.Size, &t.ModTime,
			&t.CoverArtPath, &t.MusicBrainzTrackID, &t.MusicBrainzArtistID,
			&t.MusicBrainzAlbumID, &t.MusicBrainzReleaseGroupID, &t.IsSingle,
			&t.IsAvailable, &t.Fingerprint,
			&t.PlayCount,
		)
		if err != nil {
			return nil, err
		}
		res = append(res, t)
	}
	return res, rows.Err()
}

// Search performs a cross-entity search for artists, albums, tracks, and playlists.
func (s *Storage) Search(query string, limit int) ([]library.SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	pattern := "%" + query + "%"
	var results []library.SearchResult

	// 1. Search Artists
	artRows, err := s.db.Query(`SELECT id, name, album_count, track_count FROM artists WHERE name LIKE ? ORDER BY name ASC LIMIT ?`, pattern, limit-len(results))
	if err != nil {
		return nil, fmt.Errorf("search artists: %w", err)
	}
	for artRows.Next() {
		var a library.Artist
		if err := artRows.Scan(&a.ID, &a.Name, &a.AlbumCount, &a.TrackCount); err != nil {
			artRows.Close()
			return nil, fmt.Errorf("scan artist search result: %w", err)
		}
		results = append(results, library.SearchResult{
			EntityType: "artist", EntityID: a.ID, Title: a.Name,
			Artist: &a,
		})
	}
	if err := artRows.Err(); err != nil {
		artRows.Close()
		return nil, fmt.Errorf("iterate artist search results: %w", err)
	}
	artRows.Close()
	if len(results) >= limit {
		return results, nil
	}

	// 2. Search Albums
	albRows, err := s.db.Query(`SELECT id, title, artist_id, COALESCE(artist_name, ''), year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single FROM albums WHERE title LIKE ? OR artist_name LIKE ? ORDER BY title ASC LIMIT ?`, pattern, pattern, limit-len(results))
	if err != nil {
		return nil, fmt.Errorf("search albums: %w", err)
	}
	for albRows.Next() {
		var alb library.Album
		if err := albRows.Scan(&alb.ID, &alb.Title, &alb.ArtistID, &alb.ArtistName, &alb.Year, &alb.CoverArtPath, &alb.TrackCount, &alb.Duration, &alb.DiscCount, &alb.IsSingle); err != nil {
			albRows.Close()
			return nil, fmt.Errorf("scan album search result: %w", err)
		}
		results = append(results, library.SearchResult{
			EntityType: "album", EntityID: alb.ID, Title: alb.Title,
			Album: &alb,
		})
	}
	if err := albRows.Err(); err != nil {
		albRows.Close()
		return nil, fmt.Errorf("iterate album search results: %w", err)
	}
	albRows.Close()
	if len(results) >= limit {
		return results, nil
	}

	// 3. Search Playlists
	plRows, err := s.db.Query(`
		SELECT p.id, p.name, COALESCE(p.description, ''), COUNT(pt.track_id)
		FROM playlists p LEFT JOIN playlist_tracks pt ON p.id = pt.playlist_id
		WHERE p.name LIKE ?
		GROUP BY p.id ORDER BY p.name COLLATE NOCASE ASC LIMIT ?
	`, pattern, limit-len(results))
	if err != nil {
		return nil, fmt.Errorf("search playlists: %w", err)
	}
	for plRows.Next() {
		var pl library.Playlist
		if err := plRows.Scan(&pl.ID, &pl.Name, &pl.Description, &pl.TrackCount); err != nil {
			plRows.Close()
			return nil, fmt.Errorf("scan playlist search result: %w", err)
		}
		plCopy := pl
		results = append(results, library.SearchResult{
			EntityType: "playlist", EntityID: pl.ID, Title: pl.Name,
			Playlist: &plCopy,
		})
	}
	if err := plRows.Err(); err != nil {
		plRows.Close()
		return nil, fmt.Errorf("iterate playlist search results: %w", err)
	}
	plRows.Close()
	if len(results) >= limit {
		return results, nil
	}

	// 4. Search Tracks (FTS5 with LIKE fallback)
	var tracks []library.Track
	var ftsSuccess bool
	if s.hasFTS5 {
		ftsQuery := buildFTS5Query(query)
		if ftsQuery != "" {
			ftsRows, err := s.db.Query(`
				SELECT t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
				       COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
				       t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
				       COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
				       COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single,
				       COALESCE(t.is_available, 1), COALESCE(t.fingerprint, '')
				FROM tracks t
				JOIN tracks_fts fts ON fts.rowid = t.rowid
				WHERE tracks_fts MATCH ?
				ORDER BY rank
				LIMIT ?
			`, ftsQuery, limit-len(results))
			if err != nil {
				return nil, fmt.Errorf("search tracks with FTS: %w", err)
			}
			trList, trErr := scanTracks(ftsRows)
			ftsRows.Close()
			if trErr != nil {
				return nil, fmt.Errorf("scan FTS track results: %w", trErr)
			}
			if len(trList) > 0 {
				tracks = trList
				ftsSuccess = true
			}
		}
	}

	if !ftsSuccess {
		trRows, err := s.db.Query(`
			SELECT id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
			       COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
			       track_number, disc_number, year, duration, format, size, mod_time,
			       COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
			       COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
			       COALESCE(is_available, 1), COALESCE(fingerprint, '')
			FROM tracks WHERE title LIKE ? OR artist_name LIKE ? OR album_title LIKE ? ORDER BY title ASC LIMIT ?
		`, pattern, pattern, pattern, limit-len(results))
		if err != nil {
			return nil, fmt.Errorf("search tracks with LIKE: %w", err)
		}
		tracks, err = scanTracks(trRows)
		trRows.Close()
		if err != nil {
			return nil, fmt.Errorf("scan track search results: %w", err)
		}
	}

	for _, t := range tracks {
		if len(results) >= limit {
			break
		}
		trackCopy := t
		results = append(results, library.SearchResult{
			EntityType: "track",
			EntityID:   t.ID,
			Title:      t.Title,
			Track:      &trackCopy,
		})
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
		&t.IsAvailable, &t.Fingerprint,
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
