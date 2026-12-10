//go:build linux

package secrets

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	secretServiceName      = "org.freedesktop.secrets"
	secretServicePath      = dbus.ObjectPath("/org/freedesktop/secrets")
	secretDefaultAliasPath = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")

	secretServiceIface    = "org.freedesktop.Secret.Service"
	secretCollectionIface = "org.freedesktop.Secret.Collection"
	secretItemIface       = "org.freedesktop.Secret.Item"
	secretSessionIface    = "org.freedesktop.Secret.Session"

	secretAlgoDH = "dh-ietf1024-sha256-aes128-cbc-pkcs7"

	secretNameCheckTimeout = 500 * time.Millisecond
	secretOpTimeout        = 1500 * time.Millisecond

	secretAttrApp  = "muzic" // Stable lookup ID for existing vault keys.
	secretAttrType = "vault-dek"
)

// RFC 2409 Second Oakley Group (1024-bit MODP prime) required by the
// Freedesktop Secret Service dh-ietf1024-sha256-aes128-cbc-pkcs7 algorithm.
const dhGroup2PrimeHex = "FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD1" +
	"29024E088A67CC74020BBEA63B139B22514A08798E3404DD" +
	"EF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245" +
	"E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED" +
	"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381" +
	"FFFFFFFFFFFFFFFF"

var (
	dhPrime     = mustParseHexBigInt(dhGroup2PrimeHex)
	dhGenerator = big.NewInt(2)
	dhOne       = big.NewInt(1)
	dhPrimeM1   = new(big.Int).Sub(dhPrime, dhOne)
)

func mustParseHexBigInt(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("invalid DH prime constant")
	}
	return v
}

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// SecretServiceCache is a non-intrusive Freedesktop Secret Service cache for
// the vault DEK. It checks NameHasOwner first without triggering D-Bus
// activation and never calls Collection.Unlock, so minimal Linux setups
// (Arch/NixOS/Hyprland without a keyring daemon) fall back immediately.
type SecretServiceCache struct{}

// NewDefaultDEKCache returns the platform optional DEK cache.
func NewDefaultDEKCache() DEKCache {
	return &SecretServiceCache{}
}

func (c *SecretServiceCache) LoadDEK(ctx context.Context, vaultID string) ([]byte, error) {
	if vaultID == "" {
		return nil, ErrNotFound
	}
	opCtx, cancel := withTimeout(ctx, secretOpTimeout)
	defer cancel()

	conn, err := connectUnlockedSecretService(opCtx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	sessionPath, aesKey, err := openEncryptedSession(opCtx, conn)
	if err != nil {
		return nil, err
	}
	defer clear(aesKey)
	defer closeSecretSession(conn, sessionPath)

	attrs := map[string]string{
		"application": secretAttrApp,
		"type":        secretAttrType,
		"vault_id":    vaultID,
	}
	items, err := searchCollectionItems(opCtx, conn, attrs)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}

	var sec dbusSecret
	call := conn.Object(secretServiceName, items[0]).CallWithContext(
		opCtx, secretItemIface+".GetSecret", 0, sessionPath,
	)
	if err := call.Store(&sec); err != nil {
		return nil, fmt.Errorf("secret service get secret: %w", err)
	}
	dek, err := decryptSecretPayload(aesKey, sec.Parameters, sec.Value)
	if err != nil {
		return nil, err
	}
	if len(dek) != chacha20poly1305.KeySize {
		clear(dek)
		return nil, errors.New("invalid cached dek length")
	}
	return dek, nil
}

func (c *SecretServiceCache) StoreDEK(ctx context.Context, vaultID string, dek []byte) error {
	if vaultID == "" || len(dek) != chacha20poly1305.KeySize {
		return errors.New("invalid vault dek")
	}
	opCtx, cancel := withTimeout(ctx, secretOpTimeout)
	defer cancel()

	conn, err := connectUnlockedSecretService(opCtx)
	if err != nil {
		return err
	}
	defer conn.Close()

	sessionPath, aesKey, err := openEncryptedSession(opCtx, conn)
	if err != nil {
		return err
	}
	defer clear(aesKey)
	defer closeSecretSession(conn, sessionPath)

	iv, ciphertext, err := encryptSecretPayload(aesKey, dek)
	if err != nil {
		return err
	}
	props := map[string]dbus.Variant{
		secretItemIface + ".Label": dbus.MakeVariant("MuziTUI ListenBrainz Vault Key"),
		secretItemIface + ".Attributes": dbus.MakeVariant(map[string]string{
			"application": secretAttrApp,
			"type":        secretAttrType,
			"vault_id":    vaultID,
		}),
	}
	sec := dbusSecret{
		Session:     sessionPath,
		Parameters:  iv,
		Value:       ciphertext,
		ContentType: "application/octet-stream",
	}

	var itemPath, promptPath dbus.ObjectPath
	call := conn.Object(secretServiceName, secretDefaultAliasPath).CallWithContext(
		opCtx, secretCollectionIface+".CreateItem", 0, props, sec, true,
	)
	if err := call.Store(&itemPath, &promptPath); err != nil {
		return fmt.Errorf("secret service store dek: %w", err)
	}
	if promptPath != "/" && promptPath != "" {
		return ErrLocked
	}
	return nil
}

func (c *SecretServiceCache) ClearDEK(ctx context.Context, vaultID string) error {
	if vaultID == "" {
		return nil
	}
	opCtx, cancel := withTimeout(ctx, secretOpTimeout)
	defer cancel()

	conn, err := connectUnlockedSecretService(opCtx)
	if err != nil {
		if errors.Is(err, ErrLocked) {
			return ErrCacheCleanupPending
		}
		return err
	}
	defer conn.Close()

	attrs := map[string]string{
		"application": secretAttrApp,
		"type":        secretAttrType,
		"vault_id":    vaultID,
	}
	items, err := searchCollectionItems(opCtx, conn, attrs)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCacheCleanupPending, err)
	}
	var cleanupPending bool
	for _, item := range items {
		var promptPath dbus.ObjectPath
		callErr := conn.Object(secretServiceName, item).CallWithContext(
			opCtx, secretItemIface+".Delete", 0,
		).Store(&promptPath)
		if callErr != nil || (promptPath != "/" && promptPath != "") {
			cleanupPending = true
		}
	}
	if cleanupPending {
		return ErrCacheCleanupPending
	}
	return nil
}

func withTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	if deadline, ok := parent.Deadline(); ok && time.Until(deadline) < d {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, d)
}

func connectUnlockedSecretService(ctx context.Context) (*dbus.Conn, error) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return nil, ErrUnavailable
	}

	checkCtx, cancel := withTimeout(ctx, secretNameCheckTimeout)
	defer cancel()

	// Bind the connection lifetime to the caller's opCtx (not checkCtx), so
	// canceling checkCtx on return does not tear down the live session bus.
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, ErrUnavailable
	}

	var hasOwner bool
	err = conn.BusObject().CallWithContext(
		checkCtx, "org.freedesktop.DBus.NameHasOwner", 0, secretServiceName,
	).Store(&hasOwner)
	if err != nil || !hasOwner {
		_ = conn.Close()
		return nil, ErrUnavailable
	}

	// Verify the default collection exists and is already unlocked without
	// invoking Unlock (which could block on a GUI prompt or hang on Wayland).
	var lockedVariant dbus.Variant
	err = conn.Object(secretServiceName, secretDefaultAliasPath).CallWithContext(
		checkCtx, "org.freedesktop.DBus.Properties.Get", 0, secretCollectionIface, "Locked",
	).Store(&lockedVariant)
	if err != nil {
		_ = conn.Close()
		return nil, ErrUnavailable
	}
	locked, ok := lockedVariant.Value().(bool)
	if !ok || locked {
		_ = conn.Close()
		return nil, ErrLocked
	}
	return conn, nil
}

func openEncryptedSession(ctx context.Context, conn *dbus.Conn) (dbus.ObjectPath, []byte, error) {
	priv, pubBytes, err := generateDHKeyPair()
	if err != nil {
		return "", nil, err
	}
	defer func() {
		priv.SetInt64(0)
	}()

	var output dbus.Variant
	var sessionPath dbus.ObjectPath
	call := conn.Object(secretServiceName, secretServicePath).CallWithContext(
		ctx, secretServiceIface+".OpenSession", 0, secretAlgoDH, dbus.MakeVariant(pubBytes),
	)
	if err := call.Store(&output, &sessionPath); err != nil {
		return "", nil, fmt.Errorf("secret service open session: %w", err)
	}
	serverPubBytes, ok := output.Value().([]byte)
	if !ok || len(serverPubBytes) == 0 {
		closeSecretSession(conn, sessionPath)
		return "", nil, errors.New("secret service returned invalid DH public key")
	}
	aesKey, err := deriveSessionAESKey(priv, serverPubBytes)
	if err != nil {
		closeSecretSession(conn, sessionPath)
		return "", nil, err
	}
	return sessionPath, aesKey, nil
}

func closeSecretSession(conn *dbus.Conn, sessionPath dbus.ObjectPath) {
	if conn == nil || sessionPath == "" || sessionPath == "/" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_ = conn.Object(secretServiceName, sessionPath).CallWithContext(ctx, secretSessionIface+".Close", 0).Err
}

func searchCollectionItems(ctx context.Context, conn *dbus.Conn, attrs map[string]string) ([]dbus.ObjectPath, error) {
	var items []dbus.ObjectPath
	call := conn.Object(secretServiceName, secretDefaultAliasPath).CallWithContext(
		ctx, secretCollectionIface+".SearchItems", 0, attrs,
	)
	if err := call.Store(&items); err != nil {
		return nil, fmt.Errorf("secret service search items: %w", err)
	}
	return items, nil
}

func generateDHKeyPair() (*big.Int, []byte, error) {
	privBytes := make([]byte, 128)
	if _, err := rand.Read(privBytes); err != nil {
		return nil, nil, err
	}
	defer clear(privBytes)
	priv := new(big.Int).SetBytes(privBytes)
	priv.Mod(priv, dhPrimeM1)
	if priv.Cmp(dhOne) <= 0 {
		priv.SetInt64(2)
	}
	pub := new(big.Int).Exp(dhGenerator, priv, dhPrime)
	return priv, pub.Bytes(), nil
}

func deriveSessionAESKey(priv *big.Int, serverPubBytes []byte) ([]byte, error) {
	serverPub := new(big.Int).SetBytes(serverPubBytes)
	if serverPub.Cmp(dhOne) <= 0 || serverPub.Cmp(dhPrimeM1) >= 0 {
		return nil, errors.New("invalid DH peer public key")
	}
	sharedInt := new(big.Int).Exp(serverPub, priv, dhPrime)
	shared := make([]byte, 128)
	sharedInt.FillBytes(shared)
	sharedInt.SetInt64(0)
	defer clear(shared)

	aesKey, err := hkdf.Key(sha256.New, shared, nil, "", 16)
	if err != nil {
		return nil, fmt.Errorf("derive secret service session key: %w", err)
	}
	return aesKey, nil
}

func encryptSecretPayload(aesKey, plaintext []byte) ([]byte, []byte, error) {
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, nil, err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return nil, nil, err
	}
	padded := pkcs7Pad(plaintext, aes.BlockSize)
	defer clear(padded)
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)
	return iv, ciphertext, nil
}

func decryptSecretPayload(aesKey, iv, ciphertext []byte) ([]byte, error) {
	if len(iv) != aes.BlockSize || len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("invalid secret service ciphertext framing")
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(padded, ciphertext)
	plaintext, err := pkcs7Unpad(padded, aes.BlockSize)
	if err != nil {
		clear(padded)
		return nil, err
	}
	out := append([]byte(nil), plaintext...)
	clear(padded)
	return out, nil
}

func pkcs7Pad(src []byte, blockSize int) []byte {
	padLen := blockSize - (len(src) % blockSize)
	out := make([]byte, len(src)+padLen)
	copy(out, src)
	copy(out[len(src):], bytes.Repeat([]byte{byte(padLen)}, padLen))
	return out
}

func pkcs7Unpad(src []byte, blockSize int) ([]byte, error) {
	if len(src) == 0 || len(src)%blockSize != 0 {
		return nil, errors.New("invalid pkcs7 block length")
	}
	padLen := int(src[len(src)-1])
	if padLen == 0 || padLen > blockSize || padLen > len(src) {
		return nil, errors.New("invalid pkcs7 padding")
	}
	var bad byte
	for i := len(src) - padLen; i < len(src); i++ {
		bad |= src[i] ^ byte(padLen)
	}
	if bad != 0 {
		return nil, errors.New("invalid pkcs7 padding")
	}
	return src[:len(src)-padLen], nil
}
