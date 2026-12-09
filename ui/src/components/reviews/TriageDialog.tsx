import React, { useState } from 'react';
import useEscapeKey from '../../hooks/useEscapeKey';

export type FindingRef = { file_path: string; line: number; cwe: number };

/** Asks for the reason a finding is (or is no longer) a false positive. The reason is stored with the user's name. */
const TriageDialog: React.FC<{
  finding: FindingRef;
  status: 'false_positive' | 'open';
  onCancel: () => void;
  onSubmit: (reason: string) => Promise<void>;
}> = ({ finding, status, onCancel, onSubmit }) => {
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  useEscapeKey(onCancel);
  const fp = status === 'false_positive';
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60" role="dialog" aria-modal="true">
      <div className="w-full max-w-md rounded-lg border border-slate-600 bg-slate-800 p-4 font-sans text-sm text-slate-200">
        <h4 className="text-sm font-semibold text-white">{fp ? 'Mark as false positive' : 'Reopen finding'}</h4>
        <p className="mt-1 text-xs text-slate-400">
          CWE-{finding.cwe} · {finding.file_path}:{finding.line}
        </p>
        <p className="mt-3 text-xs text-slate-300">
          {fp
            ? 'This moves the finding out of the violations and into a separate false-positive section of the review and of any certificate issued afterwards. Your name, the time and your reason are recorded permanently and cannot be edited.'
            : 'This counts the finding as a violation again. The earlier decision stays in the history.'}
        </p>
        <label className="mt-3 block text-xs text-slate-300" htmlFor="triage-reason">
          Reason (required)
        </label>
        <textarea
          id="triage-reason"
          autoFocus
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          rows={3}
          maxLength={2000}
          className="mt-1 w-full rounded border border-slate-600 bg-slate-900 p-2 text-xs text-slate-100"
          placeholder={fp ? 'e.g. The query is parameterised in the caller; input never reaches SQL.' : 'Why is this a real finding?'}
        />
        {err && <p className="mt-2 text-xs text-red-400">{err}</p>}
        <div className="mt-3 flex justify-end gap-2">
          <button type="button" onClick={onCancel} className="rounded px-3 py-1 text-xs text-slate-300 hover:text-white">
            Cancel
          </button>
          <button
            type="button"
            disabled={busy || reason.trim() === ''}
            onClick={async () => {
              setBusy(true);
              setErr(null);
              try {
                await onSubmit(reason.trim());
              } catch (e) {
                setErr(e instanceof Error ? e.message : 'Could not save');
                setBusy(false);
              }
            }}
            className="rounded bg-blue-600 px-3 py-1 text-xs text-white hover:bg-blue-500 disabled:opacity-50"
          >
            {busy ? 'Saving…' : fp ? 'Mark as false positive' : 'Reopen'}
          </button>
        </div>
      </div>
    </div>
  );
};

const fmt = (iso: string) => {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
};

/** Per-standard violation counters + certificate actions for one review. */
/** A weakness mapped to several controls is one finding; count it once. */
export const distinctFindings = (violations: { file_path: string; line: number; cwe: number }[]): number =>
  new Set(violations.map((v) => `${v.file_path}:${v.line}:${v.cwe}`)).size;

export default TriageDialog;
