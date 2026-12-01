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

// Renders a compact "files with known production errors" panel for a review, next to
// RiskAssessmentDetails. Fetches its own artifact (a point-in-time snapshot, not a long-running
// job like blast-radius) and renders nothing on 404/empty - no empty box, no error UI, since an
// org/repo with no Sentry data connected is the common case, not an error state.
export const ProductionSignals: React.FC<{ reviewId: number }> = ({ reviewId }) => {
  const [artifact, setArtifact] = useState<SentrySignalsArtifact | null>(null);

  useEffect(() => {
    let cancelled = false;
    setArtifact(null);
    apiClient
      .get<SentrySignalsArtifact>(`/api/v1/diff-review/${reviewId}/artifacts/sentry-signals`)
      .then((report) => {
        if (!cancelled) setArtifact(report);
      })
      .catch(() => {
        // 404 (no artifact for this review) or any other error - stay null, render nothing.
      });
    return () => {
      cancelled = true;
    };
  }, [reviewId]);

  if (!artifact || !artifact.matches || artifact.matches.length === 0) {
    return null;
  }

  const topFiles = [...artifact.matches]
    .sort((a, b) => b.error_count - a.error_count)
    .slice(0, 3);

  return (
    <div>
      <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Production signals</h3>
      <dl className="grid grid-cols-[1fr_4.5rem_4.5rem] gap-x-3 gap-y-1 text-xs">
        <dt className="text-slate-400">File</dt>
        <dt className="text-slate-400">Errors</dt>
        <dt className="text-slate-400">Blast radius</dt>
        {topFiles.map((f, i) => (
          <React.Fragment key={`${f.file_path}-${i}`}>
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
  );
};

export default ProductionSignals;
