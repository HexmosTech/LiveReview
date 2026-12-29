package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/livereview/internal/secretbox"
)

func signedHeader(provider, secret string, body []byte) http.Header {
	h := http.Header{}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sum := hex.EncodeToString(mac.Sum(nil))
	switch provider {
	case "gitlab":
		h.Set("X-Gitlab-Token", secret)
	case "azuredevops":
		h.Set("X-LiveReview-Secret", secret)
	case "gitea":
		h.Set("X-Gitea-Signature", sum)
	default:
		h.Set("X-Hub-Signature-256", "sha256="+sum)
	}
	return h
}

func TestWebhookAllowed(t *testing.T) {
	const own = "connector-own-secret"
	old := secretbox.LegacyWebhookSecret
	body := []byte(`{"a":1}`)
	rotated := registeredHook{"group/done", "automatic", own}
	pending := registeredHook{"group/waiting", "manual", old}
	removed := registeredHook{"group/gone", "unconnected", old}

	for _, p := range []string{"gitlab", "github", "bitbucket", "gitea", "azuredevops"} {
		check := func(name, repo, secret string, want bool, hooks ...registeredHook) {
			h := http.Header{}
			if secret != "" {
				h = signedHeader(p, secret, body)
			}
			if got, _ := webhookAllowed(p, repo, h, body, own, hooks); got != want {
				t.Errorf("%s: %s: allowed=%v, want %v", p, name, got, want)
			}
		}
		check("own secret", "group/done", own, true, rotated)
		check("own secret before any registry row", "group/new", own, true)
		check("old secret after rotation", "group/done", old, false, rotated)
		check("unsigned after rotation", "group/done", "", false, rotated)
		check("forged secret after rotation", "group/done", "guess", false, rotated)
		check("old secret while waiting", "Group/Waiting", old, true, rotated, pending)
		check("old secret for a rotated project of a half-rotated connector", "group/done", old, false, rotated, pending)
		check("renamed project while others wait", "group/renamed", old, true, rotated, pending)
		check("unknown project once all rotated", "group/other", old, false, rotated)
		check("no registry rows", "group/x", old, false)
		check("only removed hooks", "group/gone", old, false, removed)
		// Azure DevOps always had to present the secret; the others were never enforced.
		check("unsigned while waiting", "group/waiting", "", p != "azuredevops", pending)
	}
}
