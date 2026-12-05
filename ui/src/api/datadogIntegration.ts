import apiClient from './apiClient';

// ---- types mirroring internal/api/datadog_config_handler.go ----------------

export type DatadogSite =
  | 'datadoghq.com'
  | 'datadoghq.eu'
  | 'us3.datadoghq.com'
  | 'us5.datadoghq.com'
  | 'ap1.datadoghq.com';

export type DatadogMatchMethod = 'tag_match' | 'deploy_match' | 'manual' | 'fuzzy_match';
export type DatadogCorrelationLevel = 'file' | 'service' | 'dependency';

export interface DatadogServiceLink {
  repository_id: number;
  repository_name?: string;
  repository_full_name?: string;
  service_name: string;
  environment: string;
  match_method: DatadogMatchMethod;
  enabled: boolean;
  backfill_status: 'pending' | 'running' | 'done' | 'error';
  backfill_error?: string;
  backfill_started_at?: string;
  backfill_finished_at?: string;
  /** 0..100 while running; 100 once done. */
  backfill_progress?: number;
  /** Current pull category, e.g. "spans" or "deployments". */
  backfill_stage?: string;
  events_imported: number;
  prs_matched: number;
}

export interface DatadogOrgConfig {
  configured: boolean;
  id?: number;
  site?: DatadogSite;
  enabled?: boolean;
  sync_interval_minutes?: number;
  lookback_days?: number;
  last_synced_at?: string;
  // Live service names for the mapping picker (from change events,
  // monitors and SLOs) - best-effort, omitted when the API call fails.
  datadog_services?: string[];
  service_links?: DatadogServiceLink[];
}

export interface DatadogSignalRow {
  service_name: string;
  signal_type: string;
  file_path?: string;
  function_name?: string;
  peer_service?: string;
  correlation_level: DatadogCorrelationLevel;
  value: number;
  event_count: number;
  detail_url?: string;
  window_end: string;
}

export interface DatadogOutcomeRow {
  review_id: number;
  service_name?: string;
  outcome_type: string;
  reason: string;
  created_at: string;
}

export interface DatadogSignalsPage {
  rows: DatadogSignalRow[];
  outcomes: DatadogOutcomeRow[];
  total: number;
  page: number;
  per_page: number;
}

export interface DatadogSignalsReportData {
  outcomes: { date: string; count: number }[];
  model_events: { date: string; training_samples: number; holdout_auc: number; update_kind: string }[];
}

// ---- org-level Datadog connection config ------------------------------------

export const getDatadogConfig = (orgId: number): Promise<DatadogOrgConfig> =>
  apiClient.get(`/orgs/${orgId}/datadog-config`);

export const putDatadogConfig = (
  orgId: number,
  body: { api_key: string; app_key: string; site: DatadogSite; lookback_days?: number },
): Promise<DatadogOrgConfig> => apiClient.put(`/orgs/${orgId}/datadog-config`, body);

export const testDatadogConfig = (
  orgId: number,
  body: { api_key?: string; app_key?: string; site?: DatadogSite },
): Promise<{ success: boolean; message?: string }> =>
  apiClient.post(`/orgs/${orgId}/datadog-config/test`, body);

export const deleteDatadogConfig = (orgId: number, purge: boolean): Promise<{ status: string }> =>
  apiClient.delete(`/orgs/${orgId}/datadog-config${purge ? '?purge=true' : ''}`);

export const syncDatadogNow = (orgId: number): Promise<DatadogOrgConfig & {
  sync_result: { services_synced: number; events_imported: number; prs_matched: number; errors?: string[] };
}> => apiClient.post(`/orgs/${orgId}/datadog-config/sync`, {});

// ---- per-repository service mapping / backfill ----

export const listAllDatadogServiceLinks = (orgId: number): Promise<{ service_links: DatadogServiceLink[] }> =>
  apiClient.get(`/orgs/${orgId}/datadog-config/service-links`);

export const listDatadogServiceLinks = (
  orgId: number,
  repositoryId: number,
): Promise<{ service_links: DatadogServiceLink[] }> =>
  apiClient.get(`/orgs/${orgId}/datadog-config/service-links/${repositoryId}`);

export const putDatadogServiceLink = (
  orgId: number,
  repositoryId: number,
  body: { service_name: string; environment?: string; enabled?: boolean; match_method?: DatadogMatchMethod },
): Promise<DatadogServiceLink> =>
  apiClient.put(`/orgs/${orgId}/datadog-config/service-links/${repositoryId}`, body);

export const deleteDatadogServiceLink = (
  orgId: number,
  repositoryId: number,
  serviceName: string,
  environment: string,
): Promise<{ status: string }> =>
  apiClient.delete(
    `/orgs/${orgId}/datadog-config/service-links/${repositoryId}/${encodeURIComponent(serviceName)}/${encodeURIComponent(environment)}`,
  );

export const triggerDatadogBackfill = (
  orgId: number,
  repositoryId: number,
  serviceName: string,
  environment: string,
): Promise<{ status: string }> =>
  apiClient.post(
    `/orgs/${orgId}/datadog-config/service-links/${repositoryId}/${encodeURIComponent(serviceName)}/${encodeURIComponent(environment)}/backfill`,
    {},
  );

export const getDatadogRepoSignals = (
  orgId: number,
  repositoryId: number,
  page = 1,
  perPage = 20,
): Promise<DatadogSignalsPage> =>
  apiClient.get(`/orgs/${orgId}/datadog-config/service-links/${repositoryId}/signals?page=${page}&per_page=${perPage}`);

// ---- org-level production-signals report ----

export const getDatadogSignalsReport = (orgId: number): Promise<DatadogSignalsReportData> =>
  apiClient.get(`/orgs/${orgId}/datadog-signals/report`);
