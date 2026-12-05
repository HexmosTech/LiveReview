// Package datadogclient is a minimal client for the subset of Datadog's
// REST API the production-signals integration needs: credential
// validation, Error Tracking issues (the primary Level-1 source of
// file/function attribution), APM span and log analytics (additional
// file-attributed errors and latency), metric queries (service-level
// latency/error/saturation), monitors, SLOs, incidents and change events
// (deployments). Deliberately dependency-free (net/http + encoding/json),
// mirroring internal/newrelicclient's shape.
package datadogclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Site selects which Datadog SaaS site a Client talks to. Datadog is
// multi-site (US1/US3/US5/EU/AP1); the API and app hosts share the site
// suffix.
type Site string

const (
	SiteUS1 Site = "datadoghq.com"
	SiteEU  Site = "datadoghq.eu"
	SiteUS3 Site = "us3.datadoghq.com"
	SiteUS5 Site = "us5.datadoghq.com"
	SiteAP1 Site = "ap1.datadoghq.com"
)

func (s Site) normalized() Site {
	if s == "" {
		return SiteUS1
	}
	return s
}

// apiBase and appBase map a site to a fixed, literal host. Returning the
// literals directly (instead of concatenating a caller-supplied site into a
// URL) keeps an unvalidated site from ever steering a request at an arbitrary
// host - the org-config handler already allowlists sites, and this makes the
// client independently safe even if a future caller forgets to.
func (s Site) apiBase() string {
	switch s {
	case SiteEU:
		return "https://api.datadoghq.eu"
	case SiteUS3:
		return "https://api.us3.datadoghq.com"
	case SiteUS5:
		return "https://api.us5.datadoghq.com"
	case SiteAP1:
		return "https://api.ap1.datadoghq.com"
	default:
		return "https://api.datadoghq.com"
	}
}

func (s Site) appBase() string {
	switch s {
	case SiteEU:
		return "https://app.datadoghq.eu"
	case SiteUS3:
		return "https://app.us3.datadoghq.com"
	case SiteUS5:
		return "https://app.us5.datadoghq.com"
	case SiteAP1:
		return "https://app.ap1.datadoghq.com"
	default:
		return "https://app.datadoghq.com"
	}
}

// Client is a thin, synchronous Datadog REST client scoped to one org's
// credentials.
type Client struct {
	httpClient *http.Client
	apiBase    string
	appBase    string
	apiKey     string
	appKey     string
	site       Site
}

// NewClient returns a Client authenticated with a Datadog API key (the
// intake key) and Application key (the read key).
func NewClient(apiKey, appKey string, site Site) *Client {
	site = site.normalized()
	return &Client{
		httpClient: &http.Client{Timeout: 45 * time.Second},
		apiBase:    site.apiBase(),
		appBase:    site.appBase(),
		apiKey:     apiKey,
		appKey:     appKey,
		site:       site,
	}
}

// Site returns the client's normalized site.
func (c *Client) Site() Site { return c.site }

// do issues an authenticated request and decodes a JSON response into out.
// body may be nil for GETs.
func (c *Client) do(ctx context.Context, method, path string, body, out interface{}) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.apiBase+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("DD-API-KEY", c.apiKey)
	req.Header.Set("DD-APPLICATION-KEY", c.appKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("datadog request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return fmt.Errorf("failed to read datadog response: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("datadog API returned %d: %s", resp.StatusCode, truncate(string(respBody), 500))
	}
	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("failed to decode datadog response: %w", err)
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// WebAppBase returns the Datadog web application base for a site
// ("datadoghq.com" -> "https://app.datadoghq.com"). An empty or unknown
// site falls back to US1 so a link is always renderable.
func WebAppBase(site string) string { return Site(site).appBase() }

// ServiceWebURL is Datadog's APM service page for one service + environment.
// Used as the stable "where does this service live" link, distinct from the
// per-signal links that narrow further into Error Tracking or the trace
// explorer.
func ServiceWebURL(site, service, env string) string {
	u := fmt.Sprintf("%s/apm/services/%s", WebAppBase(site), url.PathEscape(service))
	if env != "" {
		u += "?env=" + url.QueryEscape(env)
	}
	return u
}

// ErrorTrackingWebURL is an Error Tracking view filtered to a service,
// environment and (when known) the code location Datadog attributed the
// errors to. Error Tracking's query language has no stable cross-SDK
// file/function facet, so the code location is added as a free-text term -
// still far narrower than the whole-service view an unfiltered link gives.
func ErrorTrackingWebURL(site, service, env, filePath, functionName string) string {
	parts := []string{"service:" + service}
	if env != "" {
		parts = append(parts, "env:"+env)
	}
	if term := codeLocationTerm(filePath, functionName); term != "" {
		parts = append(parts, strconv.Quote(term))
	}
	return fmt.Sprintf("%s/error-tracking?query=%s", WebAppBase(site), url.QueryEscape(strings.Join(parts, " ")))
}

// TraceWebURL is the APM trace explorer narrowed to one service and code
// location. This is the honest destination for span-derived latency signals,
// which have a file/function but no Error Tracking issue to point at.
func TraceWebURL(site, service, env, filePath, functionName string) string {
	parts := []string{"service:" + service}
	if env != "" {
		parts = append(parts, "env:"+env)
	}
	if filePath != "" {
		parts = append(parts, "@code.filepath:"+filePath)
	}
	if functionName != "" {
		parts = append(parts, "@code.function:"+functionName)
	}
	return fmt.Sprintf("%s/apm/traces?query=%s", WebAppBase(site), url.QueryEscape(strings.Join(parts, " ")))
}

// codeLocationTerm is the free-text search term that makes an Error Tracking
// link specific to a code location: the function when Datadog reported one,
// otherwise the file's base name (the part error issue titles are grouped by).
func codeLocationTerm(filePath, functionName string) string {
	if functionName != "" {
		return functionName
	}
	if filePath == "" {
		return ""
	}
	return path.Base(filePath)
}

// ServiceURL is Datadog's APM service page, used as the detail link for
// every signal pulled for a service. It resolves for any environment.
func (c *Client) ServiceURL(service, env string) string {
	return ServiceWebURL(string(c.site), service, env)
}

// ErrorTrackingURL is a filtered Error Tracking view for one service.
func (c *Client) ErrorTrackingURL(service string) string {
	return ErrorTrackingWebURL(string(c.site), service, "", "", "")
}

// ErrorTrackingURLFor narrows Error Tracking to a service, environment and
// code location. Sync uses this so the stored detail_url is specific to the
// file/function that produced the signal rather than the whole service.
func (c *Client) ErrorTrackingURLFor(service, env, filePath, functionName string) string {
	return ErrorTrackingWebURL(string(c.site), service, env, filePath, functionName)
}

// TraceURLFor narrows the trace explorer to a service and code location.
func (c *Client) TraceURLFor(service, env, filePath, functionName string) string {
	return TraceWebURL(string(c.site), service, env, filePath, functionName)
}

// TestConnection validates the API key against Datadog's validate
// endpoint.
func (c *Client) TestConnection(ctx context.Context) error {
	var resp struct {
		Valid bool `json:"valid"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/validate", nil, &resp); err != nil {
		return err
	}
	if !resp.Valid {
		return fmt.Errorf("datadog API key is not valid")
	}
	return nil
}

// --- Error Tracking (primary file/function-attributable source) ---

// ErrorIssue is one Datadog Error Tracking issue resolved down to a code
// location.
type ErrorIssue struct {
	ID           string
	Service      string
	FilePath     string
	FunctionName string
	ErrorType    string
	ErrorMessage string
	Version      string
	Count        int
	FirstSeen    time.Time
	LastSeen     time.Time
}

type issueSearchItem struct {
	ID         string `json:"id"`
	Attributes struct {
		Count       int    `json:"count"`
		FirstSeen   int64  `json:"first_seen"`
		LastSeen    int64  `json:"last_seen"`
		Service     string `json:"service"`
		ErrorType   string `json:"error_type"`
		ErrorMsg    string `json:"error_message"`
		FilePath    string `json:"file_path"`
		Function    string `json:"function_name"`
		SeenVersion string `json:"first_seen_version"`
	} `json:"attributes"`
	Relationships struct {
		Issue struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"issue"`
	} `json:"relationships"`
}

type issueDetail struct {
	Data struct {
		ID         string `json:"id"`
		Attributes struct {
			Count        int    `json:"count"`
			FirstSeen    int64  `json:"first_seen"`
			LastSeen     int64  `json:"last_seen"`
			Service      string `json:"service"`
			ErrorType    string `json:"error_type"`
			ErrorMessage string `json:"error_message"`
			FilePath     string `json:"file_path"`
			FunctionName string `json:"function_name"`
			SeenVersion  string `json:"first_seen_version"`
		} `json:"attributes"`
	} `json:"data"`
}

// ListErrorIssues returns Error Tracking issues matching query (usually
// "service:<name>") in [from, to], each resolved via the issue-detail
// endpoint so file_path/function_name are populated. Detail lookups are
// best-effort per issue: a failure leaves the issue service-scoped rather
// than dropping it.
func (c *Client) ListErrorIssues(ctx context.Context, query string, from, to time.Time, limit int) ([]ErrorIssue, error) {
	if limit <= 0 {
		limit = 100
	}
	body := map[string]interface{}{
		"data": map[string]interface{}{
			"type": "search_request",
			"attributes": map[string]interface{}{
				"query":   query,
				"from":    from.Unix(),
				"to":      to.Unix(),
				"track":   "trace",
				"persona": "all",
			},
		},
	}
	var resp struct {
		Data []issueSearchItem `json:"data"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v2/error-tracking/issues/search", body, &resp); err != nil {
		return nil, err
	}

	out := make([]ErrorIssue, 0, len(resp.Data))
	for _, item := range resp.Data {
		if len(out) >= limit {
			break
		}
		id := item.Relationships.Issue.Data.ID
		if id == "" {
			id = item.ID
		}
		if id == "" {
			continue
		}
		issue := ErrorIssue{
			ID:        id,
			Service:   item.Attributes.Service,
			Count:     item.Attributes.Count,
			FirstSeen: unixMillis(item.Attributes.FirstSeen),
			LastSeen:  unixMillis(item.Attributes.LastSeen),
		}
		var detail issueDetail
		if err := c.do(ctx, http.MethodGet, "/api/v2/error-tracking/issues/"+url.PathEscape(id), nil, &detail); err == nil {
			a := detail.Data.Attributes
			issue.FilePath = a.FilePath
			issue.FunctionName = a.FunctionName
			issue.Service = firstNonEmpty(a.Service, issue.Service)
			issue.ErrorType = a.ErrorType
			issue.ErrorMessage = a.ErrorMessage
			issue.Version = a.SeenVersion
			if a.Count > 0 {
				issue.Count = a.Count
			}
			if a.FirstSeen > 0 {
				issue.FirstSeen = unixMillis(a.FirstSeen)
			}
			if a.LastSeen > 0 {
				issue.LastSeen = unixMillis(a.LastSeen)
			}
		}
		if issue.Count <= 0 {
			issue.Count = 1
		}
		out = append(out, issue)
	}
	return out, nil
}

func unixMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// --- APM spans (file/function attributable; dependency evidence) ---

// Bucket is one aggregated group (by code location or peer service).
type Bucket struct {
	FilePath     string
	FunctionName string
	PeerService  string
	Count        int
	P95Ms        float64
}

type spanAggregateResponse struct {
	Data []struct {
		Attributes struct {
			Compute map[string]float64 `json:"compute"`
			By      map[string]string  `json:"by"`
		} `json:"attributes"`
	} `json:"data"`
}

func (c *Client) spanAggregate(ctx context.Context, query string, from, to time.Time, compute []map[string]interface{}, groupBy []map[string]interface{}) ([]Bucket, error) {
	attributes := map[string]interface{}{
		"filter": map[string]interface{}{
			"query": query,
			"from":  from.Format(time.RFC3339),
			"to":    to.Format(time.RFC3339),
		},
		"options": map[string]interface{}{"timezone": "UTC"},
	}
	if len(compute) > 0 {
		attributes["compute"] = compute
	}
	if len(groupBy) > 0 {
		attributes["group_by"] = groupBy
	}
	body := map[string]interface{}{
		"data": map[string]interface{}{
			"type":       "aggregate_request",
			"attributes": attributes,
		},
	}
	var resp spanAggregateResponse
	if err := c.do(ctx, http.MethodPost, "/api/v2/spans/analytics/aggregate", body, &resp); err != nil {
		return nil, err
	}
	out := make([]Bucket, 0, len(resp.Data))
	for _, d := range resp.Data {
		out = append(out, Bucket{
			FilePath:     d.Attributes.By["@code.filepath"],
			FunctionName: d.Attributes.By["@code.function"],
			PeerService:  d.Attributes.By["@peer.service"],
			Count:        int(d.Attributes.Compute["c0"]),
			P95Ms:        d.Attributes.Compute["c0"] / 1e6, // @duration is nanoseconds
		})
	}
	return out, nil
}

// SpanErrorBuckets counts error spans grouped by file/function.
func (c *Client) SpanErrorBuckets(ctx context.Context, service, env string, from, to time.Time) ([]Bucket, error) {
	query := spanServiceQuery(service, env) + " status:error @code.filepath:*"
	return c.spanAggregate(ctx, query, from, to,
		[]map[string]interface{}{{"aggregation": "count", "type": "total"}},
		[]map[string]interface{}{{"facet": "@code.filepath", "limit": 100}, {"facet": "@code.function", "limit": 100}})
}

// SpanLatencyBuckets computes p95 span duration grouped by file/function.
func (c *Client) SpanLatencyBuckets(ctx context.Context, service, env string, from, to time.Time) ([]Bucket, error) {
	query := spanServiceQuery(service, env) + " @code.filepath:*"
	return c.spanAggregate(ctx, query, from, to,
		[]map[string]interface{}{{"aggregation": "p95", "type": "total", "metric": "@duration"}},
		[]map[string]interface{}{{"facet": "@code.filepath", "limit": 100}, {"facet": "@code.function", "limit": 100}})
}

// SpanDependencyErrors counts error spans grouped by downstream peer
// service -- Level-3 (indirect) evidence only.
func (c *Client) SpanDependencyErrors(ctx context.Context, service, env string, from, to time.Time) ([]Bucket, error) {
	query := spanServiceQuery(service, env) + " status:error @peer.service:*"
	return c.spanAggregate(ctx, query, from, to,
		[]map[string]interface{}{{"aggregation": "count", "type": "total"}},
		[]map[string]interface{}{{"facet": "@peer.service", "limit": 50}})
}

func spanServiceQuery(service, env string) string {
	q := "service:" + service
	if env != "" {
		q += " env:" + env
	}
	return q
}

// --- Logs (file/function attributable corroboration) ---

type logAggregateResponse struct {
	Data struct {
		Buckets []struct {
			Computes map[string]float64 `json:"computes"`
			By       map[string]string  `json:"by"`
		} `json:"buckets"`
	} `json:"data"`
}

// LogErrorBuckets counts error logs grouped by file/function.
func (c *Client) LogErrorBuckets(ctx context.Context, service, env, index string, from, to time.Time) ([]Bucket, error) {
	filter := map[string]interface{}{
		"query": spanServiceQuery(service, env) + " status:error @code.filepath:*",
		"from":  from.Format(time.RFC3339),
		"to":    to.Format(time.RFC3339),
	}
	if index != "" {
		filter["indexes"] = []string{index}
	}
	body := map[string]interface{}{
		"filter":   filter,
		"compute":  []map[string]interface{}{{"aggregation": "count", "type": "total"}},
		"group_by": []map[string]interface{}{{"facet": "@code.filepath", "limit": 100}, {"facet": "@code.function", "limit": 100}},
	}
	var resp logAggregateResponse
	if err := c.do(ctx, http.MethodPost, "/api/v2/logs/analytics/aggregate", body, &resp); err != nil {
		return nil, err
	}
	out := make([]Bucket, 0, len(resp.Data.Buckets))
	for _, b := range resp.Data.Buckets {
		out = append(out, Bucket{
			FilePath:     b.By["@code.filepath"],
			FunctionName: b.By["@code.function"],
			Count:        int(b.Computes["c0"]),
		})
	}
	return out, nil
}

// --- Metrics (service-level) ---

// Point is one metric sample. Timestamp is epoch milliseconds, as Datadog
// returns it.
type Point struct {
	Timestamp int64
	Value     float64
}

type metricQueryResponse struct {
	Series []struct {
		PointList [][]json.Number `json:"pointlist"`
	} `json:"series"`
}

// QueryMetric runs one metrics query and returns its points, flattening
// every returned series. Callers apply their own max/sum/average.
func (c *Client) QueryMetric(ctx context.Context, query string, from, to time.Time) ([]Point, error) {
	params := url.Values{}
	params.Set("query", query)
	params.Set("from", strconv.FormatInt(from.Unix(), 10))
	params.Set("to", strconv.FormatInt(to.Unix(), 10))

	var resp metricQueryResponse
	if err := c.do(ctx, http.MethodGet, "/api/v1/query?"+params.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	var out []Point
	for _, s := range resp.Series {
		for _, p := range s.PointList {
			if len(p) < 2 || p[1] == "" {
				continue
			}
			tsFloat, err := p[0].Float64()
			if err != nil {
				continue
			}
			ts := int64(tsFloat)
			val, err := p[1].Float64()
			if err != nil {
				continue
			}
			out = append(out, Point{Timestamp: ts, Value: val})
		}
	}
	return out, nil
}

// --- Monitors ---

// Monitor is one Datadog monitor.
type Monitor struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	OverallState string   `json:"overall_state"`
	Tags         []string `json:"tags"`
	Type         string   `json:"type"`
}

// ListMonitors returns every monitor in the account.
func (c *Client) ListMonitors(ctx context.Context) ([]Monitor, error) {
	var resp []Monitor
	if err := c.do(ctx, http.MethodGet, "/api/v1/monitor", nil, &resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// --- SLOs ---

// SLO is one Datadog service-level objective.
type SLO struct {
	ID              string
	Name            string
	Tags            []string
	TargetThreshold float64
}

type sloListItem struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Tags            []string `json:"tags"`
	TargetThreshold float64  `json:"target_threshold"`
	Thresholds      []struct {
		Timeframe string  `json:"timeframe"`
		Target    float64 `json:"target"`
	} `json:"thresholds"`
}

// ListSLOs returns every SLO in the account.
func (c *Client) ListSLOs(ctx context.Context) ([]SLO, error) {
	var resp struct {
		Data []sloListItem `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/slo", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]SLO, 0, len(resp.Data))
	for _, item := range resp.Data {
		target := item.TargetThreshold
		if target == 0 {
			for _, t := range item.Thresholds {
				if t.Timeframe == "7d" && t.Target > 0 {
					target = t.Target
					break
				}
			}
		}
		if target == 0 {
			target = 99.9
		}
		out = append(out, SLO{ID: item.ID, Name: item.Name, Tags: item.Tags, TargetThreshold: target})
	}
	return out, nil
}

// SLOHistory returns the overall SLI value and state for one SLO over
// [from, to].
func (c *Client) SLOHistory(ctx context.Context, sloID string, from, to time.Time) (float64, string, error) {
	path := fmt.Sprintf("/api/v1/slo/%s/history?from_ts=%d&to_ts=%d", url.PathEscape(sloID), from.Unix(), to.Unix())
	var resp struct {
		Data struct {
			Overall struct {
				SLIValue float64 `json:"sli_value"`
				State    string  `json:"state"`
			} `json:"overall"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return 0, "", err
	}
	return resp.Data.Overall.SLIValue, resp.Data.Overall.State, nil
}

// --- Incidents ---

// Incident is one Datadog incident.
type Incident struct {
	ID       string
	Title    string
	State    string
	Severity string
	Created  time.Time
	Tags     []string
}

type incidentListItem struct {
	ID         string `json:"id"`
	Attributes struct {
		Title    string   `json:"title"`
		State    string   `json:"state"`
		Severity string   `json:"severity"`
		Created  string   `json:"created"`
		Tags     []string `json:"tags"`
		Modified string   `json:"modified"`
		Impacted bool     `json:"customer_impacted"`
	} `json:"attributes"`
}

// ListIncidents returns the account's incidents (up to 100).
func (c *Client) ListIncidents(ctx context.Context) ([]Incident, error) {
	var resp struct {
		Data []incidentListItem `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/incidents?page%5Bsize%5D=100", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Incident, 0, len(resp.Data))
	for _, item := range resp.Data {
		a := item.Attributes
		out = append(out, Incident{
			ID:       item.ID,
			Title:    a.Title,
			State:    a.State,
			Severity: a.Severity,
			Created:  parseRFC3339(a.Created),
			Tags:     a.Tags,
		})
	}
	return out, nil
}

func parseRFC3339(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// --- Change events / deployments ---

// Deployment is one change-tracking deployment parsed out of Datadog's
// event platform.
type Deployment struct {
	Service   string
	Version   string
	Commit    string
	Timestamp time.Time
}

type changeEventItem struct {
	Attributes struct {
		Timestamp  string   `json:"timestamp"`
		Tags       []string `json:"tags"`
		Message    string   `json:"message"`
		Attributes struct {
			DD struct {
				ChangeTracking struct {
					ChangeMetadataStr string `json:"change_metadata_str"`
				} `json:"change-tracking"`
				ChangeMetadataStr string `json:"change_metadata_str"`
			} `json:"_dd"`
		} `json:"attributes"`
	} `json:"attributes"`
}

// ListDeployments returns deployment change events in [from, to]. When
// service is non-empty the query is scoped to that service's tag.
func (c *Client) ListDeployments(ctx context.Context, service string, from, to time.Time) ([]Deployment, error) {
	query := "@change_metadata.version:*"
	if service != "" {
		query = "service:" + service + " " + query
	}
	body := map[string]interface{}{
		"filter": map[string]interface{}{
			"query": query,
			"from":  from.Format(time.RFC3339),
			"to":    to.Format(time.RFC3339),
		},
		"page": map[string]interface{}{"limit": 100},
	}
	var resp struct {
		Data []changeEventItem `json:"data"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v2/events/search", body, &resp); err != nil {
		return nil, err
	}

	out := make([]Deployment, 0, len(resp.Data))
	seen := map[string]bool{}
	for _, item := range resp.Data {
		a := item.Attributes
		svc := tagValue(a.Tags, "service")
		version := tagValue(a.Tags, "version")
		commit := ""

		raw := a.Attributes.DD.ChangeTracking.ChangeMetadataStr
		if raw == "" {
			raw = a.Attributes.DD.ChangeMetadataStr
		}
		if raw != "" {
			var meta struct {
				Commit  string `json:"commit"`
				Version string `json:"version"`
				Service string `json:"service"`
			}
			if err := json.Unmarshal([]byte(raw), &meta); err == nil {
				commit = meta.Commit
				version = firstNonEmpty(meta.Version, version)
				svc = firstNonEmpty(meta.Service, svc)
			}
		}

		key := svc + "|" + version + "|" + commit + "|" + a.Timestamp
		if svc == "" || commit == "" || seen[key] {
			// Without a commit there is nothing to correlate against a
			// review; skip rather than create a deploy_regression signal
			// nobody can attribute.
			continue
		}
		seen[key] = true
		out = append(out, Deployment{
			Service:   svc,
			Version:   version,
			Commit:    commit,
			Timestamp: parseRFC3339(a.Timestamp),
		})
	}
	return out, nil
}

// ListServices returns the distinct service names visible through change
// events, monitors and SLOs -- used by the discovery sweep to offer
// linkable services without needing an APM-specific listing endpoint.
func (c *Client) ListServices(ctx context.Context, from, to time.Time) ([]string, error) {
	set := map[string]bool{}

	if deployments, err := c.ListDeployments(ctx, "", from, to); err == nil {
		for _, d := range deployments {
			if d.Service != "" {
				set[d.Service] = true
			}
		}
	}
	if monitors, err := c.ListMonitors(ctx); err == nil {
		for _, m := range monitors {
			if svc := tagValue(m.Tags, "service"); svc != "" && !strings.Contains(svc, "$") {
				set[svc] = true
			}
		}
	}
	if slos, err := c.ListSLOs(ctx); err == nil {
		for _, s := range slos {
			if svc := tagValue(s.Tags, "service"); svc != "" {
				set[svc] = true
			}
		}
	}

	out := make([]string, 0, len(set))
	for svc := range set {
		out = append(out, svc)
	}
	return out, nil
}

// tagValue finds "key:value" in a Datadog tag list.
func tagValue(tags []string, key string) string {
	prefix := key + ":"
	for _, t := range tags {
		if strings.HasPrefix(t, prefix) {
			return strings.TrimPrefix(t, prefix)
		}
	}
	return ""
}

// SplitServiceName splits a Datadog service name into (prefix, suffix) on
// the last hyphen, a convenience for matching repo names like "ProdWatch"
// against services like "prodwatch-auth". Returns ("", name) when there is
// no separator.
func SplitServiceName(name string) (string, string) {
	name = strings.TrimSpace(name)
	idx := strings.LastIndex(name, "-")
	if idx <= 0 || idx == len(name)-1 {
		return "", name
	}
	return name[:idx], name[idx+1:]
}
