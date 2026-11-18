package listenbrainz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"music/internal/library"
)

// Client interacts with the ListenBrainz JSON HTTP API.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a new ListenBrainz Client.
func NewClient(apiURL, token string) *Client {
	base := strings.TrimRight(apiURL, "/")
	if base == "" {
		base = "https://api.listenbrainz.org"
	}
	return &Client{
		baseURL: base,
		token:   token,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// IsConfigured returns true if a token is present.
func (c *Client) IsConfigured() bool {
	return strings.TrimSpace(c.token) != ""
}

// ValidateToken checks if the configured token is valid and returns username.
func (c *Client) ValidateToken(ctx context.Context) (string, bool, error) {
	if !c.IsConfigured() {
		return "", false, fmt.Errorf("token não configurado")
	}

	reqURL := fmt.Sprintf("%s/1/validate-token", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", false, err
	}

	req.Header.Set("Authorization", "Token "+c.token)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	var res struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		UserName string `json:"user_name"`
		Valid    bool   `json:"valid"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", false, err
	}

	return res.UserName, res.Valid, nil
}

// SendPlayingNow notifies ListenBrainz of the currently playing track.
func (c *Client) SendPlayingNow(ctx context.Context, track *library.Track) error {
	if !c.IsConfigured() || track == nil {
		return nil
	}

	payload := buildPayload("playing_now", 0, track.Title, track.ArtistName, track.AlbumTitle, track.Duration, track.TrackNumber, track.MusicBrainzTrackID, track.MusicBrainzArtistID, track.MusicBrainzAlbumID)
	return c.submit(ctx, payload)
}

// SendListen submits an eligible listen to ListenBrainz.
func (c *Client) SendListen(ctx context.Context, entry *library.ScrobbleEntry) error {
	if !c.IsConfigured() || entry == nil {
		return nil
	}

	payload := buildPayload("single", entry.ListenedAt, entry.TrackTitle, entry.ArtistName, entry.AlbumTitle, entry.Duration, 0, entry.MusicBrainzTrackID, entry.MusicBrainzArtistID, entry.MusicBrainzAlbumID)
	return c.submit(ctx, payload)
}

func buildPayload(listenType string, listenedAt int64, title, artist, album string, duration float64, trackNum int, mbTrack, mbArtist, mbAlbum string) map[string]interface{} {
	additional := map[string]interface{}{
		"media_player":              "music-tui",
		"submission_client":         "music-tui",
		"submission_client_version": "1.0",
	}

	if duration > 0 {
		additional["duration_ms"] = int(duration * 1000)
	}
	if trackNum > 0 {
		additional["tracknumber"] = trackNum
	}
	if mbTrack != "" {
		additional["recording_mbid"] = mbTrack
	}
	if mbArtist != "" {
		additional["artist_mbids"] = []string{mbArtist}
	}
	if mbAlbum != "" {
		additional["release_mbid"] = mbAlbum
	}

	item := map[string]interface{}{
		"track_metadata": map[string]interface{}{
			"artist_name":     artist,
			"track_name":      title,
			"release_name":    album,
			"additional_info": additional,
		},
	}

	if listenType != "playing_now" && listenedAt > 0 {
		item["listened_at"] = listenedAt
	}

	return map[string]interface{}{
		"listen_type": listenType,
		"payload":     []interface{}{item},
	}
}

func (c *Client) submit(ctx context.Context, payload map[string]interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	reqURL := fmt.Sprintf("%s/1/submit-listens", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(data))
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Token "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("listenbrainz error (%s): %s", resp.Status, string(body))
	}

	return nil
}
