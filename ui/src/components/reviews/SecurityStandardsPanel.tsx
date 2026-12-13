import React, { useState } from 'react';
import TriageDialog, { FindingRef } from './TriageDialog';
import { useReadOnly } from '../../contexts/ReadOnlyContext';
import { shareTokenFromLocation } from '../../utils/shareMode';
import {
  CertificateListItem,
  ReviewSecurityReport,
  TriageEntry,
  Violation,
  downloadCertificate,
} from '../../api/securityStandards';

interface Props {
  report: ReviewSecurityReport;
  certificates: CertificateListItem[];
  canIssue: boolean;
  issuing: boolean;
  actionError?: string | null;
  onIssue: () => void;
  /** Owners can mark findings as false positives or reopen them. */
  canTriage?: boolean;
  triageHistory?: TriageEntry[];
  onTriage?: (
    finding: { file_path: string; line: number; cwe: number },
    status: 'false_positive' | 'open',
    reason: string
  ) => Promise<void>;
}

const fmt = (iso: string) => {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
};

/** A weakness mapped to several controls is one finding; count it once. */
export const distinctFindings = (violations: { file_path: string; line: number; cwe: number }[]): number =>
  new Set(violations.map((v) => `${v.file_path}:${v.line}:${v.cwe}`)).size;

export const SecurityStandardsPanel: React.FC<Props> = ({
  report,
  certificates,
  canIssue,
  issuing,
  actionError,
  onIssue,
  canTriage,
  triageHistory,
  onTriage,
}) => {
  const [dialog, setDialog] = useState<{ finding: FindingRef; status: 'false_positive' | 'open' } | null>(null);
  const readOnly = useReadOnly();
  const guest = shareTokenFromLocation() !== null;
  const [showHistory, setShowHistory] = useState(false);
  const falsePositives = report.false_positives ?? [];
  const rulesByFinding = new Map<string, { finding: FindingRef; violations: Violation[] }>();
  report.violations.forEach((v) => {
    const k = `${v.file_path}:${v.line}:${v.cwe}`;
    const e = rulesByFinding.get(k) ?? { finding: { file_path: v.file_path, line: v.line, cwe: v.cwe }, violations: [] };
    e.violations.push(v);
    rulesByFinding.set(k, e);
  });
  if (report.result === 'NOT_CHECKED') {
    return (
      <div>
        <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Security standards</h3>
        <p className="text-xs text-slate-400">
          No security standards were enabled when this review ran.{!readOnly && ' Enable them under Settings → Security Standards.'}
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
            <span className={`shrink-0 whitespace-nowrap ${s.violations > 0 ? 'font-semibold text-red-400' : 'text-green-400'}`}>
              {s.violations > 0 ? `${s.violations} violation${s.violations === 1 ? '' : 's'}` : 'none'}
            </span>
          </li>
        ))}
      </ul>

      {violated && (
        <ul className="mt-3 space-y-1.5 text-xs text-slate-300 max-h-48 overflow-auto">
          {Array.from(rulesByFinding.values()).map(({ finding, violations }) => (
            <li key={`${finding.file_path}:${finding.line}:${finding.cwe}`} className="flex items-start justify-between gap-2">
              <span>
                {violations.map((v, i) => (
                  <React.Fragment key={`${v.standard_slug}-${v.control_ref}`}>
                    {i > 0 && ', '}
                    <a className="text-blue-400 hover:text-blue-300" href={v.source_url} target="_blank" rel="noopener noreferrer">
                      {v.control_ref}
                    </a>
                    {v.basis === 'derived' && <span className="text-slate-500" title="LiveReview-authored mapping; the standard's publisher provides no CWE crosswalk"> (derived)</span>}
                  </React.Fragment>
                ))}{' '}
                <span className="text-slate-500">CWE-{finding.cwe}</span> {finding.file_path}:{finding.line}
              </span>
              {onTriage && (
                <button
                  type="button"
                  disabled={!canTriage}
                  title={canTriage ? undefined : 'Only organization owners can mark a finding as a false positive'}
                  className="shrink-0 text-slate-400 hover:text-white underline decoration-dotted disabled:opacity-50 disabled:cursor-not-allowed disabled:no-underline disabled:hover:text-slate-400"
                  onClick={() => setDialog({ finding, status: 'false_positive' })}
                >
                  Mark as false positive
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {violated && !canTriage && (
        <p className="mt-2 text-[11px] text-slate-500">Only organization owners can mark a finding as a false positive.</p>
      )}
      {report.unmapped_weaknesses.length > 0 && (
        <p className="mt-2 text-xs text-slate-500">
          {report.unmapped_weaknesses.length === 1
            ? '1 further weakness is not covered by any enabled standard.'
            : `${report.unmapped_weaknesses.length} further weaknesses are not covered by any enabled standard.`}
        </p>
      )}

      {falsePositives.length > 0 && (
        <div className="mt-4 border-t border-slate-700 pt-3">
          <span className="text-xs font-semibold text-white">
            Marked as false positive ({falsePositives.length})
          </span>
          <p className="mt-1 text-[11px] text-slate-500">
            Excluded from the counts above. Each decision is attributed, timestamped and kept in the audit log.
          </p>
          <ul className="mt-2 space-y-2 text-xs text-slate-300">
            {falsePositives.map((f) => (
              <li key={`${f.file_path}:${f.line}:${f.cwe}`} className="rounded border border-slate-700 p-2">
                <div className="flex items-start justify-between gap-2">
                  <span>
                    <span className="text-slate-500">CWE-{f.cwe}</span> {f.file_path}:{f.line}
                    {f.rules && f.rules.length > 0 && (
                      <span className="text-slate-500"> · {f.rules.map((r) => r.control_ref).join(', ')}</span>
                    )}
                  </span>
                  {canTriage && onTriage && (
                    <button
                      type="button"
                      className="shrink-0 text-slate-400 hover:text-white underline decoration-dotted"
                      onClick={() => setDialog({ finding: { file_path: f.file_path, line: f.line, cwe: f.cwe }, status: 'open' })}
                    >
                      Reopen
                    </button>
                  )}
                </div>
                <p className="mt-1 text-slate-400">“{f.reason}”</p>
                <p className="mt-0.5 text-[11px] text-slate-500">
                  {f.marked_by.name ? `${f.marked_by.name} (${f.marked_by.email})` : f.marked_by.email} · {fmt(f.marked_at)}
                </p>
              </li>
            ))}
          </ul>
        </div>
      )}
      {triageHistory && triageHistory.length > 0 && (
        <div className="mt-2">
          <button type="button" className="text-[11px] text-slate-500 hover:text-slate-300" onClick={() => setShowHistory((v) => !v)}>
            {showHistory ? 'Hide' : 'Show'} triage history ({triageHistory.length})
          </button>
          {showHistory && (
            <ul className="mt-1 space-y-1 text-[11px] text-slate-400">
              {triageHistory.map((h, i) => (
                <li key={i}>
                  {fmt(h.at)} · {h.by.name || h.by.email} {h.status === 'false_positive' ? 'marked' : 'reopened'} CWE-{h.cwe} {h.file_path}:{h.line} — “{h.reason}”
                </li>
              ))}
            </ul>
          )}
        </div>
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
                {/* Downloads are not part of the guest API. */}
                {!guest && <span className="flex gap-2">
                  <button type="button" className="text-blue-400 hover:text-blue-300" onClick={() => downloadCertificate(c.id, 'pdf')}>
                    PDF
                  </button>
                  <button type="button" className="text-blue-400 hover:text-blue-300" onClick={() => downloadCertificate(c.id, 'json')}>
                    Signed JSON
                  </button>
                </span>}
              </li>
            ))}
          </ul>
        )}
        <p className="mt-2 text-[11px] text-slate-500">
          Automated AI review of changed code; not a compliance certification.
        </p>
      </div>
      {dialog && onTriage && (
        <TriageDialog
          finding={dialog.finding}
          status={dialog.status}
          onCancel={() => setDialog(null)}
          onSubmit={async (reason) => {
            await onTriage(dialog.finding, dialog.status, reason);
            setDialog(null);
          }}
        />
      )}
    </div>
  );
};

export default SecurityStandardsPanel;
