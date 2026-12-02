import apiClient from './apiClient';

// ---- types mirroring internal/api/newrelic_config_handler.go for the New Relic
// production-signals integration ------------------------------------------------

export type NewRelicEntityType = 'APM' | 'BROWSER' | 'MOBILE' | 'INFRA_HOST' | 'KUBERNETES' | 'SYNTHETIC';
export type NewRelicMatchMethod = 'tag_match' | 'deploy_match' | 'manual';

export interface NewRelicEntityLink {
  repository_id: number;
  // Only present on the org-wide listing (listAllNewRelicEntityLinks) - the
  // per-repository listing already has the repo in scope, so it omits these.
  repository_name?: string;
  repository_full_name?: string;
  entity_guid: string;
  entity_name: string;
  entity_type: NewRelicEntityType;
  match_method: NewRelicMatchMethod;
  enabled: boolean;
  backfill_status: 'pending' | 'running' | 'done' | 'error';
  backfill_error?: string;
  backfill_started_at?: string;
  backfill_finished_at?: string;
  events_imported: number;
  prs_matched: number;
}

export interface NewRelicEntity {
  guid: string;
  name: string;
  type: string;
  tags?: Record<string, string>;
}

export interface NewRelicOrgConfig {
  configured: boolean;
  id?: number;
  account_id?: string;
  region?: 'US' | 'EU';
  enabled?: boolean;
  sync_interval_minutes?: number;
  lookback_days?: number;
  last_synced_at?: string;
  newrelic_entities?: NewRelicEntity[];
  // Present on get/put/sync responses alike (see internal/api/newrelic_config_handler.go's
  // buildConfigResponse) - every entity link, so the mapping table never needs a second
  // round-trip after connecting or syncing to show what just happened.
  entity_links?: NewRelicEntityLink[];
}

export interface NewRelicSignalRow {
  entity_guid: string;
  entity_type: string;
  signal_type: string;
  file_path?: string;
  function_name?: string;
  value: number;
  event_count: number;
  detail_url?: string;
  window_end: string;
}

export interface NewRelicOutcomeRow {
  review_id: number;
  entity_guid?: string;
  outcome_type: string;
  reason: string;
  created_at: string;
}

export interface NewRelicSignalsPage {
  rows: NewRelicSignalRow[];
  outcomes: NewRelicOutcomeRow[];
  total: number;
  page: number;
  per_page: number;
}

export interface NewRelicSignalsReportData {
  outcomes: { date: string; count: number }[];
  model_events: { date: string; training_samples: number; holdout_auc: number; update_kind: string }[];
}

// ---- org-level New Relic connection config ------------------------------------

export const getNewRelicConfig = (orgId: number): Promise<NewRelicOrgConfig> =>
  apiClient.get(`/orgs/${orgId}/newrelic-config`);

export const putNewRelicConfig = (
  orgId: number,
  body: { api_key: string; account_id: string; region: 'US' | 'EU'; lookback_days?: number },
): Promise<NewRelicOrgConfig> => apiClient.put(`/orgs/${orgId}/newrelic-config`, body);

export const testNewRelicConfig = (
  orgId: number,
  body: { api_key?: string; account_id?: string; region?: 'US' | 'EU' },
): Promise<{ success: boolean; message?: string }> =>
  apiClient.post(`/orgs/${orgId}/newrelic-config/test`, body);

export const deleteNewRelicConfig = (orgId: number, purge: boolean): Promise<{ status: string }> =>
  apiClient.delete(`/orgs/${orgId}/newrelic-config${purge ? '?purge=true' : ''}`);

// Runs the discovery sweep (tag match, then deploy-marker commit match) plus a signal pull
// synchronously, on demand - called right after connecting (so links show up immediately,
// same immediacy as Sentry's connect flow) and by the mapping table's "Sync now" button,
// instead of waiting for the 5-minute periodic dispatch job. Returns the same full config
// shape as getNewRelicConfig (entity list + entity links), plus the sync's own counts, so
// the caller can render the result directly with no follow-up fetch.
export const syncNewRelicNow = (orgId: number): Promise<NewRelicOrgConfig & {
  sync_result: { entities_synced: number; events_imported: number; prs_matched: number; errors?: string[] };
}> => apiClient.post(`/orgs/${orgId}/newrelic-config/sync`, {});

// ---- per-repository entity mapping / backfill (one-to-many, unlike Sentry) ----

// Every entity link across the whole org, each with its repository's name -
// this is the mapping overview (Settings -> Integrations -> New Relic), since
// the per-repository call below requires already knowing which repo to ask about.
export const listAllNewRelicEntityLinks = (orgId: number): Promise<{ entity_links: NewRelicEntityLink[] }> =>
  apiClient.get(`/orgs/${orgId}/newrelic-config/entity-links`);

export const listNewRelicEntityLinks = (
  orgId: number,
  repositoryId: number,
): Promise<{ entity_links: NewRelicEntityLink[] }> =>
  apiClient.get(`/orgs/${orgId}/newrelic-config/entity-links/${repositoryId}`);

export const putNewRelicEntityLink = (
  orgId: number,
  repositoryId: number,
  body: { entity_guid: string; entity_name: string; entity_type: NewRelicEntityType; enabled?: boolean },
): Promise<NewRelicEntityLink> =>
  apiClient.put(`/orgs/${orgId}/newrelic-config/entity-links/${repositoryId}`, body);

export const deleteNewRelicEntityLink = (
  orgId: number,
  repositoryId: number,
  entityGuid: string,
): Promise<{ status: string }> =>
  apiClient.delete(`/orgs/${orgId}/newrelic-config/entity-links/${repositoryId}/${entityGuid}`);

export const triggerNewRelicBackfill = (
  orgId: number,
  repositoryId: number,
  entityGuid: string,
): Promise<{ status: string }> =>
  apiClient.post(`/orgs/${orgId}/newrelic-config/entity-links/${repositoryId}/${entityGuid}/backfill`, {});

export const getNewRelicRepoSignals = (
  orgId: number,
  repositoryId: number,
  page = 1,
  perPage = 20,
): Promise<NewRelicSignalsPage> =>
  apiClient.get(`/orgs/${orgId}/newrelic-config/entity-links/${repositoryId}/signals?page=${page}&per_page=${perPage}`);

// ---- org-level production-signals report (Reports -> New Relic Signals) ------

export const getNewRelicSignalsReport = (orgId: number): Promise<NewRelicSignalsReportData> =>
  apiClient.get(`/orgs/${orgId}/newrelic-signals/report`);
