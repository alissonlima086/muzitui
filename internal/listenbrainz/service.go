package listenbrainz

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"music/internal/library"
)

// StorageInterface provides access to the scrobble queue.
type StorageInterface interface {
	EnqueueScrobble(entry *library.ScrobbleEntry) error
	GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error)
	GetPendingScrobblesCount() (int, error)
	UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error
	ResetFailedScrobbles() (int64, error)
}

type retryStorage interface {
	MarkScrobbleSubmitting(id string) error
	MarkScrobbleFailure(id string, kind string, lastErr string, nextAttempt time.Time, permanent bool) error
}

type diagnosticStorage interface {
	RecordListenBrainzDiagnostic(level, event, message string) error
}

type sessionStorage interface {
	RecordPlaybackSession(session library.PlaybackSession) error
}

// ServiceState is the externally visible ListenBrainz lifecycle state.
type ServiceState string

const (
	StateDisabled     ServiceState = "disabled"
	StateLocked       ServiceState = "locked"
	StateValidating   ServiceState = "validating"
	StateOnline       ServiceState = "online"
	StateOffline      ServiceState = "offline"
	StateInvalidToken ServiceState = "invalid-token"
)

// Diagnostic is a stable snapshot suitable for a diagnostics screen or export.
type Diagnostic struct {
	State               ServiceState
	Username            string
	Pending             int
	LastValidation      time.Time
	NextValidation      time.Time
	LastSync            time.Time
	LastPlayingNow      time.Time
	LastListen          time.Time
	LastSubmissionError string
}

// Service manages the ListenBrainz client, scrobbling criteria, and background sync.
type Service struct {
	mu                     sync.Mutex
	syncMu                 sync.Mutex
	lifecycleMu            sync.Mutex
	wg                     sync.WaitGroup
	ctx                    context.Context
	cancel                 context.CancelFunc
	closed                 bool
	startOnce              sync.Once
	revalidate             chan struct{}
	client                 *Client
	storage                StorageInterface
	enabled                bool
	username               string
	isValid                bool
	statusMsg              string
	state                  ServiceState
	lastValidation         time.Time
	nextValidation         time.Time
	validationFailures     int
	lastSync               time.Time
	lastPlayingNow         time.Time
	lastListen             time.Time
	lastSubmissionError    string
	currentTrack           *library.Track
	sessionID              string
	trackStart             time.Time
	scrobbled              bool
	effectiveListeningTime float64
	lastPosition           float64
}

// NewService creates a new ListenBrainz Service.
func NewService(client *Client, storage StorageInterface, enabled bool) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		client:     client,
		storage:    storage,
		enabled:    enabled,
		ctx:        ctx,
		cancel:     cancel,
		revalidate: make(chan struct{}, 1),
	}

	if !enabled {
		s.statusMsg = "Desativado nas configurações"
		s.state = StateDisabled
	} else if !client.IsConfigured() {
		s.statusMsg = "Ativado, mas token não configurado"
		s.state = StateDisabled
	} else {
		s.statusMsg = "Inicializando..."
		s.state = StateValidating
	}

	return s
}

// NewLockedService creates a ListenBrainz service paused while the secret vault
// is locked. Local playback history is still recorded, but playing_now and
// scrobble enqueuing remain paused until unlocked.
func NewLockedService(storage StorageInterface) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		client:     NewClient("", ""),
		storage:    storage,
		enabled:    true,
		ctx:        ctx,
		cancel:     cancel,
		revalidate: make(chan struct{}, 1),
		state:      StateLocked,
		statusMsg:  "Cofre bloqueado — use :unlock ou Configurações",
	}
}

// Start begins background validation and worker loop.
func (s *Service) Start() {
	if !s.enabled || !s.client.IsConfigured() {
		return
	}

	s.startOnce.Do(func() {
		s.launch(s.workerLoop)
	})
}

func (s *Service) validate() (time.Duration, bool) {
	s.mu.Lock()
	s.state = StateValidating
	s.statusMsg = "Validando token..."
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	username, valid, err := s.client.ValidateToken(ctx)
	cancel()
	now := time.Now()
	var currentTrack *library.Track

	s.mu.Lock()
	s.lastValidation = now
	if err == nil && valid {
		s.username = username
		s.isValid = true
		s.state = StateOnline
		s.statusMsg = fmt.Sprintf("Conectado como %s", username)
		s.validationFailures = 0
		s.nextValidation = now.Add(30 * time.Minute)
		if s.currentTrack != nil {
			trackCopy := *s.currentTrack
			currentTrack = &trackCopy
		}
		s.mu.Unlock()
		if currentTrack != nil {
			s.sendPlayingNow(currentTrack)
		}
		s.recordDiagnostic("info", "validation_online", "token validated")
		return 30 * time.Minute, true
	}

	kind, retryAfter := ClassifyError(err)
	s.isValid = false
	if err == nil || kind == ErrorPermanent {
		s.state = StateInvalidToken
		s.statusMsg = "Token ListenBrainz inválido"
		s.nextValidation = time.Time{}
		s.mu.Unlock()
		s.recordDiagnostic("error", "validation_invalid", safeError(err))
		return 0, false
	}

	s.state = StateOffline
	s.statusMsg = "ListenBrainz offline; nova tentativa agendada"
	s.validationFailures++
	delay := retryDelay(s.validationFailures, retryAfter)
	s.nextValidation = now.Add(delay)
	s.mu.Unlock()
	s.recordDiagnostic("warning", "validation_offline", safeError(err))
	return delay, false
}

func retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return retryAfter
	}
	if attempt < 1 {
		attempt = 1
	}
	delay := 5 * time.Second
	for i := 1; i < attempt && delay < 5*time.Minute; i++ {
		delay *= 2
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	// Full jitter prevents several clients from recovering in lockstep.
	jitter := time.Duration(rand.Int63n(int64(delay) + 1))
	if jitter < time.Second {
		return time.Second
	}
	return jitter
}

func safeError(err error) string {
	if err == nil {
		return "invalid token"
	}
	return err.Error()
}

func (s *Service) recordDiagnostic(level, event, message string) {
	if store, ok := s.storage.(diagnosticStorage); ok {
		_ = store.RecordListenBrainzDiagnostic(level, event, message)
	}
}

func (s *Service) requestRevalidation() {
	select {
	case s.revalidate <- struct{}{}:
	default:
	}
}

// Close stops the background worker.
func (s *Service) Close() {
	s.lifecycleMu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel()
	}
	s.lifecycleMu.Unlock()
	s.wg.Wait()
}

func (s *Service) launch(fn func()) bool {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.closed {
		return false
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn()
	}()
	return true
}

// OnTrackStarted is called when a new track starts playing.
func (s *Service) OnTrackStarted(track *library.Track) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Own an immutable-at-the-boundary copy. Callers and asynchronous HTTP
	// requests must never share the mutable session track.
	if track != nil {
		trackCopy := *track
		s.currentTrack = &trackCopy
	} else {
		s.currentTrack = nil
	}
	s.trackStart = time.Now()
	if track != nil {
		s.sessionID = fmt.Sprintf("%d-%s", s.trackStart.UnixNano(), track.ID)
	} else {
		s.sessionID = ""
	}
	s.scrobbled = false
	s.effectiveListeningTime = 0
	s.lastPosition = 0

	if !s.enabled || !s.client.IsConfigured() || track == nil {
		return
	}

	// Send playing_now asynchronously. When startup validation is still in
	// flight, Start will submit the current track immediately after validation.
	playingNowTrack := *s.currentTrack
	if s.isValid {
		s.launch(func() { s.sendPlayingNow(&playingNowTrack) })
	}
}

func (s *Service) sendPlayingNow(track *library.Track) {
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	err := s.client.SendPlayingNow(ctx, track)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.lastSubmissionError = err.Error()
		s.statusMsg = "Falha ao enviar playing_now"
		kind, _ := ClassifyError(err)
		if isAuthenticationError(err) {
			s.state = StateInvalidToken
			s.isValid = false
		} else if kind == ErrorPermanent {
			s.statusMsg = "ListenBrainz rejeitou playing_now"
		} else {
			s.state = StateOffline
			s.requestRevalidation()
		}
		s.recordDiagnostic("warning", "playing_now_failed", err.Error())
		return
	}
	s.lastPlayingNow = time.Now()
	s.lastSubmissionError = ""
}

// UpdateTrackDuration updates current track duration if it was previously unknown (<= 0).
func (s *Service) UpdateTrackDuration(duration float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.currentTrack != nil && s.currentTrack.Duration <= 0 && duration > 0 {
		s.currentTrack.Duration = duration
	}
}

// OnPositionUpdate checks if currently playing track has met scrobble eligibility criteria.
// It accumulates effective playback time only when playing monotonically, ignoring seeks and pauses.
func (s *Service) OnPositionUpdate(position float64, isPlaying ...bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.currentTrack == nil || s.scrobbled {
		return
	}

	playing := true
	if len(isPlaying) > 0 {
		playing = isPlaying[0]
	}

	if !playing {
		// Paused: do not count time, but update lastPosition so resuming doesn't register as a jump
		s.lastPosition = position
		return
	}

	// Calculate progression delta
	delta := position - s.lastPosition
	// Normal forward playback between 0 and 2.0s is accumulated
	if delta > 0 && delta < 2.0 {
		s.effectiveListeningTime += delta
	}
	s.lastPosition = position

	// Eligibility policy:
	// 1. Duration must be at least 30s
	dur := s.currentTrack.Duration
	if dur < 30 {
		return
	}

	// 2. Played at least 50% or 4 minutes (240s)
	threshold := dur * 0.5
	if threshold > 240 {
		threshold = 240
	}

	if s.effectiveListeningTime >= threshold {
		if !s.enabled || !s.client.IsConfigured() {
			return
		}
		entry := &library.ScrobbleEntry{
			TrackID:             s.currentTrack.ID,
			TrackTitle:          s.currentTrack.Title,
			ArtistName:          s.currentTrack.ArtistName,
			AlbumTitle:          s.currentTrack.AlbumTitle,
			Duration:            s.currentTrack.Duration,
			MusicBrainzTrackID:  s.currentTrack.MusicBrainzTrackID,
			MusicBrainzArtistID: s.currentTrack.MusicBrainzArtistID,
			MusicBrainzAlbumID:  s.currentTrack.MusicBrainzAlbumID,
			ListenedAt:          s.trackStart.Unix(),
			Status:              library.ScrobbleStatusPending,
			SessionID:           s.sessionID,
		}

		if err := s.storage.EnqueueScrobble(entry); err == nil {
			s.scrobbled = true
			s.launch(s.Sync)
		}
	}
}

// OnTrackFinished is called when track playback finishes (EOF).
// If the track met the listening threshold or completed playback and hasn't been scrobbled yet,
// it triggers scrobbling as a completion fallback.
func (s *Service) OnTrackFinished(track *library.Track, position float64, duration float64) {
	s.OnTrackEnded(track, position, duration, "eof")
}

// OnTrackEnded finalizes the shared playback session for EOF, stop, skip,
// replacement, playback error, or application shutdown.
func (s *Service) OnTrackEnded(track *library.Track, position float64, duration float64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if track == nil || s.sessionID == "" {
		return
	}
	if store, ok := s.storage.(sessionStorage); ok {
		session := library.PlaybackSession{
			ID:               s.sessionID,
			Track:            *track,
			StartedAt:        s.trackStart.Unix(),
			EndedAt:          time.Now().Unix(),
			DurationListened: s.effectiveListeningTime,
			EndReason:        reason,
		}
		if err := store.RecordPlaybackSession(session); err != nil {
			s.recordDiagnostic("error", "history_commit_failed", err.Error())
		}
	}
	if !s.enabled || !s.client.IsConfigured() || s.scrobbled {
		s.sessionID = ""
		return
	}

	// Update duration if provided
	if duration > 0 && s.currentTrack != nil {
		s.currentTrack.Duration = duration
	}

	dur := 0.0
	if s.currentTrack != nil && s.currentTrack.Duration > 0 {
		dur = s.currentTrack.Duration
	} else if duration > 0 {
		dur = duration
	} else if track.Duration > 0 {
		dur = track.Duration
	}

	// Eligibility rules:
	// 1. Must be at least 30s
	if dur < 30 {
		return
	}

	// 2. Threshold is 50% or 4 min (240s)
	threshold := dur * 0.5
	if threshold > 240 {
		threshold = 240
	}

	// Check if either effective listening time reached threshold,
	// or the final reported position reached threshold (e.g. at least 50% or near end)
	if s.effectiveListeningTime >= threshold || position >= threshold {
		listenedAt := s.trackStart.Unix()
		if s.trackStart.IsZero() {
			listenedAt = time.Now().Unix()
		}
		entry := &library.ScrobbleEntry{
			TrackID:             track.ID,
			TrackTitle:          track.Title,
			ArtistName:          track.ArtistName,
			AlbumTitle:          track.AlbumTitle,
			Duration:            dur,
			MusicBrainzTrackID:  track.MusicBrainzTrackID,
			MusicBrainzArtistID: track.MusicBrainzArtistID,
			MusicBrainzAlbumID:  track.MusicBrainzAlbumID,
			ListenedAt:          listenedAt,
			Status:              library.ScrobbleStatusPending,
			SessionID:           s.sessionID,
		}

		if err := s.storage.EnqueueScrobble(entry); err == nil {
			s.scrobbled = true
			s.launch(s.Sync)
		}
	}
	s.sessionID = ""
}

// Sync attempts to send pending scrobbles to ListenBrainz.
// It drains pending scrobbles in batches up to a safe threshold, stopping if errors occur.
func (s *Service) Sync() {
	if !s.enabled || !s.client.IsConfigured() {
		return
	}

	// Ensure only one sync runs at a time
	if !s.syncMu.TryLock() {
		return
	}
	defer s.syncMu.Unlock()

	const batchSize = 25
	const maxSyncPerRun = 100
	totalSynced := 0

	for totalSynced < maxSyncPerRun {
		pending, err := s.storage.GetPendingScrobbles(batchSize)
		if err != nil || len(pending) == 0 {
			break
		}

		batchHadErrors := false
		for _, entry := range pending {
			if store, ok := s.storage.(retryStorage); ok {
				if err := store.MarkScrobbleSubmitting(entry.ID); err != nil {
					s.recordDiagnostic("error", "queue_claim_failed", err.Error())
					batchHadErrors = true
					continue
				}
			}
			ctx, cancel := context.WithTimeout(s.ctx, 25*time.Second)
			err := s.client.SendListen(ctx, &entry)
			cancel()

			if err == nil {
				if updateErr := s.storage.UpdateScrobbleStatus(entry.ID, library.ScrobbleStatusSent, ""); updateErr != nil {
					// The remote accepted this listen, but the local commit is unknown.
					// Keep `submitting` so it is never automatically duplicated.
					s.recordDiagnostic("critical", "remote_sent_local_commit_failed", updateErr.Error())
					batchHadErrors = true
					continue
				}
				s.mu.Lock()
				s.lastListen = time.Now()
				s.lastSubmissionError = ""
				s.mu.Unlock()
			} else {
				kind, retryAfter := ClassifyError(err)
				permanent := kind == ErrorPermanent
				delay := retryDelay(entry.RetryCount+1, retryAfter)
				if store, ok := s.storage.(retryStorage); ok {
					_ = store.MarkScrobbleFailure(entry.ID, string(kind), err.Error(), time.Now().Add(delay), permanent)
				} else {
					_ = s.storage.UpdateScrobbleStatus(entry.ID, library.ScrobbleStatusFailed, err.Error())
				}
				s.mu.Lock()
				s.lastSubmissionError = err.Error()
				if isAuthenticationError(err) {
					s.state = StateInvalidToken
					s.isValid = false
					s.statusMsg = "Token ListenBrainz rejeitado"
				} else if permanent {
					s.statusMsg = "Scrobble rejeitado permanentemente"
				} else {
					s.state = StateOffline
					s.statusMsg = "Falha transitória ao enviar scrobble"
				}
				s.mu.Unlock()
				if !permanent {
					s.requestRevalidation()
				}
				s.recordDiagnostic("warning", "scrobble_failed", err.Error())
				batchHadErrors = true
			}
			totalSynced++
		}

		if batchHadErrors || len(pending) < batchSize {
			break
		}
	}

	s.mu.Lock()
	s.lastSync = time.Now()
	s.mu.Unlock()
}

// SyncAsync schedules a lifecycle-managed sync operation.
func (s *Service) SyncAsync() bool {
	return s.launch(s.Sync)
}

// RetryFailed resets failed scrobbles to pending and triggers an immediate sync.
func (s *Service) RetryFailed() (int64, error) {
	if s.storage == nil {
		return 0, nil
	}
	count, err := s.storage.ResetFailedScrobbles()
	if err == nil && count > 0 {
		s.launch(s.Sync)
	}
	return count, err
}

func (s *Service) workerLoop() {
	delay, online := s.validate()
	if online && s.ctx.Err() == nil {
		s.Sync()
	}
	if delay <= 0 {
		return
	}
	validationTimer := time.NewTimer(delay)
	defer validationTimer.Stop()
	syncTicker := time.NewTicker(2 * time.Minute)
	defer syncTicker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-validationTimer.C:
			next, isOnline := s.validate()
			if isOnline && s.ctx.Err() == nil {
				s.Sync()
			}
			if next <= 0 {
				return
			}
			validationTimer.Reset(next)
		case <-s.revalidate:
			if !validationTimer.Stop() {
				select {
				case <-validationTimer.C:
				default:
				}
			}
			next, isOnline := s.validate()
			if isOnline && s.ctx.Err() == nil {
				s.Sync()
			}
			if next <= 0 {
				return
			}
			validationTimer.Reset(next)
		case <-syncTicker.C:
			s.mu.Lock()
			isOnline := s.state == StateOnline
			s.mu.Unlock()
			if isOnline {
				s.Sync()
			}
		}
	}
}

// Status returns current service status message without revealing the token.
func (s *Service) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.enabled {
		return "Desativado nas configurações"
	}
	if s.state == StateLocked {
		return s.statusMsg
	}
	if !s.client.IsConfigured() {
		return "Ativado, mas token protegido não configurado"
	}

	var state string
	if s.isValid && s.username != "" {
		state = fmt.Sprintf("Conectado como %s", s.username)
	} else {
		state = s.statusMsg
	}

	pendingCount := 0
	if s.storage != nil {
		if count, err := s.storage.GetPendingScrobblesCount(); err == nil {
			pendingCount = count
		}
	}

	lastSyncStr := "nunca"
	if !s.lastSync.IsZero() {
		lastSyncStr = s.lastSync.Format("15:04:05")
	}

	submission := "nenhum envio confirmado"
	if !s.lastListen.IsZero() {
		submission = "último scrobble: " + s.lastListen.Format("15:04:05")
	} else if !s.lastPlayingNow.IsZero() {
		submission = "playing_now enviado: " + s.lastPlayingNow.Format("15:04:05")
	}
	if s.lastSubmissionError != "" {
		submission = "erro: " + s.lastSubmissionError
	}

	return fmt.Sprintf("%s | Pendentes: %d | Último sync: %s | %s", state, pendingCount, lastSyncStr, submission)
}

// Diagnostics returns structured state without tokens or request payloads.
func (s *Service) Diagnostics() Diagnostic {
	s.mu.Lock()
	d := Diagnostic{
		State:               s.state,
		Username:            s.username,
		LastValidation:      s.lastValidation,
		NextValidation:      s.nextValidation,
		LastSync:            s.lastSync,
		LastPlayingNow:      s.lastPlayingNow,
		LastListen:          s.lastListen,
		LastSubmissionError: s.lastSubmissionError,
	}
	s.mu.Unlock()
	if s.storage != nil {
		d.Pending, _ = s.storage.GetPendingScrobblesCount()
	}
	return d
}

// EffectiveListeningTime returns current effective listening seconds for the active track.
func (s *Service) EffectiveListeningTime() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.effectiveListeningTime
}

// IsScrobbled returns true if the current playback session has already triggered a scrobble.
func (s *Service) IsScrobbled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scrobbled
}
