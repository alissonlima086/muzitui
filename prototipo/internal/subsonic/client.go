package subsonic

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"music/internal/config"
)

const (
	APIVersion = "1.16.1"
	ClientName = "music-cli"
)

// Client is a Subsonic / OpenSubsonic API client.
type Client struct {
	baseURL    string
	username   string
	password   string
	token      string
	salt       string
	httpClient *http.Client
}

// SubsonicResponse represents the generic response envelope.
type SubsonicResponse struct {
	Response struct {
		Status        string         `json:"status"`
		Version       string         `json:"version"`
		Type          string         `json:"type"`
		ServerVersion string         `json:"serverVersion"`
		Error         *SubsonicError `json:"error,omitempty"`
		Artists       *struct {
			Index []struct {
				Name   string   `json:"name"`
				Artist []Artist `json:"artist"`
			} `json:"index"`
		} `json:"artists,omitempty"`
		Artist *struct {
			ID    string  `json:"id"`
			Name  string  `json:"name"`
			Album []Album `json:"album"`
		} `json:"artist,omitempty"`
		Album *struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Artist    string `json:"artist"`
			ArtistID  string `json:"artistId"`
			CoverArt  string `json:"coverArt"`
			SongCount int    `json:"songCount"`
			Duration  int    `json:"duration"`
			Song      []Song `json:"song"`
		} `json:"album,omitempty"`
	} `json:"subsonic-response"`
}

// SubsonicError represents an API error from the Subsonic server.
type SubsonicError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *SubsonicError) Error() string {
	return fmt.Sprintf("subsonic error (code %d): %s", e.Code, e.Message)
}

// NewClient initializes a new Subsonic API client.
func NewClient(cfg config.ServerConfig) *Client {
	base := strings.TrimRight(cfg.URL, "/")
	if base != "" && !strings.HasSuffix(base, "/rest") {
		base = base + "/rest"
	}

	return &Client{
		baseURL:  base,
		username: cfg.Username,
		password: cfg.Password,
		token:    cfg.Token,
		salt:     cfg.Salt,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// IsConfigured returns true if server URL and credentials are set.
func (c *Client) IsConfigured() bool {
	return c.baseURL != "" && c.username != "" && (c.password != "" || c.token != "")
}

// authParams computes the authentication query parameters.
func (c *Client) authParams() url.Values {
	params := url.Values{}
	params.Set("u", c.username)
	params.Set("v", APIVersion)
	params.Set("c", ClientName)
	params.Set("f", "json")

	if c.token != "" && c.salt != "" {
		params.Set("t", c.token)
		params.Set("s", c.salt)
	} else if c.password != "" {
		salt := randomSalt(12)
		hash := md5.Sum([]byte(c.password + salt))
		token := hex.EncodeToString(hash[:])
		params.Set("t", token)
		params.Set("s", salt)
	}

	return params
}

func randomSalt(length int) string {
	b := make([]byte, length/2+1)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)[:length]
}

// buildURL generates the endpoint URL with query parameters.
func (c *Client) buildURL(endpoint string, extra url.Values) string {
	params := c.authParams()
	for k, v := range extra {
		params[k] = v
	}
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s/%s%s%s", c.baseURL, endpoint, sep, params.Encode())
}

// request sends an HTTP GET request to the Subsonic server and decodes the response.
func (c *Client) request(ctx context.Context, endpoint string, extra url.Values) (*SubsonicResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("subsonic client is not configured")
	}

	reqURL := c.buildURL(endpoint, extra)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http error: %s", resp.Status)
	}

	var subResp SubsonicResponse
	if err := json.NewDecoder(resp.Body).Decode(&subResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	if subResp.Response.Status != "ok" {
		if subResp.Response.Error != nil {
			return nil, subResp.Response.Error
		}
		return nil, fmt.Errorf("subsonic error: status %s", subResp.Response.Status)
	}

	return &subResp, nil
}

// Ping tests connection and authentication with the Subsonic server.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.request(ctx, "ping.view", nil)
	return err
}

// GetArtists retrieves all artists from the server.
func (c *Client) GetArtists(ctx context.Context) ([]Artist, error) {
	resp, err := c.request(ctx, "getArtists.view", nil)
	if err != nil {
		return nil, err
	}

	var artists []Artist
	if resp.Response.Artists != nil {
		for _, idx := range resp.Response.Artists.Index {
			artists = append(artists, idx.Artist...)
		}
	}
	return artists, nil
}

// GetArtist retrieves an artist and their albums.
func (c *Client) GetArtist(ctx context.Context, id string) (*Artist, []Album, error) {
	params := url.Values{"id": []string{id}}
	resp, err := c.request(ctx, "getArtist.view", params)
	if err != nil {
		return nil, nil, err
	}

	if resp.Response.Artist == nil {
		return nil, nil, fmt.Errorf("artist %s not found in response", id)
	}

	artist := &Artist{
		ID:         resp.Response.Artist.ID,
		Name:       resp.Response.Artist.Name,
		AlbumCount: len(resp.Response.Artist.Album),
	}

	return artist, resp.Response.Artist.Album, nil
}

// GetAlbum retrieves an album and its track list.
func (c *Client) GetAlbum(ctx context.Context, id string) (*Album, []Song, error) {
	params := url.Values{"id": []string{id}}
	resp, err := c.request(ctx, "getAlbum.view", params)
	if err != nil {
		return nil, nil, err
	}

	if resp.Response.Album == nil {
		return nil, nil, fmt.Errorf("album %s not found in response", id)
	}

	alb := resp.Response.Album
	album := &Album{
		ID:        alb.ID,
		Title:     alb.Title,
		Artist:    alb.Artist,
		ArtistID:  alb.ArtistID,
		CoverArt:  alb.CoverArt,
		SongCount: len(alb.Song),
		Duration:  alb.Duration,
	}

	return album, alb.Song, nil
}

// StreamURL returns a fully signed streaming URL for the given song ID.
func (c *Client) StreamURL(songID string) string {
	if !c.IsConfigured() {
		return ""
	}
	return c.buildURL("stream.view", url.Values{"id": []string{songID}})
}

// GetCoverArtURL returns the URL to fetch cover art.
func (c *Client) GetCoverArtURL(coverID string, size int) string {
	if !c.IsConfigured() || coverID == "" {
		return ""
	}
	params := url.Values{"id": []string{coverID}}
	if size > 0 {
		params.Set("size", fmt.Sprintf("%d", size))
	}
	return c.buildURL("getCoverArt.view", params)
}

// GetCoverArt downloads cover art image bytes.
func (c *Client) GetCoverArt(ctx context.Context, coverID string, size int) ([]byte, error) {
	if !c.IsConfigured() || coverID == "" {
		return nil, fmt.Errorf("cover id or client not configured")
	}

	coverURL := c.GetCoverArtURL(coverID, size)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("failed to fetch cover art: %s", resp.Status)
	}

	return io.ReadAll(resp.Body)
}
