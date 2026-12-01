package appsumo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"testing"
	"time"
)

func sign(key, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(ts))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Known-answer vector published in the AppSumo docs ("Check your code with a known example",
// docs.licensing.appsumo.com/webhook/webhook__security.html): exact key, timestamp, body bytes and
// expected signature. Uses only the docs' signature, not our own sign() helper.
func TestVerifySignatureAppSumoDocsVector(t *testing.T) {
	key := "c73455d8-0f64-4354-bd64-1f454a227104" // gitleaks:allow (public AppSumo docs example)
	ts := "1625165884119"
	body := []byte(`{"license_key":"3794577c-3dbc-11ec-9bbc-0242ac130002","event":"purchase","event_timestamp":1625165884119,"created_at":1625165884100,"license_status":"inactive","tier":1,"extra":{"reason":"Purchased by customer"}}`) // gitleaks:allow (public AppSumo docs example)
	sig := "461692dfb71bd544a78f38c5896886a7c3326611d55d15dc5f5231c6a377e5c3"
	if err := VerifySignature([]string{key}, ts, body, sig, time.UnixMilli(1625165884119+1000)); err != nil {
		t.Fatalf("AppSumo docs vector rejected: %v", err)
	}
}

func TestVerifySignatureAcceptsValidSignature(t *testing.T) {
	key := "c73455d8-0f64-4354-bd64-1f454a227104" // gitleaks:allow (public AppSumo docs example)
	ts := "1625165884119"
	body := []byte(`{"license_key":"3794577c-3dbc-11ec-9bbc-0242ac130002","event":"purchase"}`) // gitleaks:allow (public AppSumo docs example)
	now := time.UnixMilli(1625165884119 + 1000)
	if err := VerifySignature([]string{key}, ts, body, sign(key, ts, body), now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
}

func TestVerifySignatureRejections(t *testing.T) {
	key := "k1"
	now := time.Now()
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	body := []byte(`{"event":"activate"}`)
	good := sign(key, ts, body)
	stale := strconv.FormatInt(now.Add(-10*time.Minute).UnixMilli(), 10)
	future := strconv.FormatInt(now.Add(10*time.Minute).UnixMilli(), 10)

	cases := []struct {
		name string
		keys []string
		ts   string
		body []byte
		sig  string
		want error
	}{
		{"no key", []string{"", " "}, ts, body, good, ErrNoSigningKey},
		{"non-numeric timestamp", []string{key}, "abc", body, good, ErrBadTimestamp},
		{"missing timestamp", []string{key}, "", body, good, ErrBadTimestamp},
		{"stale timestamp", []string{key}, stale, body, sign(key, stale, body), ErrStaleTimestamp},
		{"future timestamp", []string{key}, future, body, sign(key, future, body), ErrStaleTimestamp},
		{"tampered body", []string{key}, ts, []byte(`{"event":"deactivate"}`), good, ErrBadSignature},
		{"wrong key", []string{"other"}, ts, body, good, ErrBadSignature},
		{"missing signature", []string{key}, ts, body, "", ErrMissingSignature},
		{"non-hex signature", []string{key}, ts, body, "zz", ErrBadSignature},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := VerifySignature(tc.keys, tc.ts, tc.body, tc.sig, now); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifySignatureAcceptsPreviousKeyDuringRotation(t *testing.T) {
	now := time.Now()
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	body := []byte(`{"event":"activate"}`)
	if err := VerifySignature([]string{"new-key", "old-key"}, ts, body, sign("old-key", ts, body), now); err != nil {
		t.Fatalf("previous key rejected: %v", err)
	}
}
