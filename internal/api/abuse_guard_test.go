package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
)

func TestCheckOutboundURL(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	for _, bad := range []string{"http://127.0.0.1:4646", "http://localhost:8500", "http://10.0.0.5", "http://169.254.169.254", "file:///etc/passwd", "http://[::1]:80", ""} {
		if checkOutboundURL(bad) == nil {
			t.Errorf("%q should be refused on cloud", bad)
		}
	}
	if err := checkOutboundURL("https://8.8.8.8"); err != nil {
		t.Errorf("public address refused: %v", err)
	}
	t.Setenv("LIVEREVIEW_IS_CLOUD", "false")
	if err := checkOutboundURL("http://10.0.0.5"); err != nil {
		t.Errorf("self-hosted must allow private Git servers: %v", err)
	}
}

func TestWebhookSignatureMatches(t *testing.T) {
	body := []byte(`{"a":1}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	gh := http.Header{}
	gh.Set("X-Hub-Signature-256", sig)
	gl := http.Header{}
	gl.Set("X-Gitlab-Token", "s3cret")

	if !webhookSignatureMatches("github", gh, body, "s3cret") || !webhookSignatureMatches("gitlab", gl, body, "s3cret") {
		t.Error("valid signature rejected")
	}
	if webhookSignatureMatches("github", http.Header{}, body, "s3cret") || webhookSignatureMatches("gitlab", http.Header{}, body, "s3cret") {
		t.Error("unsigned request accepted")
	}
}
