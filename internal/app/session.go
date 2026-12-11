package app

import (
	"fmt"
	"sync"
	"time"

	"music/internal/library"
)

// playbackSessionTracker owns local playback session state, effective listening
// time accumulation, and scrobble eligibility independently from remote
// ListenBrainz transport availability.
type playbackSessionTracker struct {
	mu                     sync.Mutex
	currentTrack           *library.Track
	sessionID              string
	lastSessionID          string
	trackStart             time.Time
	effectiveListeningTime float64
	lastPosition           float64
	scrobbled              bool
	seq                    uint64
	now                    func() time.Time
}

func newPlaybackSessionTracker() *playbackSessionTracker {
	return &playbackSessionTracker{now: time.Now}
}

func scrobbleThreshold(duration float64) float64 {
	threshold := duration * 0.5
	if threshold > 240 {
		threshold = 240
	}
	return threshold
}

// Start resets session accumulators for a newly started track.
func (t *playbackSessionTracker) Start(track *library.Track) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	if track != nil {
		trackCopy := *track
		t.currentTrack = &trackCopy
		t.trackStart = now
		t.seq++
		t.sessionID = fmt.Sprintf("%d-%d-%s", now.UnixNano(), t.seq, track.ID)
		t.lastSessionID = t.sessionID
	} else {
		t.currentTrack = nil
		t.trackStart = time.Time{}
		t.sessionID = ""
		t.lastSessionID = ""
	}
	t.scrobbled = false
	t.effectiveListeningTime = 0
	t.lastPosition = 0
}

// UpdateDuration fills in the active track duration if it was previously unknown (<= 0).
func (t *playbackSessionTracker) UpdateDuration(duration float64) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.currentTrack != nil && t.currentTrack.Duration <= 0 && duration > 0 {
		t.currentTrack.Duration = duration
	}
}

// OnPosition accumulates monotonic listening time (even after scrobbling so
// local playback history records the full duration listened) and returns a
// ScrobbleEntry once eligibility is met and not yet marked scrobbled.
func (t *playbackSessionTracker) OnPosition(position float64, isPlaying bool) *library.ScrobbleEntry {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.currentTrack == nil || t.sessionID == "" {
		return nil
	}

	if !isPlaying {
		// Paused: do not count time, but update lastPosition so resuming does not register as a jump.
		t.lastPosition = position
		return nil
	}

	delta := position - t.lastPosition
	if delta > 0 && delta < 2.0 {
		t.effectiveListeningTime += delta
	}
	t.lastPosition = position

	if t.scrobbled {
		return nil
	}

	dur := t.currentTrack.Duration
	if dur < 30 {
		return nil
	}

	if t.effectiveListeningTime >= scrobbleThreshold(dur) {
		return &library.ScrobbleEntry{
			TrackID:             t.currentTrack.ID,
			TrackTitle:          t.currentTrack.Title,
			ArtistName:          t.currentTrack.ArtistName,
			AlbumTitle:          t.currentTrack.AlbumTitle,
			Duration:            t.currentTrack.Duration,
			MusicBrainzTrackID:  t.currentTrack.MusicBrainzTrackID,
			MusicBrainzArtistID: t.currentTrack.MusicBrainzArtistID,
			MusicBrainzAlbumID:  t.currentTrack.MusicBrainzAlbumID,
			ListenedAt:          t.trackStart.Unix(),
			Status:              library.ScrobbleStatusPending,
			SessionID:           t.sessionID,
		}
	}

	return nil
}

// MarkScrobbled records that the given session's scrobble was persisted to storage.
func (t *playbackSessionTracker) MarkScrobbled(sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if sessionID != "" && (t.sessionID == sessionID || (t.sessionID == "" && t.lastSessionID == sessionID)) {
		t.scrobbled = true
	}
}

// Finish closes the active session exactly once, returning the local playback
// history record and an optional fallback scrobble when eligible and not yet scrobbled.
func (t *playbackSessionTracker) Finish(track *library.Track, position, duration float64, reason string) (*library.PlaybackSession, *library.ScrobbleEntry) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if track == nil || t.sessionID == "" {
		return nil, nil
	}

	sessionID := t.sessionID
	now := t.now()
	startedAt := t.trackStart.Unix()
	if t.trackStart.IsZero() {
		startedAt = now.Unix()
	}

	session := &library.PlaybackSession{
		ID:               sessionID,
		Track:            *track,
		StartedAt:        startedAt,
		EndedAt:          now.Unix(),
		DurationListened: t.effectiveListeningTime,
		EndReason:        reason,
	}

	var fallbackScrobble *library.ScrobbleEntry
	if !t.scrobbled {
		if duration > 0 && t.currentTrack != nil {
			t.currentTrack.Duration = duration
		}

		dur := 0.0
		if t.currentTrack != nil && t.currentTrack.Duration > 0 {
			dur = t.currentTrack.Duration
		} else if duration > 0 {
			dur = duration
		} else if track.Duration > 0 {
			dur = track.Duration
		}

		if dur >= 30 {
			threshold := scrobbleThreshold(dur)
			if t.effectiveListeningTime >= threshold || position >= threshold {
				fallbackScrobble = &library.ScrobbleEntry{
					TrackID:             track.ID,
					TrackTitle:          track.Title,
					ArtistName:          track.ArtistName,
					AlbumTitle:          track.AlbumTitle,
					Duration:            dur,
					MusicBrainzTrackID:  track.MusicBrainzTrackID,
					MusicBrainzArtistID: track.MusicBrainzArtistID,
					MusicBrainzAlbumID:  track.MusicBrainzAlbumID,
					ListenedAt:          startedAt,
					Status:              library.ScrobbleStatusPending,
					SessionID:           sessionID,
				}
			}
		}
	}

	t.sessionID = ""
	return session, fallbackScrobble
}

// IsScrobbled reports whether the current playback session has been scrobbled.
func (t *playbackSessionTracker) IsScrobbled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scrobbled
}

// EffectiveListeningTime returns the accumulated effective listening time in seconds.
func (t *playbackSessionTracker) EffectiveListeningTime() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.effectiveListeningTime
}

// CurrentTrack returns a copy of the active track, if any.
func (t *playbackSessionTracker) CurrentTrack() *library.Track {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.currentTrack == nil {
		return nil
	}
	copy := *t.currentTrack
	return &copy
}
