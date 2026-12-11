package storage

import (
	"fmt"
	"strings"

	"music/internal/library"
)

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
				SELECT `+trackSelectColumnsAliased+`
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
			SELECT `+trackSelectColumns+`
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
