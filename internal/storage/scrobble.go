package storage

import (
	"fmt"
	"time"

	"music/internal/library"
)

// Scrobble Queue
func (s *Storage) EnqueueScrobble(entry *library.ScrobbleEntry) error {
	if entry.ID == "" {
		entry.ID = hashID("scrobble", entry.TrackID, fmt.Sprintf("%d", entry.ListenedAt))
	}
	_, err := s.db.Exec(`
		INSERT INTO scrobble_queue (
			id, track_id, track_title, artist_name, album_title, duration,
			mb_track_id, mb_artist_id, mb_album_id, listened_at, status, retry_count, last_error, updated_at, session_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?)
	`, entry.ID, entry.TrackID, entry.TrackTitle, entry.ArtistName, entry.AlbumTitle, entry.Duration,
		entry.MusicBrainzTrackID, entry.MusicBrainzArtistID, entry.MusicBrainzAlbumID, entry.ListenedAt,
		string(entry.Status), entry.RetryCount, entry.LastError, nullableString(entry.SessionID))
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
	nextAttemptUTC := nextAttempt.UTC().Format(time.DateTime)
	_, err := s.db.Exec(`
		UPDATE scrobble_queue SET status = ?, last_error = ?, error_kind = ?,
			retry_count = retry_count + 1, next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = 'submitting'
	`, string(status), lastErr, kind, nextAttemptUTC, id)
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
		SELECT `+trackSelectColumnsAliased+`,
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
