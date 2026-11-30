package jobqueue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/livereview/storage/providers/pullrequests"
	"github.com/riverqueue/river"
)

// insertSyncFixture adds a connector and one repository for it, both removed when the test ends.
func insertSyncFixture(t *testing.T, db *sql.DB, provider, providerURL, token, repoID, fullName string, lastSynced *time.Time) int64 {
	t.Helper()
	var connectorID int64
	if err := db.QueryRow(`
		INSERT INTO integration_tokens (provider, provider_app_id, access_token, pat_token, connection_name, provider_url, org_id)
		VALUES ($1, 'test-app', 'na', $2, 'sync-provider-test', $3, 1) RETURNING id
	`, provider, token, providerURL).Scan(&connectorID); err != nil {
		t.Fatalf("insert connector: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM integration_tokens WHERE id = $1`, connectorID) })

	var id int64
	if err := db.QueryRow(`
		INSERT INTO repositories (org_id, connector_id, provider, provider_repo_id, full_name, name, web_url, last_sync_status, last_synced_at)
		VALUES (1, $1, $2, $3, $4, $4, 'https://example.test/r', 'pending', $5) RETURNING id
	`, connectorID, provider, repoID, fullName, lastSynced).Scan(&id); err != nil {
		t.Fatalf("insert repository: %v", err)
	}
	return id
}

func pullRequestStates(t *testing.T, db *sql.DB, repoID int64) string {
	t.Helper()
	rows, err := db.Query(`SELECT number, state, source_branch FROM pull_requests WHERE repository_id = $1 ORDER BY number`, repoID)
	if err != nil {
		t.Fatalf("query PRs: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n int
		var state, branch string
		if err := rows.Scan(&n, &state, &branch); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, fmt.Sprintf("%d:%s:%s", n, state, branch))
	}
	return strings.Join(out, ",")
}

func TestRepoPRSyncWorker_GiteaBackfill(t *testing.T) {
	db, _ := testDBAndURL(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acme/svc/pulls" || r.Header.Get("Authorization") != "token gitea-pat" {
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `[{"id":901,"number":2,"title":"b","state":"open","head":{"ref":"feat"},"base":{"ref":"main"},"updated_at":"2026-11-02T00:00:00Z"},
			{"id":900,"number":1,"title":"a","state":"closed","merged":true,"head":{"ref":"old"},"updated_at":"2026-11-01T00:00:00Z"}]`)
	}))
	defer srv.Close()

	repoID := insertSyncFixture(t, db, "gitea", srv.URL, `{"pat":"gitea-pat"}`, "77", "acme/svc", nil)
	worker := &RepoPRSyncWorker{db: db, store: pullrequests.NewStore(db)}
	if err := worker.Work(context.Background(), &river.Job[RepoPRSyncJobArgs]{Args: RepoPRSyncJobArgs{RepositoryID: repoID, InitialBackfill: true}}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if got := pullRequestStates(t, db, repoID); got != "1:merged:old,2:open:feat" {
		t.Fatalf("PRs = %s", got)
	}
	var status string
	if err := db.QueryRow(`SELECT last_sync_status FROM repositories WHERE id = $1`, repoID).Scan(&status); err != nil || status != "ok" {
		t.Fatalf("last_sync_status = %q (%v)", status, err)
	}
}

// An incremental Azure DevOps sync lists active PRs plus those closed since the last sync, and its writes apply
// even though the listing has no "updated" date newer than what a webhook stored.
func TestRepoPRSyncWorker_AzureIncrementalIsAuthoritative(t *testing.T) {
	db, _ := testDBAndURL(t)
	lastSync := time.Now().Add(-30 * time.Minute).UTC()
	var minTime string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("searchCriteria.status") {
		case "active":
			fmt.Fprint(w, `{"value":[{"pullRequestId":5,"status":"active","sourceRefName":"refs/heads/f5","creationDate":"2026-11-01T00:00:00Z"}]}`)
		case "all":
			minTime = q.Get("searchCriteria.minTime")
			fmt.Fprint(w, `{"value":[{"pullRequestId":4,"status":"completed","sourceRefName":"refs/heads/f4",
				"creationDate":"2026-10-01T00:00:00Z","closedDate":"2026-10-02T00:00:00Z"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()

	repoID := insertSyncFixture(t, db, "azuredevops", srv.URL+"/org", "azure-pat", "guid-x", "Proj/repo", &lastSync)
	// A webhook already stored PR 4 as open, with an event time newer than anything the listing reports.
	store := pullrequests.NewStore(db)
	if _, err := store.UpsertPullRequest(pullrequests.PullRequestUpsert{
		RepositoryID: repoID, OrgID: 1, Provider: "azuredevops", ProviderPRID: "4", Number: 4, State: "open",
		SourceBranch: "f4", WebURL: "https://x/pullrequest/4", ProviderUpdatedAt: time.Now(), LastSyncedSource: "webhook",
	}); err != nil {
		t.Fatalf("seed webhook PR: %v", err)
	}

	worker := &RepoPRSyncWorker{db: db, store: store}
	if err := worker.Work(context.Background(), &river.Job[RepoPRSyncJobArgs]{Args: RepoPRSyncJobArgs{RepositoryID: repoID}}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if got := pullRequestStates(t, db, repoID); got != "4:merged:f4,5:open:f5" {
		t.Fatalf("PRs = %s", got)
	}
	want := lastSync.Add(-time.Hour).Format(time.RFC3339)
	if minTime != want {
		t.Fatalf("closed-since = %q, want %q (last sync minus an hour)", minTime, want)
	}
}

func TestRepoPRSyncWorker_UnsupportedProviderCancels(t *testing.T) {
	db, _ := testDBAndURL(t)
	repoID := insertSyncFixture(t, db, "perforce", "https://p4.example", "tok", "1", "a/b", nil)
	err := (&RepoPRSyncWorker{db: db, store: pullrequests.NewStore(db)}).Work(context.Background(),
		&river.Job[RepoPRSyncJobArgs]{Args: RepoPRSyncJobArgs{RepositoryID: repoID}})
	var cancelErr *river.JobCancelError
	if !errors.As(err, &cancelErr) || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("want a cancelled not-supported job, got %v", err)
	}
}
