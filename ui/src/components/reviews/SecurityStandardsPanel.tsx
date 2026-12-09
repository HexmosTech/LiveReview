import React from 'react';
import {
  CertificateListItem,
  ReviewSecurityReport,
  downloadCertificate,
} from '../../api/securityStandards';

interface Props {
  report: ReviewSecurityReport;
  certificates: CertificateListItem[];
  canIssue: boolean;
  issuing: boolean;
  actionError?: string | null;
  onIssue: () => void;
}

const fmt = (iso: string) => {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
};

/** Per-standard violation counters + certificate actions for one review. */
/** A weakness mapped to several controls is one finding; count it once. */
export const distinctFindings = (violations: { file_path: string; line: number; cwe: number }[]): number =>
  new Set(violations.map((v) => `${v.file_path}:${v.line}:${v.cwe}`)).size;

export const SecurityStandardsPanel: React.FC<Props> = ({ report, certificates, canIssue, issuing, actionError, onIssue }) => {
  if (report.result === 'NOT_CHECKED') {
    return (
      <div>
        <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Security standards</h3>
        <p className="text-xs text-slate-400">
          No security standards were enabled when this review ran. Enable them under Settings → Security Standards.
        </p>
      </div>
    );
  }
  const violated = report.result === 'VIOLATIONS_DETECTED';
  return (
    <div>
      <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Security standards</h3>
      <div
        className={`rounded-md px-3 py-2 text-xs font-medium mb-3 ${
          violated ? 'bg-red-900/40 text-red-200 border border-red-700' : 'bg-green-900/30 text-green-200 border border-green-800'
        }`}
        role="status"
      >
        {violated
          ? `${distinctFindings(report.violations)} potential finding${distinctFindings(report.violations) === 1 ? '' : 's'} breaking ${report.violations.length} rule${report.violations.length === 1 ? '' : 's'}`
          : 'No violations detected by automated checks'}
      </div>

      <ul className="space-y-1 text-xs">
        {report.standards.map((s) => (
          <li key={s.id} className="flex items-center justify-between gap-3">
            <span className="text-slate-200">
              {s.name} <span className="text-slate-400">{s.version}</span>
              {s.coverage === 'partial' && <span className="ml-1 text-amber-400" title="Only the code-checkable subset of controls is covered">(partial)</span>}
            </span>
            <span className={s.violations > 0 ? 'font-semibold text-red-400' : 'text-green-400'}>
              {s.violations > 0 ? `${s.violations} violation${s.violations === 1 ? '' : 's'}` : 'none'}
            </span>
          </li>
        ))}
      </ul>

      {violated && (
        <ul className="mt-3 space-y-1 text-xs text-slate-300 max-h-48 overflow-auto">
          {report.violations.map((v, i) => (
            <li key={`${v.standard_slug}-${v.control_ref}-${v.file_path}-${v.line}-${i}`}>
              <a className="text-blue-400 hover:text-blue-300" href={v.source_url} target="_blank" rel="noopener noreferrer">
                {v.control_ref}
              </a>{' '}
              <span className="text-slate-500">CWE-{v.cwe}</span> {v.file_path}:{v.line}
              {v.basis === 'derived' && <span className="ml-1 text-slate-500" title="LiveReview-authored mapping; the standard's publisher provides no CWE crosswalk">(derived)</span>}
            </li>
          ))}
        </ul>
      )}
      {report.unmapped_weaknesses.length > 0 && (
        <p className="mt-2 text-xs text-slate-500">
          {report.unmapped_weaknesses.length === 1
            ? '1 further weakness is not covered by any enabled standard.'
            : `${report.unmapped_weaknesses.length} further weaknesses are not covered by any enabled standard.`}
        </p>
      )}

      <div className="mt-4 border-t border-slate-700 pt-3">
        <div className="flex items-center justify-between">
          <span className="text-xs font-semibold text-white">Scan certificates</span>
          {canIssue && (
            <button
              type="button"
              onClick={onIssue}
              disabled={issuing || report.status !== 'completed'}
              className="text-xs rounded bg-blue-600 px-2 py-1 text-white hover:bg-blue-500 disabled:opacity-50"
            >
              {issuing ? 'Issuing…' : 'Issue certificate'}
            </button>
          )}
        </div>
        {actionError && <p className="mt-2 text-xs text-red-400">{actionError}</p>}
        {certificates.length === 0 ? (
          <p className="mt-2 text-xs text-slate-500">No certificate issued for this scan yet.</p>
        ) : (
          <ul className="mt-2 space-y-1 text-xs">
            {certificates.map((c) => (
              <li key={c.id} className="flex items-center justify-between gap-2">
                <span className="text-slate-300">
                  {fmt(c.issued_at)} · {c.result === 'VIOLATIONS_DETECTED' ? 'violations' : 'no violations'}
                </span>
                <span className="flex gap-2">
                  <button type="button" className="text-blue-400 hover:text-blue-300" onClick={() => downloadCertificate(c.id, 'pdf')}>
                    PDF
                  </button>
                  <button type="button" className="text-blue-400 hover:text-blue-300" onClick={() => downloadCertificate(c.id, 'json')}>
                    Signed JSON
                  </button>
                </span>
              </li>
            ))}
          </ul>
        )}
        <p className="mt-2 text-[11px] text-slate-500">
          Automated AI review of changed code; not a compliance certification.
        </p>
      </div>
    </div>
  );
};

export default SecurityStandardsPanel;
