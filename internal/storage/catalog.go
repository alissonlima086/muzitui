package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"music/internal/library"
)

const (
	albumSelectColumns = `id, title, COALESCE(artist_id, ''), COALESCE(artist_name, ''),
		year, COALESCE(cover_art_path, ''), track_count, duration, disc_count, is_single`

	albumSelectColumnsAliased = `a.id, a.title, COALESCE(a.artist_id, ''), COALESCE(a.artist_name, ''),
		a.year, COALESCE(a.cover_art_path, ''), a.track_count, a.duration, a.disc_count, a.is_single`
)

func (s *Storage) tableExists(tableName string) bool {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tableName).Scan(&count)
	return err == nil && count > 0
}

func columnExistsTx(q sqlQuerier, tableName, colName string) bool {
	var count int
	err := q.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name = ?", tableName), colName).Scan(&count)
	return err == nil && count > 0
}

func (s *Storage) columnExists(tableName, colName string) bool {
	return columnExistsTx(s.db, tableName, colName)
}

func upsertArtistTx(q sqlQuerier, name string, now time.Time) (id, canonicalName string, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Desconhecido"
	}

	// 1. Direct case-insensitive match
	err = q.QueryRow(`SELECT id, name FROM artists WHERE name = ? COLLATE NOCASE LIMIT 1`, name).Scan(&id, &canonicalName)
	if err == nil {
		return id, canonicalName, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	// 2. Inverted 2-word name match ("Calliope Mori" <-> "Mori Calliope")
	words := strings.Fields(name)
	if len(words) == 2 {
		reversed := words[1] + " " + words[0]
		err = q.QueryRow(`SELECT id, name FROM artists WHERE name = ? COLLATE NOCASE LIMIT 1`, reversed).Scan(&id, &canonicalName)
		if err == nil {
			return id, canonicalName, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
	}

	id = hashID("artist", name)
	canonicalName = name
	_, err = q.Exec(`
		INSERT INTO artists (id, name, album_count, track_count, created_at, updated_at)
		VALUES (?, ?, 0, 0, ?, ?)
		ON CONFLICT(id) DO UPDATE SET updated_at = excluded.updated_at
	`, id, canonicalName, now, now)
	if err != nil {
		return "", "", err
	}
	return id, canonicalName, nil
}

// UpsertArtist creates or retrieves an artist by name, with support for inverted 2-word names.
func (s *Storage) UpsertArtist(name string) (*library.Artist, error) {
	id, _, err := upsertArtistTx(s.db, name, time.Now())
	if err != nil {
		return nil, err
	}
	return s.GetArtist(id)
}

// ConsolidateArtists cleans up fragmented artists (features/collaborations and inverted names)
// by re-associating tracks and albums with their primary canonical artist, migrating favorites,
// and merging duplicate albums.
func (s *Storage) ConsolidateArtists() error {
	type ArtistEntry struct {
		ID   string
		Name string
	}

	hasFavAlbums := s.tableExists("favorite_albums")
	hasFavArtists := s.tableExists("favorite_artists")
	hasCanonicalKey := s.columnExists("albums", "canonical_key")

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
		albumQuery := "SELECT id, title, year, COALESCE(cover_art_path, ''), is_single, '' FROM albums WHERE artist_id = ?"
		if hasCanonicalKey {
			albumQuery = "SELECT id, title, year, COALESCE(cover_art_path, ''), is_single, COALESCE(canonical_key, '') FROM albums WHERE artist_id = ?"
		}
		albumRows, err := s.db.Query(albumQuery, a.ID)
		if err == nil {
			type Alb struct {
				id           string
				title        string
				year         int
				coverPath    string
				isSingle     bool
				canonicalKey string
			}
			var toMove []Alb
			for albumRows.Next() {
				var alb Alb
				_ = albumRows.Scan(&alb.id, &alb.title, &alb.year, &alb.coverPath, &alb.isSingle, &alb.canonicalKey)
				toMove = append(toMove, alb)
			}
			albumRows.Close()

			for _, alb := range toMove {
				var existingAlbumID string
				err := s.db.QueryRow("SELECT id FROM albums WHERE artist_id = ? AND title = ? AND id != ? LIMIT 1", targetID, alb.title, alb.id).Scan(&existingAlbumID)
				if err != nil && hasCanonicalKey && strings.HasPrefix(alb.canonicalKey, "artist:") {
					candidateKey := "artist:" + strings.ToLower(strings.TrimSpace(targetID)) + "\x00" + library.NormalizeAlbumTitle(alb.title)
					_ = s.db.QueryRow("SELECT id FROM albums WHERE canonical_key = ? AND id != ? LIMIT 1", candidateKey, alb.id).Scan(&existingAlbumID)
				}
				if existingAlbumID != "" {
					// Duplicate album exists! Merge metadata, migrate tracks & favorites, and delete alb.id.
					_, _ = s.db.Exec(`
						UPDATE albums SET
							year = CASE WHEN year <= 0 AND ? > 0 THEN ? ELSE year END,
							cover_art_path = CASE WHEN COALESCE(cover_art_path, '') = '' AND ? != '' THEN ? ELSE cover_art_path END,
							is_single = CASE WHEN is_single = 0 OR ? = 0 THEN 0 ELSE 1 END
						WHERE id = ?
					`, alb.year, alb.year, alb.coverPath, alb.coverPath, alb.isSingle, existingAlbumID)
					_, _ = s.db.Exec("UPDATE tracks SET album_id = ? WHERE album_id = ?", existingAlbumID, alb.id)
					if hasFavAlbums {
						_, _ = s.db.Exec("INSERT OR IGNORE INTO favorite_albums (album_id, added_at) SELECT ?, added_at FROM favorite_albums WHERE album_id = ?", existingAlbumID, alb.id)
						_, _ = s.db.Exec("DELETE FROM favorite_albums WHERE album_id = ?", alb.id)
					}
					_, _ = s.db.Exec("DELETE FROM albums WHERE id = ?", alb.id)
				} else {
					if hasCanonicalKey && strings.HasPrefix(alb.canonicalKey, "artist:") {
						newKey := "artist:" + strings.ToLower(strings.TrimSpace(targetID)) + "\x00" + library.NormalizeAlbumTitle(alb.title)
						_, _ = s.db.Exec("UPDATE albums SET artist_id = ?, artist_name = ?, canonical_key = ? WHERE id = ?", targetID, canonicalName, newKey, alb.id)
					} else {
						_, _ = s.db.Exec("UPDATE albums SET artist_id = ?, artist_name = ? WHERE id = ?", targetID, canonicalName, alb.id)
					}
				}
			}
		}

		// 3. Migrate favorite_artists reference before deleting fragmented artist
		if hasFavArtists {
			_, _ = s.db.Exec("INSERT OR IGNORE INTO favorite_artists (artist_id, added_at) SELECT ?, added_at FROM favorite_artists WHERE artist_id = ?", targetID, a.ID)
			_, _ = s.db.Exec("DELETE FROM favorite_artists WHERE artist_id = ?", a.ID)
		}

		// 4. Delete old fragmented artist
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

func upsertAlbumTx(q sqlQuerier, title, artistID, artistName string, year int, coverPath string, isSingle bool, now time.Time) (id string, err error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Sem Álbum"
	}
	normTitle := library.NormalizeAlbumTitle(title)
	isVarious := artistID == "" || library.IsVariousArtists(artistName)
	var canonicalKey string
	if isVarious {
		canonicalKey = "comp:" + normTitle
		artistID = ""
		artistName = "Various Artists"
	} else {
		canonicalKey = "artist:" + strings.ToLower(strings.TrimSpace(artistID)) + "\x00" + normTitle
	}

	var existingID string
	err = q.QueryRow(`SELECT id FROM albums WHERE canonical_key = ? LIMIT 1`, canonicalKey).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) && artistID != "" {
		err = q.QueryRow(`SELECT id FROM albums WHERE title = ? AND artist_id = ? LIMIT 1`, title, artistID).Scan(&existingID)
	}
	if err == nil {
		_, err = q.Exec(`
			UPDATE albums SET
				artist_name = CASE WHEN artist_id IS NULL THEN artist_name ELSE ? END,
				year = CASE WHEN ? > 0 THEN ? ELSE year END,
				cover_art_path = CASE WHEN ? != '' THEN ? ELSE cover_art_path END,
				is_single = CASE WHEN is_single = 0 OR ? = 0 THEN 0 ELSE 1 END,
				updated_at = ?
			WHERE id = ?
		`, artistName, year, year, coverPath, coverPath, isSingle, now, existingID)
		if err != nil {
			return "", err
		}
		return existingID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	if isVarious {
		id = hashID("album", canonicalKey)
	} else {
		id = hashID("album", artistID, title)
	}
	_, err = q.Exec(`
		INSERT INTO albums (
			id, title, artist_id, artist_name, year, cover_art_path,
			track_count, duration, disc_count, is_single, canonical_key, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, 0, 0, 1, ?, ?, ?, ?)
		ON CONFLICT(canonical_key) DO UPDATE SET
			artist_name = CASE WHEN albums.artist_id IS NULL THEN albums.artist_name ELSE excluded.artist_name END,
			year = CASE WHEN excluded.year > 0 THEN excluded.year ELSE albums.year END,
			cover_art_path = CASE WHEN excluded.cover_art_path != '' THEN excluded.cover_art_path ELSE albums.cover_art_path END,
			is_single = CASE WHEN albums.is_single = 0 OR excluded.is_single = 0 THEN 0 ELSE 1 END,
			updated_at = excluded.updated_at
	`, id, title, nullableString(artistID), artistName, year, coverPath, isSingle, canonicalKey, now, now)
	if err != nil {
		return "", err
	}
	var resolvedID string
	if err := q.QueryRow(`SELECT id FROM albums WHERE canonical_key = ? LIMIT 1`, canonicalKey).Scan(&resolvedID); err == nil {
		return resolvedID, nil
	}
	return id, nil
}

func upsertAlbumForTrackTx(q sqlQuerier, track *library.Track, artistID, canonicalArtist string, now time.Time) (id string, err error) {
	title := strings.TrimSpace(track.AlbumTitle)
	if title == "" {
		title = "Sem Álbum"
	}
	canonicalKey := library.AlbumCanonicalKey(track)
	isComp := library.IsCompilationTrack(track)

	var existingID, existingArtistID, existingKey string
	err = q.QueryRow(`SELECT id, COALESCE(artist_id, ''), canonical_key FROM albums WHERE canonical_key = ? LIMIT 1`, canonicalKey).
		Scan(&existingID, &existingArtistID, &existingKey)
	if errors.Is(err, sql.ErrNoRows) && !isComp && artistID != "" {
		err = q.QueryRow(`
			SELECT id, COALESCE(artist_id, ''), canonical_key
			FROM albums
			WHERE title = ? AND artist_id = ?
			  AND (canonical_key LIKE 'artist:%' OR canonical_key LIKE 'legacy:%' OR canonical_key = '')
			LIMIT 1
		`, title, artistID).Scan(&existingID, &existingArtistID, &existingKey)
	}
	if err == nil {
		multiArtist := isComp || (existingArtistID != "" && existingArtistID != artistID)
		_, err = q.Exec(`
			UPDATE albums SET
				canonical_key = ?,
				artist_id = CASE WHEN ? THEN NULL ELSE artist_id END,
				artist_name = CASE WHEN ? THEN 'Various Artists' ELSE artist_name END,
				year = CASE WHEN ? > 0 THEN ? ELSE year END,
				cover_art_path = CASE WHEN ? != '' THEN ? ELSE cover_art_path END,
				is_single = CASE WHEN is_single = 0 OR ? = 0 THEN 0 ELSE 1 END,
				updated_at = ?
			WHERE id = ?
		`, canonicalKey, multiArtist, multiArtist, track.Year, track.Year, track.CoverArtPath, track.CoverArtPath, track.IsSingle, now, existingID)
		if err != nil {
			return "", err
		}
		return existingID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	var dbArtistID any
	albumArtistName := canonicalArtist
	if isComp {
		dbArtistID = nil
		albumArtistName = "Various Artists"
	} else {
		dbArtistID = nullableString(artistID)
	}
	id = hashID("album", canonicalKey)
	_, err = q.Exec(`
		INSERT INTO albums (
			id, title, artist_id, artist_name, year, cover_art_path,
			track_count, duration, disc_count, is_single, canonical_key, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, 0, 0, 1, ?, ?, ?, ?)
		ON CONFLICT(canonical_key) DO UPDATE SET
			artist_id = CASE WHEN excluded.artist_id IS NULL OR (albums.artist_id IS NOT NULL AND albums.artist_id != excluded.artist_id) THEN NULL ELSE albums.artist_id END,
			artist_name = CASE WHEN excluded.artist_id IS NULL OR (albums.artist_id IS NOT NULL AND albums.artist_id != excluded.artist_id) THEN 'Various Artists' ELSE albums.artist_name END,
			year = CASE WHEN excluded.year > 0 THEN excluded.year ELSE albums.year END,
			cover_art_path = CASE WHEN excluded.cover_art_path != '' THEN excluded.cover_art_path ELSE albums.cover_art_path END,
			is_single = CASE WHEN albums.is_single = 0 OR excluded.is_single = 0 THEN 0 ELSE 1 END,
			updated_at = excluded.updated_at
	`, id, title, dbArtistID, albumArtistName, track.Year, track.CoverArtPath, track.IsSingle, canonicalKey, now, now)
	if err != nil {
		return "", err
	}
	var resolvedID string
	if err := q.QueryRow(`SELECT id FROM albums WHERE canonical_key = ? LIMIT 1`, canonicalKey).Scan(&resolvedID); err == nil {
		return resolvedID, nil
	}
	return id, nil
}

// UpsertAlbum creates or retrieves an album.
func (s *Storage) UpsertAlbum(title, artistID, artistName string, year int, coverPath string, isSingle bool) (*library.Album, error) {
	id, err := upsertAlbumTx(s.db, title, artistID, artistName, year, coverPath, isSingle, time.Now())
	if err != nil {
		return nil, err
	}
	return s.GetAlbum(id)
}

// GetAlbum retrieves an album by ID.
func (s *Storage) GetAlbum(id string) (*library.Album, error) {
	row := s.db.QueryRow(`SELECT `+albumSelectColumns+` FROM albums WHERE id = ?`, id)
	return scanAlbum(row)
}

// GetAlbums retrieves all albums ordered by title.
func (s *Storage) GetAlbums() ([]library.Album, error) {
	rows, err := s.db.Query(`SELECT ` + albumSelectColumns + ` FROM albums WHERE is_single = 0 ORDER BY title COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAlbums(rows)
}

// GetSingles retrieves all single releases.
func (s *Storage) GetSingles() ([]library.Album, error) {
	rows, err := s.db.Query(`SELECT ` + albumSelectColumns + ` FROM albums WHERE is_single = 1 ORDER BY title COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAlbums(rows)
}

// GetAlbumsByArtist retrieves albums in which an artist participates (via tracks.artist_id or albums.artist_id).
func (s *Storage) GetAlbumsByArtist(artistID string) ([]library.Album, error) {
	rows, err := s.db.Query(`
		SELECT `+albumSelectColumnsAliased+`
		FROM albums a
		WHERE a.artist_id = ?
		   OR EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = a.id AND t.artist_id = ?)
		ORDER BY a.year DESC, a.title COLLATE NOCASE ASC
	`, artistID, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanAlbums(rows)
}

func scanAlbum(row interface{ Scan(...any) error }) (*library.Album, error) {
	var a library.Album
	err := row.Scan(&a.ID, &a.Title, &a.ArtistID, &a.ArtistName, &a.Year, &a.CoverArtPath, &a.TrackCount, &a.Duration, &a.DiscCount, &a.IsSingle)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func scanAlbums(rows *sql.Rows) ([]library.Album, error) {
	var res []library.Album
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		res = append(res, *a)
	}
	return res, rows.Err()
}

// UpsertTrack inserts or updates a track in the database.
func (s *Storage) UpsertTrack(t *library.Track) error {
	return upsertTrack(s.db, t)
}

func upsertTrack(exec sqlQuerier, t *library.Track) error {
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
		artistID, canonicalArtist, err := upsertArtistTx(tx, primaryArtist, now)
		if err != nil {
			return fmt.Errorf("upsert artist %q: %w", primaryArtist, err)
		}
		track.ArtistID = artistID
		albumID, err := upsertAlbumForTrackTx(tx, track, artistID, canonicalArtist, now)
		if err != nil {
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
	row := s.db.QueryRow(`SELECT `+trackSelectColumns+` FROM tracks WHERE id = ?`, id)
	return scanTrack(row)
}

// GetTrackByPath retrieves a track by file path.
func (s *Storage) GetTrackByPath(path string) (*library.Track, error) {
	row := s.db.QueryRow(`SELECT `+trackSelectColumns+` FROM tracks WHERE path = ?`, path)
	return scanTrack(row)
}

// GetTracks retrieves all tracks ordered by title.
func (s *Storage) GetTracks() ([]library.Track, error) {
	rows, err := s.db.Query(`SELECT ` + trackSelectColumns + ` FROM tracks ORDER BY title COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetTracksByAlbum retrieves tracks belonging to an album sorted by disc and track number.
func (s *Storage) GetTracksByAlbum(albumID string) ([]library.Track, error) {
	rows, err := s.db.Query(`SELECT `+trackSelectColumns+` FROM tracks WHERE album_id = ? ORDER BY disc_number ASC, track_number ASC, title ASC`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}

// GetTracksByArtist retrieves all tracks for an artist.
func (s *Storage) GetTracksByArtist(artistID string) ([]library.Track, error) {
	rows, err := s.db.Query(`SELECT `+trackSelectColumns+` FROM tracks WHERE artist_id = ? ORDER BY year DESC, album_title ASC, track_number ASC`, artistID)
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

func syncTrackAvailabilityTx(tx *sql.Tx, validPaths []string) error {
	if _, err := tx.Exec(`CREATE TEMP TABLE temp_valid_paths (path TEXT PRIMARY KEY)`); err != nil {
		return err
	}

	if len(validPaths) > 0 {
		stmt, err := tx.Prepare(`INSERT OR IGNORE INTO temp_valid_paths (path) VALUES (?)`)
		if err != nil {
			return err
		}
		for _, p := range validPaths {
			if _, err := stmt.Exec(p); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}

		// 1. Mark found tracks as available
		if _, err := tx.Exec(`UPDATE tracks SET is_available = 1 WHERE path IN (SELECT path FROM temp_valid_paths) AND COALESCE(is_available, 0) != 1`); err != nil {
			return err
		}
	}

	// 2. Mark missing tracks as unavailable
	if _, err := tx.Exec(`UPDATE tracks SET is_available = 0 WHERE path NOT IN (SELECT path FROM temp_valid_paths) AND COALESCE(is_available, 1) != 0`); err != nil {
		return err
	}

	if _, err := tx.Exec(`DROP TABLE temp_valid_paths`); err != nil {
		return err
	}
	return nil
}

func updateAlbumAndArtistCountsTx(tx *sql.Tx) error {
	compExpr := "albums.artist_id IS NULL AND LOWER(TRIM(COALESCE(albums.artist_name, ''))) = 'various artists'"
	if columnExistsTx(tx, "albums", "canonical_key") {
		compExpr = "canonical_key LIKE 'comp:%'"
	}

	// Update albums stats and resolve multi-artist album display/artist_id=NULL
	query := fmt.Sprintf(`
		UPDATE albums SET
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.album_id = albums.id),
			duration = (SELECT COALESCE(SUM(duration), 0) FROM tracks WHERE tracks.album_id = albums.id),
			artist_id = CASE
				WHEN %s THEN NULL
				WHEN (SELECT COUNT(DISTINCT t.artist_id) FROM tracks t WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '') > 1 THEN NULL
				WHEN (SELECT COUNT(DISTINCT t.artist_id) FROM tracks t WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '') = 1 THEN (SELECT MIN(t.artist_id) FROM tracks t WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '')
				ELSE albums.artist_id
			END,
			artist_name = CASE
				WHEN %s THEN 'Various Artists'
				WHEN (SELECT COUNT(DISTINCT t.artist_id) FROM tracks t WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '') > 1 THEN 'Various Artists'
				WHEN (SELECT COUNT(DISTINCT t.artist_id) FROM tracks t WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '') = 1 THEN COALESCE(
					(SELECT a.name FROM artists a JOIN tracks t ON t.artist_id = a.id WHERE t.album_id = albums.id AND t.artist_id IS NOT NULL AND t.artist_id != '' LIMIT 1),
					albums.artist_name
				)
				ELSE albums.artist_name
			END
	`, compExpr, compExpr)
	if _, err := tx.Exec(query); err != nil {
		return err
	}

	// Update artists stats deriving album_count via tracks.artist_id (and direct albums.artist_id)
	if _, err := tx.Exec(`
		UPDATE artists SET
			album_count = (
				SELECT COUNT(DISTINCT a.id) FROM albums a
				WHERE a.artist_id = artists.id
				   OR EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = a.id AND t.artist_id = artists.id)
			),
			track_count = (SELECT COUNT(*) FROM tracks WHERE tracks.artist_id = artists.id)
	`); err != nil {
		return err
	}

	return nil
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

	if err := syncTrackAvailabilityTx(tx, validPaths); err != nil {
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

	if err := syncTrackAvailabilityTx(tx, validPaths); err != nil {
		return err
	}
	if err := updateAlbumAndArtistCountsTx(tx); err != nil {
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

	if err := updateAlbumAndArtistCountsTx(tx); err != nil {
		return err
	}
	return tx.Commit()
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
