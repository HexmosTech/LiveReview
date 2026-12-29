package secretbox

import (
	"context"
	"sync"
)

// domainIntegrationSecrets is the HKDF info string for every column covered by the
// first encryption-at-rest pass: integration_tokens (access/refresh/client_secret/
// pat_token) and webhook_registry.webhook_secret. A later pass covering AI connector
// keys, chat-ops bot tokens, etc. should use its own info string so that key material
// never overlaps across unrelated secret categories.
const domainIntegrationSecrets = "livereview-integration-secrets-v1"

var (
	defaultMu  sync.Mutex
	defaultBox *SecretBox
)

// Init builds the package-level default box from provider, so startup fails fast on a
// missing or malformed ENCRYPTION_KEY instead of on a later request.
func Init(ctx context.Context, provider KeyProvider) error {
	box, err := New(ctx, provider, domainIntegrationSecrets)
	if err != nil {
		return err
	}
	defaultMu.Lock()
	defer defaultMu.Unlock()
	defaultBox = box
	return nil
}

// defaultInstance builds the default box from the environment if Init was never called
// (e.g. a one-off script).
func defaultInstance() (*SecretBox, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultBox == nil {
		box, err := New(context.Background(), &EnvKeyProvider{Getenv: getenvOrDotEnv}, domainIntegrationSecrets)
		if err != nil {
			return nil, err
		}
		defaultBox = box
	}
	return defaultBox, nil
}

// Encrypt encrypts plaintext with the package-level default box (integration tokens +
// webhook secrets domain). See SecretBox.Encrypt.
func Encrypt(plaintext string) (string, error) {
	box, err := defaultInstance()
	if err != nil {
		return "", err
	}
	return box.Encrypt(plaintext)
}

// Decrypt decrypts value with the package-level default box, returning non-prefixed
// (legacy plaintext) values unchanged. See SecretBox.Decrypt.
func Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if _, ok := cutPrefix(value); !ok {
		plaintextFallback(value)
		return value, nil
	}
	box, err := defaultInstance()
	if err != nil {
		return "", err
	}
	return box.Decrypt(value)
}

// DecryptFields decrypts each scanned column value in place. Call it right after a
// Scan of any encrypted column; nil pointers are skipped.
func DecryptFields(fields ...*string) error {
	for _, f := range fields {
		if f == nil {
			continue
		}
		plain, err := Decrypt(*f)
		if err != nil {
			return err
		}
		*f = plain
	}
	return nil
}

// EncryptFields encrypts each value in place, for use right before a write.
func EncryptFields(fields ...*string) error {
	for _, f := range fields {
		if f == nil {
			continue
		}
		enc, err := Encrypt(*f)
		if err != nil {
			return err
		}
		*f = enc
	}
	return nil
}
