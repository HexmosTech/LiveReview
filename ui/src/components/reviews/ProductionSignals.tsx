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
// RiskAssessmentDetails. Fetches both production-signal artifacts in parallel (a point-in-time
// snapshot, not a long-running job like blast-radius) and renders nothing when neither has data -
// no empty box, no error UI, since an org/repo with no Sentry or New Relic data connected is the
// common case, not an error state. The two sources are shown as separate labeled tables rather
// than merged into one, since their per-row metrics (error_count vs. value/signal_type) aren't
// directly comparable.
export const ProductionSignals: React.FC<{ reviewId: number }> = ({ reviewId }) => {
  const [sentryArtifact, setSentryArtifact] = useState<SentrySignalsArtifact | null>(null);
  const [newrelicArtifact, setNewrelicArtifact] = useState<NewRelicSignalsArtifact | null>(null);

  useEffect(() => {
    let cancelled = false;
    setSentryArtifact(null);
    setNewrelicArtifact(null);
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
    return () => {
      cancelled = true;
    };
  }, [reviewId]);

  const topSentryFiles = (sentryArtifact?.matches || [])
    .slice()
    .sort((a, b) => b.error_count - a.error_count)
    .slice(0, 3);
  const topNewRelicFiles = (newrelicArtifact?.matches || []).slice(0, 3);

  if (topSentryFiles.length === 0 && topNewRelicFiles.length === 0) {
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
    </div>
  );
};

export default ProductionSignals;
