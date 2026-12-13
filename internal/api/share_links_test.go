package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/sso"
	"github.com/livereview/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGuestFilter(t *testing.T) {
	in := `{"envelope":{"plan":"x"},"userEmail":"a@b.com","message":"by a@b.com","id":9007199254740993,
		"metadata":{"failure_reason":"r","secret":"s"},
		"events":[{"data":{"kind":"prompt","url":"/review_logs/review_1_prompt.txt","previewHead":"p","previewTail":"q"}}],
		"files":[{"ImpactedRelatedRepos":[1],"by":{"email":"a@b.com","name":"A"}}]}`
	out, err := guestFilter{maskEmails: true, review: true}.apply([]byte(in))
	require.NoError(t, err)
	got := string(out)
	for _, leaked := range []string{"a@b.com", "envelope", "secret", "previewHead", "previewTail", "ImpactedRelatedRepos", "review_logs"} {
		assert.NotContains(t, got, leaked)
	}
	assert.Contains(t, got, `"failure_reason":"r"`)
	assert.Contains(t, got, `"name":"A"`)
	assert.Contains(t, got, "9007199254740993", "large ids must survive")

	code, err := guestFilter{}.apply([]byte(`{"content":"mail to ops@example.com"}`))
	require.NoError(t, err)
	assert.Contains(t, string(code), "ops@example.com", "code is not rewritten")
}

func TestShareLinksEndToEnd(t *testing.T) {
	db, err := sql.Open("postgres", testDatabaseURL())
	require.NoError(t, err)
	defer db.Close()
	var ready bool
	if err := db.QueryRow(`SELECT to_regclass('review_share_links') IS NOT NULL`).Scan(&ready); err != nil || !ready {
		t.Skip("database with the review_share_links migration not available")
	}

	// Names are made unique in SQL, so no query is built from Go strings.
	stamp := time.Now().UnixNano()
	var orgID, userID, roleID, reviewID, otherReviewID int64
	var email string
	require.NoError(t, db.QueryRow(`INSERT INTO orgs (name) VALUES ('share-' || $1::bigint) RETURNING id`, stamp).Scan(&orgID))
	require.NoError(t, db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ('share-' || $1::bigint || '@example.com', 'x') RETURNING id, email`, stamp).Scan(&userID, &email))
	require.NoError(t, db.QueryRow(`INSERT INTO roles (name) VALUES ('member') ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`).Scan(&roleID))
	_, err = db.Exec(`INSERT INTO user_roles (user_id, role_id, org_id) VALUES ($1, $2, $3)`, userID, roleID, orgID)
	require.NoError(t, err)
	for _, id := range []*int64{&reviewID, &otherReviewID} {
		require.NoError(t, db.QueryRow(`INSERT INTO reviews (repository, branch, commit_hash, pr_mr_url, provider, status, trigger_type, org_id, user_email, metadata)
			VALUES ('acme/app', 'main', '', '', 'cli', 'completed', 'cli_diff', $1, $2, '{"review_result":{"summary":"ok","comments":[]}}') RETURNING id`, orgID, email).Scan(id))
	}

	box, err := sso.NewSecretBox("test-secret")
	require.NoError(t, err)
	s := &Server{db: db, echo: echo.New(), auditRecorder: auditlog.NewRecorder(db), auditRegistry: auditlog.NewRegistry(), shareBox: box}
	s.registerShareRoutes(s.echo.Group("/api/v1"))

	// member invokes a management handler with the context the middleware would build.
	member := func(h echo.HandlerFunc, method, body string, params map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := s.echo.NewContext(req, rec)
		var names, values []string
		for k, v := range params {
			names, values = append(names, k), append(values, v)
		}
		c.SetParamNames(names...)
		c.SetParamValues(values...)
		c.Set("org_id", orgID)
		c.Set(authMethodContextKey, authMethodSession)
		c.Set(string(auth.PermissionContextKey), &auth.PermissionContext{
			User: &models.User{ID: userID, Email: email}, OrgID: orgID, Role: "member", IsMember: true,
		})
		require.NoError(t, h(c))
		return rec
	}
	create := func() (string, int64) {
		rec := member(s.CreateShareLink, http.MethodPost, `{}`, map[string]string{"id": strconv.FormatInt(reviewID, 10)})
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		var out struct {
			Token string `json:"token"`
			Link  struct {
				ID        int64      `json:"id"`
				ExpiresAt *time.Time `json:"expires_at"`
			} `json:"link"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.Nil(t, out.Link.ExpiresAt, "links do not expire by default")
		return out.Token, out.Link.ID
	}
	// A new client address per request, so the per-IP limiter stays out of the
	// way and the per-link limiter is the one under test.
	requests := 0
	guest := func(token, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/shared"+path, nil)
		requests++
		req.RemoteAddr = fmt.Sprintf("10.0.%d.%d:1234", requests/250, requests%250+1)
		if token != "" {
			req.Header.Set(shareTokenHeader, token)
		}
		rec := httptest.NewRecorder()
		s.echo.ServeHTTP(rec, req)
		return rec
	}
	reviewPath := fmt.Sprintf("/reviews/%d", reviewID)

	token, linkID := create()
	listed := member(s.ListReviewShareLinks, http.MethodGet, "", map[string]string{"id": strconv.FormatInt(reviewID, 10)})
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	assert.Contains(t, listed.Body.String(), token, "a signed-in member can copy the link again")
	assert.Contains(t, listed.Body.String(), `"can_revoke":true`)
	var stored string
	require.NoError(t, db.QueryRow(`SELECT token_hash || token_encrypted FROM review_share_links WHERE id = $1`, linkID).Scan(&stored))
	assert.NotContains(t, stored, token, "the token is never stored in the clear")
	for _, path := range []string{
		"/link", reviewPath, reviewPath + "/events", reviewPath + "/events/log", reviewPath + "/summary",
		reviewPath + "/accounting", reviewPath + "/commits", reviewPath + "/policy-log",
		fmt.Sprintf("/diff-review/%d", reviewID), fmt.Sprintf("/security-standards/reviews/%d", reviewID),
	} {
		rec := guest(token, path)
		assert.Equal(t, http.StatusOK, rec.Code, "%s: %s", path, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), email, path)
		assert.NotContains(t, rec.Body.String(), `"envelope"`, path)
	}
	var views int
	require.NoError(t, db.QueryRow(`SELECT view_count FROM review_share_links WHERE id = $1`, linkID).Scan(&views))
	assert.Equal(t, 1, views, "one viewing session, however many requests")

	other := strconv.FormatInt(otherReviewID, 10)
	assert.Equal(t, http.StatusNotFound, guest(token, "/reviews/"+other).Code, "another review of the same org")
	assert.Equal(t, http.StatusNotFound, guest(token, "/diff-review/"+other).Code)
	assert.Equal(t, http.StatusNotFound, guest("", reviewPath).Code)
	assert.Equal(t, http.StatusNotFound, guest(shareTokenPrefix+"nope", reviewPath).Code)

	mustExec := func(q string, args ...interface{}) {
		_, err := db.Exec(q, args...)
		require.NoError(t, err)
	}
	mustExec(`INSERT INTO org_share_settings (org_id, enabled) VALUES ($1, false)`, orgID)
	assert.Equal(t, http.StatusNotFound, guest(token, reviewPath).Code, "sharing off")
	mustExec(`DELETE FROM org_share_settings WHERE org_id = $1`, orgID)

	mustExec(`UPDATE review_share_links SET expires_at = now() - interval '1 minute' WHERE id = $1`, linkID)
	assert.Equal(t, http.StatusNotFound, guest(token, reviewPath).Code, "expired")
	mustExec(`UPDATE review_share_links SET expires_at = NULL WHERE id = $1`, linkID)

	mustExec(`UPDATE users SET is_active = false WHERE id = $1`, userID)
	assert.Equal(t, http.StatusNotFound, guest(token, reviewPath).Code, "creator deactivated")
	mustExec(`UPDATE users SET is_active = true WHERE id = $1`, userID)
	assert.Equal(t, http.StatusOK, guest(token, reviewPath).Code)

	limited := false
	for i := 0; i < 150 && !limited; i++ {
		limited = guest(token, "/link").Code == http.StatusTooManyRequests
	}
	assert.True(t, limited, "one link cannot be hammered")

	rec := member(s.RevokeShareLink, http.MethodDelete, ``, map[string]string{
		"id": strconv.FormatInt(reviewID, 10), "link_id": strconv.FormatInt(linkID, 10),
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusNotFound, guest(token, reviewPath).Code, "revoked links 404 before rate limiting")
}
