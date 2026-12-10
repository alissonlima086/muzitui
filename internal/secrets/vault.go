package secrets

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	VaultVersion          = 2
	ListenBrainzTokenName = "listenbrainz-token"
	MinPassphraseLength   = 8

	DefaultArgonMemoryKiB uint32 = 64 * 1024 // 64 MiB
	DefaultArgonTime      uint32 = 3
	DefaultArgonThreads   uint8  = 4
	SaltSize                     = 32
	VaultIDBytes                 = 16

	minArgonMemoryKiB uint32 = 16 * 1024  // 16 MiB
	maxArgonMemoryKiB uint32 = 512 * 1024 // 512 MiB
	minArgonTime      uint32 = 1
	maxArgonTime      uint32 = 20
	minArgonThreads   uint8  = 1
	maxArgonThreads   uint8  = 16
	minSaltSize              = 16
	maxSaltSize              = 64
)

var (
	ErrNotFound            = errors.New("secret not found")
	ErrLocked              = errors.New("secret vault is locked")
	ErrInvalidPassphrase   = errors.New("invalid vault passphrase")
	ErrWeakPassphrase      = errors.New("vault passphrase too short")
	ErrInsecurePermissions = errors.New("insecure secret file permissions")
	ErrInsecureDirectory   = errors.New("insecure secret vault directory permissions")
	ErrRelativePath        = errors.New("secret vault path must be absolute")
	ErrSymlink             = errors.New("secret vault path must not be a symlink")
	ErrUnavailable         = errors.New("secret store is unavailable")
	ErrCacheCleanupPending = errors.New("keyring cache cleanup is pending or failed")
)

// DEKCache is an optional session-level cache for the vault DEK (e.g., OS
// Secret Service). The encrypted vault file remains the single source of truth;
// cache failures always fall back cleanly to passphrase unlocking.
type DEKCache interface {
	LoadDEK(ctx context.Context, vaultID string) ([]byte, error)
	StoreDEK(ctx context.Context, vaultID string, dek []byte) error
	ClearDEK(ctx context.Context, vaultID string) error
}

// KDFParams records Argon2id derivation parameters stored alongside the vault.
type KDFParams struct {
	Algorithm string `json:"algorithm"`
	MemoryKiB uint32 `json:"memory_kib"`
	Time      uint32 `json:"time"`
	Threads   uint8  `json:"threads"`
	Salt      []byte `json:"salt"`
}

func DefaultKDFParams() KDFParams {
	return KDFParams{
		Algorithm: "argon2id",
		MemoryKiB: DefaultArgonMemoryKiB,
		Time:      DefaultArgonTime,
		Threads:   DefaultArgonThreads,
	}
}

type encryptedEntry struct {
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

type diskVault struct {
	Version    int                       `json:"version"`
	VaultID    string                    `json:"vault_id"`
	DEKCached  bool                      `json:"dek_cached,omitempty"`
	KDF        KDFParams                 `json:"kdf"`
	WrappedDEK encryptedEntry            `json:"wrapped_dek"`
	Entries    map[string]encryptedEntry `json:"entries"`
}

// VaultSnapshot captures the raw state of a vault on disk and in memory so
// callers can roll back cleanly if a companion config write fails.
type VaultSnapshot struct {
	existed           bool
	raw               []byte
	unlockedVaultID   string
	unlockedDEK       []byte
	unlockedDEKCached bool
}

// Clear wipes sensitive key bytes from a snapshot.
func (s *VaultSnapshot) Clear() {
	if s == nil {
		return
	}
	clear(s.raw)
	s.raw = nil
	clear(s.unlockedDEK)
	s.unlockedDEK = nil
	s.unlockedVaultID = ""
}

// Vault encrypts secrets with a random DEK wrapped under a passphrase-derived
// Argon2id KEK (envelope encryption). No plaintext key is ever persisted to disk.
type Vault struct {
	mu                sync.Mutex
	path              string
	cache             DEKCache
	kdf               KDFParams
	unlockedVaultID   string
	unlockedDEK       []byte
	unlockedDEKCached bool
	cacheWarning      error
}

func NewVault(path string, cache DEKCache) *Vault {
	return &Vault{
		path:  path,
		cache: cache,
		kdf:   DefaultKDFParams(),
	}
}

// DefaultVaultPath returns the standard XDG location for secrets.v2.
// Per the XDG Base Directory Specification, relative XDG_DATA_HOME values are ignored.
func DefaultVaultPath() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" || !filepath.IsAbs(home) {
			return "", fmt.Errorf("resolve home directory for secret vault: %w", err)
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "music", "secrets.v2"), nil
}

// Cache returns the currently configured optional DEK cache.
func (v *Vault) Cache() DEKCache {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cache
}

// SetCache replaces the optional DEK cache used by the vault.
func (v *Vault) SetCache(cache DEKCache) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.cache = cache
}

// PeekVaultMeta returns the vault_id and whether its DEK was ever cached in an
// external keyring.
func (v *Vault) PeekVaultMeta() (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.peekVaultMetaLocked()
}

// SyncCacheForUnlocked stores the currently unlocked DEK in the active cache
// (if any) and persists the dek_cached flag on disk when caching succeeds.
func (v *Vault) SyncCacheForUnlocked(ctx context.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cache == nil || len(v.unlockedDEK) != chacha20poly1305.KeySize || v.unlockedVaultID == "" {
		return
	}
	if err := v.cache.StoreDEK(ctx, v.unlockedVaultID, v.unlockedDEK); err == nil {
		v.unlockedDEKCached = true
		if vault, loadErr := v.loadLocked(); loadErr == nil && vault.VaultID == v.unlockedVaultID && !vault.DEKCached {
			vault.DEKCached = true
			_ = writeJSONAtomic(v.path, vault)
		}
	}
}

// ClearCacheEntry removes a specific vault_id from the given cache. If the key
// was previously cached (wasCached) and the cache service is unavailable,
// locked, or requires confirmation, ErrCacheCleanupPending is returned.
func (v *Vault) ClearCacheEntry(ctx context.Context, cache DEKCache, vaultID string, wasCached bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	err := clearCacheForID(ctx, cache, vaultID, wasCached)
	if err == nil && wasCached && vaultID != "" {
		if v.unlockedVaultID == vaultID {
			v.unlockedDEKCached = false
		}
		if vault, loadErr := v.loadLocked(); loadErr == nil && vault.VaultID == vaultID && vault.DEKCached {
			vault.DEKCached = false
			_ = writeJSONAtomic(v.path, vault)
		}
	}
	return err
}

// ClearCacheForCurrentVault removes only this vault's cached DEK from the
// configured DEKCache, returning ErrCacheCleanupPending if deletion failed,
// required user confirmation, or the service was unavailable for a cached key.
func (v *Vault) ClearCacheForCurrentVault(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vaultID, wasCached := v.peekVaultMetaLocked()
	err := clearCacheForID(ctx, v.cache, vaultID, wasCached)
	if err == nil && wasCached && vaultID != "" {
		if v.unlockedVaultID == vaultID {
			v.unlockedDEKCached = false
		}
		if vault, loadErr := v.loadLocked(); loadErr == nil && vault.VaultID == vaultID && vault.DEKCached {
			vault.DEKCached = false
			_ = writeJSONAtomic(v.path, vault)
		}
	}
	return err
}

// TakeCacheWarning returns and clears the last non-fatal keyring cache cleanup warning.
func (v *Vault) TakeCacheWarning() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	w := v.cacheWarning
	v.cacheWarning = nil
	return w
}

// Path returns the vault file path.
func (v *Vault) Path() string {
	return v.path
}

// Exists reports whether the v2 vault file exists on disk.
func (v *Vault) Exists() (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !filepath.IsAbs(v.path) {
		return false, ErrRelativePath
	}
	info, err := os.Lstat(v.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, ErrSymlink
	}
	return true, nil
}

// IsUnlocked reports whether a DEK is currently held in memory.
func (v *Vault) IsUnlocked() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.unlockedDEK) == chacha20poly1305.KeySize
}

// Lock wipes the cached DEK from process memory.
func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lockLocked()
}

func (v *Vault) lockLocked() {
	clear(v.unlockedDEK)
	v.unlockedDEK = nil
	v.unlockedVaultID = ""
	v.unlockedDEKCached = false
}

// Snapshot captures the current vault file and in-memory unlock state for rollback.
func (v *Vault) Snapshot() (*VaultSnapshot, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	snap := &VaultSnapshot{
		unlockedVaultID:   v.unlockedVaultID,
		unlockedDEKCached: v.unlockedDEKCached,
	}
	if len(v.unlockedDEK) > 0 {
		snap.unlockedDEK = append([]byte(nil), v.unlockedDEK...)
	}
	raw, err := readSecureFile(v.path)
	if err == nil {
		snap.existed = true
		snap.raw = raw
		return snap, nil
	}
	if errors.Is(err, ErrNotFound) {
		return snap, nil
	}
	// If the existing file is unreadable/corrupted, snapshot still allows best-effort rollback.
	return snap, nil
}

// RestoreSnapshot reverts the vault file, in-memory state, and optional cache.
func (v *Vault) RestoreSnapshot(ctx context.Context, snap *VaultSnapshot) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if snap == nil {
		return nil
	}
	currentID, currentCached := v.peekVaultMetaLocked()
	v.lockLocked()
	if snap.existed {
		if err := writeBytesAtomic(v.path, snap.raw); err != nil {
			return err
		}
	} else {
		if err := os.Remove(v.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if currentID != "" && currentID != snap.unlockedVaultID {
		v.clearCachedDEKLocked(ctx, currentID, currentCached)
	}
	if len(snap.unlockedDEK) == chacha20poly1305.KeySize {
		v.unlockedVaultID = snap.unlockedVaultID
		v.unlockedDEK = append([]byte(nil), snap.unlockedDEK...)
		v.unlockedDEKCached = snap.unlockedDEKCached
		if v.cache != nil && snap.unlockedDEKCached {
			_ = v.cache.StoreDEK(ctx, v.unlockedVaultID, v.unlockedDEK)
		}
	} else if currentID != "" {
		v.clearCachedDEKLocked(ctx, currentID, currentCached)
	}
	return nil
}

// TryUnlockFromCache attempts to unlock the vault using the optional OS keyring
// cache without prompting the user. Returns ErrLocked when no valid cached DEK
// is available.
func (v *Vault) TryUnlockFromCache(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		return err
	}
	if len(v.unlockedDEK) == chacha20poly1305.KeySize && v.unlockedVaultID == vault.VaultID {
		return nil
	}
	if v.cache == nil {
		return ErrLocked
	}
	dek, err := v.cache.LoadDEK(ctx, vault.VaultID)
	if err != nil {
		return ErrLocked
	}
	defer clear(dek)
	if len(dek) != chacha20poly1305.KeySize {
		v.clearCachedDEKLocked(ctx, vault.VaultID, true)
		return ErrLocked
	}
	if !verifyDEKAgainstEntries(dek, vault) {
		v.clearCachedDEKLocked(ctx, vault.VaultID, true)
		return ErrLocked
	}
	v.lockLocked()
	v.unlockedVaultID = vault.VaultID
	v.unlockedDEK = append([]byte(nil), dek...)
	v.unlockedDEKCached = true
	return nil
}

// UnlockWithPassphrase derives the KEK via Argon2id, unwraps the vault DEK,
// holds it in process memory, and opportunistically populates the OS cache.
func (v *Vault) UnlockWithPassphrase(ctx context.Context, passphrase []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		return err
	}
	if err := validateKDFParams(vault.KDF); err != nil {
		return err
	}
	kek := deriveKEK(passphrase, vault.KDF)
	defer clear(kek)

	dek, err := decryptBytes(kek, dekAAD(vault.VaultID), vault.WrappedDEK)
	if err != nil {
		return ErrInvalidPassphrase
	}
	defer clear(dek)
	if len(dek) != chacha20poly1305.KeySize {
		return ErrInvalidPassphrase
	}
	if !verifyDEKAgainstEntries(dek, vault) {
		return ErrInvalidPassphrase
	}

	v.lockLocked()
	v.unlockedVaultID = vault.VaultID
	v.unlockedDEK = append([]byte(nil), dek...)
	v.unlockedDEKCached = vault.DEKCached
	if v.cache != nil {
		if storeErr := v.cache.StoreDEK(ctx, vault.VaultID, dek); storeErr == nil {
			v.unlockedDEKCached = true
			if !vault.DEKCached {
				vault.DEKCached = true
				_ = writeJSONAtomic(v.path, vault)
			}
		}
	}
	return nil
}

// Get decrypts and returns a secret from an unlocked vault (or tries the
// optional cache once if locked).
func (v *Vault) Get(ctx context.Context, name string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		return nil, err
	}
	entry, ok := vault.Entries[name]
	if !ok {
		return nil, ErrNotFound
	}
	if len(v.unlockedDEK) != chacha20poly1305.KeySize || v.unlockedVaultID != vault.VaultID {
		if v.cache == nil {
			return nil, ErrLocked
		}
		dek, cacheErr := v.cache.LoadDEK(ctx, vault.VaultID)
		if cacheErr != nil {
			return nil, ErrLocked
		}
		defer clear(dek)
		if len(dek) != chacha20poly1305.KeySize {
			v.clearCachedDEKLocked(ctx, vault.VaultID, true)
			return nil, ErrLocked
		}
		plaintext, decErr := decryptBytes(dek, entryAAD(vault.VaultID, name), entry)
		if decErr != nil {
			v.clearCachedDEKLocked(ctx, vault.VaultID, true)
			return nil, ErrLocked
		}
		v.lockLocked()
		v.unlockedVaultID = vault.VaultID
		v.unlockedDEK = append([]byte(nil), dek...)
		v.unlockedDEKCached = true
		return plaintext, nil
	}
	return decryptBytes(v.unlockedDEK, entryAAD(vault.VaultID, name), entry)
}

// SetWithPassphrase creates or replaces the encrypted vault using a fresh
// vault_id, fresh random DEK, and a KEK derived from passphrase via Argon2id.
// It intentionally succeeds even if a previous vault was locked or corrupted.
func (v *Vault) SetWithPassphrase(ctx context.Context, name string, value []byte, passphrase []byte) error {
	if err := ValidatePassphrase(passphrase); err != nil {
		return err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	oldVaultID, oldDEKCached := v.peekVaultMetaLocked()

	vaultID, err := randomHex(VaultIDBytes)
	if err != nil {
		return fmt.Errorf("generate vault id: %w", err)
	}
	dek := make([]byte, chacha20poly1305.KeySize)
	if _, err := rand.Read(dek); err != nil {
		return fmt.Errorf("generate encryption key: %w", err)
	}
	defer clear(dek)

	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("generate kdf salt: %w", err)
	}
	params := v.kdf
	params.Salt = salt
	if err := validateKDFParams(params); err != nil {
		return err
	}

	kek := deriveKEK(passphrase, params)
	defer clear(kek)

	wrappedDEK, err := encryptBytes(kek, dekAAD(vaultID), dek)
	if err != nil {
		return err
	}
	entry, err := encryptBytes(dek, entryAAD(vaultID, name), value)
	if err != nil {
		return err
	}

	vault := &diskVault{
		Version:    VaultVersion,
		VaultID:    vaultID,
		KDF:        params,
		WrappedDEK: wrappedDEK,
		Entries: map[string]encryptedEntry{
			name: entry,
		},
	}
	if err := writeJSONAtomic(v.path, vault); err != nil {
		return err
	}

	v.lockLocked()
	v.unlockedVaultID = vaultID
	v.unlockedDEK = append([]byte(nil), dek...)
	v.clearCachedDEKLocked(ctx, oldVaultID, oldDEKCached)
	if v.cache != nil {
		if storeErr := v.cache.StoreDEK(ctx, vaultID, dek); storeErr == nil {
			v.unlockedDEKCached = true
			vault.DEKCached = true
			_ = writeJSONAtomic(v.path, vault)
		}
	}
	return nil
}

// SetUnlocked updates an entry in an already-unlocked vault without changing
// the vault passphrase.
func (v *Vault) SetUnlocked(ctx context.Context, name string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		return err
	}
	if len(v.unlockedDEK) != chacha20poly1305.KeySize || v.unlockedVaultID != vault.VaultID {
		return ErrLocked
	}
	entry, err := encryptBytes(v.unlockedDEK, entryAAD(vault.VaultID, name), value)
	if err != nil {
		return err
	}
	vault.Entries[name] = entry
	return writeJSONAtomic(v.path, vault)
}

// ChangePassphrase rotates the vault_id, DEK, and Argon2id salt/KEK for an
// already-unlocked vault, re-encrypting all entries and updating the OS cache.
func (v *Vault) ChangePassphrase(ctx context.Context, newPassphrase []byte) error {
	if err := ValidatePassphrase(newPassphrase); err != nil {
		return err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		return err
	}
	if len(v.unlockedDEK) != chacha20poly1305.KeySize || v.unlockedVaultID != vault.VaultID {
		return ErrLocked
	}

	plainEntries := make(map[string][]byte, len(vault.Entries))
	defer func() {
		for _, pt := range plainEntries {
			clear(pt)
		}
	}()
	for name, entry := range vault.Entries {
		pt, decErr := decryptBytes(v.unlockedDEK, entryAAD(vault.VaultID, name), entry)
		if decErr != nil {
			return decErr
		}
		plainEntries[name] = pt
	}

	newVaultID, err := randomHex(VaultIDBytes)
	if err != nil {
		return fmt.Errorf("generate vault id: %w", err)
	}
	newDEK := make([]byte, chacha20poly1305.KeySize)
	if _, err := rand.Read(newDEK); err != nil {
		return fmt.Errorf("generate encryption key: %w", err)
	}
	defer clear(newDEK)

	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("generate kdf salt: %w", err)
	}
	params := v.kdf
	params.Salt = salt
	if err := validateKDFParams(params); err != nil {
		return err
	}

	kek := deriveKEK(newPassphrase, params)
	defer clear(kek)

	wrappedDEK, err := encryptBytes(kek, dekAAD(newVaultID), newDEK)
	if err != nil {
		return err
	}
	newEntries := make(map[string]encryptedEntry, len(plainEntries))
	for name, pt := range plainEntries {
		enc, encErr := encryptBytes(newDEK, entryAAD(newVaultID, name), pt)
		if encErr != nil {
			return encErr
		}
		newEntries[name] = enc
	}

	updated := &diskVault{
		Version:    VaultVersion,
		VaultID:    newVaultID,
		KDF:        params,
		WrappedDEK: wrappedDEK,
		Entries:    newEntries,
	}
	if err := writeJSONAtomic(v.path, updated); err != nil {
		return err
	}

	oldVaultID := vault.VaultID
	oldDEKCached := vault.DEKCached || v.unlockedDEKCached
	v.lockLocked()
	v.unlockedVaultID = newVaultID
	v.unlockedDEK = append([]byte(nil), newDEK...)
	v.clearCachedDEKLocked(ctx, oldVaultID, oldDEKCached)
	if v.cache != nil {
		if storeErr := v.cache.StoreDEK(ctx, newVaultID, newDEK); storeErr == nil {
			v.unlockedDEKCached = true
			updated.DEKCached = true
			_ = writeJSONAtomic(v.path, updated)
		}
	}
	return nil
}

// Delete removes a secret entry. When the last entry is removed, the vault file
// and any cached DEK are removed cleanly.
func (v *Vault) Delete(ctx context.Context, name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	vault, err := v.loadLocked()
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return v.resetLocked(ctx)
		}
		// If the vault file is corrupted and caller is removing the token, reset it.
		return v.resetLocked(ctx)
	}
	delete(vault.Entries, name)
	if len(vault.Entries) == 0 {
		return v.resetLocked(ctx)
	}
	return writeJSONAtomic(v.path, vault)
}

// Reset removes the vault file, in-memory key, and OS cache entry.
func (v *Vault) Reset(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.resetLocked(ctx)
}

func (v *Vault) resetLocked(ctx context.Context) error {
	oldVaultID, oldDEKCached := v.peekVaultMetaLocked()
	v.lockLocked()
	v.clearCachedDEKLocked(ctx, oldVaultID, oldDEKCached)
	if err := os.Remove(v.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove secret vault: %w", err)
	}
	return nil
}

func (v *Vault) peekVaultMetaLocked() (string, bool) {
	if vault, err := v.loadLocked(); err == nil && vault != nil {
		cached := vault.DEKCached || (v.unlockedVaultID == vault.VaultID && v.unlockedDEKCached)
		return vault.VaultID, cached
	}
	if v.unlockedVaultID != "" {
		return v.unlockedVaultID, v.unlockedDEKCached
	}
	return "", false
}

func (v *Vault) clearCachedDEKLocked(ctx context.Context, vaultID string, wasCached bool) {
	if err := clearCacheForID(ctx, v.cache, vaultID, wasCached); err != nil {
		v.cacheWarning = err
	}
}

func clearCacheForID(ctx context.Context, cache DEKCache, vaultID string, wasCached bool) error {
	if vaultID == "" {
		return nil
	}
	if cache == nil {
		if wasCached {
			return ErrCacheCleanupPending
		}
		return nil
	}
	err := cache.ClearDEK(ctx, vaultID)
	if err == nil || errors.Is(err, ErrNotFound) {
		return nil
	}
	if errors.Is(err, ErrUnavailable) && !wasCached {
		return nil
	}
	return ErrCacheCleanupPending
}

// ValidatePassphrase enforces the minimum vault passphrase requirement.
func ValidatePassphrase(passphrase []byte) error {
	if utf8.RuneCount(passphrase) < MinPassphraseLength {
		return ErrWeakPassphrase
	}
	return nil
}

func (v *Vault) loadLocked() (*diskVault, error) {
	if !filepath.IsAbs(v.path) {
		return nil, ErrRelativePath
	}
	data, err := readSecureFile(v.path)
	if err != nil {
		return nil, err
	}
	defer clear(data)

	var vault diskVault
	if err := json.Unmarshal(data, &vault); err != nil {
		return nil, fmt.Errorf("decode secret vault: %w", err)
	}
	if vault.Version != VaultVersion {
		return nil, fmt.Errorf("unsupported secret vault version %d", vault.Version)
	}
	if vault.VaultID == "" {
		return nil, errors.New("missing vault id")
	}
	if vault.Entries == nil {
		vault.Entries = map[string]encryptedEntry{}
	}
	return &vault, nil
}

func validateKDFParams(p KDFParams) error {
	if p.Algorithm != "argon2id" {
		return fmt.Errorf("unsupported kdf algorithm %q", p.Algorithm)
	}
	if p.MemoryKiB < minArgonMemoryKiB || p.MemoryKiB > maxArgonMemoryKiB {
		return fmt.Errorf("kdf memory_kib out of bounds: %d", p.MemoryKiB)
	}
	if p.Time < minArgonTime || p.Time > maxArgonTime {
		return fmt.Errorf("kdf time out of bounds: %d", p.Time)
	}
	if p.Threads < minArgonThreads || p.Threads > maxArgonThreads {
		return fmt.Errorf("kdf threads out of bounds: %d", p.Threads)
	}
	if len(p.Salt) < minSaltSize || len(p.Salt) > maxSaltSize {
		return fmt.Errorf("kdf salt length out of bounds: %d", len(p.Salt))
	}
	return nil
}

func deriveKEK(passphrase []byte, p KDFParams) []byte {
	return argon2.IDKey(passphrase, p.Salt, p.Time, p.MemoryKiB, p.Threads, chacha20poly1305.KeySize)
}

func verifyDEKAgainstEntries(dek []byte, vault *diskVault) bool {
	for name, entry := range vault.Entries {
		pt, err := decryptBytes(dek, entryAAD(vault.VaultID, name), entry)
		if err != nil {
			return false
		}
		clear(pt)
		return true
	}
	return true
}

func dekAAD(vaultID string) []byte {
	return []byte("music-secrets-v2:dek:" + vaultID)
}

func entryAAD(vaultID, name string) []byte {
	return []byte("music-secrets-v2:entry:" + vaultID + ":" + name)
}

func randomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func encryptBytes(key, aad, plaintext []byte) (encryptedEntry, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return encryptedEntry{}, fmt.Errorf("initialize secret encryption: %w", err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return encryptedEntry{}, fmt.Errorf("generate secret nonce: %w", err)
	}
	ciphertext := aead.Seal(nil, nonce, plaintext, aad)
	return encryptedEntry{Nonce: nonce, Ciphertext: ciphertext}, nil
}

func decryptBytes(key, aad []byte, entry encryptedEntry) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, fmt.Errorf("initialize secret decryption: %w", err)
	}
	if len(entry.Nonce) != aead.NonceSize() {
		return nil, errors.New("invalid secret nonce size")
	}
	plaintext, err := aead.Open(nil, entry.Nonce, entry.Ciphertext, aad)
	if err != nil {
		return nil, errors.New("secret authentication failed")
	}
	return plaintext, nil
}

func writeJSONAtomic(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode secret file: %w", err)
	}
	defer clear(raw)
	raw = append(raw, '\n')
	return writeBytesAtomic(path, raw)
}

func writeBytesAtomic(path string, content []byte) error {
	if !filepath.IsAbs(path) {
		return ErrRelativePath
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return ErrSymlink
	}
	dir := filepath.Dir(path)
	dirInfo, statErr := os.Lstat(dir)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create secret directory: %w", err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return fmt.Errorf("protect secret directory: %w", err)
		}
	} else if statErr != nil {
		return fmt.Errorf("inspect secret directory: %w", statErr)
	} else {
		if err := validateExistingSecretDir(dirInfo); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".secrets-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary secret file: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		return fmt.Errorf("protect secret file: %w", err)
	}
	if _, err := tmp.Write(content); err != nil {
		return fmt.Errorf("write secret file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync secret file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close secret file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("commit secret file: %w", err)
	}
	committed = true
	if handle, err := os.Open(dir); err == nil {
		_ = handle.Sync()
		_ = handle.Close()
	}
	return nil
}
