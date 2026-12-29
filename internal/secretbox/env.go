package secretbox

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// getenvOrDotEnv also reads the nearest .env, as database.NewDB does for DATABASE_URL, so
// one-off tools that never export their env file can still decrypt.
func getenvOrDotEnv(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if f, err := os.Open(filepath.Join(dir, ".env")); err == nil {
			defer f.Close()
			for sc := bufio.NewScanner(f); sc.Scan(); {
				k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
				if ok && strings.TrimSpace(k) == key {
					return strings.Trim(strings.TrimSpace(v), "\"'")
				}
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func osGetenv(key string) string {
	return os.Getenv(key)
}

// SetupHelp tells whoever runs LiveReview how to provide the key. It is a one-time step.
const SetupHelp = `LiveReview encrypts stored git tokens with ENCRYPTION_KEY. Set it once; everything else is automatic.
  lrops.sh install:  lrops.sh self-update && lrops.sh start   (creates the key for you)
  other installs:    echo "ENCRYPTION_KEY=$(openssl rand -hex 32)" >> .env   then restart
Back the key up. If this install had a key before, restore that one: a new key cannot read existing data.`

// loadEncryptionKey decodes ENCRYPTION_KEY (64 hex characters = 32 bytes).
func loadEncryptionKey(getenv func(string) string) ([]byte, error) {
	raw := getenv("ENCRYPTION_KEY")
	if raw == "" {
		return nil, errors.New("ENCRYPTION_KEY not set.\n\n" + SetupHelp)
	}
	key, err := hex.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("ENCRYPTION_KEY must be 64 hex characters (openssl rand -hex 32): %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_KEY must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}
