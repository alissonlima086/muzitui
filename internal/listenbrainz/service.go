package listenbrainz

import (
	"context"
	"fmt"
	"sync"
	"time"

	"music/internal/library"
)

// StorageInterface provides access to the scrobble queue.
type StorageInterface interface {
	EnqueueScrobble(entry *library.ScrobbleEntry) error
	GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error)
	UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error
}

// Service manages the ListenBrainz client, scrobbling criteria, and background sync.
type Service struct {
	mu           sync.Mutex
	client       *Client
	storage      StorageInterface
	enabled      bool
	username     string
	isValid      bool
	statusMsg    string
	currentTrack *library.Track
	trackStart   time.Time
	scrobbled    bool
	stopChan     chan struct{}
}

// NewService creates a new ListenBrainz Service.
func NewService(client *Client, storage StorageInterface, enabled bool) *Service {
	s := &Service{
		client:   client,
		storage:  storage,
		enabled:  enabled,
		stopChan: make(chan struct{}),
	}

	if !enabled {
		s.statusMsg = "Desativado nas configurações"
	} else if !client.IsConfigured() {
		s.statusMsg = "Ativado, mas token não configurado"
	} else {
		s.statusMsg = "Inicializando..."
	}

	return s
}

// Start begins background validation and worker loop.
func (s *Service) Start() {
	if !s.enabled || !s.client.IsConfigured() {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		userName, valid, err := s.client.ValidateToken(ctx)
		s.mu.Lock()
		if err == nil && valid {
			s.username = userName
			s.isValid = true
			s.statusMsg = fmt.Sprintf("Conectado como %s", userName)
		} else {
			s.isValid = false
			s.statusMsg = "Token inválido ou offline"
		}
		s.mu.Unlock()

		// Initial sync
		s.Sync()
	}()

	go s.workerLoop()
}

// Close stops the background worker.
func (s *Service) Close() {
	s.mu.Lock()
	select {
	case <-s.stopChan:
	default:
		close(s.stopChan)
	}
	s.mu.Unlock()
}

// OnTrackStarted is called when a new track starts playing.
func (s *Service) OnTrackStarted(track *library.Track) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.currentTrack = track
	s.trackStart = time.Now()
	s.scrobbled = false

	if !s.enabled || !s.client.IsConfigured() || track == nil {
		return
	}

	// Send playing_now asynchronously
	go func(t *library.Track) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.client.SendPlayingNow(ctx, t)
	}(track)
}

// OnPositionUpdate checks if currently playing track has met scrobble eligibility criteria.
func (s *Service) OnPositionUpdate(position float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.currentTrack == nil || s.scrobbled {
		return
	}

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

	if position >= threshold {
		s.scrobbled = true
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
		}

		_ = s.storage.EnqueueScrobble(entry)
		go s.Sync()
	}
}

// Sync attempts to send pending scrobbles to ListenBrainz.
func (s *Service) Sync() {
	if !s.enabled || !s.client.IsConfigured() {
		return
	}

	pending, err := s.storage.GetPendingScrobbles(10)
	if err != nil || len(pending) == 0 {
		return
	}

	for _, entry := range pending {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := s.client.SendListen(ctx, &entry)
		cancel()

		if err == nil {
			_ = s.storage.UpdateScrobbleStatus(entry.ID, library.ScrobbleStatusSent, "")
		} else {
			_ = s.storage.UpdateScrobbleStatus(entry.ID, library.ScrobbleStatusFailed, err.Error())
		}
	}
}

func (s *Service) workerLoop() {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
			s.Sync()
		}
	}
}

// Status returns current service status message.
func (s *Service) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusMsg
}
