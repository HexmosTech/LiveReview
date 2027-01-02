package jobqueue

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/toolclassifier"
	networktools "github.com/livereview/network/tools"
)

// helper to seed a test org and review with customizable status and metadata
func seedToolWorkerTestOrgAndReview(t *testing.T, db *sql.DB, status string, metadata map[string]interface{}) (int64, int64) {
	t.Helper()
	var orgID int64
	orgName := fmt.Sprintf("tool-worker-test-org-%d", time.Now().UnixNano())
	if err := db.QueryRow(`INSERT INTO public.orgs (name) VALUES ($1) RETURNING id`, orgName).Scan(&orgID); err != nil {
		t.Fatalf("insert test org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM public.dashboard_cache WHERE org_id = $1`, orgID)
		_, _ = db.Exec(`DELETE FROM public.review_events WHERE org_id = $1`, orgID)
		_, _ = db.Exec(`DELETE FROM public.reviews WHERE org_id = $1`, orgID)
		_, _ = db.Exec(`DELETE FROM public.orgs WHERE id = $1`, orgID)
	})

	metaBytes, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}

	var reviewID int64
	if err := db.QueryRow(`
		INSERT INTO public.reviews (repository, branch, commit_hash, status, org_id, metadata, created_at)
		VALUES ('test/repo', 'main', 'test-commit', $1, $2, $3::jsonb, NOW()) RETURNING id`,
		status, orgID, metaBytes).Scan(&reviewID); err != nil {
		t.Fatalf("insert test review: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM public.review_events WHERE review_id = $1`, reviewID)
		_, _ = db.Exec(`DELETE FROM public.reviews WHERE id = $1`, reviewID)
	})
	return orgID, reviewID
}

// insertTestReviewEvent is a test helper to insert dispatch or result events
func insertTestReviewEvent(t *testing.T, db *sql.DB, reviewID, orgID int64, eventType, level string, data interface{}) {
	t.Helper()
	dataBytes, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal event data: %v", err)
	}
	_, err = db.Exec(`
		INSERT INTO public.review_events (review_id, org_id, event_type, level, data)
		VALUES ($1, $2, $3, $4, $5::jsonb)
	`, reviewID, orgID, eventType, level, dataBytes)
	if err != nil {
		t.Fatalf("insert review event: %v", err)
	}
}

// parseLambdaFindingsTest replicates the Lambda findings parsing logic from ToolReviewWorker.Work.
func parseLambdaFindingsTest(outBytes []byte) ([]toolclassifier.RawToolFinding, error) {
	var altResp struct {
		Findings []struct {
			Rule        string `json:"rule"`
			RuleID      string `json:"rule_id"`
			CheckID     string `json:"check_id"`
			Message     string `json:"message"`
			Description string `json:"description"`
			File        string `json:"file"`
			Path        string `json:"path"`
			Line        int    `json:"line"`
			Start       struct {
				Line int `json:"line"`
			} `json:"start"`
			Extra struct {
				Message string `json:"message"`
			} `json:"extra"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(outBytes, &altResp); err != nil {
		return nil, err
	}
	rawList := make([]toolclassifier.RawToolFinding, len(altResp.Findings))
	for i, f := range altResp.Findings {
		rule := f.Rule
		if rule == "" {
			rule = f.RuleID
		}
		if rule == "" {
			rule = f.CheckID
		}
		msg := f.Message
		if msg == "" {
			msg = f.Description
		}
		if msg == "" {
			msg = f.Extra.Message
		}
		file := f.File
		if file == "" {
			file = f.Path
		}
		line := f.Line
		if line == 0 && f.Start.Line > 0 {
			line = f.Start.Line
		}
		rawList[i] = toolclassifier.RawToolFinding{
			File:    file,
			Line:    line,
			Rule:    rule,
			Message: msg,
		}
	}
	return rawList, nil
}

// TestToolReviewWorker_W2_AlternateFindings_RuleIDAndDescription verifies Lambda result
// parsing handles alternate findings structures with rule_id, description, path, and start.line.
func TestToolReviewWorker_W2_AlternateFindings_RuleIDAndDescription(t *testing.T) {
	testToolReviewWorker_W2_AlternateFindings_RuleIDAndDescription(t)
}

func testToolReviewWorker_W2_AlternateFindings_RuleIDAndDescription(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	orgID, reviewID := seedToolWorkerTestOrgAndReview(t, db, "in_progress", map[string]interface{}{
		"ai_review_done": "false",
	})

	// Sample Lambda response using rule_id, description, path, and start.line
	lambdaOutput := []byte(`{
		"exit_code": 1,
		"findings": [
			{
				"rule_id": "F401",
				"description": "module 'os' imported but unused",
				"path": "internal/api/handler.py",
				"start": {
					"line": 15
				}
			}
		]
	}`)

	rawList, err := parseLambdaFindingsTest(lambdaOutput)
	if err != nil {
		t.Fatalf("failed to parse lambda findings: %v", err)
	}

	if len(rawList) != 1 {
		t.Fatalf("expected 1 raw finding, got %d", len(rawList))
	}

	finding := rawList[0]
	if finding.Rule != "F401" {
		t.Errorf("expected Rule 'F401' extracted from rule_id, got %q", finding.Rule)
	}
	if finding.Message != "module 'os' imported but unused" {
		t.Errorf("expected Message extracted from description, got %q", finding.Message)
	}
	if finding.File != "internal/api/handler.py" {
		t.Errorf("expected File extracted from path, got %q", finding.File)
	}
	if finding.Line != 15 {
		t.Errorf("expected Line 15 extracted from start.line, got %d", finding.Line)
	}

	// Verify classification works with the extracted findings
	classifiedComments, classErr := toolclassifier.ClassifyToolResult(ctx, db, orgID, license.PlanFree, "ruff", rawList, nil)
	if classErr != nil {
		t.Fatalf("ClassifyToolResult failed: %v", classErr)
	}
	if len(classifiedComments) == 0 {
		t.Fatalf("expected at least 1 classified comment for ruff rule F401")
	}

	c := classifiedComments[0]
	if c.FilePath != "internal/api/handler.py" {
		t.Errorf("expected comment FilePath 'internal/api/handler.py', got %q", c.FilePath)
	}
	if c.Line != 15 {
		t.Errorf("expected comment Line 15, got %d", c.Line)
	}

	// Verify appending tool comments to review metadata in database
	toolComments := []map[string]interface{}{
		{
			"file_path":   c.FilePath,
			"line":        c.Line,
			"content":     c.Content,
			"severity":    string(c.Severity),
			"category":    c.Category,
			"subcategory": c.Subcategory,
			"confidence":  c.Confidence,
			"type":        c.Type,
			"suggestions": c.Suggestions,
			"source":      "tool",
			"tool_name":   "ruff",
		},
	}
	commentsBytes, err := json.Marshal(toolComments)
	if err != nil {
		t.Fatalf("marshal tool comments: %v", err)
	}

	appendQuery := `
		UPDATE public.reviews
		SET metadata = jsonb_set(
			COALESCE(metadata, '{}'::jsonb),
			'{review_result}',
			COALESCE(metadata->'review_result', '{}'::jsonb) || jsonb_build_object(
				'comments',
				COALESCE(metadata->'review_result'->'comments', '[]'::jsonb) || $1::jsonb
			)
		)
		WHERE id = $2
	`
	if _, execErr := db.ExecContext(ctx, appendQuery, commentsBytes, reviewID); execErr != nil {
		t.Fatalf("failed to append tool comments to review metadata: %v", execErr)
	}

	// Query metadata back and verify comments array
	var storedCommentsCount int
	err = db.QueryRowContext(ctx, `
		SELECT jsonb_array_length(metadata->'review_result'->'comments')
		FROM public.reviews WHERE id = $1
	`, reviewID).Scan(&storedCommentsCount)
	if err != nil {
		t.Fatalf("failed to query metadata comments count: %v", err)
	}
	if storedCommentsCount != 1 {
		t.Errorf("expected 1 comment stored in metadata->review_result->comments, got %d", storedCommentsCount)
	}
}

// TestToolReviewWorker_W3_AlternateFindings_CheckIDAndExtraMessage verifies Lambda result
// parsing handles check_id and extra.message alternate structures and verifies precedence.
func TestToolReviewWorker_W3_AlternateFindings_CheckIDAndExtraMessage(t *testing.T) {
	testToolReviewWorker_W3_AlternateFindings_CheckIDAndExtraMessage(t)
}

func testToolReviewWorker_W3_AlternateFindings_CheckIDAndExtraMessage(t *testing.T) {
	// 1. Alternate structure with check_id and extra.message
	lambdaOutput1 := []byte(`{
		"exit_code": 1,
		"findings": [
			{
				"check_id": "CKV_AWS_21",
				"extra": {
					"message": "Ensure all S3 buckets have versioning enabled"
				},
				"file": "terraform/storage.tf",
				"line": 42
			}
		]
	}`)

	rawList1, err := parseLambdaFindingsTest(lambdaOutput1)
	if err != nil {
		t.Fatalf("failed to parse lambda findings: %v", err)
	}
	if len(rawList1) != 1 {
		t.Fatalf("expected 1 raw finding, got %d", len(rawList1))
	}
	if rawList1[0].Rule != "CKV_AWS_21" {
		t.Errorf("expected Rule 'CKV_AWS_21' from check_id, got %q", rawList1[0].Rule)
	}
	if rawList1[0].Message != "Ensure all S3 buckets have versioning enabled" {
		t.Errorf("expected Message from extra.message, got %q", rawList1[0].Message)
	}
	if rawList1[0].File != "terraform/storage.tf" {
		t.Errorf("expected File 'terraform/storage.tf', got %q", rawList1[0].File)
	}
	if rawList1[0].Line != 42 {
		t.Errorf("expected Line 42, got %d", rawList1[0].Line)
	}

	// 2. Precedence test: primary 'rule' takes precedence over 'rule_id' and 'check_id',
	// and 'message' takes precedence over 'description' and 'extra.message'.
	lambdaOutput2 := []byte(`{
		"findings": [
			{
				"rule": "PRIMARY_RULE",
				"rule_id": "SECONDARY_RULE_ID",
				"check_id": "TERTIARY_CHECK_ID",
				"message": "PRIMARY_MSG",
				"description": "SECONDARY_DESC",
				"extra": { "message": "TERTIARY_EXTRA_MSG" },
				"file": "primary.go",
				"path": "secondary.go",
				"line": 100,
				"start": { "line": 200 }
			}
		]
	}`)

	rawList2, err := parseLambdaFindingsTest(lambdaOutput2)
	if err != nil {
		t.Fatalf("failed to parse precedence test output: %v", err)
	}
	if len(rawList2) != 1 {
		t.Fatalf("expected 1 raw finding, got %d", len(rawList2))
	}
	f2 := rawList2[0]
	if f2.Rule != "PRIMARY_RULE" {
		t.Errorf("expected primary rule to win, got %q", f2.Rule)
	}
	if f2.Message != "PRIMARY_MSG" {
		t.Errorf("expected primary message to win, got %q", f2.Message)
	}
	if f2.File != "primary.go" {
		t.Errorf("expected primary file to win, got %q", f2.File)
	}
	if f2.Line != 100 {
		t.Errorf("expected primary line to win, got %d", f2.Line)
	}
}


type workerSettingsMockDriver struct {
	mu   sync.Mutex
	rows [][]driver.Value
}

func (d *workerSettingsMockDriver) Open(name string) (driver.Conn, error) {
	return &workerSettingsMockConn{driver: d}, nil
}

type workerSettingsMockConn struct{ driver *workerSettingsMockDriver }

func (c *workerSettingsMockConn) Prepare(query string) (driver.Stmt, error) {
	return &workerSettingsMockStmt{conn: c}, nil
}
func (c *workerSettingsMockConn) Close() error              { return nil }
func (c *workerSettingsMockConn) Begin() (driver.Tx, error) { return nil, nil }
func (c *workerSettingsMockConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.driver.mu.Lock()
	defer c.driver.mu.Unlock()
	copied := make([][]driver.Value, len(c.driver.rows))
	copy(copied, c.driver.rows)
	return &workerSettingsMockRows{cols: []string{"name", "data"}, rows: copied}, nil
}

type workerSettingsMockStmt struct{ conn *workerSettingsMockConn }

func (s *workerSettingsMockStmt) Close() error                                    { return nil }
func (s *workerSettingsMockStmt) NumInput() int                                   { return 0 }
func (s *workerSettingsMockStmt) Exec(args []driver.Value) (driver.Result, error) { return nil, nil }
func (s *workerSettingsMockStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.conn.QueryContext(context.Background(), "", nil)
}

type workerSettingsMockRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *workerSettingsMockRows) Columns() []string { return r.cols }
func (r *workerSettingsMockRows) Close() error      { return nil }
func (r *workerSettingsMockRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

var (
	workerSettingsDriverOnce sync.Once
	workerSettingsDriver     workerSettingsMockDriver
	workerSettingsMockDB     *sql.DB
)

func getWorkerSettingsMockDB(rows [][]driver.Value) *sql.DB {
	workerSettingsDriverOnce.Do(func() {
		sql.Register("tool-worker-settings-mock", &workerSettingsDriver)
		db, err := sql.Open("tool-worker-settings-mock", "")
		if err != nil {
			panic(err)
		}
		workerSettingsMockDB = db
	})
	workerSettingsDriver.mu.Lock()
	workerSettingsDriver.rows = rows
	workerSettingsDriver.mu.Unlock()
	return workerSettingsMockDB
}

func TestLoadAWSLambdaConfig_StrictlyDBNoEnvOrHardcodedFallback(t *testing.T) {
	// Even when AWS env vars are populated, loader must ignore them completely.
	t.Setenv("AWS_ACCESS_KEY_ID", "env-key-should-be-ignored")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "env-secret-should-be-ignored")
	t.Setenv("AWS_REGION", "eu-west-99")
	t.Setenv("AWS_ACCOUNT_ID", "999999999999")

	// 1. Nil DB / empty settings must NOT fall back to env vars or hardcoded us-east-1
	nilCfg, nilRegion, nilAccount := loadAWSLambdaConfig(nil)
	if nilRegion != "" {
		t.Fatalf("expected empty region with nil DB, got %q", nilRegion)
	}
	if nilAccount != "" {
		t.Fatalf("expected empty accountID with nil DB, got %q", nilAccount)
	}
	if nilCfg.Region != "" {
		t.Fatalf("expected empty awsCfg.Region with nil DB, got %q", nilCfg.Region)
	}
	if nilCfg.Credentials != nil {
		t.Fatalf("expected nil awsCfg.Credentials with nil DB (must not load env creds)")
	}
	if _, err := networktools.InvokeTool(context.Background(), nilCfg, "ruff-python-linter", []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("expected DB configuration error from InvokeTool when unconfigured, got %v", err)
	}

	// 2. Empty DB rows must leave settings empty (no env fallback)
	emptyDB := getWorkerSettingsMockDB(nil)
	emptyCfg, emptyRegion, emptyAccount := loadAWSLambdaConfig(emptyDB)
	if emptyRegion != "" || emptyAccount != "" || emptyCfg.Credentials != nil {
		t.Fatalf("expected empty settings on empty DB, got region=%q accountID=%q creds=%v", emptyRegion, emptyAccount, emptyCfg.Credentials)
	}

	// 3. DB rows split across aws_lambda and aws_credentials merge cleanly and override env
	splitDB := getWorkerSettingsMockDB([][]driver.Value{
		{"aws_lambda", []byte(`{"region":"ap-south-1","account_id":"111122223333"}`)},
		{"aws_credentials", []byte(`{"access_key_id":"db-access-key","secret_access_key":"db-secret-key"}`)},
	})
	dbCfg, dbRegion, dbAccount := loadAWSLambdaConfig(splitDB)
	if dbRegion != "ap-south-1" {
		t.Fatalf("expected region 'ap-south-1' from DB, got %q", dbRegion)
	}
	if dbAccount != "111122223333" {
		t.Fatalf("expected accountID '111122223333' from DB, got %q", dbAccount)
	}
	if dbCfg.Credentials == nil {
		t.Fatalf("expected credentials from DB to be set")
	}
	creds, err := dbCfg.Credentials.Retrieve(context.Background())
	if err != nil {
		t.Fatalf("retrieve credentials: %v", err)
	}
	if creds.AccessKeyID != "db-access-key" || creds.SecretAccessKey != "db-secret-key" {
		t.Fatalf("expected DB credentials, got %+v", creds)
	}
}

func TestSyncToolResultBytesForKeptFindings(t *testing.T) {
	raw := []byte(`{"exit_code":1,"findings":[{"path":"a.go","line":1},{"path":"a.go","line":18}],"lines_of_code":20}`)

	keptOne := syncToolResultBytesForKeptFindings(raw, []int{1}, 2)
	var outOne struct {
		ExitCode int                      `json:"exit_code"`
		Findings []map[string]interface{} `json:"findings"`
	}
	if err := json.Unmarshal(keptOne, &outOne); err != nil {
		t.Fatalf("unmarshal keptOne: %v", err)
	}
	if len(outOne.Findings) != 1 || outOne.ExitCode != 1 {
		t.Fatalf("expected 1 surviving finding and exit_code=1, got findings=%d exit_code=%d", len(outOne.Findings), outOne.ExitCode)
	}

	keptNone := syncToolResultBytesForKeptFindings(raw, nil, 2)
	var outNone struct {
		ExitCode int                      `json:"exit_code"`
		Findings []map[string]interface{} `json:"findings"`
	}
	if err := json.Unmarshal(keptNone, &outNone); err != nil {
		t.Fatalf("unmarshal keptNone: %v", err)
	}
	if len(outNone.Findings) != 0 || outNone.ExitCode != 0 {
		t.Fatalf("expected 0 findings and exit_code=0 when all findings suppressed, got findings=%d exit_code=%d", len(outNone.Findings), outNone.ExitCode)
	}
}
