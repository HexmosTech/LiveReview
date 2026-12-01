package gitea

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/livereview/pkg/models"
)

func TestPostCommentInline(t *testing.T) {
	var capturedInlinePayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /user/login":
			io.WriteString(w, `<input name="_csrf" value="csrf123">`)
		case "POST /user/login":
			w.Header().Add("Set-Cookie", "gitea_incredible=abc; Path=/")
			w.Header().Add("Set-Cookie", "_csrf=csrfCookie; Path=/")
			w.WriteHeader(http.StatusFound)
		case "GET /api/v1/repos/owner/repo/pulls/42":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"head":{"sha":"headsha"},"base":{"sha":"basesha"}}`)
		case "POST /api/v1/repos/owner/repo/pulls/42/reviews":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&capturedInlinePayload))
			io.WriteString(w, `{"id":1}`)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	p, err := NewProvider(Config{BaseURL: server.URL, Token: `{"pat":"t","username":"u","password":"pw"}`})
	require.NoError(t, err)

	err = p.PostComment(context.Background(), "owner/repo/42", &models.ReviewComment{
		FilePath: "file.go",
		Line:     10,
		Content:  "c",
	})
	require.NoError(t, err)

	// Gitea's review API: one single-comment COMMENT review per finding, new-side line number.
	require.Equal(t, "headsha", capturedInlinePayload["commit_id"])
	require.Equal(t, "COMMENT", capturedInlinePayload["event"])
	comments := capturedInlinePayload["comments"].([]interface{})
	require.Len(t, comments, 1)
	c := comments[0].(map[string]interface{})
	require.Equal(t, "file.go", c["path"])
	require.Equal(t, float64(10), c["new_position"])
	require.NotContains(t, c, "old_position")
}

func TestPostCommentInlineDeletedLineUsesLeftSide(t *testing.T) {
	var capturedInlinePayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /user/login":
			io.WriteString(w, `<input name="_csrf" value="csrf123">`)
		case "POST /user/login":
			w.Header().Add("Set-Cookie", "gitea_incredible=abc; Path=/")
			w.Header().Add("Set-Cookie", "_csrf=csrfCookie; Path=/")
			w.WriteHeader(http.StatusFound)
		case "GET /api/v1/repos/owner/repo/pulls/42":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"head":{"sha":"headsha"},"base":{"sha":"basesha"}}`)
		case "POST /api/v1/repos/owner/repo/pulls/42/reviews":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&capturedInlinePayload))
			io.WriteString(w, `{"id":1}`)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	p, err := NewProvider(Config{BaseURL: server.URL, Token: `{"pat":"t","username":"u","password":"pw"}`})
	require.NoError(t, err)

	err = p.PostComment(context.Background(), "owner/repo/42", &models.ReviewComment{
		FilePath:      "file.go",
		Line:          5,
		Content:       "c",
		IsDeletedLine: true,
	})
	require.NoError(t, err)

	c := capturedInlinePayload["comments"].([]interface{})[0].(map[string]interface{})
	require.Equal(t, float64(5), c["old_position"])
	require.NotContains(t, c, "new_position")
}

func TestPostCommentGeneral(t *testing.T) {
	called := false
	capturedBody := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/repos/owner/repo/issues/42/comments":
			called = true
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			capturedBody = string(raw)
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	p, err := NewProvider(Config{BaseURL: server.URL, Token: "t"})
	require.NoError(t, err)

	err = p.PostComment(context.Background(), "owner/repo/42", &models.ReviewComment{Content: "hi"})
	require.NoError(t, err)
	require.True(t, called)

	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(capturedBody), &payload))
	require.Equal(t, "hi", payload["body"])
}

func TestPostCommentGeneral_SanitizesBody(t *testing.T) {
	var capturedBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/repos/owner/repo/issues/42/comments":
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			capturedBody = string(raw)
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	p, err := NewProvider(Config{BaseURL: server.URL, Token: "t"})
	require.NoError(t, err)

	err = p.PostComment(context.Background(), "owner/repo/42", &models.ReviewComment{Content: "[x](javascript:alert(1)) <script>alert(1)</script>"})
	require.NoError(t, err)

	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(capturedBody), &payload))
	body := payload["body"]
	require.NotContains(t, body, "javascript:")
	require.NotContains(t, body, "<script>")
	require.Contains(t, body, "[x](#)")
}

// Fallback path: the review API fails, so the provider uses the session login (older Gitea) to post inline.
func TestPostCommentInlineSessionFallback(t *testing.T) {
	loginServed := false
	var capturedSide string
	var capturedCSRF string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /user/login":
			loginServed = true
			io.WriteString(w, `<html><input name="_csrf" value="csrf123">`)
		case "POST /user/login":
			w.Header().Add("Set-Cookie", "gitea_incredible=abc; Path=/")
			w.Header().Add("Set-Cookie", "_csrf=csrfCookie; Path=/")
			w.WriteHeader(http.StatusFound)
		case "GET /api/v1/repos/owner/repo/pulls/42":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"head":{"sha":"headsha"}}`)
		case "POST /api/v1/repos/owner/repo/pulls/42/reviews":
			w.WriteHeader(http.StatusNotFound) // force the session fallback (older Gitea)
		case "POST /owner/repo/pulls/42/files/reviews/comments":
			_ = r.ParseForm()
			capturedSide = r.FormValue("side")
			capturedCSRF = r.FormValue("_csrf")
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	p, err := NewProvider(Config{BaseURL: server.URL, Token: `{"pat":"p","username":"u","password":"pw"}`})
	require.NoError(t, err)

	err = p.PostComment(context.Background(), "owner/repo/42", &models.ReviewComment{
		FilePath:      "file.go",
		Line:          10,
		Content:       "c",
		IsDeletedLine: true,
	})
	require.NoError(t, err)
	require.True(t, loginServed)
	require.Equal(t, "previous", capturedSide) // deleted -> previous side
	require.Equal(t, "csrfCookie", capturedCSRF)
}
