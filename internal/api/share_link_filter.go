package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/labstack/echo/v4"
)

// Guests see a shared review through the same handlers members use, so every
// response is filtered here before it leaves the server.

// guestDroppedKeys are removed wherever they appear: personal data, LLM
// prompt/response previews, internal ids, org billing state, and anything
// that describes repositories other than the shared review's.
var guestDroppedKeys = map[string]bool{
	"envelope":  true,
	"userEmail": true, "user_email": true, "email": true, "actorEmail": true, "actor_email": true,
	"previewHead": true, "previewTail": true,
	"operationId": true, "idempotencyKey": true,
	"connectorId": true, "repository_id": true, "comments_not_posted": true,
	"ImpactedRelatedRepos": true, "ImpactedRepoChains": true, "CrossRepoDiagnostics": true,
}

// guestReviewMetadataKeys is the allowlist of reviews.metadata keys the review
// page reads.
var guestReviewMetadataKeys = []string{
	"failure_reason", "ai_summary_title", "pr_link_policy",
	"leader_ai_connector_name", "leader_ai_execution_mode", "leader_ai_execution_source", "leader_ai_provider_name",
	"helper_ai_connector_name", "helper_ai_execution_mode", "helper_ai_execution_source", "helper_ai_provider_name",
}

var guestEmailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

type guestFilter struct {
	// maskEmails rewrites addresses inside free text. Off for diffs and
	// artifacts, where an address is part of the code being reviewed.
	maskEmails bool
	// review additionally narrows the review record's metadata.
	review bool
	// accounting drops the raw metadata string of an accounting operation.
	accounting bool
}

func (f guestFilter) apply(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc interface{}
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if root, ok := doc.(map[string]interface{}); ok {
		if meta, ok := root["metadata"].(map[string]interface{}); ok && f.review {
			kept := map[string]interface{}{}
			for _, k := range guestReviewMetadataKeys {
				if v, ok := meta[k]; ok {
					kept[k] = v
				}
			}
			root["metadata"] = kept
		}
		if op, ok := root["latestOperation"].(map[string]interface{}); ok && f.accounting {
			delete(op, "metadata")
		}
	}
	return json.Marshal(f.walk(doc))
}

func (f guestFilter) walk(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, child := range t {
			// Artifact events link to the prompt/response log files on disk.
			path, _ := child.(string)
			if guestDroppedKeys[k] || strings.HasPrefix(path, "/review_logs/") {
				delete(t, k)
				continue
			}
			t[k] = f.walk(child)
		}
	case []interface{}:
		for i := range t {
			t[i] = f.walk(t[i])
		}
	case string:
		if f.maskEmails {
			return guestEmailPattern.ReplaceAllString(t, "[email hidden]")
		}
	}
	return v
}

type guestResponseBuffer struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (b *guestResponseBuffer) Header() http.Header         { return b.header }
func (b *guestResponseBuffer) Write(p []byte) (int, error) { return b.body.Write(p) }
func (b *guestResponseBuffer) WriteHeader(code int)        { b.status = code }

// filtered runs h and passes its JSON response through f. It fails closed: a
// body that cannot be parsed is never forwarded.
func (f guestFilter) filtered(h echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		res := c.Response()
		original := res.Writer
		buf := &guestResponseBuffer{header: original.Header(), status: http.StatusOK}
		res.Writer = buf
		err := h(c)
		res.Writer = original
		if !res.Committed {
			return err
		}

		body, ferr := f.apply(buf.body.Bytes())
		status := buf.status
		if ferr != nil {
			status = http.StatusInternalServerError
			body = []byte(`{"error":"failed to prepare shared response"}`)
		}
		res.Status = status
		original.Header().Del(echo.HeaderContentLength)
		original.Header().Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		original.WriteHeader(status)
		if _, werr := original.Write(body); werr != nil {
			return werr
		}
		return err
	}
}
