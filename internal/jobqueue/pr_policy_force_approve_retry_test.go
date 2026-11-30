package jobqueue

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/livereview/storage/providers/pullrequests"
	"github.com/riverqueue/river"
)

// A publish that fails (provider down) must drop the claim, so River's retry actually posts the override.
func TestPRPolicyForceApproveRetriesAfterProviderError(t *testing.T) {
	db, _ := testDBAndURL(t)
	down, posted := true, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		posted++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	repoID := insertSyncFixture(t, db, "gitea", srv.URL, `{"pat":"gitea-pat"}`, "91", "acme/force", nil)
	prID, err := pullrequests.NewStore(db).UpsertPullRequest(pullrequests.PullRequestUpsert{
		RepositoryID: repoID, OrgID: 1, Provider: "gitea", ProviderPRID: "1", Number: 1, State: "open", WebURL: "https://x/pulls/1",
	})
	if err != nil {
		t.Fatalf("insert PR: %v", err)
	}
	var reviewID int64
	if err := db.QueryRow(`INSERT INTO reviews (repository, status, org_id, metadata, pull_request_id)
		VALUES ('acme/force', 'completed', 1, '{}'::jsonb, $1) RETURNING id`, prID).Scan(&reviewID); err != nil {
		t.Fatalf("insert review: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM reviews WHERE id = $1`, reviewID) })

	w := &PRPolicyForceApproveWorker{db: db}
	job := &river.Job[PRPolicyForceApproveJobArgs]{Args: PRPolicyForceApproveJobArgs{OrgID: 1, ReviewID: reviewID, Reason: "test"}}
	if err := w.Work(context.Background(), job); err == nil {
		t.Fatal("want an error while the provider is down")
	}
	down = false
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if posted == 0 {
		t.Fatal("the retry posted nothing")
	}
}
