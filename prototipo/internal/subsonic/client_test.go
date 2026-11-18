package subsonic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"music/internal/config"
)

func TestClientAuthAndPing(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("u") != "testuser" {
			t.Errorf("expected user testuser, got %s", q.Get("u"))
		}
		if q.Get("f") != "json" {
			t.Errorf("expected format json, got %s", q.Get("f"))
		}
		if q.Get("t") == "" || q.Get("s") == "" {
			t.Errorf("expected token and salt")
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"subsonic-response": {"status": "ok", "version": "1.16.1"}}`))
	}))
	defer ts.Close()

	client := NewClient(config.ServerConfig{
		URL:      ts.URL,
		Username: "testuser",
		Password: "testpassword",
	})

	if err := client.Ping(context.Background()); err != nil {
		t.Fatalf("unexpected ping error: %v", err)
	}
}

func TestClientGetArtists(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{
			"subsonic-response": {
				"status": "ok",
				"version": "1.16.1",
				"artists": {
					"index": [
						{
							"name": "D",
							"artist": [
								{"id": "1", "name": "Daft Punk", "albumCount": 3}
							]
						}
					]
				}
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resp))
	}))
	defer ts.Close()

	client := NewClient(config.ServerConfig{
		URL:      ts.URL,
		Username: "user",
		Password: "pass",
	})

	artists, err := client.GetArtists(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(artists) != 1 || artists[0].Name != "Daft Punk" {
		t.Fatalf("expected Daft Punk, got %+v", artists)
	}
}

func TestClientErrorResponse(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{
			"subsonic-response": {
				"status": "failed",
				"error": {
					"code": 40,
					"message": "Wrong username or password"
				}
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resp))
	}))
	defer ts.Close()

	client := NewClient(config.ServerConfig{
		URL:      ts.URL,
		Username: "baduser",
		Password: "badpassword",
	})

	err := client.Ping(context.Background())
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	subErr, ok := err.(*SubsonicError)
	if !ok || subErr.Code != 40 {
		t.Fatalf("expected SubsonicError code 40, got %v", err)
	}
}
