package storage

import "fmt"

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
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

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
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("migration 6 failed on %q: %w", q, err)
			}
		}
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (6, CURRENT_TIMESTAMP);`); err != nil {
		return err
	}
	return tx.Commit()
}
