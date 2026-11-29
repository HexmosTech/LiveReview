// Package appsumo is the business logic for AppSumo licensing (Cloud only): webhook verification and
// ordering, OAuth redemption, and claiming a license into an org. Database work lives in
// storage/appsumo and HTTP calls in network/appsumo.
package appsumo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// MaxTimestampSkew is how far X-Appsumo-Timestamp may be from the server clock, either way (docs: 5 min).
const MaxTimestampSkew = 5 * time.Minute

var (
	ErrNoSigningKey     = errors.New("appsumo webhook signing key is not configured")
	ErrBadTimestamp     = errors.New("appsumo webhook timestamp is missing or not numeric")
	ErrStaleTimestamp   = errors.New("appsumo webhook timestamp is outside the allowed window")
	ErrBadSignature     = errors.New("appsumo webhook signature does not match")
	ErrMissingSignature = errors.New("appsumo webhook signature is missing")
)

// VerifySignature checks an AppSumo webhook: signature = lowercase hex(HMAC-SHA256(key, timestamp + raw
// body)), with the timestamp within MaxTimestampSkew of now. keys holds the current key and, during a
// rotation, the previous one; empty entries are ignored. rawBody must be the exact bytes received.
func VerifySignature(keys []string, timestampHeader string, rawBody []byte, signatureHeader string, now time.Time) error {
	usable := make([]string, 0, len(keys))
	for _, k := range keys {
		if strings.TrimSpace(k) != "" {
			usable = append(usable, k)
		}
	}
	if len(usable) == 0 {
		return ErrNoSigningKey
	}
	ts := strings.TrimSpace(timestampHeader)
	tsMs, err := strconv.ParseInt(ts, 10, 64)
	if ts == "" || err != nil {
		return ErrBadTimestamp
	}
	skew := now.UnixMilli() - tsMs
	if skew < 0 {
		skew = -skew
	}
	if skew > MaxTimestampSkew.Milliseconds() {
		return ErrStaleTimestamp
	}
	got, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(signatureHeader)))
	if strings.TrimSpace(signatureHeader) == "" {
		return ErrMissingSignature
	}
	if err != nil {
		return ErrBadSignature
	}
	for _, key := range usable {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(ts))
		mac.Write(rawBody)
		if hmac.Equal(mac.Sum(nil), got) {
			return nil
		}
	}
	return ErrBadSignature
}
