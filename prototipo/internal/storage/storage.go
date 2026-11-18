package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"music/internal/subsonic"
)

// Storage handles local SQLite persistence and cover file caching.
type Storage struct {
	db       *sql.DB
	coverDir string
}

// Open initializes the SQLite database at dbPath and prepares coverDir.
func Open(dbPath string, coverDir string) (*Storage, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}
	if err := os.MkdirAll(coverDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create cover directory: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	s := &Storage{
		db:       db,
		coverDir: coverDir,
	}

	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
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

func (s *Storage) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS artists (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		album_count INTEGER DEFAULT 0,
		cover_art TEXT,
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS albums (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		artist_id TEXT,
		artist_name TEXT,
		year INTEGER,
		cover_art TEXT,
		song_count INTEGER DEFAULT 0,
		duration INTEGER DEFAULT 0,
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS songs (
		id TEXT PRIMARY KEY,
		album_id TEXT NOT NULL,
		title TEXT NOT NULL,
		artist TEXT,
		album TEXT,
		track INTEGER DEFAULT 0,
		duration INTEGER DEFAULT 0,
		year INTEGER DEFAULT 0,
		cover_art TEXT,
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS covers (
		id TEXT PRIMARY KEY,
		local_path TEXT NOT NULL,
		updated_at DATETIME NOT NULL
	);

	CREATE INDEX IF NOT EXISTS idx_albums_artist ON albums(artist_id);
	CREATE INDEX IF NOT EXISTS idx_songs_album ON songs(album_id);
	`
	_, err := s.db.Exec(schema)
	return err
}

// SaveArtists caches a list of artists.
func (s *Storage) SaveArtists(artists []subsonic.Artist) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO artists (id, name, album_count, cover_art, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			album_count = excluded.album_count,
			cover_art = excluded.cover_art,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now()
	for _, a := range artists {
		if _, err := stmt.Exec(a.ID, a.Name, a.AlbumCount, a.CoverArt, now); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// GetArtists retrieves cached artists ordered by name.
func (s *Storage) GetArtists() ([]subsonic.Artist, error) {
	rows, err := s.db.Query(`SELECT id, name, album_count, cover_art FROM artists ORDER BY name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artists []subsonic.Artist
	for rows.Next() {
		var a subsonic.Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.AlbumCount, &a.CoverArt); err != nil {
			return nil, err
		}
		artists = append(artists, a)
	}
	return artists, rows.Err()
}

// SaveAlbums caches albums for an artist.
func (s *Storage) SaveAlbums(artistID string, albums []subsonic.Album) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO albums (id, title, artist_id, artist_name, year, cover_art, song_count, duration, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = excluded.title,
			artist_id = excluded.artist_id,
			artist_name = excluded.artist_name,
			year = excluded.year,
			cover_art = excluded.cover_art,
			song_count = excluded.song_count,
			duration = excluded.duration,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now()
	for _, alb := range albums {
		if alb.ArtistID == "" {
			alb.ArtistID = artistID
		}
		if _, err := stmt.Exec(alb.ID, alb.Title, alb.ArtistID, alb.Artist, alb.Year, alb.CoverArt, alb.SongCount, alb.Duration, now); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// GetAlbumsByArtist retrieves cached albums for a given artist.
func (s *Storage) GetAlbumsByArtist(artistID string) ([]subsonic.Album, error) {
	rows, err := s.db.Query(`SELECT id, title, artist_id, artist_name, year, cover_art, song_count, duration FROM albums WHERE artist_id = ? ORDER BY year DESC, title ASC`, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var albums []subsonic.Album
	for rows.Next() {
		var alb subsonic.Album
		if err := rows.Scan(&alb.ID, &alb.Title, &alb.ArtistID, &alb.Artist, &alb.Year, &alb.CoverArt, &alb.SongCount, &alb.Duration); err != nil {
			return nil, err
		}
		albums = append(albums, alb)
	}
	return albums, rows.Err()
}

// SaveSongs caches songs for an album.
func (s *Storage) SaveSongs(albumID string, songs []subsonic.Song) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO songs (id, album_id, title, artist, album, track, duration, year, cover_art, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			album_id = excluded.album_id,
			title = excluded.title,
			artist = excluded.artist,
			album = excluded.album,
			track = excluded.track,
			duration = excluded.duration,
			year = excluded.year,
			cover_art = excluded.cover_art,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now()
	for _, song := range songs {
		if song.AlbumID == "" {
			song.AlbumID = albumID
		}
		if _, err := stmt.Exec(song.ID, song.AlbumID, song.Title, song.Artist, song.Album, song.Track, song.Duration, song.Year, song.CoverArt, now); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// GetSongsByAlbum retrieves songs for an album ordered by track number.
func (s *Storage) GetSongsByAlbum(albumID string) ([]subsonic.Song, error) {
	rows, err := s.db.Query(`SELECT id, album_id, title, artist, album, track, duration, year, cover_art FROM songs WHERE album_id = ? ORDER BY track ASC, title ASC`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var songs []subsonic.Song
	for rows.Next() {
		var sg subsonic.Song
		if err := rows.Scan(&sg.ID, &sg.AlbumID, &sg.Title, &sg.Artist, &sg.Album, &sg.Track, &sg.Duration, &sg.Year, &sg.CoverArt); err != nil {
			return nil, err
		}
		songs = append(songs, sg)
	}
	return songs, rows.Err()
}

// SaveCoverFile saves image data to the local cover directory and records the path in SQLite.
func (s *Storage) SaveCoverFile(coverID string, data []byte) (string, error) {
	filePath := filepath.Join(s.coverDir, fmt.Sprintf("%s.png", coverID))
	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return "", fmt.Errorf("failed to write cover file: %w", err)
	}

	_, err := s.db.Exec(`
		INSERT INTO covers (id, local_path, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			local_path = excluded.local_path,
			updated_at = excluded.updated_at
	`, coverID, filePath, time.Now())
	if err != nil {
		return "", fmt.Errorf("failed to record cover in database: %w", err)
	}

	return filePath, nil
}

// GetCoverPath retrieves the local path to the cached cover image if available.
func (s *Storage) GetCoverPath(coverID string) (string, bool) {
	var path string
	err := s.db.QueryRow(`SELECT local_path FROM covers WHERE id = ?`, coverID).Scan(&path)
	if err != nil || path == "" {
		return "", false
	}
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}
