package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"

	azuredevopsprovider "github.com/livereview/internal/provider_input/azuredevops"
	"github.com/livereview/internal/secretbox"
)

// webhookVerifiedKey marks a request whose signature an earlier handler checked
// (the GitHub App endpoint). Clients cannot set context values.
const webhookVerifiedKey = "webhook_verified"

var legacyWebhookLogged sync.Map

// webhookSignatureMatches reports whether a request carries secret the way the
// provider sends it.
func webhookSignatureMatches(provider string, header http.Header, body []byte, secret string) bool {
	equal := func(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }
	switch {
	case strings.HasPrefix(provider, "gitlab"):
		return equal(header.Get("X-Gitlab-Token"), secret)
	case strings.HasPrefix(provider, "azuredevops"):
		return equal(header.Get(azuredevopsprovider.SharedSecretHeader), secret)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sum := hex.EncodeToString(mac.Sum(nil))
	if strings.HasPrefix(provider, "gitea") && equal(header.Get("X-Gitea-Signature"), sum) {
		return true
	}
	got := header.Get("X-Hub-Signature-256")
	if got == "" {
		got = header.Get("X-Hub-Signature")
	}
	return equal(got, "sha256="+sum)
}

// legacyWebhookAccepted keeps a not-yet-rotated hook working as before.
func legacyWebhookAccepted(provider string, header http.Header, body []byte) bool {
	switch {
	case strings.HasPrefix(provider, "azuredevops"):
		return webhookSignatureMatches(provider, header, body, secretbox.LegacyWebhookSecret)
	case strings.HasPrefix(provider, "gitea"):
		return header.Get("X-Gitea-Signature") == "" || webhookSignatureMatches(provider, header, body, secretbox.LegacyWebhookSecret)
	}
	return true
}

// webhookRepository is the repository a payload is about, named as the webhook
// registry names it, or "" when the payload does not say.
func webhookRepository(body []byte) string {
	type azureRepo struct {
		Name    string `json:"name"`
		Project struct {
			Name string `json:"name"`
		} `json:"project"`
	}
	var p struct {
		Project struct {
			Path string `json:"path_with_namespace"`
		} `json:"project"` // GitLab
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"` // GitHub, Gitea, Bitbucket
		Resource struct {
			Repository  azureRepo `json:"repository"`
			PullRequest struct {
				Repository azureRepo `json:"repository"`
			} `json:"pullRequest"`
		} `json:"resource"` // Azure DevOps
	}
	// A field of an unexpected type leaves the others decoded.
	_ = json.Unmarshal(body, &p)
	for _, r := range []azureRepo{p.Resource.Repository, p.Resource.PullRequest.Repository} {
		if r.Name != "" {
			return r.Project.Name + "/" + r.Name
		}
	}
	if p.Project.Path != "" {
		return p.Project.Path
	}
	return p.Repository.FullName
}

type registeredHook struct{ project, status, secret string }

// webhookAllowed decides whether a request on a connector's webhook URL is genuine.
// The connector's own secret always is. Anything else only passes for a project
// whose hook still has the old secret, until the rotation reaches it.
func webhookAllowed(provider, repo string, header http.Header, body []byte, ownSecret string, hooks []registeredHook) (ok, legacy bool) {
	if webhookSignatureMatches(provider, header, body, ownSecret) {
		return true, false
	}
	found, projectPending, anyPending := false, false, false
	for _, h := range hooks {
		pending := (h.status == "automatic" || h.status == "manual") &&
			(h.secret == "" || h.secret == secretbox.LegacyWebhookSecret)
		anyPending = anyPending || pending
		if strings.EqualFold(h.project, repo) {
			found = true
			projectPending = projectPending || pending
		}
	}
	// An unknown project may be a renamed one whose hook is still waiting.
	if (found && !projectPending) || (!found && !anyPending) {
		return false, false
	}
	return legacyWebhookAccepted(provider, header, body), true
}

func (s *Server) verifyWebhook(connectorID int64, provider, repo string, header http.Header, body []byte) (bool, error) {
	own, err := secretbox.WebhookSecret(connectorID)
	if err != nil {
		return false, err
	}
	rows, err := s.db.Query(`SELECT project_full_name, status, COALESCE(webhook_secret, '') FROM webhook_registry WHERE integration_token_id = $1`, connectorID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var hooks []registeredHook
	for rows.Next() {
		var h registeredHook
		if err := rows.Scan(&h.project, &h.status, &h.secret); err != nil {
			return false, err
		}
		if err := secretbox.DecryptFields(&h.secret); err != nil {
			return false, err
		}
		hooks = append(hooks, h)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	ok, legacy := webhookAllowed(provider, repo, header, body, own, hooks)
	if ok && legacy {
		if _, seen := legacyWebhookLogged.LoadOrStore(connectorID, true); !seen {
			log.Printf("[SECURITY] webhook accepted on the old shared secret: connector_id=%d provider=%s (awaiting rotation)", connectorID, provider)
		}
	}
	return ok, nil
}
