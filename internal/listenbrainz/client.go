package listenbrainz

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"music/internal/library"
)

const maxValidationResponseBytes = 64 << 10

var terminalEscapeRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|(?:\x1b\[|\x9b)[0-?]*[ -/]*[@-~]`)

// ErrOriginMismatch indicates an attempt to send a token to an API origin
// different from the one explicitly approved for that token.
var ErrOriginMismatch = errors.New("origem da API ListenBrainz difere da origem autorizada para o token")

// Client interacts with the ListenBrainz JSON HTTP API.
type Client struct {
	baseURL          string
	token            string
	authorizedOrigin string
	httpClient       *http.Client
}

// NewClient creates a new ListenBrainz Client with strict TLS and redirect hardening.
func NewClient(apiURL, token string) *Client {
	return NewOriginBoundClient(apiURL, token, "")
}

// NewOriginBoundClient creates a ListenBrainz Client that refuses to send the
// token unless apiURL matches authorizedOrigin (when authorizedOrigin is non-empty).
func NewOriginBoundClient(apiURL, token, authorizedOrigin string) *Client {
	base := strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if base == "" {
		base = "https://api.listenbrainz.org"
	}
	var transport *http.Transport
	if baseTransport, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = baseTransport.Clone()
	} else {
		transport = &http.Transport{}
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	} else {
		transport.TLSClientConfig = transport.TLSClientConfig.Clone()
		if transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
			transport.TLSClientConfig.MinVersion = tls.VersionTLS12
		}
	}
	return &Client{
		baseURL:          base,
		token:            token,
		authorizedOrigin: strings.TrimSpace(authorizedOrigin),
		httpClient: &http.Client{
			Timeout:   25 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("redirecionamentos HTTP não são permitidos para requisições ListenBrainz")
			},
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
	if err := c.verifyAuthorizedEndpoint(); err != nil {
		return "", false, err
	}

	reqURL := fmt.Sprintf("%s/1/validate-token", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", false, err
	}

	req.Header.Set("Authorization", "Token "+c.token)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", false, &APIError{Operation: "validate token", Kind: ErrorTransient, Err: redactError(err, c.token)}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", false, responseError("validate token", resp, c.token)
	}

	var res struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		UserName string `json:"user_name"`
		Valid    bool   `json:"valid"`
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxValidationResponseBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(body) > maxValidationResponseBytes {
		return "", false, errors.New("resposta de validação ListenBrainz excede o limite")
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", false, err
	}

	return sanitizeUsername(res.UserName), res.Valid, nil
}

func (c *Client) verifyAuthorizedEndpoint() error {
	origin, err := normalizeEndpointOrigin(c.baseURL)
	if err != nil {
		return err
	}
	if c.authorizedOrigin != "" {
		approved, err := normalizeEndpointOrigin(c.authorizedOrigin)
		if err != nil || origin != approved {
			return &APIError{
				Operation: "origin check",
				Kind:      ErrorPermanent,
				Err:       ErrOriginMismatch,
			}
		}
	}
	return nil
}

func normalizeEndpointOrigin(rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("endpoint ListenBrainz inválido")
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("endpoint ListenBrainz inválido")
	}
	if scheme != "https" {
		if !(scheme == "http" && (host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()))) {
			return "", fmt.Errorf("endpoint ListenBrainz deve usar HTTPS")
		}
	}
	port := parsed.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	authority := host
	if port != "" {
		authority = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	return scheme + "://" + authority, nil
}

func sanitizeUsername(raw string) string {
	const maxUsernameRunes = 64
	cleaned := terminalEscapeRe.ReplaceAllString(raw, "")
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(cleaned) {
		if count >= maxUsernameRunes {
			break
		}
		if unicode.IsControl(r) || isBidiControl(r) {
			continue
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F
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
	if err := c.verifyAuthorizedEndpoint(); err != nil {
		return err
	}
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
		return &APIError{Operation: "submit listen", Kind: ErrorTransient, Err: redactError(err, c.token)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseError("submit listen", resp, c.token)
	}

	return nil
}

func redactError(err error, token string) error {
	if err == nil || token == "" {
		return err
	}
	msg := err.Error()
	replacements := []string{
		token,
		url.QueryEscape(token),
		base64.StdEncoding.EncodeToString([]byte(token)),
		base64.RawURLEncoding.EncodeToString([]byte(token)),
	}
	changed := false
	for _, needle := range replacements {
		if needle != "" && strings.Contains(msg, needle) {
			msg = strings.ReplaceAll(msg, needle, "[REDACTED]")
			changed = true
		}
	}
	if !changed {
		return err
	}
	return errors.New(msg)
}

func responseError(operation string, resp *http.Response, _ string) error {
	// Drain and discard any remote response body so untrusted server text
	// (including encoded token reflections) never reaches SQLite or the TUI.
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	}

	kind := ErrorPermanent
	if resp.StatusCode == http.StatusTooManyRequests {
		kind = ErrorRateLimit
	} else if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500 {
		kind = ErrorTransient
	}
	return &APIError{
		Operation:  operation,
		StatusCode: resp.StatusCode,
		Kind:       kind,
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
		Message:    localHTTPStatusMessage(resp.StatusCode),
	}
}

func localHTTPStatusMessage(statusCode int) string {
	switch {
	case statusCode == http.StatusBadRequest:
		return "bad request"
	case statusCode == http.StatusUnauthorized:
		return "unauthorized"
	case statusCode == http.StatusForbidden:
		return "forbidden"
	case statusCode == http.StatusNotFound:
		return "not found"
	case statusCode == http.StatusRequestTimeout:
		return "request timeout"
	case statusCode == http.StatusTooManyRequests:
		return "rate limited"
	case statusCode >= 500 && statusCode <= 599:
		return "server error"
	default:
		return "unexpected status"
	}
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0
	}
	return when.Sub(now)
}
