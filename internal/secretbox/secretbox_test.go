package secretbox

import (
	"context"
	"strings"
	"testing"
)

func testBox(t *testing.T, info string) *SecretBox {
	t.Helper()
	provider := &EnvKeyProvider{Getenv: func(k string) string {
		if k == "ENCRYPTION_KEY" {
			return "abd3e96fed5486b6b7be412a9fa958247dec33f26f8f79ef8c095c4324c981f7"
		}
		return ""
	}}
	box, err := New(context.Background(), provider, info)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return box
}

func TestRoundTrip(t *testing.T) {
	box := testBox(t, "test-domain-v1")
	ct, err := box.Encrypt("ghp_supersecrettoken")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(ct, Prefix) {
		t.Fatalf("ciphertext missing prefix: %q", ct)
	}
	pt, err := box.Decrypt(ct)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if pt != "ghp_supersecrettoken" {
		t.Fatalf("got %q, want original plaintext", pt)
	}
}

func TestEmptyStringNoOp(t *testing.T) {
	box := testBox(t, "test-domain-v1")
	ct, err := box.Encrypt("")
	if err != nil || ct != "" {
		t.Fatalf("Encrypt(\"\") = %q, %v; want \"\", nil", ct, err)
	}
	pt, err := box.Decrypt("")
	if err != nil || pt != "" {
		t.Fatalf("Decrypt(\"\") = %q, %v; want \"\", nil", pt, err)
	}
}

func TestDecryptLegacyPlaintextPassesThrough(t *testing.T) {
	box := testBox(t, "test-domain-v1")
	for _, legacy := range []string{"ghp_legacyplaintext", "NA", "some-old-value"} {
		pt, err := box.Decrypt(legacy)
		if err != nil {
			t.Fatalf("Decrypt(%q): %v", legacy, err)
		}
		if pt != legacy {
			t.Fatalf("Decrypt(%q) = %q; want unchanged", legacy, pt)
		}
	}
}

func TestTamperDetection(t *testing.T) {
	box := testBox(t, "test-domain-v1")
	ct, err := box.Encrypt("ghp_supersecrettoken")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	tampered := ct[:len(ct)-1] + "X"
	if _, err := box.Decrypt(tampered); err == nil {
		t.Fatal("expected error decrypting tampered ciphertext, got nil")
	}
}

func TestDomainSeparation(t *testing.T) {
	boxA := testBox(t, "domain-a")
	boxB := testBox(t, "domain-b")
	ct, err := boxA.Encrypt("secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if _, err := boxB.Decrypt(ct); err == nil {
		t.Fatal("expected a different domain's box to fail decrypting, got nil error")
	}
}

func TestNewRejectsEmptyKey(t *testing.T) {
	provider := &EnvKeyProvider{Getenv: func(string) string { return "" }}
	if _, err := New(context.Background(), provider, "test-domain-v1"); err == nil {
		t.Fatal("expected error for missing ENCRYPTION_KEY, got nil")
	}
}

func TestNewRejectsWrongLengthKey(t *testing.T) {
	provider := &EnvKeyProvider{Getenv: func(string) string { return "tooshort" }}
	if _, err := New(context.Background(), provider, "test-domain-v1"); err == nil {
		t.Fatal("expected error for short ENCRYPTION_KEY, got nil")
	}
}

func TestGlobalEncryptDecryptRoundTrip(t *testing.T) {
	defaultMu.Lock()
	defaultBox = nil
	defaultMu.Unlock()
	defer func() {
		defaultMu.Lock()
		defaultBox = nil
		defaultMu.Unlock()
	}()

	provider := &EnvKeyProvider{Getenv: func(k string) string {
		if k == "ENCRYPTION_KEY" {
			return "abd3e96fed5486b6b7be412a9fa958247dec33f26f8f79ef8c095c4324c981f7"
		}
		return ""
	}}
	if err := Init(context.Background(), provider); err != nil {
		t.Fatalf("Init: %v", err)
	}

	ct, err := Encrypt("ghp_global")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	pt, err := Decrypt(ct)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if pt != "ghp_global" {
		t.Fatalf("got %q, want ghp_global", pt)
	}

	// A legacy, non-prefixed value passes through Decrypt unchanged even
	// without ever calling Encrypt first.
	legacy, err := Decrypt("legacy-plaintext-token")
	if err != nil {
		t.Fatalf("Decrypt(legacy): %v", err)
	}
	if legacy != "legacy-plaintext-token" {
		t.Fatalf("got %q, want unchanged legacy value", legacy)
	}
}
