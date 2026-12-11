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

	_ "modernc.org/sqlite"

	"music/internal/localfile"
)

// Storage handles local SQLite persistence, migrations, and full-text search.
type Storage struct {
	db      *sql.DB
	hasFTS5 bool
}

type sqlQuerier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

const (
	trackSelectColumns = `id, path, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		COALESCE(album_id, ''), COALESCE(album_title, ''), COALESCE(album_artist, ''),
		track_number, disc_number, year, duration, format, size, mod_time,
		COALESCE(cover_art_path, ''), COALESCE(mb_track_id, ''), COALESCE(mb_artist_id, ''),
		COALESCE(mb_album_id, ''), COALESCE(mb_release_group_id, ''), is_single,
		COALESCE(is_available, 1), COALESCE(fingerprint, '')`

	trackSelectColumnsAliased = `t.id, t.path, t.title, COALESCE(t.artist_id, ''), COALESCE(t.artist_name, ''),
		COALESCE(t.album_id, ''), COALESCE(t.album_title, ''), COALESCE(t.album_artist, ''),
		t.track_number, t.disc_number, t.year, t.duration, t.format, t.size, t.mod_time,
		COALESCE(t.cover_art_path, ''), COALESCE(t.mb_track_id, ''), COALESCE(t.mb_artist_id, ''),
		COALESCE(t.mb_album_id, ''), COALESCE(t.mb_release_group_id, ''), t.is_single,
		COALESCE(t.is_available, 1), COALESCE(t.fingerprint, '')`
)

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

func hashID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(strings.ToLower(strings.TrimSpace(p))))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func nullableString(value string) interface{} {
	if value == "" {
		return nil
	}
	return value
}
