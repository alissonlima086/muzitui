package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type memoryDEKCache struct {
	entries   map[string][]byte
	fail      bool
	clearErr  error
	clears    int
	lastVault string
}

func newMemoryDEKCache() *memoryDEKCache {
	return &memoryDEKCache{entries: map[string][]byte{}}
}

func (c *memoryDEKCache) LoadDEK(_ context.Context, vaultID string) ([]byte, error) {
	if c.fail || c.entries == nil {
		return nil, ErrNotFound
	}
	dek, ok := c.entries[vaultID]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), dek...), nil
}

func (c *memoryDEKCache) StoreDEK(_ context.Context, vaultID string, dek []byte) error {
	if c.fail {
		return ErrUnavailable
	}
	if c.entries == nil {
		c.entries = map[string][]byte{}
	}
	c.lastVault = vaultID
	c.entries[vaultID] = append([]byte(nil), dek...)
	return nil
}

func (c *memoryDEKCache) ClearDEK(_ context.Context, vaultID string) error {
	c.clears++
	if c.clearErr != nil {
		return c.clearErr
	}
	if dek, ok := c.entries[vaultID]; ok {
		clear(dek)
		delete(c.entries, vaultID)
	}
	return nil
}

func fastTestVault(path string, cache DEKCache) *Vault {
	v := NewVault(path, cache)
	v.kdf = KDFParams{
		Algorithm: "argon2id",
		MemoryKiB: minArgonMemoryKiB,
		Time:      1,
		Threads:   1,
	}
	return v
}

func TestVaultDefaultArgon2idRoundTripAndTamperDetection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.v2")
	vault := NewVault(path, nil)

	token := []byte("private-listenbrainz-token-12345")
	passphrase := []byte("correct horse battery staple")

	if err := vault.SetWithPassphrase(ctx, ListenBrainzTokenName, token, passphrase); err != nil {
		t.Fatalf("SetWithPassphrase: %v", err)
	}

	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(onDisk, token) {
		t.Fatal("vault contains plaintext token")
	}
	if bytes.Contains(onDisk, passphrase) {
		t.Fatal("vault contains plaintext passphrase")
	}
	if _, err := os.Stat(filepath.Join(dir, "vault-key.v1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("vault-key.v1 must not exist")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("vault permissions = %o, err=%v", info.Mode().Perm(), err)
	}

	reopened := NewVault(path, nil)
	if _, err := reopened.Get(ctx, ListenBrainzTokenName); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked on fresh vault without cache, got %v", err)
	}
	if err := reopened.UnlockWithPassphrase(ctx, []byte("wrong passphrase")); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("expected ErrInvalidPassphrase, got %v", err)
	}
	if err := reopened.UnlockWithPassphrase(ctx, passphrase); err != nil {
		t.Fatalf("UnlockWithPassphrase: %v", err)
	}
	got, err := reopened.Get(ctx, ListenBrainzTokenName)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, token) {
		t.Fatalf("got %q, want %q", got, token)
	}

	// Tampering with ciphertext must fail authentication.
	var tampered diskVault
	if err := json.Unmarshal(onDisk, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.Entries[ListenBrainzTokenName].Ciphertext[0] ^= 0xff
	tamperedBytes, _ := json.Marshal(tampered)
	if err := os.WriteFile(path, tamperedBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Get(ctx, ListenBrainzTokenName); err == nil {
		t.Fatal("tampered ciphertext was accepted")
	}

	// Tampering with vault_id must fail AAD check during unlock.
	var tamperedID diskVault
	if err := json.Unmarshal(onDisk, &tamperedID); err != nil {
		t.Fatal(err)
	}
	tamperedID.VaultID = "ffffffffffffffffffffffffffffffff"
	tamperedIDBytes, _ := json.Marshal(tamperedID)
	if err := os.WriteFile(path, tamperedIDBytes, 0600); err != nil {
		t.Fatal(err)
	}
	reopened.Lock()
	if err := reopened.UnlockWithPassphrase(ctx, passphrase); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("tampered vault_id expected ErrInvalidPassphrase, got %v", err)
	}
}

func TestVaultRejectsWeakPassphrase(t *testing.T) {
	vault := fastTestVault(filepath.Join(t.TempDir(), "secrets.v2"), nil)
	if err := vault.SetWithPassphrase(context.Background(), ListenBrainzTokenName, []byte("tok"), []byte("short")); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatalf("expected ErrWeakPassphrase, got %v", err)
	}
}

func TestVaultRejectsSymlinksAndLoosePermissions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.v2")
	linkPath := filepath.Join(dir, "secrets.v2")

	vault := fastTestVault(realPath, nil)
	if err := vault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok"), []byte("strongpass")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}
	linkVault := fastTestVault(linkPath, nil)
	if err := linkVault.TryUnlockFromCache(ctx); !errors.Is(err, ErrSymlink) {
		t.Fatalf("expected ErrSymlink on read, got %v", err)
	}
	if err := linkVault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok2"), []byte("strongpass")); !errors.Is(err, ErrSymlink) {
		t.Fatalf("expected ErrSymlink on write, got %v", err)
	}

	if err := os.Chmod(realPath, 0644); err != nil {
		t.Fatal(err)
	}
	if err := vault.TryUnlockFromCache(ctx); !errors.Is(err, ErrInsecurePermissions) {
		t.Fatalf("expected ErrInsecurePermissions, got %v", err)
	}
}

func TestVaultCacheAutoUnlockRotationAndFallback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "secrets.v2")
	cache := newMemoryDEKCache()
	vault := fastTestVault(path, cache)

	if err := vault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok-one"), []byte("passphrase-1")); err != nil {
		t.Fatal(err)
	}
	if len(cache.entries) != 1 {
		t.Fatal("expected DEK cache to be populated")
	}

	// Reopened vault unlocks automatically from cache without passphrase.
	reopened := fastTestVault(path, cache)
	if err := reopened.TryUnlockFromCache(ctx); err != nil {
		t.Fatalf("TryUnlockFromCache: %v", err)
	}
	got, err := reopened.Get(ctx, ListenBrainzTokenName)
	if err != nil || string(got) != "tok-one" {
		t.Fatalf("Get = %q, err=%v", got, err)
	}

	// Corrupt cached DEK must be rejected and cleared.
	cache.entries[cache.lastVault][0] ^= 0xaa
	corruptReopen := fastTestVault(path, cache)
	if err := corruptReopen.TryUnlockFromCache(ctx); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked for corrupt cache DEK, got %v", err)
	}
	if len(cache.entries) != 0 {
		t.Fatal("corrupt cached DEK was not cleared")
	}

	// Unlocking with passphrase repopulates cache.
	if err := corruptReopen.UnlockWithPassphrase(ctx, []byte("passphrase-1")); err != nil {
		t.Fatalf("UnlockWithPassphrase: %v", err)
	}
	if len(cache.entries) != 1 {
		t.Fatal("expected cache to be repopulated after passphrase unlock")
	}

	// ChangePassphrase rotates vault_id and DEK, invalidating old passphrase.
	oldVaultID := cache.lastVault
	if err := corruptReopen.ChangePassphrase(ctx, []byte("passphrase-2")); err != nil {
		t.Fatalf("ChangePassphrase: %v", err)
	}
	if cache.lastVault == oldVaultID {
		t.Fatal("expected ChangePassphrase to rotate vault_id")
	}
	if _, stillOld := cache.entries[oldVaultID]; stillOld {
		t.Fatal("old vault_id was not cleared from cache on rotation")
	}

	afterRotate := fastTestVault(path, nil)
	if err := afterRotate.UnlockWithPassphrase(ctx, []byte("passphrase-1")); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("old passphrase should fail, got %v", err)
	}
	if err := afterRotate.UnlockWithPassphrase(ctx, []byte("passphrase-2")); err != nil {
		t.Fatalf("new passphrase should succeed, got %v", err)
	}
	got, err = afterRotate.Get(ctx, ListenBrainzTokenName)
	if err != nil || string(got) != "tok-one" {
		t.Fatalf("token after ChangePassphrase = %q, err=%v", got, err)
	}

	// Delete removes vault and clears cache.
	if err := corruptReopen.Delete(ctx, ListenBrainzTokenName); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(cache.entries) != 0 {
		t.Fatal("expected cache cleared on Delete")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected vault file removed when empty")
	}
}

func TestVaultScopedCacheClearPreservesOtherProfilesAndReportsPendingWarning(t *testing.T) {
	ctx := context.Background()
	cache := newMemoryDEKCache()
	vaultA := fastTestVault(filepath.Join(t.TempDir(), "secrets.v2"), cache)
	vaultB := fastTestVault(filepath.Join(t.TempDir(), "secrets.v2"), cache)

	if err := vaultA.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok-a"), []byte("passphrase-a")); err != nil {
		t.Fatal(err)
	}
	idA := cache.lastVault
	if err := vaultB.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok-b"), []byte("passphrase-b")); err != nil {
		t.Fatal(err)
	}
	idB := cache.lastVault

	// Rotating or deleting vault A must NOT erase vault B's cached DEK.
	if err := vaultA.Delete(ctx, ListenBrainzTokenName); err != nil {
		t.Fatal(err)
	}
	if _, existsA := cache.entries[idA]; existsA {
		t.Fatal("vault A DEK should have been cleared")
	}
	if _, existsB := cache.entries[idB]; !existsB {
		t.Fatal("vault B DEK was unexpectedly cleared by vault A deletion")
	}

	// Pending cleanup failure records a warning without failing rotation.
	cache.clearErr = ErrCacheCleanupPending
	if err := vaultB.ChangePassphrase(ctx, []byte("passphrase-b2")); err != nil {
		t.Fatalf("ChangePassphrase should succeed even with pending cache cleanup: %v", err)
	}
	if warn := vaultB.TakeCacheWarning(); !errors.Is(warn, ErrCacheCleanupPending) {
		t.Fatalf("expected ErrCacheCleanupPending warning, got %v", warn)
	}
	if warn := vaultB.TakeCacheWarning(); warn != nil {
		t.Fatalf("expected warning to clear after TakeCacheWarning, got %v", warn)
	}

	// If a DEK was previously cached and the keyring service later becomes
	// unavailable (ErrUnavailable), rotation must still warn that the old key
	// may remain cached when the service returns.
	cache.clearErr = ErrUnavailable
	if err := vaultB.ChangePassphrase(ctx, []byte("passphrase-b3")); err != nil {
		t.Fatalf("ChangePassphrase with unavailable cache failed: %v", err)
	}
	if warn := vaultB.TakeCacheWarning(); !errors.Is(warn, ErrCacheCleanupPending) {
		t.Fatalf("expected ErrCacheCleanupPending when clearing previously cached DEK from unavailable service, got %v", warn)
	}

	// Conversely, on a system where no keyring daemon was ever available
	// (StoreDEK always failed with ErrUnavailable), rotating must not emit a
	// false-positive warning.
	noKeyringCache := &memoryDEKCache{fail: true, clearErr: ErrUnavailable}
	vaultC := fastTestVault(filepath.Join(t.TempDir(), "secrets.v2"), noKeyringCache)
	if err := vaultC.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok-c"), []byte("passphrase-c")); err != nil {
		t.Fatal(err)
	}
	if err := vaultC.ChangePassphrase(ctx, []byte("passphrase-c2")); err != nil {
		t.Fatal(err)
	}
	if warn := vaultC.TakeCacheWarning(); warn != nil {
		t.Fatalf("unexpected false-positive warning on keyring-less system: %v", warn)
	}
}

func TestVaultRejectsRelativePathAndPreservesPreexistingInsecureDirectory(t *testing.T) {
	ctx := context.Background()
	relVault := fastTestVault("relative/secrets.v2", nil)
	if err := relVault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok"), []byte("strongpass")); !errors.Is(err, ErrRelativePath) {
		t.Fatalf("expected ErrRelativePath on write, got %v", err)
	}
	if _, err := relVault.Get(ctx, ListenBrainzTokenName); !errors.Is(err, ErrRelativePath) {
		t.Fatalf("expected ErrRelativePath on read, got %v", err)
	}

	// Relative XDG_DATA_HOME must be ignored per XDG spec.
	t.Setenv("XDG_DATA_HOME", "relative/xdg")
	defaultPath, err := DefaultVaultPath()
	if err != nil {
		t.Fatalf("DefaultVaultPath: %v", err)
	}
	if !filepath.IsAbs(defaultPath) {
		t.Fatalf("DefaultVaultPath returned relative path %q", defaultPath)
	}

	// Preexisting directory owned by current user with 0755 must preserve its
	// permissions (never silently chmod to 0700).
	readonlyOtherDir := filepath.Join(t.TempDir(), "preexisting-0755")
	if err := os.Mkdir(readonlyOtherDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(readonlyOtherDir, 0755); err != nil {
		t.Fatal(err)
	}
	okVault := fastTestVault(filepath.Join(readonlyOtherDir, "secrets.v2"), nil)
	if err := okVault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok"), []byte("strongpass")); err != nil {
		t.Fatalf("unexpected error on preexisting 0755 dir: %v", err)
	}
	info, err := os.Stat(readonlyOtherDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("preexisting directory permissions were mutated to %o; expected 0755", info.Mode().Perm())
	}

	// Preexisting group-writable directory (0775) must be rejected AND preserved.
	sharedDir := filepath.Join(t.TempDir(), "shared-writable")
	if err := os.Mkdir(sharedDir, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sharedDir, 0775); err != nil {
		t.Fatal(err)
	}
	sharedVault := fastTestVault(filepath.Join(sharedDir, "secrets.v2"), nil)
	if err := sharedVault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("tok"), []byte("strongpass")); !errors.Is(err, ErrInsecureDirectory) {
		t.Fatalf("expected ErrInsecureDirectory on 0775 dir, got %v", err)
	}
	sharedInfo, err := os.Stat(sharedDir)
	if err != nil {
		t.Fatal(err)
	}
	if sharedInfo.Mode().Perm() != 0775 {
		t.Fatalf("shared directory permissions were mutated to %o; expected 0775", sharedInfo.Mode().Perm())
	}
}

func TestVaultRecoversFromCorruptFileAndSupportsSnapshotRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "secrets.v2")
	if err := os.WriteFile(path, []byte("{corrupt json"), 0600); err != nil {
		t.Fatal(err)
	}

	vault := fastTestVault(path, nil)
	if err := vault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("recovered-token"), []byte("passphrase-ok")); err != nil {
		t.Fatalf("SetWithPassphrase should recover corrupt vault: %v", err)
	}

	snap, err := vault.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Clear()

	if err := vault.SetWithPassphrase(ctx, ListenBrainzTokenName, []byte("new-token"), []byte("another-pass")); err != nil {
		t.Fatal(err)
	}
	if err := vault.RestoreSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	got, err := vault.Get(ctx, ListenBrainzTokenName)
	if err != nil || string(got) != "recovered-token" {
		t.Fatalf("after RestoreSnapshot got %q, err=%v", got, err)
	}
}

func TestVaultRejectsOutOfBoundsKDFParameters(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "secrets.v2")
	bad := diskVault{
		Version: VaultVersion,
		VaultID: "0123456789abcdef0123456789abcdef",
		KDF: KDFParams{
			Algorithm: "argon2id",
			MemoryKiB: maxArgonMemoryKiB + 1,
			Time:      1,
			Threads:   1,
			Salt:      bytes.Repeat([]byte{1}, 32),
		},
	}
	raw, _ := json.Marshal(bad)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	vault := fastTestVault(path, nil)
	if err := vault.UnlockWithPassphrase(ctx, []byte("some-passphrase")); err == nil {
		t.Fatal("expected out-of-bounds KDF parameters to be rejected")
	}
}
