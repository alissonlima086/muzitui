//go:build linux

package secrets

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestSecretServiceDHSessionEncryptionRoundTrip(t *testing.T) {
	privA, pubA, err := generateDHKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	privB, pubB, err := generateDHKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	keyA, err := deriveSessionAESKey(privA, pubB)
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := deriveSessionAESKey(privB, pubA)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(keyA, keyB) {
		t.Fatal("derived DH session AES keys do not match")
	}
	if len(keyA) != 16 {
		t.Fatalf("expected 16-byte AES-128 key, got %d", len(keyA))
	}

	dek := bytes.Repeat([]byte{0x42}, 32)
	iv, ct, err := encryptSecretPayload(keyA, dek)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, dek) {
		t.Fatal("ciphertext contains plaintext DEK")
	}
	got, err := decryptSecretPayload(keyB, iv, ct)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("decrypted DEK mismatch")
	}

	// Invalid peer public key (1) must be rejected.
	if _, err := deriveSessionAESKey(privA, []byte{1}); err == nil {
		t.Fatal("expected invalid DH peer public key to fail")
	}
}

func TestSecretServiceFastFailsWithoutDBusAddress(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	cache := NewDefaultDEKCache()
	if _, err := cache.LoadDEK(context.Background(), "0123456789abcdef"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable without DBUS_SESSION_BUS_ADDRESS, got %v", err)
	}
	if err := cache.StoreDEK(context.Background(), "0123456789abcdef", make([]byte, 32)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on StoreDEK without bus, got %v", err)
	}
	if err := cache.ClearDEK(context.Background(), "0123456789abcdef"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on ClearDEK without bus, got %v", err)
	}
	if err := cache.ClearDEK(context.Background(), ""); err != nil {
		t.Fatalf("expected empty vaultID ClearDEK to be a safe no-op, got %v", err)
	}
}
