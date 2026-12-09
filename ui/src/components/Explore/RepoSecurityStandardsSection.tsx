import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { Alert, Select, Spinner } from '../UIPrimitives';
import { useOrgContext } from '../../hooks/useOrgContext';
import {
  EffectiveStandard,
  RepoMode,
  getSecurityStandards,
  putRepoSecurityStandards,
} from '../../api/securityStandards';

const errMsg = (e: unknown) => (e instanceof Error ? e.message : String(e));

// The mode stored for a repo is not returned directly; infer it from the resolved source.
const modeOf = (e: EffectiveStandard): RepoMode =>
  e.source === 'repo' ? (e.enabled ? 'enabled' : 'disabled') : 'inherit';

/**
 * Per-repository security standards: which standards are checked for this
 * repository's reviews. An override here wins over the organization setting;
 * "Inherit" follows it. Same data as Settings → Security Standards → Repository overrides.
 */
const RepoSecurityStandardsSection: React.FC<{ repositoryId: number }> = ({ repositoryId }) => {
  const { currentOrg, canManageCurrentOrg, isSuperAdmin } = useOrgContext();
  const canEdit = canManageCurrentOrg || currentOrg?.role === 'owner' || isSuperAdmin;
  const [view, setView] = useState<EffectiveStandard[] | null>(null);
  const [orgView, setOrgView] = useState<EffectiveStandard[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    setError(null);
    try {
      const v = await getSecurityStandards(repositoryId);
      setView(v.repository ?? []);
      setOrgView(v.org ?? []);
    } catch (e) {
      setError(errMsg(e));
    }
  }, [repositoryId]);

  useEffect(() => {
    setView(null);
    load();
  }, [load]);

  const orgOf = (e: EffectiveStandard) => orgView.find((o) => o.standard.id === e.standard.id);

  const setMode = async (e: EffectiveStandard, mode: RepoMode) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const v = await putRepoSecurityStandards(repositoryId, [{ standard_id: e.standard.id, mode }]);
      setView(v.repository ?? []);
      if (v.org) setOrgView(v.org);
      setNotice('Saved.');
    } catch (err) {
      setError(errMsg(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div>
      <h2 className="text-lg font-semibold text-white">Security Standards</h2>
      <p className="mt-1 text-sm text-slate-400">
        Which security standards are checked on this repository’s reviews. “Inherit” follows the organization setting; an
        override applies to this repository only.
      </p>
      <p className="mb-4 mt-2 text-sm">
        <Link to="/settings#security-standards" className="text-blue-400 hover:text-blue-300">
          Organization security standards →
        </Link>
      </p>
      {error && <Alert variant="error">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}
      {!view && !error && <div className="flex justify-center py-6"><Spinner /></div>}
      {view && (
        <ul className="divide-y divide-slate-700">
          {view.map((e) => (
            <li key={e.standard.id} className="flex items-center justify-between gap-4 py-3">
              <div>
                <div className="text-sm text-white">
                  {e.standard.name} <span className="text-slate-400">{e.standard.version}</span>
                </div>
              </div>
              <div className="w-44">
                <Select
                  aria-label={`Override ${e.standard.name} ${e.standard.version}`}
                  value={modeOf(e)}
                  disabled={!canEdit || busy}
                  onChange={(ev) => setMode(e, ev.target.value as RepoMode)}
                  options={[
                    { value: 'inherit', label: `Inherit (${orgOf(e)?.enabled ? 'on' : 'off'})` },
                    { value: 'enabled', label: 'Always on' },
                    { value: 'disabled', label: 'Always off' },
                  ]}
                />
              </div>
            </li>
          ))}
        </ul>
      )}
      {!canEdit && view && <p className="mt-3 text-xs text-slate-500">Only organization owners can change these settings.</p>}
    </div>
  );
};

export default RepoSecurityStandardsSection;
