package jobqueue

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/livereview/cmd/mrmodel/lib"
	"github.com/livereview/internal/database"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/lrcconfig"
	"github.com/livereview/pkg/models"
	storagetools "github.com/livereview/storage/tools"
)

// -------------------------------------------------------------------------
// Mock Database Infrastructure for Tool Dispatcher Tests
// -------------------------------------------------------------------------

type mockDBState struct {
	mu sync.Mutex

	queryCount int
	execCount  int
	queries    []string
	execs      []string

	failAllQueries      bool
	failDeductCredits   bool
	failReviewEvents    bool
	failReviewsMetadata bool

	orgSettingsJSON     []byte
	repoSettingsJSON    []byte
	billingUsed         float64
	billingLimit        float64

	ledgerDeducted      float64
	ledgerBreakdown     []storagetools.ToolCharge
	idempotencyKey      string

	dispatchEvents      []string
	resultEvents        []string
	priorReviewEvents   [][]driver.Value
	metaDispatchedCount int
	metaConfigSource    ToolsConfigSourceMetadata
	toolsCatalog        []storagetools.AvailableTool
}

func (s *mockDBState) getAvailableToolRows() [][]driver.Value {
	if s.toolsCatalog != nil {
		rows := make([][]driver.Value, len(s.toolsCatalog))
		for i, t := range s.toolsCatalog {
			rows[i] = []driver.Value{t.ID, t.Name, t.Description, t.LambdaARN, t.Multiplier, t.UseCase, t.Category, t.DocsURL}
		}
		return rows
	}
	// Minimal generic test fixtures for unit tests (no real ARNs or account IDs)
	testTools := []struct {
		name string
		mult float64
	}{
		{"ruff", 1.0},
		{"gitleaks", 12.0},
		{"trivy", 4.0},
		{"semgrep", 12.0},
		{"bandit", 12.0},
		{"eslint", 12.0},
	}
	rows := make([][]driver.Value, len(testTools))
	for i, tt := range testTools {
		rows[i] = []driver.Value{
			int64(i + 1),
			tt.name,
			tt.name,
			"mock-lambda-" + tt.name,
			tt.mult,
			"test",
			"test",
			"",
		}
	}
	return rows
}

type mockDBDriver struct {
	mu    sync.Mutex
	state *mockDBState
}

func (d *mockDBDriver) Open(name string) (driver.Conn, error) {
	return &mockDBConn{driver: d}, nil
}

type mockDBConn struct {
	driver *mockDBDriver
}

func (c *mockDBConn) Prepare(query string) (driver.Stmt, error) {
	return &mockDBStmt{conn: c, query: query}, nil
}

func (c *mockDBConn) Close() error { return nil }
func (c *mockDBConn) Begin() (driver.Tx, error) {
	c.driver.mu.Lock()
	state := c.driver.state
	c.driver.mu.Unlock()
	if state != nil && state.failDeductCredits {
		return nil, errors.New("simulated begin tx error")
	}
	return &mockDBTx{}, nil
}

type mockDBTx struct{}

func (t *mockDBTx) Commit() error   { return nil }
func (t *mockDBTx) Rollback() error { return nil }

type mockRows struct {
	columns []string
	rows    [][]driver.Value
	idx     int
}

func (r *mockRows) Columns() []string { return r.columns }
func (r *mockRows) Close() error     { return nil }
func (r *mockRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	for i, v := range r.rows[r.idx] {
		dest[i] = v
	}
	r.idx++
	return nil
}

type mockResult struct {
	rowsAffected int64
}

func (r mockResult) LastInsertId() (int64, error) { return 0, nil }
func (r mockResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

func (c *mockDBConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.driver.mu.Lock()
	state := c.driver.state
	c.driver.mu.Unlock()

	if state == nil {
		return nil, fmt.Errorf("unexpected query on nil state: %s", query)
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	state.queryCount++
	state.queries = append(state.queries, query)

	if state.failAllQueries {
		return nil, errors.New("query failed: mock database failure")
	}

	// 1. system_settings (LoadCatalog)
	if strings.Contains(query, "system_settings") {
		// Return ErrNoRows so LoadCatalog gracefully falls back to available_tools table
		return &mockRows{columns: []string{"data"}, rows: nil}, nil
	}


	// 1b. available_tools (LoadCatalog Tier 2)
	if strings.Contains(query, "available_tools") {
		return &mockRows{
			columns: []string{"id", "name", "description", "lambda_arn", "multiplier", "use_case", "category", "docs_url"},
			rows:    state.getAvailableToolRows(),
		}, nil
	}
	if strings.Contains(query, "repositories") && strings.Contains(query, "settings") {
		return &mockRows{
			columns: []string{"settings"},
			rows:    [][]driver.Value{{state.repoSettingsJSON}},
		}, nil
	}
	if strings.Contains(query, "orgs") && strings.Contains(query, "settings") {
		raw := state.orgSettingsJSON
		if raw == nil {
			raw = []byte("{}")
		}
		return &mockRows{
			columns: []string{"settings"},
			rows:    [][]driver.Value{{raw}},
		}, nil
	}

	// 3. org_billing_state (ensureAndLockBillingState in DeductCredits)
	if strings.Contains(query, "org_billing_state") {
		if state.failDeductCredits {
			return nil, errors.New("insufficient tool credits: review requires credits")
		}
		limit := state.billingLimit
		if limit <= 0 {
			limit = 50000.0
		}
		now := time.Now()
		return &mockRows{
			columns: []string{"tool_credits_used_month", "tool_credits_limit_month", "billing_period_start", "billing_period_end"},
			rows:    [][]driver.Value{{state.billingUsed, limit, now.Add(-24 * time.Hour), now.Add(24 * 30 * time.Hour)}},
		}, nil
	}

	// 4. tool_credit_ledger (insert in DeductCredits)
	if strings.Contains(query, "tool_credit_ledger") {
		if state.failDeductCredits {
			return nil, errors.New("failed to insert ledger")
		}
		for _, arg := range args {
			if arg.Ordinal == 3 {
				if v, ok := arg.Value.(float64); ok {
					state.ledgerDeducted = v
				}
			} else if arg.Ordinal == 4 {
				switch v := arg.Value.(type) {
				case []byte:
					_ = json.Unmarshal(v, &state.ledgerBreakdown)
				case string:
					_ = json.Unmarshal([]byte(v), &state.ledgerBreakdown)
				}
			} else if arg.Ordinal == 5 {
				if v, ok := arg.Value.(string); ok {
					state.idempotencyKey = v
				}
			}
		}
		return &mockRows{
			columns: []string{"id"},
			rows:    [][]driver.Value{{int64(1001)}},
		}, nil
	}

	// 2. review_events (prior execution / retry hydration lookup)
	if strings.Contains(query, "FROM public.review_events") {
		rows := state.priorReviewEvents
		return &mockRows{
			columns: []string{"event_type", "batch_id", "data"},
			rows:    rows,
		}, nil
	}

	return nil, fmt.Errorf("unhandled query in mock: %s", query)
}

func (c *mockDBConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.driver.mu.Lock()
	state := c.driver.state
	c.driver.mu.Unlock()

	if state == nil {
		return nil, fmt.Errorf("unexpected exec on nil state: %s", query)
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	state.execCount++
	state.execs = append(state.execs, query)

	if state.failAllQueries {
		return nil, errors.New("exec failed: mock database failure")
	}

	// 1. UPDATE org_billing_state
	if strings.Contains(query, "org_billing_state") {
		if len(args) > 0 {
			if v, ok := args[0].Value.(float64); ok {
				state.billingUsed = v
			}
		}
		return mockResult{rowsAffected: 1}, nil
	}

	// 2. INSERT INTO / UPDATE review_events
	if strings.Contains(query, "review_events") {
		if state.failReviewEvents {
			return nil, errors.New("failed to insert review event")
		}
		if strings.Contains(query, "INSERT INTO") && strings.Contains(query, "'tool_dispatch'") {
			for _, arg := range args {
				if arg.Ordinal == 3 {
					switch v := arg.Value.(type) {
					case []byte:
						state.dispatchEvents = append(state.dispatchEvents, string(v))
					case string:
						state.dispatchEvents = append(state.dispatchEvents, v)
					}
				}
			}
		}
		if strings.Contains(query, "INSERT INTO") && strings.Contains(query, "'tool_result'") {
			for _, arg := range args {
				if arg.Ordinal == 3 {
					switch v := arg.Value.(type) {
					case []byte:
						state.resultEvents = append(state.resultEvents, string(v))
					case string:
						state.resultEvents = append(state.resultEvents, v)
					}
				}
			}
		}
		return mockResult{rowsAffected: 1}, nil
	}

	// 3. UPDATE reviews SET metadata = ...
	if strings.Contains(query, "reviews") {
		if state.failReviewsMetadata {
			return nil, errors.New("failed to update reviews metadata")
		}
		if len(args) > 0 {
			switch v := args[0].Value.(type) {
			case int64:
				state.metaDispatchedCount = int(v)
			case int:
				state.metaDispatchedCount = v
			}
		}
		if len(args) > 2 {
			switch v := args[2].Value.(type) {
			case []byte:
				_ = json.Unmarshal(v, &state.metaConfigSource)
			case string:
				_ = json.Unmarshal([]byte(v), &state.metaConfigSource)
			}
		}
		return mockResult{rowsAffected: 1}, nil
	}

	return mockResult{rowsAffected: 1}, nil
}

type mockDBStmt struct {
	conn  *mockDBConn
	query string
}

func (s *mockDBStmt) Close() error { return nil }
func (s *mockDBStmt) NumInput() int { return -1 }
func (s *mockDBStmt) Exec(args []driver.Value) (driver.Result, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.ExecContext(context.Background(), s.query, named)
}
func (s *mockDBStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.QueryContext(context.Background(), s.query, named)
}

var (
	testMockDriver   mockDBDriver
	testMockDriverMu sync.Mutex
)

func init() {
	sql.Register("tooldispatcher-mock", &testMockDriver)
}

func setupMockDB(t *testing.T) (*sql.DB, *mockDBState) {
	testMockDriverMu.Lock()
	state := &mockDBState{
		billingLimit: 50000.0,
	}
	testMockDriver.mu.Lock()
	testMockDriver.state = state
	testMockDriver.mu.Unlock()

	db, err := sql.Open("tooldispatcher-mock", "")
	if err != nil {
		testMockDriverMu.Unlock()
		t.Fatalf("failed to open mock db: %v", err)
	}

	t.Cleanup(func() {
		_ = db.Close()
		testMockDriver.mu.Lock()
		testMockDriver.state = nil
		testMockDriver.mu.Unlock()
		testMockDriverMu.Unlock()
	})

	return db, state
}

func createTestJobQueue(t *testing.T, mockDB *sql.DB) *JobQueue {
	dbURL, err := database.LoadDatabaseURL()
	if err == nil {
		realDB, err := database.NewDB()
		if err == nil {
			defer realDB.Close()
			jq, err := NewJobQueue(dbURL, realDB)
			if err == nil {
				jq.db = mockDB
				t.Cleanup(func() {
					if jq.pool != nil {
						jq.pool.Close()
					}
				})
				return jq
			}
		}
	}
	return &JobQueue{db: mockDB}
}

// -------------------------------------------------------------------------
// Test Event Sink
// -------------------------------------------------------------------------

type testEventSink struct {
	mu     sync.Mutex
	events []struct {
		Level   string
		Message string
	}
}

func (s *testEventSink) EmitStatusEvent(ctx context.Context, reviewID, orgID int64, status string) error {
	return nil
}

func (s *testEventSink) EmitLogEvent(ctx context.Context, reviewID, orgID int64, level, message, batchID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, struct {
		Level   string
		Message string
	}{Level: level, Message: message})
	return nil
}

func (s *testEventSink) EmitBatchEvent(ctx context.Context, reviewID, orgID int64, batchID, status string, tokenEstimate, fileCount int, comments interface{}) error {
	return nil
}

func (s *testEventSink) EmitArtifactEvent(ctx context.Context, reviewID, orgID int64, kind, url, batchID string, sizeBytes int64, previewHead, previewTail string) error {
	return nil
}

func (s *testEventSink) EmitCompletionEvent(ctx context.Context, reviewID, orgID int64, resultSummary string, commentCount int, errorSummary string) error {
	return nil
}

// -------------------------------------------------------------------------
// Existing Field and Nil Tests
// -------------------------------------------------------------------------

func TestDispatchTools_NilDBError(t *testing.T) {
	ctx := context.Background()

	// In cloud mode, nil jq or nil db must return an error
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	var nilJQ *JobQueue
	if _, err := nilJQ.DispatchTools(ctx, ToolDispatchParams{}); err == nil {
		t.Error("expected error when jq is nil in cloud mode, got nil")
	}

	emptyJQ := &JobQueue{}
	if _, err := emptyJQ.DispatchTools(ctx, ToolDispatchParams{}); err == nil {
		t.Error("expected error when jq.db is nil in cloud mode, got nil")
	}

	// In self-hosted mode, DispatchTools short-circuits to (0, nil) without checking DB
	t.Setenv("LIVEREVIEW_IS_CLOUD", "")
	if count, err := nilJQ.DispatchTools(ctx, ToolDispatchParams{}); err != nil || count != 0 {
		t.Errorf("expected (0, nil) for nilJQ in self-hosted mode, got (%d, %v)", count, err)
	}
	if count, err := emptyJQ.DispatchTools(ctx, ToolDispatchParams{}); err != nil || count != 0 {
		t.Errorf("expected (0, nil) for emptyJQ in self-hosted mode, got (%d, %v)", count, err)
	}
}

func TestToolDispatchParams_FieldInitialization(t *testing.T) {
	params := ToolDispatchParams{
		OrgID:         123,
		ReviewID:      456,
		PlanCode:      "team_plan",
		DiffZipBase64: "dGVzdA==",
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "main.go"}},
		LRCBundle:     lrcconfig.Bundle{Files: map[string][]byte{}},
		Logger:        nil,
		EventSink:     nil,
	}

	if params.OrgID != 123 || params.ReviewID != 456 || params.PlanCode != "team_plan" {
		t.Errorf("ToolDispatchParams fields not properly initialized: %+v", params)
	}
	if len(params.LocalDiffs) != 1 || params.LocalDiffs[0].NewPath != "main.go" {
		t.Errorf("ToolDispatchParams LocalDiffs mismatch: %+v", params.LocalDiffs)
	}
}

// -------------------------------------------------------------------------
// Required Tests D1 - D8
// -------------------------------------------------------------------------

// D1: When LIVEREVIEW_IS_CLOUD="" (self-hosted), DispatchTools returns 0, nil without querying DB.
func TestDispatchTools_D1_SelfHostedNoDBQuery(t *testing.T) {
	ctx := context.Background()
	mockDB, state := setupMockDB(t)
	// Fail all queries so that if any query is executed, it errors immediately
	state.failAllQueries = true

	jq := &JobQueue{db: mockDB}

	// Test with LIVEREVIEW_IS_CLOUD=""
	t.Setenv("LIVEREVIEW_IS_CLOUD", "")
	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:    1,
		ReviewID: 100,
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "main.py"},
		},
	})
	if err != nil {
		t.Fatalf("expected nil error in self-hosted mode, got %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 tools dispatched in self-hosted mode, got %d", count)
	}
	if state.queryCount != 0 {
		t.Fatalf("expected 0 queries in self-hosted mode, got %d", state.queryCount)
	}
	if state.execCount != 0 {
		t.Fatalf("expected 0 execs in self-hosted mode, got %d", state.execCount)
	}

	// Test with LIVEREVIEW_IS_CLOUD="false"
	t.Setenv("LIVEREVIEW_IS_CLOUD", "false")
	count, err = jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:    1,
		ReviewID: 100,
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "main.py"},
		},
	})
	if err != nil {
		t.Fatalf("expected nil error for LIVEREVIEW_IS_CLOUD=false, got %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 tools dispatched for LIVEREVIEW_IS_CLOUD=false, got %d", count)
	}
	if state.queryCount != 0 {
		t.Fatalf("expected 0 queries for LIVEREVIEW_IS_CLOUD=false, got %d", state.queryCount)
	}
}

// Ineligible plans (free, community, self-hosted, empty) short-circuit to 0 tools without querying or dispatching.
func TestDispatchTools_IneligiblePlan(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)
	// Fail all queries so that if any query is executed, it errors immediately
	state.failAllQueries = true
	jq := &JobQueue{db: mockDB}

	ineligiblePlans := []string{
		string(license.PlanFree30K),
		string(license.PlanEnterpriseSelfhosted),
		"free",
		"community",
		"",
	}

	for _, plan := range ineligiblePlans {
		count, err := jq.DispatchTools(ctx, ToolDispatchParams{
			OrgID:    1,
			ReviewID: 100,
			PlanCode: plan,
			LocalDiffs: []lib.LocalCodeDiff{
				{NewPath: "main.py"},
			},
		})
		if err != nil {
			t.Fatalf("expected nil error for plan %q, got %v", plan, err)
		}
		if count != 0 {
			t.Fatalf("expected 0 tools dispatched for ineligible plan %q, got %d", plan, count)
		}
	}
}

// D2: When LIVEREVIEW_IS_CLOUD="true" (cloud), tools are evaluated and dispatched.
func TestDispatchTools_D2_CloudDispatched(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff and gitleaks enabled
	state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}, "gitleaks": {"enabled": true}}`)

	jq := createTestJobQueue(t, mockDB)

	params := ToolDispatchParams{
		OrgID:         1,
		ReviewID:      200,
		PlanCode:      string(license.PlanTeam),
		DiffZipBase64: "UEsDBBQAAAAIA...",
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "service.py"},
			{NewPath: "secrets.env"},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools failed in cloud mode: %v", err)
	}

	// Both tools should be evaluated and dispatched
	if count != 2 {
		t.Fatalf("expected 2 tools dispatched, got %d", count)
	}

	// Verify DeductCredits recorded ledger insert with 2 tools
	if len(state.ledgerBreakdown) != 2 {
		t.Fatalf("expected 2 tools in ledger breakdown, got %d: %+v", len(state.ledgerBreakdown), state.ledgerBreakdown)
	}

	// ruff (1.0) + gitleaks (12.0) = 13.0
	expectedDeduction := 13.0
	if state.ledgerDeducted < expectedDeduction-0.001 || state.ledgerDeducted > expectedDeduction+0.001 {
		t.Errorf("expected total deducted %.2f, got %.4f", expectedDeduction, state.ledgerDeducted)
	}

	// Verify review_events received tool_dispatch events
	if len(state.dispatchEvents) != 2 {
		t.Errorf("expected 2 dispatch events, got %d", len(state.dispatchEvents))
	}

	// Verify reviews table metadata was updated with tools_dispatched count
	if state.metaDispatchedCount != 2 {
		t.Errorf("expected metaDispatchedCount 2, got %d", state.metaDispatchedCount)
	}
}

// D3: When .lrc/policy/tools.toml is provided, it acts as an overlay on org settings:
// tools enabled in .lrc run even if disabled in org settings, and unlisted tools inherit org defaults.
func TestDispatchTools_D3_RepoPolicyOverridesOrgSettings(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org ONLY has gitleaks enabled. trivy is NOT enabled by the org.
	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)

	jq := createTestJobQueue(t, mockDB)

	// Repo explicitly enables trivy via .lrc/policy/tools.toml, but does not list gitleaks
	policyTOML := []byte(`
[trivy]
enabled = true
`)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 300,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}

	// Both trivy (enabled via .lrc) and gitleaks (inherited from org baseline) should run.
	if count != 2 {
		t.Fatalf("expected exactly 2 tools dispatched (trivy + gitleaks), got %d", count)
	}

	if len(state.ledgerBreakdown) != 2 {
		t.Fatalf("expected 2 tools in breakdown, got %d: %+v", len(state.ledgerBreakdown), state.ledgerBreakdown)
	}

	toolNames := make(map[string]bool)
	for _, tc := range state.ledgerBreakdown {
		toolNames[strings.ToLower(tc.ToolName)] = true
	}
	if !toolNames["trivy"] || !toolNames["gitleaks"] {
		t.Errorf("expected trivy and gitleaks in breakdown, got %+v", toolNames)
	}
}

// D4: Repo config enabled = false disables an org-enabled tool and excludes its multiplier from the breakdown.
func TestDispatchTools_D4_RepoConfigDisableExcludesFromBreakdown(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff (multiplier 1.0) and gitleaks (multiplier 12.0) enabled
	state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}, "gitleaks": {"enabled": true}}`)

	jq := createTestJobQueue(t, mockDB)

	// Repo config explicitly disables ruff and enables gitleaks
	policyTOML := []byte(`
[ruff]
enabled = false

[gitleaks]
enabled = true
`)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 400,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}

	// Only gitleaks should be dispatched
	if count != 1 {
		t.Fatalf("expected 1 tool dispatched, got %d", count)
	}

	// Breakdown must contain ONLY gitleaks, with multiplier 0.20
	if len(state.ledgerBreakdown) != 1 {
		t.Fatalf("expected exactly 1 breakdown entry, got %d: %+v", len(state.ledgerBreakdown), state.ledgerBreakdown)
	}

	chargedTool := state.ledgerBreakdown[0]
	if strings.ToLower(chargedTool.ToolName) != "gitleaks" {
		t.Errorf("expected gitleaks charged, got %s", chargedTool.ToolName)
	}

	expectedGitleaksMultiplier := 12.0
	if state.ledgerDeducted < expectedGitleaksMultiplier-0.001 || state.ledgerDeducted > expectedGitleaksMultiplier+0.001 {
		t.Errorf("expected ledger deduction %.2f, got %.4f (ruff multiplier must be excluded)", expectedGitleaksMultiplier, state.ledgerDeducted)
	}
}

// D5: Zero matched tools returns 0 and does NOT call DeductCredits.
func TestDispatchTools_D5_ZeroMatchedToolsNoDeductCredits(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()

	// Subtest 1: Org has no tools enabled at all
	t.Run("OrgHasNoToolsEnabled", func(t *testing.T) {
		mockDB, state := setupMockDB(t)
		state.orgSettingsJSON = []byte(`{}`)

		jq := createTestJobQueue(t, mockDB)

		count, err := jq.DispatchTools(ctx, ToolDispatchParams{
			OrgID:    1,
			ReviewID: 501,
			LocalDiffs: []lib.LocalCodeDiff{
				{NewPath: "main.py"},
			},
		})
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if count != 0 {
			t.Fatalf("expected 0 tools dispatched, got %d", count)
		}
		if len(state.ledgerBreakdown) != 0 || state.ledgerDeducted != 0 {
			t.Fatalf("DeductCredits must NOT be called when no tools matched")
		}
	})

	// Subtest 2: Org has tools enabled, but diff files match no trigger rules
	t.Run("NoDiffFilesMatchedRules", func(t *testing.T) {
		mockDB, state := setupMockDB(t)
		state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}}`)

		jq := createTestJobQueue(t, mockDB)

		// Repo config configures ruff to only run on python files
		policyTOML := []byte(`
[ruff]
include = ["*.py"]
`)

		// Diffs only contain Markdown files
		count, err := jq.DispatchTools(ctx, ToolDispatchParams{
			OrgID:    1,
			ReviewID: 502,
			LocalDiffs: []lib.LocalCodeDiff{
				{NewPath: "README.md"},
			},
			LRCBundle: lrcconfig.Bundle{
				Files: map[string][]byte{
					"policy/tools.toml": policyTOML,
				},
			},
		})
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if count != 0 {
			t.Fatalf("expected 0 tools dispatched, got %d", count)
		}
		if len(state.ledgerBreakdown) != 0 || state.ledgerDeducted != 0 {
			t.Fatalf("DeductCredits must NOT be called when no tools matched trigger rules")
		}
	})
}

// D6: Failure in DeductCredits returns error and aborts tool execution.
func TestDispatchTools_D6_DeductCreditsFailureAbortsExecution(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff enabled
	state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}}`)
	// Simulate DeductCredits failure (e.g. credit limit exceeded or database failure)
	state.failDeductCredits = true

	sink := &testEventSink{}
	jq := createTestJobQueue(t, mockDB)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 600,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		EventSink: sink,
	}

	count, err := jq.DispatchTools(ctx, params)
	if err == nil {
		t.Fatal("expected error from DispatchTools when DeductCredits fails, got nil")
	}
	if !strings.Contains(err.Error(), "failed to deduct tool credits") {
		t.Errorf("expected error to mention failed to deduct tool credits, got: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 tools dispatched on deduction failure, got %d", count)
	}

	// Tool execution must be completely aborted: no dispatch events inserted
	if len(state.dispatchEvents) != 0 {
		t.Errorf("expected 0 dispatch events on credit deduction failure, got %d", len(state.dispatchEvents))
	}

	// Review metadata update for tools_dispatched must NOT occur
	if state.metaDispatchedCount != 0 {
		t.Errorf("expected metaDispatchedCount 0, got %d", state.metaDispatchedCount)
	}

	// Warning event should be emitted to EventSink
	if len(sink.events) == 0 {
		t.Errorf("expected EventSink to receive warning event")
	} else if sink.events[0].Level != "warn" {
		t.Errorf("expected warn level event, got %s", sink.events[0].Level)
	}
}

// D7: Inline tool execution does not enqueue River tool_review jobs, so closing jq.pool does not block dispatch.
func TestDispatchTools_D7_QueueToolReviewJobFailure(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff enabled
	state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}}`)

	jq := createTestJobQueue(t, mockDB)

	// Close the job queue connection pool: inline execution must not depend on River queueing.
	if jq.pool != nil {
		jq.pool.Close()
	}

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 700,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("expected nil error from DispatchTools with closed pool, got %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 inline tool dispatched without River queue pool, got %d", count)
	}

	// Credits were still deducted before tool execution.
	if len(state.ledgerBreakdown) != 1 {
		t.Fatalf("expected credit deduction to have occurred, got breakdown: %+v", state.ledgerBreakdown)
	}
}

// D8: Mixed tools override: 3 enabled in repo (including 1 disabled in org), 1 repo-disabled, 1 unlisted org tool (inherits baseline), 1 repo-unknown -> Breakdown has exactly 4 entries.
func TestDispatchTools_D8_MixedToolsBreakdownCount(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has 4 tools enabled: ruff, gitleaks, bandit, eslint. Notice semgrep is NOT enabled in org.
	state.orgSettingsJSON = []byte(`{
		"ruff": {"enabled": true},
		"gitleaks": {"enabled": true},
		"bandit": {"enabled": true},
		"eslint": {"enabled": true}
	}`)

	jq := createTestJobQueue(t, mockDB)

	// Repo config:
	// - explicitly enables ruff, gitleaks (org-enabled tools)
	// - explicitly enables semgrep (repo overrides org setting where semgrep was absent/disabled)
	// - disables bandit (repo-disabled overrides org enablement)
	// - leaves eslint unlisted (unlisted tool inherits org enablement and runs)
	// - attempts to enable unknown_tool (repo-unknown, not in catalog)
	policyTOML := []byte(`
[ruff]
enabled = true

[gitleaks]
enabled = true

[semgrep]
enabled = true

[bandit]
enabled = false

[unknown_tool]
enabled = true
`)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 800,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}

	// Exactly 4 tools dispatched: ruff, gitleaks, semgrep, eslint (inherited from org)
	if count != 4 {
		t.Fatalf("expected exactly 4 tools dispatched, got %d", count)
	}

	// Breakdown must have exactly 4 entries
	if len(state.ledgerBreakdown) != 4 {
		t.Fatalf("expected exactly 4 entries in ledger breakdown, got %d: %+v", len(state.ledgerBreakdown), state.ledgerBreakdown)
	}

	toolNames := make(map[string]bool)
	for _, tc := range state.ledgerBreakdown {
		toolNames[strings.ToLower(tc.ToolName)] = true
	}

	if !toolNames["ruff"] || !toolNames["gitleaks"] || !toolNames["semgrep"] || !toolNames["eslint"] {
		t.Errorf("expected ruff, gitleaks, semgrep, eslint in breakdown, got %+v", toolNames)
	}

	if toolNames["bandit"] {
		t.Errorf("bandit should have been disabled by repo config")
	}

	if !toolNames["eslint"] {
		t.Errorf("eslint was unlisted in repo config and should run from org baseline")
	}

	if toolNames["unknown_tool"] {
		t.Errorf("unknown_tool should not have been added because it is not a known tool in catalog")
	}
}

// D9: Empty or comments-only policy/tools.toml specifies no tool overrides, so it inherits organization defaults.
func TestDispatchTools_D9_EmptyPolicyInheritsOrgDefaults(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff and gitleaks enabled
	state.orgSettingsJSON = []byte(`{
		"ruff": {"enabled": true},
		"gitleaks": {"enabled": true}
	}`)

	jq := createTestJobQueue(t, mockDB)

	// Repo provides policy/tools.toml with only comments
	emptyPolicyTOML := []byte(`# Repository config file with comments only
# No overrides configured
`)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 801,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": emptyPolicyTOML,
			},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}

	// 2 tools should be dispatched (inheriting ruff and gitleaks from org defaults)
	if count != 2 {
		t.Fatalf("expected 2 tools dispatched inheriting org defaults, got %d", count)
	}

	if len(state.ledgerBreakdown) != 2 {
		t.Fatalf("expected 2 ledger deductions, got %d entries", len(state.ledgerBreakdown))
	}
}

// D10: Syntax error in policy/tools.toml triggers safe fallback to organization defaults.
func TestDispatchTools_D10_SyntaxErrorFallsBackToOrgSettings(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org has ruff enabled
	state.orgSettingsJSON = []byte(`{"ruff": {"enabled": true}}`)

	jq := createTestJobQueue(t, mockDB)

	// Malformed TOML syntax
	malformedTOML := []byte(`[invalid syntax [[[ === broken`)

	params := ToolDispatchParams{
		OrgID:    1,
		ReviewID: 802,
		PlanCode: string(license.PlanTeam),
		LocalDiffs: []lib.LocalCodeDiff{
			{NewPath: "app.py"},
		},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": malformedTOML,
			},
		},
	}

	count, err := jq.DispatchTools(ctx, params)
	if err != nil {
		t.Fatalf("DispatchTools should not fail on syntax error, got: %v", err)
	}

	// Safe fallback to org settings -> ruff is dispatched
	if count != 1 {
		t.Fatalf("expected 1 tool dispatched via fallback, got %d", count)
	}

	if len(state.ledgerBreakdown) != 1 || strings.ToLower(state.ledgerBreakdown[0].ToolName) != "ruff" {
		t.Fatalf("expected ruff dispatched via fallback, got %+v", state.ledgerBreakdown)
	}
}

// D11: PR review with repo settings mode="custom" uses repo's enabled map instead of org settings.
func TestDispatchTools_D11_RepoCustomSettingsOverrideOrgForPRReview(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org enables gitleaks only. Repo custom enables ruff only (disables gitleaks).
	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(`{"mode": "custom", "tools": {"ruff": {"enabled": true}, "gitleaks": {"enabled": false}}}`)

	jq := createTestJobQueue(t, mockDB)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 55,
		ReviewID:     901,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 1 || len(state.ledgerBreakdown) != 1 || strings.ToLower(state.ledgerBreakdown[0].ToolName) != "ruff" {
		t.Fatalf("expected only ruff dispatched from repo custom settings, got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
}

// D12: PR review with repo settings mode="inherit" follows org defaults.
func TestDispatchTools_D12_RepoInheritFollowsOrgDefaults(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	state.orgSettingsJSON = []byte(`{"trivy": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(`{"mode": "inherit", "tools": {"ruff": {"enabled": true}}}`)

	jq := createTestJobQueue(t, mockDB)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 56,
		ReviewID:     902,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "Dockerfile"}},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 1 || len(state.ledgerBreakdown) != 1 || strings.ToLower(state.ledgerBreakdown[0].ToolName) != "trivy" {
		t.Fatalf("expected org default trivy in inherit mode, got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
}

// D13: Non-PR reviews (RepositoryID == 0) never query or apply repository settings.
func TestDispatchTools_D13_ZeroRepositoryIDIgnoresRepoSettings(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(`{"mode": "custom", "tools": {"ruff": {"enabled": true}, "gitleaks": {"enabled": false}}}`)

	jq := createTestJobQueue(t, mockDB)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 0,
		ReviewID:     903,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 1 || len(state.ledgerBreakdown) != 1 || strings.ToLower(state.ledgerBreakdown[0].ToolName) != "gitleaks" {
		t.Fatalf("expected org gitleaks when RepositoryID==0, got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
	for _, q := range state.queries {
		if strings.Contains(q, "public.repositories") {
			t.Fatalf("did not expect repository settings query when RepositoryID==0: %s", q)
		}
	}
}

// D14: Org enabled list stays intact as base; Repo custom and .lrc/policy/tools.toml
// merge on top (when repo updated_at is unset, .lrc wins overlapping tools).
func TestDispatchTools_D14_RepoCustomWithLRCOverlay(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	// Org enables gitleaks; repo custom enables ruff + bandit; .lrc disables ruff and enables trivy.
	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(`{"mode": "custom", "tools": {"ruff": {"enabled": true}, "bandit": {"enabled": true}}}`)

	jq := createTestJobQueue(t, mockDB)

	policyTOML := []byte(`
[ruff]
enabled = false

[trivy]
enabled = true
`)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 57,
		ReviewID:     904,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
		},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 3 || len(state.ledgerBreakdown) != 3 {
		t.Fatalf("expected 3 tools (gitleaks from Org + bandit from repo custom + trivy from .lrc), got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
	names := map[string]bool{}
	for _, tc := range state.ledgerBreakdown {
		names[strings.ToLower(tc.ToolName)] = true
	}
	if !names["gitleaks"] || !names["bandit"] || !names["trivy"] || names["ruff"] {
		t.Fatalf("unexpected resolved tools: %+v", names)
	}
	if state.metaConfigSource.ConflictWinner != "lrc_policy" || len(state.metaConfigSource.Sources) != 3 {
		t.Fatalf("expected persisted config source conflict_winner=lrc_policy with 3 sources, got %+v", state.metaConfigSource)
	}
}

// D15: When Repo UI settings are newer than .lrc/policy/tools.toml, Repo UI wins on
// conflicting tools/globs while non-conflicting .lrc tools and Org base still merge in.
func TestDispatchTools_D15_RepoCustomNewerThanLRCWinsConflictsAndMerges(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	lrcTime := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	repoTime := lrcTime.Add(2 * time.Hour)

	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(fmt.Sprintf(`{
		"mode": "custom",
		"updated_at": %q,
		"tools": {
			"ruff": {"enabled": true},
			"bandit": {"enabled": true, "config_json": {"include": ["**/*.py"]}}
		}
	}`, repoTime.Format(time.RFC3339)))

	jq := createTestJobQueue(t, mockDB)

	policyTOML := []byte(`
[ruff]
enabled = false

[bandit]
enabled = false

[trivy]
enabled = true
`)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 58,
		ReviewID:     905,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
			PolicyUpdatedAt: lrcTime,
		},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 4 || len(state.ledgerBreakdown) != 4 {
		t.Fatalf("expected 4 merged tools (gitleaks, ruff, bandit, trivy), got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
	names := map[string]bool{}
	for _, tc := range state.ledgerBreakdown {
		names[strings.ToLower(tc.ToolName)] = true
	}
	if !names["gitleaks"] || !names["ruff"] || !names["bandit"] || !names["trivy"] {
		t.Fatalf("unexpected resolved tools: %+v", names)
	}
	if state.metaConfigSource.ConflictWinner != "repo_ui" || len(state.metaConfigSource.Sources) != 3 {
		t.Fatalf("expected persisted config source conflict_winner=repo_ui with 3 sources, got %+v", state.metaConfigSource)
	}
}

// D16: When .lrc/policy/tools.toml is newer than Repo UI settings, .lrc wins on
// conflicting tools while non-conflicting Repo UI tools and Org base still apply.
func TestDispatchTools_D16_LRCNewerThanRepoCustomWinsConflictsAndMerges(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	repoTime := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	lrcTime := repoTime.Add(2 * time.Hour)

	state.orgSettingsJSON = []byte(`{"gitleaks": {"enabled": true}}`)
	state.repoSettingsJSON = []byte(fmt.Sprintf(`{
		"mode": "custom",
		"updated_at": %q,
		"tools": {
			"ruff": {"enabled": true},
			"bandit": {"enabled": true}
		}
	}`, repoTime.Format(time.RFC3339)))

	jq := createTestJobQueue(t, mockDB)

	policyTOML := []byte(`
[ruff]
enabled = false

[trivy]
enabled = true
`)

	count, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 59,
		ReviewID:     906,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
			PolicyUpdatedAt: lrcTime,
		},
	})
	if err != nil {
		t.Fatalf("DispatchTools failed: %v", err)
	}
	if count != 3 || len(state.ledgerBreakdown) != 3 {
		t.Fatalf("expected 3 merged tools (gitleaks, bandit, trivy), got count=%d breakdown=%+v", count, state.ledgerBreakdown)
	}
	names := map[string]bool{}
	for _, tc := range state.ledgerBreakdown {
		names[strings.ToLower(tc.ToolName)] = true
	}
	if !names["gitleaks"] || !names["bandit"] || !names["trivy"] || names["ruff"] {
		t.Fatalf("unexpected resolved tools: %+v", names)
	}
	if state.metaConfigSource.ConflictWinner != "lrc_policy" || len(state.metaConfigSource.Sources) != 3 {
		t.Fatalf("expected persisted config source conflict_winner=lrc_policy with 3 sources, got %+v", state.metaConfigSource)
	}
}

// D17: Newer Repo UI enablement without globs preserves older .lrc include/exclude globs
// without inheriting .lrc's stale enabled=false flag.
func TestDispatchTools_D17_RepoNewerEnablePreservesOlderLRCGlobsSafely(t *testing.T) {
	t.Setenv("LIVEREVIEW_IS_CLOUD", "true")
	ctx := context.Background()
	mockDB, state := setupMockDB(t)

	lrcTime := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	repoTime := lrcTime.Add(time.Hour)

	state.repoSettingsJSON = []byte(fmt.Sprintf(`{
		"mode": "custom",
		"updated_at": %q,
		"tools": {"ruff": {"enabled": true}}
	}`, repoTime.Format(time.RFC3339)))

	jq := createTestJobQueue(t, mockDB)
	policyTOML := []byte(`
[ruff]
enabled = false
include = ["**/*.py"]
`)

	// Matching Python file: runs because Repo UI enabled ruff more recently.
	countPy, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 60,
		ReviewID:     907,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "app.py"}},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
			PolicyUpdatedAt: lrcTime,
		},
	})
	if err != nil {
		t.Fatalf("DispatchTools py failed: %v", err)
	}
	if countPy != 1 {
		t.Fatalf("expected ruff to run on app.py, got count=%d", countPy)
	}

	// Non-Python file: skips because .lrc include=["**/*.py"] globs still scope it.
	countMD, err := jq.DispatchTools(ctx, ToolDispatchParams{
		OrgID:        1,
		RepositoryID: 60,
		ReviewID:     908,
		PlanCode:     string(license.PlanTeam),
		LocalDiffs:   []lib.LocalCodeDiff{{NewPath: "README.md"}},
		LRCBundle: lrcconfig.Bundle{
			Files: map[string][]byte{
				"policy/tools.toml": policyTOML,
			},
			PolicyUpdatedAt: lrcTime,
		},
	})
	if err != nil {
		t.Fatalf("DispatchTools md failed: %v", err)
	}
	if countMD != 0 {
		t.Fatalf("expected ruff skipped on README.md via preserved .lrc globs, got count=%d", countMD)
	}
}

func TestBuildPlannedToolDispatches_PerToolDiffZips(t *testing.T) {
	diffs := []*models.CodeDiff{
		{
			FilePath: "app.py",
			Hunks:    []models.DiffHunk{{NewStartLine: 1, NewLineCount: 2, Content: "@@ -0,0 +1,2 @@\n+x = 1\n"}},
		},
		{
			FilePath: "main.go",
			Hunks:    []models.DiffHunk{{NewStartLine: 1, NewLineCount: 2, Content: "@@ -0,0 +1,2 @@\n+package main\n"}},
		},
	}

	candidates := []plannedToolCandidate{
		{
			tool:    storagetools.AvailableTool{ID: 1, Name: "ruff"},
			ruleCfg: &lrcconfig.ToolRuleConfig{Include: []string{"*.py"}},
		},
		{
			tool:    storagetools.AvailableTool{ID: 2, Name: "golangci-lint"},
			ruleCfg: &lrcconfig.ToolRuleConfig{Exclude: []string{"*.py"}},
		},
		{
			tool:    storagetools.AvailableTool{ID: 3, Name: "eslint"},
			ruleCfg: &lrcconfig.ToolRuleConfig{Include: []string{"*.ts"}},
		},
	}

	planned, err := buildPlannedToolDispatches(candidates, diffs, nil, "", func(string, ...interface{}) {})
	if err != nil {
		t.Fatalf("buildPlannedToolDispatches failed: %v", err)
	}
	if len(planned) != 2 {
		t.Fatalf("expected 2 matched tools (eslint skipped), got %d", len(planned))
	}

	extractDiffText := func(payload []byte) string {
		var body struct {
			ZipFile string `json:"zip_file"`
		}
		if err := json.Unmarshal(payload, &body); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		rawZip, err := base64.StdEncoding.DecodeString(body.ZipFile)
		if err != nil {
			t.Fatalf("decode zip_file: %v", err)
		}
		zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
		if err != nil {
			t.Fatalf("open zip: %v", err)
		}
		if len(zr.File) != 1 || zr.File[0].Name != "diff.txt" {
			t.Fatalf("expected only diff.txt in tool zip, got %d files", len(zr.File))
		}
		rc, err := zr.File[0].Open()
		if err != nil {
			t.Fatalf("open diff.txt: %v", err)
		}
		defer rc.Close()
		b, _ := io.ReadAll(rc)
		return string(b)
	}

	ruffDiff := extractDiffText(planned[0].payloadBytes)
	if !strings.Contains(ruffDiff, "app.py") || strings.Contains(ruffDiff, "main.go") {
		t.Fatalf("expected ruff zip to contain only app.py, got:\n%s", ruffDiff)
	}

	goDiff := extractDiffText(planned[1].payloadBytes)
	if !strings.Contains(goDiff, "main.go") || strings.Contains(goDiff, "app.py") {
		t.Fatalf("expected golangci-lint zip to contain only main.go, got:\n%s", goDiff)
	}
}
