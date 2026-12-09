import React, { useEffect, useMemo, useState } from 'react';
import useEscapeKey from '../hooks/useEscapeKey';
import { Spinner } from './UIPrimitives';
import { InspectMapping, StandardInspection, inspectSecurityStandard } from '../api/securityStandards';

const Stat: React.FC<{ label: string; value: React.ReactNode; hint?: string }> = ({ label, value, hint }) => (
  <div className="rounded border border-slate-700 bg-slate-900/60 px-3 py-2" title={hint}>
    <div className="text-lg font-semibold text-white">{value}</div>
    <div className="text-[11px] text-slate-400">{label}</div>
  </div>
);

/** Mappings that share the same provenance are shown once, with their CWEs as chips. */
const groupMappings = (ms: InspectMapping[]): { key: string; m: InspectMapping; cwes: number[] }[] => {
  const out: { key: string; m: InspectMapping; cwes: number[] }[] = [];
  for (const m of ms) {
    const key = [m.basis, m.source, m.source_version, m.vetted_by, m.vetted_at, m.derivation_note ?? ''].join('|');
    const g = out.find((x) => x.key === key);
    if (g) g.cwes.push(m.cwe);
    else out.push({ key, m, cwes: [m.cwe] });
  }
  return out;
};

const fmtDate = (s?: string) => (s ? new Date(s).toLocaleDateString() : '—');

/** Read-only view of every control and CWE mapping stored for one standard, with provenance and this org's usage. */
const StandardRulesDialog: React.FC<{ standardId: number; onClose: () => void }> = ({ standardId, onClose }) => {
  const [data, setData] = useState<StandardInspection | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [q, setQ] = useState('');
  const [basis, setBasis] = useState<'all' | 'official' | 'derived'>('all');
  const [onlyHit, setOnlyHit] = useState(false);
  const [open, setOpen] = useState<Set<string>>(new Set());
  useEscapeKey(onClose);

  useEffect(() => {
    inspectSecurityStandard(standardId).then(setData).catch((e) => setError(e instanceof Error ? e.message : String(e)));
  }, [standardId]);

  const controls = useMemo(() => {
    if (!data) return [];
    const needle = q.trim().toLowerCase().replace(/^cwe-/, '');
    return data.controls.filter((c) => {
      if (onlyHit && c.org_findings === 0) return false;
      if (basis !== 'all' && !c.mappings.some((m) => m.basis === basis)) return false;
      if (!needle) return true;
      return (
        c.control_ref.toLowerCase().includes(needle) ||
        c.title.toLowerCase().includes(needle) ||
        c.mappings.some((m) => String(m.cwe) === needle)
      );
    });
  }, [data, q, basis, onlyHit]);

  const toggle = (ref: string) =>
    setOpen((p) => {
      const n = new Set(p);
      if (n.has(ref)) n.delete(ref);
      else n.add(ref);
      return n;
    });

  const st = data?.stats;
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" role="dialog" aria-modal="true" onClick={onClose}>
      <div
        className="flex max-h-[90vh] w-full max-w-4xl flex-col rounded-lg border border-slate-600 bg-slate-800 text-sm text-slate-200"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-start justify-between gap-4 border-b border-slate-700 p-4">
          <div>
            <h3 className="text-base font-semibold text-white">
              {data ? `${data.standard.name} ${data.standard.version}` : 'Standard'} — stored rules
            </h3>
            {data && (
              <p className="mt-0.5 text-xs text-slate-400">
                {data.standard.publisher} ·{' '}
                <a className="text-blue-400 hover:text-blue-300" href={data.standard.source_url} target="_blank" rel="noopener noreferrer">
                  official source
                </a>{' '}
                · {data.standard.coverage} coverage
              </p>
            )}
          </div>
          <button type="button" onClick={onClose} className="text-slate-400 hover:text-white" aria-label="Close">✕</button>
        </div>

        <div className="overflow-y-auto p-4">
          {error && <p className="text-red-400">{error}</p>}
          {!data && !error && <div className="flex justify-center py-10"><Spinner /></div>}
          {data && st && (
            <>
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                <Stat label="Controls" value={st.controls} hint={`${st.controls_with_cwe} have at least one CWE mapping`} />
                <Stat label="Distinct CWEs" value={st.distinct_cwes} />
                <Stat label="Mappings" value={st.mappings} hint="CWE → control links" />
                <Stat label="Official / derived" value={`${st.official_mappings} / ${st.derived_mappings}`} hint="Official: published by the standard's owner. Derived: LiveReview-authored." />
                <Stat label="Findings (your org)" value={st.org_findings} />
                <Stat label="Reviews affected" value={st.org_reviews} />
                <Stat label="Controls hit" value={`${st.org_controls_hit} / ${st.controls}`} />
                <Stat label="False positives" value={st.org_dismissed} />
              </div>
              <p className="mt-2 text-[11px] text-slate-500">
                Last mapping vetted {fmtDate(st.latest_vetted_at)} · last finding {fmtDate(st.last_finding_at)}. Counts under “your org” cover only your organization.
              </p>

              <div className="mt-4 flex flex-wrap items-center gap-2">
                <input
                  className="min-w-[14rem] flex-1 rounded-md border border-slate-600 bg-slate-900 px-3 py-1.5 text-xs text-white"
                  placeholder="Filter by control, title or CWE (e.g. 89)…"
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                  aria-label="Filter rules"
                />
                <select
                  className="rounded-md border border-slate-600 bg-slate-900 px-2 py-1.5 text-xs text-white"
                  value={basis}
                  onChange={(e) => setBasis(e.target.value as typeof basis)}
                  aria-label="Mapping basis"
                >
                  <option value="all">All mappings</option>
                  <option value="official">Official only</option>
                  <option value="derived">Derived only</option>
                </select>
                <label className="flex items-center gap-1 text-xs text-slate-300">
                  <input type="checkbox" checked={onlyHit} onChange={(e) => setOnlyHit(e.target.checked)} /> Only controls with findings
                </label>
                <span className="text-xs text-slate-500">{controls.length} of {data.controls.length} controls</span>
              </div>

              <ul className="mt-3 divide-y divide-slate-700 rounded border border-slate-700">
                {controls.map((c) => {
                  const isOpen = open.has(c.control_ref);
                  return (
                    <li key={c.control_ref}>
                      <button
                        type="button"
                        className="flex w-full items-start justify-between gap-3 px-3 py-2 text-left hover:bg-slate-700/40"
                        onClick={() => toggle(c.control_ref)}
                        aria-expanded={isOpen}
                      >
                        <span>
                          <span className="font-medium text-white">{c.control_ref}</span>{' '}
                          <span className="text-slate-300">{c.title}</span>
                        </span>
                        <span className="shrink-0 text-[11px] text-slate-400">
                          {c.mappings.length} CWE{c.mappings.length === 1 ? '' : 's'}
                          {c.org_findings > 0 && <span className="ml-2 text-amber-400">{c.org_findings} finding{c.org_findings === 1 ? '' : 's'}</span>}
                        </span>
                      </button>
                      {isOpen && (
                        <div className="space-y-2 bg-slate-900/40 px-4 py-2 text-xs">
                          <a className="text-blue-400 hover:text-blue-300" href={c.source_url} target="_blank" rel="noopener noreferrer">
                            Official rule ↗
                          </a>
                          {c.mappings.length === 0 && <p className="text-slate-500">No CWE is mapped to this control, so a review cannot flag it.</p>}
                          {groupMappings(c.mappings).map((g) => (
                            <div key={g.key} className="rounded border border-slate-700 p-2">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className={g.m.basis === 'official' ? 'text-emerald-400' : 'text-amber-400'}>{g.m.basis}</span>
                                <span className="text-slate-500">
                                  {g.m.source} ({g.m.source_version}) · vetted {fmtDate(g.m.vetted_at)} by {g.m.vetted_by}
                                </span>
                              </div>
                              {g.m.derivation_note && <p className="mt-1 text-slate-400">{g.m.derivation_note}</p>}
                              <div className="mt-1.5 flex flex-wrap gap-1">
                                {g.cwes.map((n) => (
                                  <a
                                    key={n}
                                    className="rounded bg-slate-800 px-1.5 py-0.5 text-blue-400 hover:text-blue-300"
                                    href={`https://cwe.mitre.org/data/definitions/${n}.html`}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                  >
                                    CWE-{n}
                                  </a>
                                ))}
                              </div>
                            </div>
                          ))}
                        </div>
                      )}
                    </li>
                  );
                })}
                {controls.length === 0 && <li className="px-3 py-4 text-center text-slate-500">No controls match.</li>}
              </ul>
            </>
          )}
        </div>
      </div>
    </div>
  );
};

export default StandardRulesDialog;
