package secrets

import (
	"errors"
	"testing"
)

func TestNormalizeListenBrainzOrigin(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"https://api.listenbrainz.org", "https://api.listenbrainz.org", false},
		{"HTTPS://API.ListenBrainz.org:443/1/submit", "https://api.listenbrainz.org", false},
		{"https://lb.example.com:8443/api", "https://lb.example.com:8443", false},
		{"http://localhost:8080/v1", "http://localhost:8080", false},
		{"http://127.0.0.1:80/v1", "http://127.0.0.1", false},
		{"http://[::1]:9000", "http://[::1]:9000", false},
		{"http://api.listenbrainz.org", "", true},
		{"https://user:pass@api.listenbrainz.org", "", true},
		{"ftp://api.listenbrainz.org", "", true},
		{"", "", true},
	}

	for _, tc := range tests {
		got, err := NormalizeListenBrainzOrigin(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeListenBrainzOrigin(%q) = %q, expected error", tc.input, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("NormalizeListenBrainzOrigin(%q) = (%q, %v), want (%q, nil)", tc.input, got, err, tc.want)
		}
	}
}

func TestListenBrainzCredentialOriginBinding(t *testing.T) {
	raw, err := EncodeListenBrainzCredential("my-token", "https://api.listenbrainz.org:443/extra")
	if err != nil {
		t.Fatalf("EncodeListenBrainzCredential: %v", err)
	}
	cred, err := DecodeListenBrainzCredential(raw)
	if err != nil {
		t.Fatalf("DecodeListenBrainzCredential: %v", err)
	}
	if cred.Token != "my-token" || cred.Origin != "https://api.listenbrainz.org" {
		t.Fatalf("unexpected credential: %+v", cred)
	}
	if err := VerifyCredentialOrigin(cred, "https://API.LISTENBRAINZ.ORG/1/validate-token"); err != nil {
		t.Fatalf("matching origin rejected: %v", err)
	}
	if err := VerifyCredentialOrigin(cred, "https://evil.example.com"); !errors.Is(err, ErrOriginMismatch) {
		t.Fatalf("expected ErrOriginMismatch, got %v", err)
	}
	if _, err := DecodeListenBrainzCredential([]byte("legacy-raw-token-without-origin")); !errors.Is(err, ErrOriginUnbound) {
		t.Fatalf("expected ErrOriginUnbound for unbound payload, got %v", err)
	}
}
