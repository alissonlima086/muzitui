package listenbrainz

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"music/internal/library"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestResponseErrorClassifiesRetryAfterAndPermanentFailures(t *testing.T) {
	rateLimited := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"37"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"slow down"}`)),
	}
	err := responseError("submit", rateLimited, "secret")
	kind, retryAfter := ClassifyError(err)
	if kind != ErrorRateLimit || retryAfter != 37*time.Second {
		t.Fatalf("classification = %s, %s", kind, retryAfter)
	}

	unauthorized := &http.Response{
		StatusCode: http.StatusUnauthorized,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"error":"bad token"}`)),
	}
	kind, _ = ClassifyError(responseError("submit", unauthorized, "secret"))
	if kind != ErrorPermanent {
		t.Fatalf("401 classification = %s", kind)
	}
}

func TestValidateTransitionsOfflineThenOnline(t *testing.T) {
	attempt := 0
	client := NewClient("http://localhost", "token")
	client.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempt++
		if attempt == 1 {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":"offline"}`)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"valid":true,"user_name":"alice"}`)),
		}, nil
	})}
	service := NewService(client, newMockStorage(), true)
	defer service.Close()

	if _, online := service.validate(); online {
		t.Fatal("first validation unexpectedly online")
	}
	if got := service.Diagnostics().State; got != StateOffline {
		t.Fatalf("state after 503 = %s", got)
	}
	if _, online := service.validate(); !online {
		t.Fatal("second validation did not recover")
	}
	diagnostic := service.Diagnostics()
	if diagnostic.State != StateOnline || diagnostic.Username != "alice" {
		t.Fatalf("recovered diagnostic = %+v", diagnostic)
	}

	_, _, err := client.ValidateToken(context.Background())
	if err != nil {
		t.Fatalf("subsequent validation: %v", err)
	}
}

func TestClientBlocksRedirectsAndProtectsAuthorization(t *testing.T) {
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	client := NewClient(redirector.URL, "super-secret-token")
	if _, _, err := client.ValidateToken(context.Background()); err == nil {
		t.Fatal("expected redirect during ValidateToken to be rejected")
	}
	if err := client.SendListen(context.Background(), &library.ScrobbleEntry{TrackTitle: "Song", ArtistName: "Artist", ListenedAt: 1700000000}); err == nil {
		t.Fatal("expected redirect during SendListen to be rejected")
	}
	if targetHits != 0 {
		t.Fatalf("redirect target received %d requests; expected 0", targetHits)
	}
}

func TestClientRedactsTokenInTransportErrors(t *testing.T) {
	secret := "ultra-secret-token-xyz"
	client := NewClient("http://localhost", secret)
	client.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("proxy failure echoing " + secret)
	})}

	_, _, err := client.ValidateToken(context.Background())
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("transport error leaked token: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in transport error, got %q", err.Error())
	}
}

func TestLockedServiceReportsLockedWithoutEnqueuingScrobbles(t *testing.T) {
	store := newMockStorage()
	svc := NewLockedService(store)
	defer svc.Close()

	if diag := svc.Diagnostics(); diag.State != StateLocked {
		t.Fatalf("expected StateLocked, got %s", diag.State)
	}
	if !strings.Contains(svc.Status(), "bloqueado") {
		t.Fatalf("unexpected locked status: %q", svc.Status())
	}

	entry := &library.ScrobbleEntry{
		TrackID:    "t-lock",
		TrackTitle: "Locked Song",
		ArtistName: "Artist",
		Duration:   60,
		ListenedAt: 1700000000,
		Status:     library.ScrobbleStatusPending,
		SessionID:  "locked-session-1",
	}
	enqueued, err := svc.EnqueueScrobble(entry)
	if err != nil || enqueued {
		t.Fatalf("expected locked service EnqueueScrobble to return (false, nil), got (%v, %v)", enqueued, err)
	}
	if count, _ := store.GetPendingScrobblesCount(); count != 0 {
		t.Fatalf("expected 0 scrobbles queued while locked, got %d", count)
	}
}

func TestOriginBoundClientBlocksRequestsToDifferentOrigin(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewOriginBoundClient(server.URL, "secret-token", "https://api.listenbrainz.org")
	if _, _, err := client.ValidateToken(context.Background()); !errors.Is(err, ErrOriginMismatch) {
		t.Fatalf("expected ErrOriginMismatch on ValidateToken, got %v", err)
	}
	if err := client.SendPlayingNow(context.Background(), &library.Track{Title: "Song"}); !errors.Is(err, ErrOriginMismatch) {
		t.Fatalf("expected ErrOriginMismatch on SendPlayingNow, got %v", err)
	}
	if err := client.SendListen(context.Background(), &library.ScrobbleEntry{TrackTitle: "Song", ListenedAt: 1700000000}); !errors.Is(err, ErrOriginMismatch) {
		t.Fatalf("expected ErrOriginMismatch on SendListen, got %v", err)
	}
	if hits != 0 {
		t.Fatalf("server received %d requests despite origin mismatch; expected 0", hits)
	}
}

func TestClientUsesLocalErrorMessagesAndSanitizesUsername(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/1/validate-token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{\"valid\":true,\"user_name\":\"alice\\u001b]52;c;ZGVhZA==\\u0007\\u009b31m\\u202e\"}"))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"dGVzdC10b2tlbg== raw remote reflection should never leak"}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-token")
	username, valid, err := client.ValidateToken(context.Background())
	if err != nil || !valid {
		t.Fatalf("ValidateToken failed: valid=%v err=%v", valid, err)
	}
	if username != "alice" {
		t.Fatalf("username was not properly sanitized: got %q, want %q", username, "alice")
	}

	err = client.SendListen(context.Background(), &library.ScrobbleEntry{TrackTitle: "Song", ListenedAt: 1700000000})
	if err == nil {
		t.Fatal("expected HTTP 400 error")
	}
	if strings.Contains(err.Error(), "raw remote reflection") || strings.Contains(err.Error(), "dGVzdC10b2tlbg==") {
		t.Fatalf("remote response body leaked into error: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "bad request") {
		t.Fatalf("expected local status message, got %q", err.Error())
	}
}

func TestValidateTokenResponseSize(t *testing.T) {
	const response = `{"valid":true,"user_name":"listener"}`
	for _, size := range []int{maxValidationResponseBytes, maxValidationResponseBytes + 1} {
		client := NewClient("https://api.listenbrainz.org", "test-token")
		client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			body := response + strings.Repeat(" ", size-len(response))
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})
		user, valid, err := client.ValidateToken(context.Background())
		if size == maxValidationResponseBytes {
			if err != nil || !valid || user != "listener" {
				t.Fatalf("expected validation at the byte limit, got %q, %t, %v", user, valid, err)
			}
		} else if err == nil {
			t.Fatal("accepted validation body over the byte limit")
		}
	}
}

func TestSyncExitsPromptlyOnCanceledContextWithFullBatch(t *testing.T) {
	store := newMockStorage()
	for i := range 30 {
		if err := store.EnqueueScrobble(&library.ScrobbleEntry{
			ID:         fmt.Sprintf("scrobble-%02d", i),
			TrackID:    fmt.Sprintf("track-%02d", i),
			TrackTitle: fmt.Sprintf("Song %02d", i),
			ArtistName: "Artist",
			ListenedAt: int64(1700000000 + i),
			Status:     library.ScrobbleStatusPending,
		}); err != nil {
			t.Fatalf("EnqueueScrobble %d failed: %v", i, err)
		}
	}

	var svc *Service
	sent := 0
	client := NewClient("http://localhost", "token")
	client.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sent++
		// Cancel the service context right after the first listen succeeds (mid-batch,
		// with batchSize=25 and batchHadErrors=false). Sync must break out of BOTH loops.
		if sent == 1 && svc != nil {
			svc.cancel()
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"status":"ok"}`)),
		}, nil
	})}

	svc = NewService(client, store, true)
	defer svc.Close()

	done := make(chan struct{})
	go func() {
		svc.Sync()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Sync livelocked after context cancellation on full batch")
	}

	if sent != 1 {
		t.Fatalf("expected Sync to stop immediately after 1 sent item on cancel, got %d", sent)
	}

	// A second Sync call with an already-canceled context must return immediately with 0 new sends.
	done2 := make(chan struct{})
	go func() {
		svc.Sync()
		close(done2)
	}()

	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("Sync livelocked with already-canceled context on full batch")
	}

	if sent != 1 {
		t.Fatalf("expected 0 additional sends on canceled context, total sent=%d", sent)
	}
}
