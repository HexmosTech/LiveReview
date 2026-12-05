import React, { useEffect, useState } from 'react';
import apiClient from '../../api/apiClient';

// Artifact shape produced server-side for a single review, distinct from the org-wide
// SentryFileSignalRow shape in api/sentryIntegration.ts (that one is a paginated settings-page
// listing; this is a point-in-time snapshot attached to one review/PR).
interface ProductionSignalFile {
  file_path: string;
  function_name?: string;
  error_count: number;
  blast_radius: number;
  sentry_issue_url?: string;
}

interface SentrySignalsArtifact {
  matches: ProductionSignalFile[];
}

// New Relic's artifact shape (internal/policyengine/engine.go's writeNewRelicSignalsArtifact):
// generic across signal types (apdex deficit, p95 latency, error groups, ...), so it carries a
// raw value/event_count pair plus signal_type rather than Sentry's error_count - humanized below
// the same way the backend's humanSignalType does for Math Mode's Detail text.
interface NewRelicSignalFile {
  file_path: string;
  function_name?: string;
  signal_type: string;
  value: number;
  event_count: number;
  detail_url?: string;
}

interface NewRelicSignalsArtifact {
  matches: NewRelicSignalFile[];
}

// Datadog's artifact shape (internal/policyengine/engine.go's
// writeDatadogSignalsArtifact): file matches are correlation_level='file' and may be shown against a
// changed line; service_signals carries everything that is only attributable to a whole service or a
// downstream peer, which must never be presented as an exact file finding.
interface DatadogSignalFile {
  file_path: string;
  function_name?: string;
  signal_type: string;
  value: number;
  event_count: number;
  correlation_level: 'file' | 'service' | 'dependency';
  detail_url?: string;
}

interface DatadogServiceSignal {
  service_name: string;
  peer_service?: string;
  signal_type: string;
  value: number;
  event_count: number;
  correlation_level: 'service' | 'dependency';
  detail_url?: string;
}

interface DatadogSignalsArtifact {
  matches: DatadogSignalFile[];
  service_signals: DatadogServiceSignal[];
}

function describeDatadogSignal(signalType: string, value: number, eventCount: number): string {
  switch (signalType) {
    case 'datadog_error_count':
      return `${eventCount || Math.round(value)} production error${eventCount === 1 ? '' : 's'}`;
    case 'datadog_p95_latency_ms':
      return `p95 latency ${Math.round(value)}ms`;
    case 'datadog_db_query_time_ms':
      return `DB query p95 ${Math.round(value)}ms`;
    case 'datadog_error_rate':
      return `error rate ${(value * 100).toFixed(1)}%`;
    case 'datadog_apdex_deficit':
      return `latency frustration ${Math.round(value * 100)}%`;
    case 'datadog_infra_saturation':
      return `infra saturation ${Math.round(value * 100)}%`;
    case 'datadog_pod_restarts':
      return `${Math.round(value)} pod restart${Math.round(value) === 1 ? '' : 's'}`;
    case 'datadog_slo_burn':
      return `SLO burn ${Math.round(value * 100)}%`;
    case 'datadog_alert_violations':
      return `${Math.round(value)} alert violation${Math.round(value) === 1 ? '' : 's'}`;
    case 'datadog_incident_count':
      return `${Math.round(value)} open incident${Math.round(value) === 1 ? '' : 's'}`;
    case 'datadog_dependency_errors':
      return `${eventCount || Math.round(value)} dependency error${eventCount === 1 ? '' : 's'}`;
    case 'datadog_deploy_regression':
      return 'post-deploy regression';
    default:
      return `${eventCount || Math.round(value)} ${signalType.replace(/^datadog_/, '').replace(/_/g, ' ')}`;
  }
}

function describeNewRelicSignal(f: NewRelicSignalFile): string {
  switch (f.signal_type) {
    case 'apdex_deficit':
      return `Apdex deficit ${Math.round(f.value * 100)}%`;
    case 'p95_latency_ms':
      return `p95 latency ${Math.round(f.value)}ms`;
    case 'db_query_time_ms':
      return `DB query time ${Math.round(f.value)}ms`;
    case 'error_group_count':
      return `${f.event_count} production error${f.event_count === 1 ? '' : 's'}`;
    default:
      return `${f.event_count || Math.round(f.value)} ${f.signal_type.replace(/_/g, ' ')}`;
  }
}

// Renders a compact "files with known production errors" panel for a review, next to
// RiskAssessmentDetails. Fetches the Sentry, New Relic and Datadog production-signal artifacts in
// parallel (point-in-time snapshots, not long-running jobs like blast-radius) and renders nothing
// when none has data - no empty box, no error UI, since an org/repo with no production signals
// connected is the common case, not an error state. The sources are shown as separate labeled
// tables rather than merged, since their per-row metrics aren't directly comparable.
export const ProductionSignals: React.FC<{ reviewId: number }> = ({ reviewId }) => {
  const [sentryArtifact, setSentryArtifact] = useState<SentrySignalsArtifact | null>(null);
  const [newrelicArtifact, setNewrelicArtifact] = useState<NewRelicSignalsArtifact | null>(null);
  const [datadogArtifact, setDatadogArtifact] = useState<DatadogSignalsArtifact | null>(null);

  useEffect(() => {
    let cancelled = false;
    setSentryArtifact(null);
    setNewrelicArtifact(null);
    setDatadogArtifact(null);
    apiClient
      .get<SentrySignalsArtifact>(`/api/v1/diff-review/${reviewId}/artifacts/sentry-signals`)
      .then((report) => {
        if (!cancelled) setSentryArtifact(report);
      })
      .catch(() => {
        // 404 (no artifact for this review) or any other error - stay null, render nothing.
      });
    apiClient
      .get<NewRelicSignalsArtifact>(`/api/v1/diff-review/${reviewId}/artifacts/newrelic-signals`)
      .then((report) => {
        if (!cancelled) setNewrelicArtifact(report);
      })
      .catch(() => {
        // 404 (no artifact for this review) or any other error - stay null, render nothing.
      });
    apiClient
      .get<DatadogSignalsArtifact>(`/api/v1/diff-review/${reviewId}/artifacts/datadog-signals`)
      .then((report) => {
        if (!cancelled) setDatadogArtifact(report);
      })
      .catch(() => {
        // 404 (no artifact for this review) or any other error - stay null, render nothing.
      });
    return () => {
      cancelled = true;
    };
  }, [reviewId]);

  const topSentryFiles = (sentryArtifact?.matches || [])
    .slice()
    .sort((a, b) => b.error_count - a.error_count)
    .slice(0, 3);
  const topNewRelicFiles = (newrelicArtifact?.matches || []).slice(0, 3);
  const topDatadogFiles = (datadogArtifact?.matches || []).slice(0, 3);
  const datadogServiceSignals = (datadogArtifact?.service_signals || []).slice(0, 6);

  if (topSentryFiles.length === 0 && topNewRelicFiles.length === 0 && topDatadogFiles.length === 0 && datadogServiceSignals.length === 0) {
    return null;
  }

  return (
    <div className="space-y-3">
      <h3 className="text-xs font-semibold text-white uppercase tracking-wide">Production signals</h3>
      {topSentryFiles.length > 0 && (
        <div>
          <div className="text-[11px] font-semibold text-slate-400 mb-1">Sentry</div>
          <dl className="grid grid-cols-[1fr_4.5rem_4.5rem] gap-x-3 gap-y-1 text-xs">
            <dt className="text-slate-400">File</dt>
            <dt className="text-slate-400">Errors</dt>
            <dt className="text-slate-400">Blast radius</dt>
            {topSentryFiles.map((f, i) => (
              <React.Fragment key={`sentry-${f.file_path}-${i}`}>
                <dd
                  className="text-white truncate font-mono"
                  title={f.function_name ? `${f.file_path} (${f.function_name})` : f.file_path}
                >
                  {f.sentry_issue_url ? (
                    <a href={f.sentry_issue_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                      {f.file_path}
                    </a>
                  ) : (
                    f.file_path
                  )}
                  {f.function_name && <span className="text-slate-400"> · {f.function_name}</span>}
                </dd>
                <dd className="text-white">{f.error_count}</dd>
                <dd className="text-white">{Math.round(f.blast_radius)}</dd>
              </React.Fragment>
            ))}
          </dl>
        </div>
      )}
      {topNewRelicFiles.length > 0 && (
        <div>
          <div className="text-[11px] font-semibold text-slate-400 mb-1">New Relic</div>
          <dl className="grid grid-cols-[1fr_8rem] gap-x-3 gap-y-1 text-xs">
            <dt className="text-slate-400">File</dt>
            <dt className="text-slate-400">Signal</dt>
            {topNewRelicFiles.map((f, i) => (
              <React.Fragment key={`newrelic-${f.file_path}-${f.signal_type}-${i}`}>
                <dd
                  className="text-white truncate font-mono"
                  title={f.function_name ? `${f.file_path} (${f.function_name})` : f.file_path}
                >
                  {f.detail_url ? (
                    <a href={f.detail_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                      {f.file_path}
                    </a>
                  ) : (
                    f.file_path
                  )}
                  {f.function_name && <span className="text-slate-400"> · {f.function_name}</span>}
                </dd>
                <dd className="text-white">{describeNewRelicSignal(f)}</dd>
              </React.Fragment>
            ))}
          </dl>
        </div>
      )}
      {topDatadogFiles.length > 0 && (
        <div>
          <div className="text-[11px] font-semibold text-slate-400 mb-1">
            Datadog <span className="font-normal text-emerald-400">· exact file</span>
          </div>
          <dl className="grid grid-cols-[1fr_9rem] gap-x-3 gap-y-1 text-xs">
            <dt className="text-slate-400">File</dt>
            <dt className="text-slate-400">Signal</dt>
            {topDatadogFiles.map((f, i) => (
              <React.Fragment key={`datadog-${f.file_path}-${f.signal_type}-${i}`}>
                <dd
                  className="text-white truncate font-mono"
                  title={f.function_name ? `${f.file_path} (${f.function_name})` : f.file_path}
                >
                  {f.detail_url ? (
                    <a href={f.detail_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                      {f.file_path}
                    </a>
                  ) : (
                    f.file_path
                  )}
                  {f.function_name && <span className="text-slate-400"> · {f.function_name}</span>}
                </dd>
                <dd className="text-white">{describeDatadogSignal(f.signal_type, f.value, f.event_count)}</dd>
              </React.Fragment>
            ))}
          </dl>
        </div>
      )}
      {datadogServiceSignals.length > 0 && (
        <div>
          <div className="text-[11px] font-semibold text-slate-400 mb-1">
            Datadog <span className="font-normal text-amber-400">· service / dependency context (not line-level)</span>
          </div>
          <ul className="space-y-1 text-xs">
            {datadogServiceSignals.map((s, i) => (
              <li key={`datadog-svc-${s.service_name}-${s.signal_type}-${i}`} className="text-slate-300">
                <span className="font-mono text-white">{s.service_name}</span>
                {s.peer_service && <span className="text-slate-500"> → {s.peer_service}</span>}
                <span className="text-slate-400"> — {describeDatadogSignal(s.signal_type, s.value, s.event_count)}</span>
                <span className={`ml-2 rounded border px-1 py-0.5 text-[9px] font-semibold uppercase ${s.correlation_level === 'dependency' ? 'border-slate-600 text-slate-300' : 'border-amber-700/50 text-amber-300'}`}>
                  {s.correlation_level}
                </span>
                {s.detail_url && (
                  <a
                    href={s.detail_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="ml-2 inline-flex items-center gap-0.5 whitespace-nowrap text-blue-400 underline decoration-blue-400/70 decoration-1 underline-offset-2 hover:text-blue-300"
                  >
                    View in Datadog
                  </a>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
};

export default ProductionSignals;
