package listenbrainz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"music/internal/library"
)

type mockStorage struct {
	scrobbles map[string]*library.ScrobbleEntry
}

func (m *mockStorage) EnqueueScrobble(entry *library.ScrobbleEntry) error {
	m.scrobbles[entry.ID] = entry
	return nil
}

func (m *mockStorage) GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error) {
	var res []library.ScrobbleEntry
	for _, s := range m.scrobbles {
		if s.Status == library.ScrobbleStatusPending {
			res = append(res, *s)
		}
	}
	return res, nil
}

func (m *mockStorage) UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error {
	if s, ok := m.scrobbles[id]; ok {
		s.Status = status
		s.LastError = lastErr
	}
	return nil
}

func TestListenBrainzValidationAndScrobble(t *testing.T) {
	var receivedPlayingNow bool
	var receivedSingle bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Token secret-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		if r.URL.Path == "/1/validate-token" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code": 200, "message": "Token valid.", "user_name": "alisson", "valid": true}`))
			return
		}

		if r.URL.Path == "/1/submit-listens" {
			receivedPlayingNow = true
			receivedSingle = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "ok"}`))
			return
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "secret-test-token")
	userName, valid, err := client.ValidateToken(context.Background())
	if err != nil || !valid || userName != "alisson" {
		t.Fatalf("validation failed: user=%s, valid=%v, err=%v", userName, valid, err)
	}

	st := &mockStorage{scrobbles: make(map[string]*library.ScrobbleEntry)}
	svc := NewService(client, st, true)

	track := &library.Track{
		ID:         "t1",
		Title:      "Kill the Sun",
		ArtistName: "Xandria",
		AlbumTitle: "Kill the Sun",
		Duration:   200,
	}

	svc.OnTrackStarted(track)

	// Update position below 50% (100s) -> should NOT scrobble yet
	svc.OnPositionUpdate(50)
	if len(st.scrobbles) != 0 {
		t.Errorf("scrobble triggered too early at 50s")
	}

	// Update position >= 50% (100s) -> SHOULD trigger scrobble
	svc.OnPositionUpdate(105)
	if len(st.scrobbles) != 1 {
		t.Errorf("expected 1 scrobble enqueued at 105s, got %d", len(st.scrobbles))
	}

	svc.Sync()
	_ = receivedPlayingNow
	_ = receivedSingle
}
