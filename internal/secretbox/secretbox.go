// Package secretbox encrypts small secrets (git provider tokens, webhook
// signing secrets, etc.) at rest using AES-256-GCM, so a database dump or
// read-replica leak does not hand out live credentials.
//
// Ciphertext is self-describing: it carries a fixed "enc:v1:" prefix, so a
// column that already holds unencrypted legacy data can be migrated in
// place. Decrypt returns any non-prefixed value unchanged (treating it as
// legacy plaintext) instead of erroring, and callers that write through
// Encrypt naturally re-encrypt a row the next time they touch it.
package secretbox

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sync"

	"golang.org/x/crypto/hkdf"
)

// Prefix marks a value in a secret column as AES-GCM ciphertext produced by
// this package, as opposed to legacy plaintext predating encryption.
const Prefix = "enc:v1:"

// KeyProvider supplies the raw 32-byte root key material used to derive the
// AES-256-GCM key. EnvKeyProvider is the only implementation today; a future
// KMS-backed provider (e.g. AWS KMS Decrypt) can implement this interface
// without any change to SecretBox or its callers.
type KeyProvider interface {
	RootKey(ctx context.Context) ([]byte, error)
}

// SecretBox encrypts/decrypts strings for storage in a TEXT column.
type SecretBox struct {
	webhookKey []byte // see WebhookSecret
	gcm        cipher.AEAD
}

// New derives an AES-GCM cipher from the key provider's root key via HKDF,
// domain-separated by info so different call sites never reuse the same
// derived key even when they share a root key.
func New(ctx context.Context, provider KeyProvider, info string) (*SecretBox, error) {
	root, err := provider.RootKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("secretbox: loading root key: %w", err)
	}
	if len(root) == 0 {
		return nil, errors.New("secretbox: root key is empty")
	}
	var key [32]byte
	if _, err := io.ReadFull(hkdf.New(sha256.New, root, nil, []byte(info)), key[:]); err != nil {
		return nil, fmt.Errorf("secretbox: deriving key: %w", err)
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("secretbox: creating cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: creating gcm: %w", err)
	}
	var webhookKey [32]byte
	if _, err := io.ReadFull(hkdf.New(sha256.New, root, nil, []byte(domainWebhookSecrets)), webhookKey[:]); err != nil {
		return nil, fmt.Errorf("secretbox: deriving webhook key: %w", err)
	}
	return &SecretBox{gcm: gcm, webhookKey: webhookKey[:]}, nil
}

// Encrypt returns a "enc:v1:"-prefixed, base64-encoded ciphertext safe for
// storing in a TEXT column. Empty plaintext encrypts to an empty string (so
// clearing a secret is a no-op round trip, not a decrypt error later).
func (b *SecretBox) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("secretbox: generating nonce: %w", err)
	}
	ciphertext := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return Prefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// Decrypt reverses Encrypt. A value without the "enc:v1:" prefix (empty
// string, a legacy plaintext token, or a non-secret placeholder like "NA")
// is returned unchanged, so already-migrated and not-yet-migrated rows read
// back correctly side by side.
func (b *SecretBox) Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	rest, ok := cutPrefix(value)
	if !ok {
		return value, nil
	}
	data, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return "", fmt.Errorf("secretbox: decoding ciphertext: %w", err)
	}
	nonceSize := b.gcm.NonceSize()
	if len(data) < nonceSize {
		return "", errors.New("secretbox: ciphertext too short")
	}
	nonce, ciphertext := data[:nonceSize], data[nonceSize:]
	plaintext, err := b.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("secretbox: decrypting: %w", err)
	}
	return string(plaintext), nil
}

func cutPrefix(s string) (string, bool) {
	if len(s) < len(Prefix) || s[:len(Prefix)] != Prefix {
		return "", false
	}
	return s[len(Prefix):], true
}

// EnvKeyProvider reads the root key once from the ENCRYPTION_KEY environment
// variable (64 hex characters = 32 bytes) and caches it in memory.
type EnvKeyProvider struct {
	once sync.Once
	key  []byte
	err  error
	// Getenv is overridable for tests; defaults to os.Getenv.
	Getenv func(string) string
}

func (p *EnvKeyProvider) RootKey(ctx context.Context) ([]byte, error) {
	p.once.Do(func() {
		p.key, p.err = loadEncryptionKey(p.getenv())
	})
	return p.key, p.err
}

func (p *EnvKeyProvider) getenv() func(string) string {
	if p.Getenv != nil {
		return p.Getenv
	}
	return osGetenv
}
