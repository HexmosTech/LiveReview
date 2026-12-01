import apiClient from './apiClient';

// ---- types mirroring internal/api/* for the Sentry production-signals integration ---------

export interface SentryProjectLink {
  repository_id: number;
  sentry_project_slug: string | null;
  enabled: boolean;
  backfill_status: 'pending' | 'running' | 'done' | 'error';
  backfill_error?: string;
  backfill_started_at?: string;
  backfill_finished_at?: string;
  events_imported: number;
  prs_matched: number;
}

export interface SentryProject {
  slug: string;
  name: string;
  id?: string;
}

export interface SentryOrgConfig {
  configured: boolean;
  id?: number;
  sentry_org_slug?: string;
  enabled?: boolean;
  sync_interval_minutes?: number;
  lookback_days?: number;
  last_synced_at?: string;
  sentry_project_links?: SentryProjectLink[];
  // Judgment call (see plan's open-questions section / final report): the plan doesn't name an
  // explicit endpoint for the Sentry project list used to populate the repo-mapping Select, so
  // this expects it inline on the GET /sentry-config response, populated once connected. If the
  // real backend instead exposes a separate `/sentry-config/projects` endpoint, swap this field
  // for a dedicated `getSentryProjects()` call below - straightforward, not a redesign.
  sentry_projects?: SentryProject[];
}

export interface SentryFileSignalRow {
  file_path: string;
  function_name?: string;
  error_count: number;
  error_rate: number;
  blast_radius: number;
  seer_fixability?: number;
  seer_priority?: string;
  sentry_issue_url?: string;
  window_end: string;
}

export interface SentryOutcomeRow {
  review_id: number;
  sentry_issue_url?: string;
  outcome_type: string;
  created_at: string;
}

export interface SentrySignalsPage {
  rows: SentryFileSignalRow[];
  outcomes: SentryOutcomeRow[];
  total: number;
  page: number;
  per_page: number;
}

export interface SentrySignalsReportData {
  outcomes: { date: string; count: number }[];
  model_events: { date: string; training_samples: number; holdout_auc: number; update_kind: string }[];
}

// ---- org-level Sentry connection config -------------------------------------------------

export const getSentryConfig = (orgId: number): Promise<SentryOrgConfig> =>
  apiClient.get(`/orgs/${orgId}/sentry-config`);

export const putSentryConfig = (
  orgId: number,
  body: { api_token: string; sentry_org_slug: string },
): Promise<SentryOrgConfig> => apiClient.put(`/orgs/${orgId}/sentry-config`, body);

export const testSentryConfig = (
  orgId: number,
  body: { api_token: string; sentry_org_slug: string },
): Promise<{ success: boolean; message?: string }> =>
  apiClient.post(`/orgs/${orgId}/sentry-config/test`, body);

export const deleteSentryConfig = (orgId: number, purge: boolean): Promise<{ status: string }> =>
  apiClient.delete(`/orgs/${orgId}/sentry-config${purge ? '?purge=true' : ''}`);

// ---- per-repository project mapping / backfill ------------------------------------------

export const putSentryProjectLink = (
  orgId: number,
  repositoryId: number,
  body: { sentry_project_slug: string | null; enabled?: boolean },
): Promise<SentryProjectLink> =>
  apiClient.put(`/orgs/${orgId}/sentry-config/project-links/${repositoryId}`, body);

// sentry_project_slug is NOT NULL on the backend - "Unmapped" means no row at all, so it's a
// delete, not an update with an empty value.
export const deleteSentryProjectLink = (orgId: number, repositoryId: number): Promise<{ status: string }> =>
  apiClient.delete(`/orgs/${orgId}/sentry-config/project-links/${repositoryId}`);

export const triggerSentryBackfill = (orgId: number, repositoryId: number): Promise<{ status: string }> =>
  apiClient.post(`/orgs/${orgId}/sentry-config/project-links/${repositoryId}/backfill`, {});

export const getSentryRepoSignals = (
  orgId: number,
  repositoryId: number,
  page = 1,
  perPage = 20,
): Promise<SentrySignalsPage> =>
  apiClient.get(`/orgs/${orgId}/sentry-config/project-links/${repositoryId}/signals?page=${page}&per_page=${perPage}`);

// ---- org-level production-signals report (Reports -> Sentry Signals) --------------------

export const getSentrySignalsReport = (orgId: number): Promise<SentrySignalsReportData> =>
  apiClient.get(`/orgs/${orgId}/sentry-signals/report`);
