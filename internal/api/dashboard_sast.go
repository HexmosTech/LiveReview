package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/livereview/storage/dashboard"
	storagetools "github.com/livereview/storage/tools"
)

type sastToolSummaryRow struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Category   string  `json:"category,omitempty"`
	UseCase    string  `json:"use_case,omitempty"`
	Multiplier float64 `json:"multiplier"`
	Enabled    bool    `json:"enabled"`
}

type sastToolUsageRow struct {
	Tool     string  `json:"tool"`
	Category string  `json:"category,omitempty"`
	Runs     int     `json:"runs"`
	Findings int     `json:"findings"`
	Credits  float64 `json:"credits"`
}

type sastToolsPeriodSummary struct {
	TotalRuns     int                `json:"total_runs"`
	TotalFindings int                `json:"total_findings"`
	TotalCredits  float64            `json:"total_credits"`
	Tools         []sastToolUsageRow `json:"tools"`
}

type sastToolsSnapshot struct {
	TotalTools        int                               `json:"total_tools"`
	EnabledCount      int                               `json:"enabled_count"`
	TotalMultiplier   float64                           `json:"total_multiplier"`
	CreditsUsedMonth  float64                           `json:"credits_used_month"`
	CreditsLimitMonth float64                           `json:"credits_limit_month"`
	Tools             []sastToolSummaryRow              `json:"tools"`
	Periods           map[string]sastToolsPeriodSummary `json:"periods"`
}

type sastToolDayStats struct {
	Runs     int     `json:"runs,omitempty"`
	Findings int     `json:"findings,omitempty"`
	Credits  float64 `json:"credits,omitempty"`
}

type sastDayAgg map[string]sastToolDayStats

type orgSastStaticState struct {
	TotalTools        int
	EnabledCount      int
	TotalMultiplier   float64
	CreditsUsedMonth  float64
	CreditsLimitMonth float64
	Tools             []sastToolSummaryRow
}

const sastRunsAndCreditsRangeQuery = `
SELECT
  tcl.org_id,
  TO_CHAR((tcl.created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS day_utc,
  LOWER(COALESCE(NULLIF(item->>'tool', ''), '')) AS tool_name,
  COUNT(*) AS runs,
  COALESCE(SUM(COALESCE((item->>'multiplier')::double precision, 0)), 0) AS credits
FROM tool_credit_ledger tcl
CROSS JOIN LATERAL jsonb_array_elements(
  CASE WHEN jsonb_typeof(tcl.breakdown) = 'array' THEN tcl.breakdown ELSE '[]'::jsonb END
) AS item
WHERE tcl.org_id = ANY($1)
  AND tcl.credits_deducted > 0
  AND tcl.created_at >= $2
  AND tcl.created_at <  $3
  AND COALESCE(NULLIF(item->>'tool', ''), '') <> ''
GROUP BY tcl.org_id, day_utc, tool_name
`

const sastFindingsRangeQuery = `
SELECT
  r.org_id,
  TO_CHAR((r.created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS day_utc,
  LOWER(COALESCE(NULLIF(c.comment->>'tool_name',''), NULLIF(c.comment->>'ToolName',''), NULLIF(c.comment->>'toolName',''), '')) AS tool_name,
  COUNT(*) AS findings
FROM reviews r
CROSS JOIN LATERAL jsonb_array_elements(
  CASE
    WHEN jsonb_typeof(r.metadata->'review_result'->'comments') = 'array'  THEN r.metadata->'review_result'->'comments'
    WHEN jsonb_typeof(r.metadata->'review_result'->'comments') = 'object' THEN jsonb_build_array(r.metadata->'review_result'->'comments')
    ELSE '[]'::jsonb
  END
) AS c(comment)
WHERE r.org_id = ANY($1)
  AND r.created_at >= $2
  AND r.created_at <  $3
  AND (
    LOWER(COALESCE(c.comment->>'source', '')) = 'tool'
    OR COALESCE(NULLIF(c.comment->>'tool_name',''), NULLIF(c.comment->>'ToolName',''), NULLIF(c.comment->>'toolName',''), '') <> ''
  )
GROUP BY r.org_id, day_utc, tool_name
`

func (dm *DashboardManager) fetchOrgSastStaticStates(ctx context.Context, orgIDs []int64) (map[int64]orgSastStaticState, map[string]string, error) {
	toolsStore := storagetools.NewToolsStore(dm.db)
	catalog, err := toolsStore.LoadCatalog(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load tools catalog: %w", err)
	}

	categoryByTool := make(map[string]string, len(catalog))
	for _, t := range catalog {
		if t.Category != "" {
			categoryByTool[strings.ToLower(t.Name)] = t.Category
		}
	}

	orgToolConfigs := make(map[int64]map[string]storagetools.OrgToolConfig, len(orgIDs))
	orgRows, err := dm.db.QueryContext(ctx, `SELECT id, COALESCE(settings->'tools', '{}'::jsonb) FROM public.orgs WHERE id = ANY($1)`, pq.Array(orgIDs))
	if err != nil {
		return nil, nil, fmt.Errorf("query org tool configs: %w", err)
	}
	defer orgRows.Close()
	for orgRows.Next() {
		var orgID int64
		var raw []byte
		if scanErr := orgRows.Scan(&orgID, &raw); scanErr != nil {
			return nil, nil, fmt.Errorf("scan org tool config: %w", scanErr)
		}
		orgToolConfigs[orgID] = storagetools.ParseToolConfigJSON(raw)
	}
	if err := orgRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("rows org tool configs: %w", err)
	}

	type creditPair struct{ used, limit float64 }
	creditsByOrg := make(map[int64]creditPair, len(orgIDs))
	creditRows, err := dm.db.QueryContext(ctx, `
		SELECT org_id, COALESCE(tool_credits_used_month, 0)::double precision, COALESCE(tool_credits_limit_month, 0)::double precision
		FROM public.org_billing_state
		WHERE org_id = ANY($1)
	`, pq.Array(orgIDs))
	if err != nil {
		return nil, nil, fmt.Errorf("query org billing tool credits: %w", err)
	}
	defer creditRows.Close()
	for creditRows.Next() {
		var orgID int64
		var cp creditPair
		if scanErr := creditRows.Scan(&orgID, &cp.used, &cp.limit); scanErr != nil {
			return nil, nil, fmt.Errorf("scan org billing tool credits: %w", scanErr)
		}
		creditsByOrg[orgID] = cp
	}
	if err := creditRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("rows org billing tool credits: %w", err)
	}

	states := make(map[int64]orgSastStaticState, len(orgIDs))
	for _, orgID := range orgIDs {
		cfgMap := orgToolConfigs[orgID]
		toolSummaries := make([]sastToolSummaryRow, 0, len(catalog))
		enabledCount := 0
		totalMult := 0.0
		for _, t := range catalog {
			cfg, _ := storagetools.LookupToolConfig(cfgMap, t)
			if cfg.Enabled {
				enabledCount++
				totalMult += t.Multiplier
			}
			toolSummaries = append(toolSummaries, sastToolSummaryRow{
				ID:         t.ID,
				Name:       t.Name,
				Category:   t.Category,
				UseCase:    t.UseCase,
				Multiplier: t.Multiplier,
				Enabled:    cfg.Enabled,
			})
		}
		cp := creditsByOrg[orgID]
		states[orgID] = orgSastStaticState{
			TotalTools:        len(catalog),
			EnabledCount:      enabledCount,
			TotalMultiplier:   totalMult,
			CreditsUsedMonth:  cp.used,
			CreditsLimitMonth: cp.limit,
			Tools:             toolSummaries,
		}
	}
	return states, categoryByTool, nil
}

func (dm *DashboardManager) fetchSastActivityRange(ctx context.Context, orgIDs []int64, sinceUTC, untilUTC string) (map[int64]map[string]sastDayAgg, error) {
	sinceDay, err := time.Parse("2006-01-02", sinceUTC)
	if err != nil {
		return nil, fmt.Errorf("parse since day: %w", err)
	}
	untilDay, err := time.Parse("2006-01-02", untilUTC)
	if err != nil {
		return nil, fmt.Errorf("parse until day: %w", err)
	}
	untilExclusive := untilDay.AddDate(0, 0, 1)

	result := make(map[int64]map[string]sastDayAgg, len(orgIDs))
	ensureEntry := func(orgID int64, day, tool string) sastToolDayStats {
		if result[orgID] == nil {
			result[orgID] = map[string]sastDayAgg{}
		}
		if result[orgID][day] == nil {
			result[orgID][day] = sastDayAgg{}
		}
		return result[orgID][day][tool]
	}

	runRows, err := dm.db.QueryContext(ctx, sastRunsAndCreditsRangeQuery, pq.Array(orgIDs), sinceDay, untilExclusive)
	if err != nil {
		return nil, fmt.Errorf("query sast runs/credits: %w", err)
	}
	defer runRows.Close()
	for runRows.Next() {
		var orgID int64
		var dayUTC, toolName string
		var runs int
		var credits float64
		if scanErr := runRows.Scan(&orgID, &dayUTC, &toolName, &runs, &credits); scanErr != nil {
			return nil, fmt.Errorf("scan sast runs/credits: %w", scanErr)
		}
		cur := ensureEntry(orgID, dayUTC, toolName)
		cur.Runs += runs
		cur.Credits += credits
		result[orgID][dayUTC][toolName] = cur
	}
	if err := runRows.Err(); err != nil {
		return nil, fmt.Errorf("rows sast runs/credits: %w", err)
	}

	findingRows, err := dm.db.QueryContext(ctx, sastFindingsRangeQuery, pq.Array(orgIDs), sinceDay, untilExclusive)
	if err != nil {
		return nil, fmt.Errorf("query sast findings: %w", err)
	}
	defer findingRows.Close()
	for findingRows.Next() {
		var orgID int64
		var dayUTC, toolName string
		var findings int
		if scanErr := findingRows.Scan(&orgID, &dayUTC, &toolName, &findings); scanErr != nil {
			return nil, fmt.Errorf("scan sast findings: %w", scanErr)
		}
		if toolName == "" {
			toolName = "unknown"
		}
		cur := ensureEntry(orgID, dayUTC, toolName)
		cur.Findings += findings
		result[orgID][dayUTC][toolName] = cur
	}
	if err := findingRows.Err(); err != nil {
		return nil, fmt.Errorf("rows sast findings: %w", err)
	}

	return result, nil
}

func extractDaySast(dayEntryRaw json.RawMessage) (sastDayAgg, bool) {
	if len(dayEntryRaw) == 0 {
		return nil, false
	}
	var wrapper struct {
		Sast sastDayAgg `json:"sast_tools"`
	}
	if err := json.Unmarshal(dayEntryRaw, &wrapper); err != nil || wrapper.Sast == nil {
		return nil, false
	}
	return wrapper.Sast, true
}

func hasAnySastHistory(jsonRawMap map[string]json.RawMessage) bool {
	for _, raw := range jsonRawMap {
		if _, ok := extractDaySast(raw); ok {
			return true
		}
	}
	return false
}

func deriveSastToolsPeriods(jsonRawMap map[string]json.RawMessage, todayUTC string, categoryByTool map[string]string) map[string]sastToolsPeriodSummary {
	todayTime, err := time.Parse("2006-01-02", todayUTC)
	if err != nil {
		todayTime = time.Now().UTC()
	}
	weekCutoff := todayTime.AddDate(0, 0, -6).Format("2006-01-02")
	monthCutoff := todayTime.AddDate(0, 0, -29).Format("2006-01-02")

	sumForWindow := func(match func(day string) bool) sastToolsPeriodSummary {
		totals := map[string]sastToolDayStats{}
		totalRuns := 0
		totalFindings := 0
		totalCredits := 0.0
		for day, raw := range jsonRawMap {
			if !match(day) {
				continue
			}
			agg, ok := extractDaySast(raw)
			if !ok {
				continue
			}
			for tool, stats := range agg {
				cur := totals[tool]
				cur.Runs += stats.Runs
				cur.Findings += stats.Findings
				cur.Credits += stats.Credits
				totals[tool] = cur
				totalRuns += stats.Runs
				totalFindings += stats.Findings
				totalCredits += stats.Credits
			}
		}

		tools := make([]sastToolUsageRow, 0, len(totals))
		for tool, stats := range totals {
			tools = append(tools, sastToolUsageRow{
				Tool:     tool,
				Category: categoryByTool[strings.ToLower(tool)],
				Runs:     stats.Runs,
				Findings: stats.Findings,
				Credits:  stats.Credits,
			})
		}
		sort.Slice(tools, func(i, j int) bool {
			if tools[i].Findings != tools[j].Findings {
				return tools[i].Findings > tools[j].Findings
			}
			if tools[i].Runs != tools[j].Runs {
				return tools[i].Runs > tools[j].Runs
			}
			return tools[i].Tool < tools[j].Tool
		})

		return sastToolsPeriodSummary{
			TotalRuns:     totalRuns,
			TotalFindings: totalFindings,
			TotalCredits:  totalCredits,
			Tools:         tools,
		}
	}

	return map[string]sastToolsPeriodSummary{
		"day":   sumForWindow(func(d string) bool { return d == todayUTC }),
		"week":  sumForWindow(func(d string) bool { return d >= weekCutoff && d <= todayUTC }),
		"month": sumForWindow(func(d string) bool { return d >= monthCutoff && d <= todayUTC }),
		"all":   sumForWindow(func(string) bool { return true }),
	}
}

func buildSastToolsCacheRow(
	orgID int64,
	existingRow dashboard.CacheRow,
	dayUpdates map[string]sastDayAgg,
	staticState orgSastStaticState,
	categoryByTool map[string]string,
	todayUTC string,
	now time.Time,
) (dashboard.CacheRow, error) {
	jsonRawMap := map[string]json.RawMessage{}
	if len(existingRow.JSONRaw) > 0 {
		if err := json.Unmarshal(existingRow.JSONRaw, &jsonRawMap); err != nil {
			log.Printf("[dashboard_cache] failed to parse existing json_raw org_id=%d err=%v — starting fresh", orgID, err)
			jsonRawMap = map[string]json.RawMessage{}
		}
	}

	// Always ensure today's entry carries a sast_tools key so subsequent ticks know history is initialized.
	if dayUpdates == nil {
		dayUpdates = map[string]sastDayAgg{}
	}
	if _, ok := dayUpdates[todayUTC]; !ok {
		dayUpdates[todayUTC] = sastDayAgg{}
	}

	for day, agg := range dayUpdates {
		if agg == nil {
			agg = sastDayAgg{}
		}
		dayEntry := map[string]json.RawMessage{}
		if existingDay, ok := jsonRawMap[day]; ok {
			if err := json.Unmarshal(existingDay, &dayEntry); err != nil {
				dayEntry = map[string]json.RawMessage{}
			}
		}
		sastBytes, err := json.Marshal(agg)
		if err != nil {
			return dashboard.CacheRow{}, fmt.Errorf("marshal sast day=%s: %w", day, err)
		}
		dayEntry["sast_tools"] = sastBytes
		dayEntryBytes, err := json.Marshal(dayEntry)
		if err != nil {
			return dashboard.CacheRow{}, fmt.Errorf("marshal day entry=%s: %w", day, err)
		}
		jsonRawMap[day] = dayEntryBytes
	}

	newJSONRaw, err := json.Marshal(jsonRawMap)
	if err != nil {
		return dashboard.CacheRow{}, fmt.Errorf("marshal json_raw: %w", err)
	}

	finalMap := map[string]json.RawMessage{}
	if len(existingRow.FinalJSON) > 0 {
		if err := json.Unmarshal(existingRow.FinalJSON, &finalMap); err != nil {
			log.Printf("[dashboard_cache] failed to parse existing final_json org_id=%d err=%v — starting fresh", orgID, err)
			finalMap = map[string]json.RawMessage{}
		}
	}

	toolsList := staticState.Tools
	if toolsList == nil {
		toolsList = []sastToolSummaryRow{}
	}
	snapshot := sastToolsSnapshot{
		TotalTools:        staticState.TotalTools,
		EnabledCount:      staticState.EnabledCount,
		TotalMultiplier:   staticState.TotalMultiplier,
		CreditsUsedMonth:  staticState.CreditsUsedMonth,
		CreditsLimitMonth: staticState.CreditsLimitMonth,
		Tools:             toolsList,
		Periods:           deriveSastToolsPeriods(jsonRawMap, todayUTC, categoryByTool),
	}
	snapBytes, err := json.Marshal(snapshot)
	if err != nil {
		return dashboard.CacheRow{}, fmt.Errorf("marshal final sast_tools: %w", err)
	}
	finalMap["sast_tools"] = snapBytes

	newFinalJSON, err := json.Marshal(finalMap)
	if err != nil {
		return dashboard.CacheRow{}, fmt.Errorf("marshal final_json: %w", err)
	}

	return dashboard.CacheRow{
		OrgID:     orgID,
		JSONRaw:   newJSONRaw,
		FinalJSON: newFinalJSON,
		UpdatedAt: now,
	}, nil
}

// SetCloudMode sets whether SAST tools dashboard accumulation is active (cloud-only).
func (dm *DashboardManager) SetCloudMode(isCloud bool) {
	dm.isCloud = isCloud
}

func (dm *DashboardManager) refreshSastToolsForOrgs(ctx context.Context, orgIDs []int64) (map[int64]sastToolsSnapshot, error) {
	if !dm.isCloud || dm.cacheStore == nil || len(orgIDs) == 0 {
		return nil, nil
	}

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	monthStart := now.AddDate(0, 0, -29).Format("2006-01-02")

	existing, err := dm.cacheStore.GetBatch(ctx, orgIDs)
	if err != nil {
		return nil, fmt.Errorf("get existing cache batch: %w", err)
	}

	// If any org has never accumulated sast_tools history yet, fetch the trailing 30 days once in batch.
	sinceDay := today
	for _, orgID := range orgIDs {
		rawMap := map[string]json.RawMessage{}
		if len(existing[orgID].JSONRaw) > 0 {
			_ = json.Unmarshal(existing[orgID].JSONRaw, &rawMap)
		}
		if !hasAnySastHistory(rawMap) {
			sinceDay = monthStart
			break
		}
	}

	staticStates, categoryByTool, err := dm.fetchOrgSastStaticStates(ctx, orgIDs)
	if err != nil {
		return nil, err
	}
	activityByOrg, err := dm.fetchSastActivityRange(ctx, orgIDs, sinceDay, today)
	if err != nil {
		return nil, err
	}

	rows := make([]dashboard.CacheRow, 0, len(orgIDs))
	snapshots := make(map[int64]sastToolsSnapshot, len(orgIDs))
	for _, orgID := range orgIDs {
		row, buildErr := buildSastToolsCacheRow(orgID, existing[orgID], activityByOrg[orgID], staticStates[orgID], categoryByTool, today, now)
		if buildErr != nil {
			log.Printf("[dashboard_cache] failed to build sast_tools row org_id=%d err=%v — skipping", orgID, buildErr)
			continue
		}
		rows = append(rows, row)

		var finalWrap struct {
			SastTools sastToolsSnapshot `json:"sast_tools"`
		}
		if err := json.Unmarshal(row.FinalJSON, &finalWrap); err == nil {
			snapshots[orgID] = finalWrap.SastTools
		}
	}

	if err := dm.cacheStore.UpsertBatch(ctx, rows); err != nil {
		return nil, fmt.Errorf("upsert batch: %w", err)
	}

	return snapshots, nil
}

// refreshAllSastTools updates final_json.sast_tools across all orgs in batch during the dashboard tick.
func (dm *DashboardManager) refreshAllSastTools(ctx context.Context, orgIDs []int64) error {
	if !dm.isCloud || len(orgIDs) == 0 {
		return nil
	}
	start := time.Now()
	queryCtx, cancel := context.WithTimeout(ctx, dashboardDBQueryTimeout)
	defer cancel()

	snapshots, err := dm.refreshSastToolsForOrgs(queryCtx, orgIDs)
	if err != nil {
		return err
	}
	log.Printf("[dashboard_cache] refreshed sast_tools for %d/%d orgs duration_ms=%d", len(snapshots), len(orgIDs), time.Since(start).Milliseconds())
	return nil
}

// RefreshOrgSastTools recomputes and stores sast_tools in dashboard_cache for one org on demand.
func (dm *DashboardManager) RefreshOrgSastTools(ctx context.Context, orgID int64) (sastToolsSnapshot, error) {
	if !dm.isCloud || dm.cacheStore == nil {
		return sastToolsSnapshot{}, nil
	}
	start := time.Now()
	queryCtx, cancel := context.WithTimeout(ctx, dashboardDBQueryTimeout)
	defer cancel()

	snapshots, err := dm.refreshSastToolsForOrgs(queryCtx, []int64{orgID})
	if err != nil {
		return sastToolsSnapshot{}, err
	}
	log.Printf("[dashboard_cache] refreshed sast_tools trigger=manual org_id=%d duration_ms=%d", orgID, time.Since(start).Milliseconds())
	return snapshots[orgID], nil
}

// collectSastTools reads precomputed sast_tools from dashboard_cache (populated on the dashboard
// tick, manual refresh, and org tool updates); if absent on first cloud load, seeds it once on demand.
func (dm *DashboardManager) collectSastTools(ctx context.Context, data *DashboardData, orgID int64) error {
	if !dm.isCloud || dm.cacheStore == nil {
		return nil
	}

	queryCtx, cancel := context.WithTimeout(ctx, dashboardDBQueryTimeout)
	defer cancel()

	raw, err := dm.cacheStore.GetFinalJSON(queryCtx, orgID)
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		var wrapper struct {
			SastTools json.RawMessage `json:"sast_tools"`
		}
		if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.SastTools) > 0 && string(wrapper.SastTools) != "null" {
			data.SastTools = wrapper.SastTools
			return nil
		}
	}

	snap, err := dm.RefreshOrgSastTools(queryCtx, orgID)
	if err != nil {
		return err
	}
	snapBytes, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("marshal sast_tools snapshot: %w", err)
	}
	data.SastTools = snapBytes
	return nil
}
