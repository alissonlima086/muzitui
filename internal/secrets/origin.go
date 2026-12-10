package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

var (
	ErrOriginMismatch = errors.New("listenbrainz token is bound to a different origin")
	ErrOriginUnbound  = errors.New("listenbrainz token has no authorized origin")
)

// ListenBrainzCredential is stored inside the authenticated vault entry so the
// token is cryptographically bound to its approved API origin.
type ListenBrainzCredential struct {
	Token  string `json:"token"`
	Origin string `json:"origin"`
}

// NormalizeListenBrainzOrigin validates and canonicalizes an API URL to its
// origin (scheme://host[:port]). Non-loopback HTTP and embedded userinfo are
// rejected.
func NormalizeListenBrainzOrigin(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty listenbrainz url")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errors.New("invalid listenbrainz url")
	}
	if parsed.User != nil {
		return "", errors.New("listenbrainz url must not contain userinfo")
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", errors.New("invalid listenbrainz host")
	}
	if scheme != "https" {
		if !(scheme == "http" && (host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()))) {
			return "", errors.New("listenbrainz url must use https")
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

// EncodeListenBrainzCredential serializes a token bound to its normalized API origin.
func EncodeListenBrainzCredential(token, rawURL string) ([]byte, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("empty listenbrainz token")
	}
	origin, err := NormalizeListenBrainzOrigin(rawURL)
	if err != nil {
		return nil, err
	}
	return json.Marshal(ListenBrainzCredential{
		Token:  token,
		Origin: origin,
	})
}

// DecodeListenBrainzCredential parses an authenticated vault payload and
// verifies that an authorized origin is present.
func DecodeListenBrainzCredential(raw []byte) (ListenBrainzCredential, error) {
	var cred ListenBrainzCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return ListenBrainzCredential{}, ErrOriginUnbound
	}
	cred.Token = strings.TrimSpace(cred.Token)
	if cred.Token == "" {
		return ListenBrainzCredential{}, ErrNotFound
	}
	origin, err := NormalizeListenBrainzOrigin(cred.Origin)
	if err != nil {
		return ListenBrainzCredential{}, ErrOriginUnbound
	}
	cred.Origin = origin
	return cred, nil
}

// VerifyCredentialOrigin checks that rawURL resolves to the exact origin bound
// to the credential.
func VerifyCredentialOrigin(cred ListenBrainzCredential, rawURL string) error {
	targetOrigin, err := NormalizeListenBrainzOrigin(rawURL)
	if err != nil {
		return err
	}
	if cred.Origin == "" {
		return ErrOriginUnbound
	}
	if targetOrigin != cred.Origin {
		return fmt.Errorf("%w: authorized %s, target %s", ErrOriginMismatch, cred.Origin, targetOrigin)
	}
	return nil
}
