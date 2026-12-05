// Presentation helpers for Datadog's review-level production-signal artifact
// (internal/policyengine/engine.go's writeDatadogSignalsArtifact).
//
// The artifact keeps file-attributable signals and service/dependency context
// in separate blocks. The service block is flat and can contain a dozen signals
// across several services, so it needs grouping before it is rendered: a flat
// slice only ever shows the alphabetically-first service.

export interface DatadogServiceSignal {
  service_name: string;
  peer_service?: string;
  environment?: string;
  signal_type: string;
  value: number;
  event_count: number;
  correlation_level: 'service' | 'dependency';
  detail_url?: string;
  service_url?: string;
}

// Orders service-context signals by how much they should draw the eye:
// active incidents/alerts first, then SLI degradation, then saturation and
// restart background noise.
const DATADOG_SIGNAL_RANK = [
  'datadog_incident_count',
  'datadog_alert_violations',
  'datadog_slo_burn',
  'datadog_error_rate',
  'datadog_error_count',
  'datadog_p95_latency_ms',
  'datadog_db_query_time_ms',
  'datadog_apdex_deficit',
  'datadog_infra_saturation',
  'datadog_pod_restarts',
  'datadog_deploy_regression',
  'datadog_dependency_errors',
];

export function datadogSignalRank(signalType: string): number {
  const i = DATADOG_SIGNAL_RANK.indexOf(signalType);
  return i === -1 ? DATADOG_SIGNAL_RANK.length : i;
}

export interface DatadogServiceGroup {
  serviceName: string;
  level: 'service' | 'dependency';
  serviceURL?: string;
  rows: DatadogServiceSignal[];
}

/**
 * Groups the flat service/dependency signal list per service, orders each
 * service's signals by severity, and puts the service with the most urgent
 * signal first (ties broken by signal count). Stable for equal groups.
 */
export function groupDatadogServiceSignals(signals: DatadogServiceSignal[]): DatadogServiceGroup[] {
  const byService = new Map<string, DatadogServiceSignal[]>();
  for (const signal of signals) {
    const rows = byService.get(signal.service_name);
    if (rows) rows.push(signal);
    else byService.set(signal.service_name, [signal]);
  }

  const groups: DatadogServiceGroup[] = [];
  for (const [serviceName, rows] of byService) {
    rows.sort((a, b) => datadogSignalRank(a.signal_type) - datadogSignalRank(b.signal_type));
    groups.push({
      serviceName,
      level: rows.some((r) => r.correlation_level === 'service') ? 'service' : 'dependency',
      serviceURL: rows.find((r) => r.service_url)?.service_url,
      rows,
    });
  }

  groups.sort(
    (a, b) =>
      datadogSignalRank(a.rows[0].signal_type) - datadogSignalRank(b.rows[0].signal_type) ||
      b.rows.length - a.rows.length
  );
  return groups;
}

export const DATADOG_SERVICE_SIGNALS_PER_GROUP = 4;
