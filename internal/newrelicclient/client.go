// Package newrelicclient is a minimal client for the subset of New
// Relic's NerdGraph API the production-signals integration needs:
// entity search/lookup, NRQL-backed signal pulls across every entity
// type in the taxonomy (APM, Infrastructure, Kubernetes, Browser,
// Mobile, Synthetics, Logs, Distributed Tracing), deployment markers,
// and alert violations. Deliberately dependency-free (net/http +
// encoding/json), one GraphQL endpoint instead of Sentry's several REST
// endpoints -- see docs/newrelic-signals plan.
package newrelicclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Region selects which NerdGraph endpoint a Client talks to. New Relic
// has two real SaaS regions (US/EU) that differ by account, not by
// self-hosting -- there is no on-prem NerdGraph to point at instead.
type Region string

const (
	RegionUS Region = "US"
	RegionEU Region = "EU"
)

func (r Region) endpoint() string {
	if r == RegionEU {
		return "https://api.eu.newrelic.com/graphql"
	}
	return "https://api.newrelic.com/graphql"
}

// Client is a thin, synchronous NerdGraph client scoped to one account.
type Client struct {
	httpClient *http.Client
	endpoint   string
	accountID  string
	apiKey     string
	region     Region
}

// NewClient returns a Client authenticated with a New Relic User API Key
// (NRAK-...), scoped to accountID and region.
func NewClient(accountID, apiKey string, region Region) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		endpoint:   region.endpoint(),
		accountID:  accountID,
		apiKey:     apiKey,
		region:     region,
	}
}

// EntityURL returns New Relic's generic entity deep link, which resolves
// to the right page for any entity type (APM overview, Browser summary,
// Infra host, ...) without this client needing to know which. Confirmed
// live against a real account via browser-control: /redirect/entity/<guid>
// 302s to the entity's actual nr1-core page. one.eu.newrelic.com is EU's
// matching UI host (api.eu.newrelic.com is the GraphQL counterpart).
func (c *Client) EntityURL(entityGUID string) string {
	host := "one.newrelic.com"
	if c.region == RegionEU {
		host = "one.eu.newrelic.com"
	}
	return fmt.Sprintf("https://%s/redirect/entity/%s", host, entityGUID)
}

// Entity is a New Relic entity (APM service, Browser app, Mobile app,
// Infra host, Kubernetes workload, Synthetic monitor), as returned by
// entitySearch.
type Entity struct {
	GUID string            `json:"guid"`
	Name string            `json:"name"`
	Type string            `json:"type"`
	Tags map[string]string `json:"-"` // flattened from entitySearch's tags{key,values} shape by ListEntities
}

// Signal is one generic signal row pulled for an entity -- the client's
// return shape mirrors newrelic_signals' columns directly so callers can
// upsert with minimal translation.
type Signal struct {
	SignalType   string
	FilePath     string // "" for entity-scoped signal types, by design
	FunctionName string
	Value        float64
	EventCount   int
	DetailURL    string
}

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type gqlError struct {
	Message string `json:"message"`
}

type gqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []gqlError      `json:"errors"`
}

// do issues an authenticated POST of a GraphQL query/mutation and decodes
// the "data" field into out.
func (c *Client) do(ctx context.Context, query string, variables map[string]any, out interface{}) error {
	body, err := json.Marshal(gqlRequest{Query: query, Variables: variables})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("API-Key", c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("newrelic request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return fmt.Errorf("failed to read newrelic response: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("newrelic API returned %d: %s", resp.StatusCode, string(respBody))
	}

	var gr gqlResponse
	if err := json.Unmarshal(respBody, &gr); err != nil {
		return fmt.Errorf("failed to decode newrelic response: %w", err)
	}
	if len(gr.Errors) > 0 {
		msgs := make([]string, len(gr.Errors))
		for i, e := range gr.Errors {
			msgs[i] = e.Message
		}
		return fmt.Errorf("newrelic GraphQL error: %s", strings.Join(msgs, "; "))
	}
	if out != nil && len(gr.Data) > 0 {
		if err := json.Unmarshal(gr.Data, out); err != nil {
			return fmt.Errorf("failed to decode newrelic data: %w", err)
		}
	}
	return nil
}

// nrql runs one NRQL query against c's account and decodes each result
// row into T. Used by every signal puller below -- NerdGraph wraps NRQL
// as a sub-query rather than exposing separate REST endpoints the way
// Sentry does.
func nrqlQuery[T any](ctx context.Context, c *Client, query string) ([]T, error) {
	var resp struct {
		Actor struct {
			Account struct {
				NRQL struct {
					Results []T `json:"results"`
				} `json:"nrql"`
			} `json:"account"`
		} `json:"actor"`
	}
	gql := fmt.Sprintf(
		`query($q: Nrql!) { actor { account(id: %s) { nrql(query: $q) { results } } } }`,
		c.accountID,
	)
	if err := c.do(ctx, gql, map[string]any{"q": query}, &resp); err != nil {
		return nil, err
	}
	return resp.Actor.Account.NRQL.Results, nil
}

// TestConnection verifies the API key is valid.
func (c *Client) TestConnection(ctx context.Context) error {
	var resp struct {
		Actor struct {
			User struct {
				Email string `json:"email"`
			} `json:"user"`
		} `json:"actor"`
	}
	return c.do(ctx, `{ actor { user { email } } }`, nil, &resp)
}

// ListEntities lists every entity of entityType (APM/BROWSER/MOBILE/
// INFRA_HOST/KUBERNETES/SYNTHETIC) in c's account, for the "add entity"
// picker and the tag-match discovery sweep (mapping tier 1).
func (c *Client) ListEntities(ctx context.Context, entityType string) ([]Entity, error) {
	domainType := entityDomainType(entityType)
	var resp struct {
		Actor struct {
			EntitySearch struct {
				Results struct {
					Entities []struct {
						GUID string `json:"guid"`
						Name string `json:"name"`
						Type string `json:"type"`
						Tags []struct {
							Key    string   `json:"key"`
							Values []string `json:"values"`
						} `json:"tags"`
					} `json:"entities"`
				} `json:"results"`
			} `json:"entitySearch"`
		} `json:"actor"`
	}
	gql := fmt.Sprintf(
		`{ actor { entitySearch(query: "accountId = '%s' AND %s") { results { entities { guid name type tags { key values } } } } } }`,
		c.accountID, domainType,
	)
	if err := c.do(ctx, gql, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Entity, 0, len(resp.Actor.EntitySearch.Results.Entities))
	for _, e := range resp.Actor.EntitySearch.Results.Entities {
		tags := map[string]string{}
		for _, t := range e.Tags {
			if len(t.Values) > 0 {
				tags[t.Key] = t.Values[0]
			}
		}
		out = append(out, Entity{GUID: e.GUID, Name: e.Name, Type: entityType, Tags: tags})
	}
	return out, nil
}

// entityDomainType maps this integration's entity_type values onto
// NerdGraph's domain/type filter clause.
func entityDomainType(entityType string) string {
	switch entityType {
	case "APM":
		return "domain = 'APM' AND type = 'APPLICATION'"
	case "BROWSER":
		return "domain = 'BROWSER' AND type = 'APPLICATION'"
	case "MOBILE":
		return "domain = 'MOBILE' AND type = 'APPLICATION'"
	case "INFRA_HOST":
		return "domain = 'INFRA' AND type = 'HOST'"
	case "KUBERNETES":
		return "domain = 'INFRA' AND type = 'K8S_WORKLOAD'"
	case "SYNTHETIC":
		return "domain = 'SYNTH' AND type = 'MONITOR'"
	default:
		return "domain = 'APM'"
	}
}

// --- Error-type signals (file/symbol attributable via stack trace) ---

// NerdGraph only echoes a facet dimension back as its own named key
// (e.g. "transactionUiName") when FACET has exactly one dimension -
// confirmed directly against a live account. With four, as here, it comes
// back solely as a "facet" array in FACET-clause order, so Facet (not the
// named fields) is what actually carries the data; the named fields are
// kept only as a documented fallback in case a future single-dimension
// caller reuses this struct.
type errorGroupRow struct {
	Facet             []string `json:"facet"`
	TransactionUIName string   `json:"transactionUiName"`
	Service           string   `json:"service"`
	File              string   `json:"file"`
	ErrorClass        string   `json:"error.class"`
	Count             float64  `json:"count"`
}

func (r errorGroupRow) transactionUIName() string {
	if len(r.Facet) > 0 {
		return r.Facet[0]
	}
	return r.TransactionUIName
}

func (r errorGroupRow) file() string {
	if len(r.Facet) > 2 {
		return r.Facet[2]
	}
	return r.File
}

// ListErrorGroups pulls error counts for entityGUID since `since`, one
// row per (transaction, error class) -- the raw-NRQL fallback this
// integration uses as its primary error source (Errors Inbox's own
// `errorGroups` GraphQL field has an unconfirmed schema as of this
// writing; this TransactionError-based query was verified end to end
// against a real account in ProdWatch's Phase 0 pipeline). entityType
// selects which event type carries errors for that kind of entity.
func (c *Client) ListErrorGroups(ctx context.Context, entityGUID, entityType string, since time.Time) ([]Signal, error) {
	eventType := errorEventType(entityType)
	if eventType == "" {
		return nil, nil
	}
	// NRQL requires SELECT to carry only aggregates once FACET is used - the facet
	// dimensions (transactionUiName, service, file, error.class) come back as their
	// own keys in each result row regardless, so they must NOT also be listed in
	// SELECT (that previously produced "Value must be constant in its context").
	q := fmt.Sprintf(
		"SELECT count(*) FROM %s "+
			"WHERE entityGuid = '%s' SINCE %d FACET transactionUiName, service, file, error.class LIMIT 200",
		eventType, entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[errorGroupRow](ctx, c, q)
	if err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(rows))
	for _, r := range rows {
		file := r.file()
		_, function := SplitTransactionName(r.transactionUIName())
		out = append(out, Signal{
			SignalType:   "error_group_count",
			FilePath:     nonEmpty(file),
			FunctionName: function,
			Value:        r.Count,
			EventCount:   int(r.Count),
			DetailURL:    c.EntityURL(entityGUID),
		})
	}
	return out, nil
}

func errorEventType(entityType string) string {
	switch entityType {
	case "APM":
		return "TransactionError"
	case "BROWSER":
		return "JavaScriptError"
	case "MOBILE":
		return "MobileHandledException"
	default:
		return ""
	}
}

// SplitTransactionName splits New Relic's "<service>.<function>"
// transactionUiName convention (confirmed against a real account) into
// service/function parts -- the New Relic analog of
// sentryclient.CulpritFileFunction. Falls back to ("", name) when the
// transaction wasn't named that way (e.g. a raw HTTP route).
func SplitTransactionName(name string) (service, function string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ""
	}
	if idx := strings.LastIndex(name, "."); idx >= 0 && idx < len(name)-1 {
		return name[:idx], name[idx+1:]
	}
	return "", name
}

func nonEmpty(s string) string {
	if s == "" {
		return ""
	}
	return s
}

func sinceEpochSeconds(t time.Time) int64 {
	if t.IsZero() {
		return time.Now().Add(-24 * time.Hour).Unix()
	}
	return t.Unix()
}

// --- APM performance signals (file/symbol attributable via transaction name) ---

// apdex(...) and percentile(...) don't decode as plain numbers - NRQL returns both as nested
// objects ({"score":1.0,"count":...,...} and {"95": <value>} respectively, keyed by the requested
// percentile) - confirmed directly against a live account. A plain float64 field silently never
// matched any row as long as this query's FACET clause (formerly "transactionUiName", an attribute
// this account's events don't carry at all) returned zero rows; faceting by the attribute that
// actually exists ("name") surfaces real rows, so the nested shapes have to be modeled correctly
// or every real decode attempt fails and the whole APM pull errors out.
type apdexRow struct {
	Name  string `json:"name"`
	Apdex struct {
		Score float64 `json:"score"`
	} `json:"apdex"`
	P95    map[string]float64 `json:"p95"`
	DBTime float64            `json:"dbTime"`
}

// GetApdexAndLatency pulls per-transaction Apdex/p95-latency/db-time for
// an APM entity, faceted by transaction name (the same `name` carrying
// the handler function this integration's symbol-search parses).
func (c *Client) GetApdexAndLatency(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT apdex(duration) as apdex, percentile(duration, 95) as p95, average(databaseDuration) as dbTime "+
			"FROM Transaction WHERE entityGuid = '%s' SINCE %d FACET name LIMIT 100",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[apdexRow](ctx, c, q)
	if err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(rows)*2)
	detailURL := c.EntityURL(entityGUID)
	for _, r := range rows {
		_, function := SplitTransactionName(r.Name)
		p95 := r.P95["95"]
		out = append(out,
			Signal{SignalType: "apdex_deficit", FunctionName: function, Value: clamp01(1 - r.Apdex.Score), DetailURL: detailURL},
			Signal{SignalType: "p95_latency_ms", FunctionName: function, Value: p95 * 1000, DetailURL: detailURL},
		)
		if r.DBTime > 0 {
			out = append(out, Signal{SignalType: "db_query_time_ms", FunctionName: function, Value: r.DBTime * 1000, DetailURL: detailURL})
		}
	}
	return out, nil
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// --- Distributed tracing (file/symbol attributable via span name) ---

type spanErrorRow struct {
	Name  string  `json:"name"`
	Count float64 `json:"count"`
}

// GetSpanErrors pulls error-span counts faceted by operation name, for
// any entity that participates in distributed tracing.
func (c *Client) GetSpanErrors(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	// Same NRQL rule as ListErrorGroups above: SELECT must be aggregates-only
	// alongside FACET - "name" comes back as its own key via the facet, not SELECT.
	q := fmt.Sprintf(
		"SELECT count(*) as count FROM Span WHERE entityGuid = '%s' AND error IS true SINCE %d FACET name LIMIT 100",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[spanErrorRow](ctx, c, q)
	if err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(rows))
	detailURL := c.EntityURL(entityGUID)
	for _, r := range rows {
		_, function := SplitTransactionName(r.Name)
		out = append(out, Signal{SignalType: "span_error_rate", FunctionName: function, Value: r.Count, EventCount: int(r.Count), DetailURL: detailURL})
	}
	return out, nil
}

// --- Entity-scoped signals (no file/symbol attribution, by design) ---

type infraRow struct {
	CPUPercent float64 `json:"cpuPercent"`
	MemPercent float64 `json:"memPercent"`
}

// GetInfraSaturation pulls host CPU/memory saturation for an INFRA_HOST
// entity.
func (c *Client) GetInfraSaturation(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT average(cpuPercent) as cpuPercent, average(memoryUsedPercent) as memPercent "+
			"FROM SystemSample WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[infraRow](ctx, c, q)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	detailURL := c.EntityURL(entityGUID)
	return []Signal{
		{SignalType: "host_cpu_saturation", Value: r.CPUPercent, DetailURL: detailURL},
		{SignalType: "host_memory_saturation", Value: r.MemPercent, DetailURL: detailURL},
	}, nil
}

type k8sRow struct {
	Restarts  float64 `json:"restarts"`
	OOMKilled float64 `json:"oomKilled"`
}

// GetKubernetesHealth pulls pod restart/OOMKilled counts for a
// KUBERNETES entity.
func (c *Client) GetKubernetesHealth(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT sum(restartCount) as restarts FROM K8sPodSample WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[k8sRow](ctx, c, q)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	oomQ := fmt.Sprintf(
		"SELECT count(*) as oomKilled FROM K8sContainerSample WHERE entityGuid = '%s' AND reason = 'OOMKilled' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	oomRows, _ := nrqlQuery[k8sRow](ctx, c, oomQ)
	oom := 0.0
	if len(oomRows) > 0 {
		oom = oomRows[0].OOMKilled
	}
	detailURL := c.EntityURL(entityGUID)
	return []Signal{
		{SignalType: "pod_restart_count", Value: rows[0].Restarts, EventCount: int(rows[0].Restarts), DetailURL: detailURL},
		{SignalType: "pod_oom_killed_count", Value: oom, EventCount: int(oom), DetailURL: detailURL},
	}, nil
}

type syntheticRow struct {
	FailureRate float64 `json:"failureRate"`
	AvgDuration float64 `json:"avgDuration"`
}

// GetSyntheticResults pulls check failure rate and latency for a
// SYNTHETIC monitor entity.
func (c *Client) GetSyntheticResults(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT filter(count(*), WHERE result = 'FAILED') / count(*) as failureRate, average(duration) as avgDuration "+
			"FROM SyntheticCheck WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[syntheticRow](ctx, c, q)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	detailURL := c.EntityURL(entityGUID)
	return []Signal{
		{SignalType: "synthetic_failure_rate", Value: clamp01(r.FailureRate), DetailURL: detailURL},
		{SignalType: "synthetic_latency_ms", Value: r.AvgDuration * 1000, DetailURL: detailURL},
	}, nil
}

type browserRow struct {
	JSErrorCount float64 `json:"jsErrorCount"`
	WebVital     float64 `json:"webVital"`
}

// GetBrowserSignals pulls JS error rate and a Core Web Vitals proxy
// (largest contentful paint) for a BROWSER entity.
func (c *Client) GetBrowserSignals(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT count(*) as jsErrorCount FROM JavaScriptError WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[browserRow](ctx, c, q)
	if err != nil {
		return nil, err
	}
	vitalsQ := fmt.Sprintf(
		"SELECT percentile(largestContentfulPaint, 75) as webVital FROM PageViewTiming WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	vitalsRows, _ := nrqlQuery[browserRow](ctx, c, vitalsQ)
	detailURL := c.EntityURL(entityGUID)
	out := []Signal{}
	if len(rows) > 0 {
		out = append(out, Signal{SignalType: "browser_js_error_rate", Value: rows[0].JSErrorCount, EventCount: int(rows[0].JSErrorCount), DetailURL: detailURL})
	}
	if len(vitalsRows) > 0 && vitalsRows[0].WebVital > 0 {
		out = append(out, Signal{SignalType: "core_web_vital_regression", Value: vitalsRows[0].WebVital, DetailURL: detailURL})
	}
	return out, nil
}

type mobileRow struct {
	CrashCount    float64 `json:"crashCount"`
	HandledErrors float64 `json:"handledErrors"`
}

// GetMobileSignals pulls crash/handled-exception counts for a MOBILE
// entity.
func (c *Client) GetMobileSignals(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT filter(count(*), WHERE category = 'Crash') as crashCount FROM Mobile WHERE entityGuid = '%s' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[mobileRow](ctx, c, q)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return []Signal{
		{SignalType: "mobile_crash_rate", Value: rows[0].CrashCount, EventCount: int(rows[0].CrashCount), DetailURL: c.EntityURL(entityGUID)},
	}, nil
}

type logRow struct {
	Count float64 `json:"count"`
}

// GetLogErrorCounts pulls error-level log counts for any entity --
// corroborating signal only, file attribution depends entirely on the
// account's own log parsing (not attempted here).
func (c *Client) GetLogErrorCounts(ctx context.Context, entityGUID string, since time.Time) ([]Signal, error) {
	q := fmt.Sprintf(
		"SELECT count(*) as count FROM Log WHERE entityGuid = '%s' AND level = 'ERROR' SINCE %d",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[logRow](ctx, c, q)
	if err != nil || len(rows) == 0 || rows[0].Count == 0 {
		return nil, err
	}
	return []Signal{{SignalType: "log_error_count", Value: rows[0].Count, EventCount: int(rows[0].Count), DetailURL: c.EntityURL(entityGUID)}}, nil
}

// --- Alerts (cross-cutting) ---

type Issue struct {
	IssueID string `json:"issueId"`
	Title   string `json:"title"`
	State   string `json:"state"`
}

// ListAlertViolations returns open/triggered aiIssues for entityGUID.
func (c *Client) ListAlertViolations(ctx context.Context, entityGUID string) ([]Issue, error) {
	var resp struct {
		Actor struct {
			Account struct {
				AIIssues struct {
					Issues struct {
						Issues []Issue `json:"issues"`
					} `json:"issues"`
				} `json:"aiIssues"`
			} `json:"account"`
		} `json:"actor"`
	}
	gql := fmt.Sprintf(
		`{ actor { account(id: %s) { aiIssues { issues(filter: {entityGuids: "%s", states: ACTIVATED}) { issues { issueId title state } } } } } }`,
		c.accountID, entityGUID,
	)
	if err := c.do(ctx, gql, nil, &resp); err != nil {
		// Alerts/AI Issues availability varies by plan; never fail the
		// whole sync over this one best-effort pull.
		return nil, nil
	}
	return resp.Actor.Account.AIIssues.Issues.Issues, nil
}

// --- Deployment markers ---

// Deployment is one New Relic deployment marker.
type Deployment struct {
	Version   string
	Commit    string
	Timestamp time.Time
}

type deploymentRow struct {
	Version   string  `json:"version"`
	Commit    string  `json:"commit"`
	Timestamp float64 `json:"timestamp"`
}

// ListDeployments pulls recent deployment markers for entityGUID via the
// Deployment NRQL event type that changeTrackingCreateDeployment writes
// to (confirmed against a real account in ProdWatch's Phase 0 pipeline).
func (c *Client) ListDeployments(ctx context.Context, entityGUID string, since time.Time) ([]Deployment, error) {
	q := fmt.Sprintf(
		"SELECT version, commit, timestamp FROM Deployment WHERE entityGuid = '%s' SINCE %d LIMIT 50",
		entityGUID, sinceEpochSeconds(since),
	)
	rows, err := nrqlQuery[deploymentRow](ctx, c, q)
	if err != nil {
		return nil, err
	}
	out := make([]Deployment, 0, len(rows))
	for _, r := range rows {
		out = append(out, Deployment{
			Version:   r.Version,
			Commit:    r.Commit,
			Timestamp: time.Unix(int64(r.Timestamp/1000), 0).UTC(),
		})
	}
	return out, nil
}

// CreateDeploymentMarker records a deployment marker for entityGUID via
// the changeTrackingCreateDeployment mutation. New Relic only accepts a
// timestamp within roughly the last 24 hours (unlike a Sentry release,
// which can be backdated freely) -- callers should pass time.Now() or
// close to it.
func (c *Client) CreateDeploymentMarker(ctx context.Context, entityGUID, version, commit string, ts time.Time) error {
	mutation := `
	mutation($guid: EntityGuid!, $version: String!, $commit: String, $ts: EpochMilliseconds!) {
	  changeTrackingCreateDeployment(deployment: {
	    entityGuid: $guid, version: $version, commit: $commit, deploymentType: BASIC, timestamp: $ts
	  }) { deploymentId }
	}`
	vars := map[string]any{
		"guid":    entityGUID,
		"version": version,
		"commit":  commit,
		"ts":      ts.UnixMilli(),
	}
	return c.do(ctx, mutation, vars, nil)
}

// --- Performance Risks (paid "Advanced Compute" add-on; null-safe) ---

// GetPerformanceRiskScore returns New Relic's AI-flagged performance-
// anomaly score for entityGUID, or (0, nil) when the account lacks the
// paid "Advanced Compute" add-on -- confirmed gated on a real account,
// same null-safe posture as Sentry's seerFixabilityScore.
func (c *Client) GetPerformanceRiskScore(ctx context.Context, entityGUID string) (float64, error) {
	var resp struct {
		Actor struct {
			Entity struct {
				PerformanceRiskScore *float64 `json:"performanceRiskScore"`
			} `json:"entity"`
		} `json:"actor"`
	}
	gql := fmt.Sprintf(`{ actor { entity(guid: "%s") { ... on ApmApplicationEntity { performanceRiskScore } } } }`, entityGUID)
	if err := c.do(ctx, gql, nil, &resp); err != nil {
		// Field doesn't resolve without Advanced Compute on most accounts --
		// read as absent, never an error.
		return 0, nil
	}
	if resp.Actor.Entity.PerformanceRiskScore == nil {
		return 0, nil
	}
	return *resp.Actor.Entity.PerformanceRiskScore, nil
}
