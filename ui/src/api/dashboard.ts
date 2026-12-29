// API functions for dashboard data
import { useQuery } from '@tanstack/react-query';
import apiClient from './apiClient';

export interface ActivityItem {
    id: number;
    action: string;
    repository: string;
    timestamp: string;
    time_ago: string;
    type: string;
}

export interface PerformanceMetrics {
    avg_response_time_seconds: number;
    reviews_this_week: number;
    comments_this_week: number;
    success_rate_percentage: number;
}

export interface SystemStatus {
    job_queue_health: string;
    database_health: string;
    api_health: string;
    last_health_check: string;
}

export interface WebhookHealthSummary {
    total_connectors: number;
    total_projects: number;
    connected_projects: number;
    unconnected_projects: number;
    health_percent: number;
    health_status: 'healthy' | 'partial' | 'setup_required';
    setup_required_connectors: number;
    most_recent_connector_needing_setup_id?: number;
    most_recent_connector_needing_setup_name?: string;
}

export interface ConnectorSetupProgress {
    connector_id: number;
    connector_name: string;
    provider: string;
    // Phase: "discovering" (no projects yet), "installing" (projects exist, webhooks in progress), "ready" (all done), "error" (something failed)
    phase: 'discovering' | 'installing' | 'ready' | 'error';
    total_projects: number;
    connected_projects: number;
    message: string;
}

export interface ReviewLayerCategoryCount {
    category: string;
    count: number;
}

export interface ReviewLayer {
    id: string;
    label: string;
    reviews_run: number;
    issues_found: number;
    categories: ReviewLayerCategoryCount[];
}

export interface ReviewLayers {
    day: ReviewLayer[];
    week: ReviewLayer[];
    month: ReviewLayer[];
    all: ReviewLayer[];
}

// Trailing-window count: day=added in the last 1 day, week=last 7, month=last 30, all=ever.
export interface CountsByWindow {
    day: number;
    week: number;
    month: number;
    all: number;
}

// Trailing-window: each period is activity in the last N days (day=1, week=7, month=30, all=unbounded).
export interface RatesByWindow {
    day: number;
    week: number;
    month: number;
    all: number;
}

export interface RepoOverview {
    name: string;
    pr_count: CountsByWindow;
    coverage_pct: RatesByWindow;
}

export interface HostRepoGroup {
    host: string;
    repos: RepoOverview[];
}

export interface ConnectedProvider {
    id: string;
    name: string;
    kind: 'git' | 'ai';
    provider: string;
    last_synced_at: string;
}

export interface SystemOverview {
    git_hosts: CountsByWindow;
    ai_connectors: CountsByWindow;
    total_repos: CountsByWindow;
    total_prs: CountsByWindow;
    coverage_pct: RatesByWindow;
    avg_reviews_per_pr: RatesByWindow;
    avg_reviews_per_commit: RatesByWindow;
    repo_hierarchy: HostRepoGroup[];
    connected_providers: ConnectedProvider[];
}

export interface PeopleContributor {
    email: string;
    name: string;
    reviews_given: number;
    loc_reviewed: number;
}

// Trailing-window, same reasoning as SystemOverview's rate metrics — a "top reviewer" ranking should reflect recent activity.
export interface PeopleContributorsByWindow {
    day: PeopleContributor[];
    week: PeopleContributor[];
    month: PeopleContributor[];
    all: PeopleContributor[];
}

export interface CalendarDay {
    date: string;
    count: number;
}

export interface People {
    contributors: PeopleContributorsByWindow;
    // Not period-scoped — always the full lookback range, same treatment as ConnectedProviders.
    contribution_calendar: CalendarDay[];
}

// Summary of Sentry production-signals activity, read by ProductionSignalsWidget on the
// dashboard. Mirrors the backend plan's "add a SentrySignalsSummary field to DashboardData,
// same batched-query pattern as collectStatistics" - the Go struct itself is the backend
// agent's responsibility; this is just the frontend-side typed shape, matching field names.
export interface SentrySignalsSummary {
    issues_synced: number;
    prs_with_outcome_30d: number;
    category_multiplier: number;
}

export interface SastToolSummaryRow {
    id: number;
    name: string;
    category?: string;
    use_case?: string;
    multiplier: number;
    enabled: boolean;
}

export interface SastToolUsageRow {
    tool: string;
    category?: string;
    runs: number;
    findings: number;
    credits: number;
}

export interface SastToolsPeriodSummary {
    total_runs: number;
    total_findings: number;
    total_credits: number;
    tools: SastToolUsageRow[];
}

export interface SastToolsDashboardData {
    total_tools: number;
    enabled_count: number;
    total_multiplier: number;
    credits_used_month: number;
    credits_limit_month: number;
    tools: SastToolSummaryRow[];
    periods?: Record<'day' | 'week' | 'month' | 'all', SastToolsPeriodSummary>;
}

export interface DashboardData {
    total_reviews: number;
    total_comments: number;
    connected_providers: number;
    active_ai_connectors: number;
    webhook_health?: WebhookHealthSummary;
    connector_setup_progress?: ConnectorSetupProgress[];
    onboarding_api_key?: string;
    api_url: string;
    cli_installed: boolean;
    recent_activity: ActivityItem[];
    performance_metrics: PerformanceMetrics;
    system_status: SystemStatus;
    review_layers?: ReviewLayers;
    system_overview?: SystemOverview;
    people?: People;
    issue_treemap?: IssueTreemapData;
    sentry_signals_summary?: SentrySignalsSummary;
    sast_tools?: SastToolsDashboardData;
    last_updated: string;
}

export interface IssueTreemapChild {
    name: string;
    value: number;
}

export interface IssueTreemapCategory {
    name: string;
    value: number;
    children: IssueTreemapChild[];
}

export interface IssueTreemapData {
    day: { categories: IssueTreemapCategory[] };
    week: { categories: IssueTreemapCategory[] };
    month: { categories: IssueTreemapCategory[] };
    all: { categories: IssueTreemapCategory[] };
}

// Coalesces concurrent callers into a single network request. Dashboard.tsx and each of the
// three widget-layer providers (ReviewLayers/SystemOverview/People) independently call this on
// mount, all within the same render — without this they'd fire as separate simultaneous GETs
// for the exact same response.
let inFlightDashboardDataRequest: Promise<DashboardData> | null = null;

export const getDashboardData = async (): Promise<DashboardData> => {
    if (inFlightDashboardDataRequest) {
        return inFlightDashboardDataRequest;
    }
    inFlightDashboardDataRequest = apiClient.get<DashboardData>('/api/v1/dashboard').finally(() => {
        inFlightDashboardDataRequest = null;
    });
    return inFlightDashboardDataRequest;
};

export interface RefreshDashboardResponse {
    message: string;
    last_updated: string;
    review_layers?: ReviewLayers;
    system_overview?: SystemOverview;
    people?: People;
}

// Force-refresh the dashboard cache on the server so counts update immediately
export const refreshDashboardData = async (): Promise<RefreshDashboardResponse> => {
    return apiClient.post<RefreshDashboardResponse>('/api/v1/dashboard/refresh', {});
};

export const DASHBOARD_QUERY_KEY = ['dashboard'] as const;

// Shared dashboard-data query. Every component that needs dashboard data (Dashboard.tsx, the
// ReviewLayers/SystemOverview/People widget providers, CreateReviewCLI) should use this instead
// of calling getDashboardData() directly, so they share one cached in-flight request/result
// rather than each firing an independent round trip - see docs/perf-improvement.md ("Fix 2").
//
// Deliberately just a plain GET, not a refresh+get pair: `dashboard_cache` is already kept
// fresh by a server-side background job that runs every 5 minutes for every org
// (DashboardManager.Start, internal/api/dashboard.go), independent of any frontend request.
// Calling refreshDashboardData() here on every mount/refetch would force an expensive ~25-30
// sequential-query recompute (internal/api/dashboard.go's RefreshOrgDashboard/ReviewLayers/
// SystemOverview/People, several scanning unbounded org history) purely redundant with that
// background job - it was adding 1-2+ seconds to every dashboard load for no freshness benefit.
// refreshDashboardData() is still exported below for an explicit user-triggered "Refresh now"
// action (see DashboardGrid.tsx's RefreshWidgetsButton).
// Wait — `dashboard_cache` is kept fresh by DashboardManager every 2 minutes
// (and updated immediately on manual Refresh or tool setting changes).
export function useDashboardQuery() {
    return useQuery<DashboardData>({
        queryKey: DASHBOARD_QUERY_KEY,
        queryFn: getDashboardData,
        refetchInterval: 2 * 60_000,
        refetchOnWindowFocus: true,
    });
}
