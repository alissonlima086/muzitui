package storage

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"music/internal/library"
)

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
		SELECT ` + trackSelectColumnsAliased + `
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
		SELECT `+trackSelectColumnsAliased+`
		FROM playlist_tracks pt JOIN tracks t ON pt.track_id = t.id
		WHERE pt.playlist_id = ? ORDER BY pt.position ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanTracks(rows)
}
