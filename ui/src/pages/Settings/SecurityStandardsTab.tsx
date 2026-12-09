import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useOrgContext } from '../../hooks/useOrgContext';
import { Alert, Badge, Card, Select, Spinner, Toggle } from '../../components/UIPrimitives';
import {
  EffectiveStandard,
  RepoMode,
  getInstanceSecurityStandardsDefault,
  getSecurityStandards,
  getSecurityStandardsStats,
  StandardStats,
  putInstanceSecurityStandardsDefault,
  putOrgSecurityStandards,
  putRepoSecurityStandards,
} from '../../api/securityStandards';
import { getRepositories } from '../../api/repositories';
import { Repository } from '../../types/explore';
import StandardRulesDialog from '../../components/StandardRulesDialog';
import { isCloudMode } from '../../utils/deploymentMode';

const SOURCE_LABEL: Record<EffectiveStandard['source'], string> = {
  repo: 'repository override',
  org: 'organization setting',
  instance: 'instance default',
  none: 'not enabled anywhere',
};

const errMsg = (e: unknown) => (e instanceof Error ? e.message : String(e));

const CoverageBadge: React.FC<{ coverage: 'full' | 'partial' }> = ({ coverage }) => (
  <span title={coverage === 'partial' ? 'Only the code-checkable subset of this standard’s controls can be detected from code review.' : 'Detection covers this standard’s published weakness list.'}>
    <Badge variant={coverage === 'full' ? 'success' : 'warning'} size="sm">
      {coverage === 'full' ? 'full coverage' : 'partial coverage'}
    </Badge>
  </span>
);

const SecurityStandardsTab: React.FC = () => {
  const { currentOrgId, currentOrg, canManageCurrentOrg, isSuperAdmin } = useOrgContext();
  const canEdit = canManageCurrentOrg || currentOrg?.role === 'owner' || isSuperAdmin;
  const canEditInstance = isSuperAdmin || (currentOrg?.role === 'owner' && !isCloudMode());

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [orgView, setOrgView] = useState<EffectiveStandard[]>([]);
  const [instanceSlugs, setInstanceSlugs] = useState<string[] | null>(null);

  const [repos, setRepos] = useState<Repository[]>([]);
  const [repoSearch, setRepoSearch] = useState('');
  const [repoId, setRepoId] = useState<number | null>(null);
  const [repoView, setRepoView] = useState<EffectiveStandard[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [stats, setStats] = useState<Record<number, StandardStats>>({});
  const [inspectId, setInspectId] = useState<number | null>(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      const view = await getSecurityStandards();
      setOrgView(view.org);
      getSecurityStandardsStats()
        .then((l) => setStats(Object.fromEntries(l.map((x) => [x.standard_id, x]))))
        .catch((): void => undefined);
      if (canEditInstance) {
        setInstanceSlugs((await getInstanceSecurityStandardsDefault()).enabled_slugs);
      }
    } catch (e) {
      setError(errMsg(e));
    } finally {
      setLoading(false);
    }
  }, [canEditInstance]);

  useEffect(() => {
    if (currentOrgId) load();
  }, [currentOrgId, load]);

  useEffect(() => {
    if (!currentOrgId) return;
    const t = setTimeout(() => {
      getRepositories({ search: repoSearch || undefined, perPage: 20 })
        .then((r) => setRepos(r.repositories || []))
        .catch(() => setRepos([]));
    }, 250);
    return () => clearTimeout(t);
  }, [currentOrgId, repoSearch]);

  const loadRepo = useCallback(async (id: number) => {
    setRepoId(id);
    setRepoView(null);
    try {
      setRepoView((await getSecurityStandards(id)).repository ?? []);
    } catch (e) {
      setError(errMsg(e));
    }
  }, []);

  const run = async (fn: () => Promise<void>, ok: string) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await fn();
      setNotice(ok);
    } catch (e) {
      setError(errMsg(e));
    } finally {
      setBusy(false);
    }
  };

  const toggleOrg = (e: EffectiveStandard, enabled: boolean) =>
    run(async () => {
      const view = await putOrgSecurityStandards([{ standard_id: e.standard.id, enabled }]);
      setOrgView(view.org);
      if (repoId) await loadRepo(repoId);
    }, `${e.standard.name} ${e.standard.version} ${enabled ? 'enabled' : 'disabled'} for this organization.`);

  const toggleInstance = (slug: string, enabled: boolean) =>
    run(async () => {
      const next = new Set(instanceSlugs ?? []);
      if (enabled) next.add(slug);
      else next.delete(slug);
      const saved = await putInstanceSecurityStandardsDefault(Array.from(next));
      setInstanceSlugs(saved.enabled_slugs);
      await load();
    }, 'Instance default saved.');

  const setRepoMode = (e: EffectiveStandard, mode: RepoMode) =>
    run(async () => {
      if (!repoId) return;
      const view = await putRepoSecurityStandards(repoId, [{ standard_id: e.standard.id, mode }]);
      setRepoView(view.repository ?? []);
    }, 'Repository override saved.');

  // The mode currently stored for a repo row is not returned directly; infer it
  // from the resolved source (repo => explicit override, else inherit).
  const repoModeOf = (e: EffectiveStandard): RepoMode =>
    e.source === 'repo' ? (e.enabled ? 'enabled' : 'disabled') : 'inherit';

  if (loading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner size="lg" />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-xl font-semibold text-white">Security standards</h2>
        <p className="text-sm text-slate-400 mt-1">
          Choose which security standards reviews are checked against. Findings are tagged with the matching control
          (for example OWASP A03:2021) and the review page counts violations per standard. Precedence: a repository
          override beats the organization setting, which beats the instance default.
        </p>
        <p className="text-xs text-slate-500 mt-2">
          Results come from automated AI review of changed code. They help you find potential violations; they are not a
          compliance certification. Mappings marked <em>derived</em> are LiveReview-authored because the standard's
          publisher provides no CWE crosswalk.
        </p>
      </div>

      {error && <Alert variant="error">{error}</Alert>}
      {notice && <Alert variant="success" onClose={() => setNotice(null)}>{notice}</Alert>}
      {!canEdit && <Alert variant="info">Only organization owners can change these settings.</Alert>}

      <Card title="Organization" subtitle="Applies to every repository unless overridden below.">
        <ul className="divide-y divide-slate-700">
          {orgView.map((e) => (
            <li key={e.standard.id} className="flex items-center justify-between py-3 gap-4">
              <div>
                <div className="text-sm font-medium text-white">
                  {e.standard.name} <span className="text-slate-400">{e.standard.version}</span>{' '}
                  <CoverageBadge coverage={e.standard.coverage} />
                </div>
                <div className="text-xs text-slate-500 mt-0.5">Currently {e.enabled ? 'on' : 'off'} — {SOURCE_LABEL[e.source]}</div>
                {stats[e.standard.id] && (
                  <div className="text-xs text-slate-400 mt-0.5">
                    {stats[e.standard.id].controls} controls · {stats[e.standard.id].distinct_cwes} CWEs ·{' '}
                    {stats[e.standard.id].official_mappings} official / {stats[e.standard.id].derived_mappings} derived mappings ·{' '}
                    {stats[e.standard.id].org_findings} finding{stats[e.standard.id].org_findings === 1 ? '' : 's'} in {stats[e.standard.id].org_reviews} review{stats[e.standard.id].org_reviews === 1 ? '' : 's'}
                    {' · '}
                    <button type="button" className="text-blue-400 hover:text-blue-300 underline decoration-dotted" onClick={() => setInspectId(e.standard.id)}>
                      Inspect rules
                    </button>
                  </div>
                )}
              </div>
              <Toggle
                checked={e.enabled}
                disabled={!canEdit || busy}
                onChange={(v) => toggleOrg(e, v)}
                aria-label={`${e.standard.name} ${e.standard.version}`}
              />
            </li>
          ))}
          {orgView.length === 0 && <li className="py-3 text-sm text-slate-400">No standards are available yet.</li>}
        </ul>
      </Card>

      {canEditInstance && instanceSlugs && (
        <Card title="Instance default" subtitle="Used by organizations that have not set their own value. Instance administrators only.">
          <ul className="divide-y divide-slate-700">
            {orgView.map((e) => (
              <li key={e.standard.slug} className="flex items-center justify-between py-3">
                <span className="text-sm text-white">
                  {e.standard.name} <span className="text-slate-400">{e.standard.version}</span>
                </span>
                <Toggle
                  checked={instanceSlugs.includes(e.standard.slug)}
                  disabled={busy}
                  onChange={(v) => toggleInstance(e.standard.slug, v)}
                  aria-label={`Instance default: ${e.standard.name} ${e.standard.version}`}
                />
              </li>
            ))}
          </ul>
        </Card>
      )}

      <Card title="Repository overrides" subtitle="An override here wins over the organization setting for that repository only.">
        <div className="grid gap-3 sm:grid-cols-2">
          <input
            className="rounded-md bg-slate-800 border border-slate-600 px-3 py-2 text-sm text-white"
            placeholder="Search repositories…"
            value={repoSearch}
            onChange={(ev) => setRepoSearch(ev.target.value)}
            aria-label="Search repositories"
          />
          <Select
            aria-label="Repository"
            value={repoId ? String(repoId) : ''}
            onChange={(ev) => ev.target.value && loadRepo(Number(ev.target.value))}
            options={[{ value: '', label: 'Select a repository…' }, ...repos.map((r) => ({ value: String(r.id), label: r.full_name }))]}
          />
        </div>

        {repoId && (
          <p className="mt-3 text-sm">
            <Link to={`/explore/repositories/${repoId}/settings#security-standards`} className="text-blue-400 hover:text-blue-300">
              Open {repos.find((r) => r.id === repoId)?.full_name ?? 'repository'} settings →
            </Link>
          </p>
        )}
        {repoId && !repoView && <div className="flex justify-center py-6"><Spinner /></div>}
        {repoView && (
          <ul className="divide-y divide-slate-700 mt-4">
            {repoView.map((e) => (
              <li key={e.standard.id} className="flex items-center justify-between py-3 gap-4">
                <div>
                  <div className="text-sm text-white">
                    {e.standard.name} <span className="text-slate-400">{e.standard.version}</span>
                  </div>

                </div>
                <div className="w-40">
                  <Select
                    aria-label={`Override ${e.standard.name} ${e.standard.version}`}
                    value={repoModeOf(e)}
                    disabled={!canEdit || busy}
                    onChange={(ev) => setRepoMode(e, ev.target.value as RepoMode)}
                    options={[
                      { value: 'inherit', label: `Inherit (${orgView.find((o) => o.standard.id === e.standard.id)?.enabled ? 'on' : 'off'})` },
                      { value: 'enabled', label: 'Always on' },
                      { value: 'disabled', label: 'Always off' },
                    ]}
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {inspectId !== null && <StandardRulesDialog standardId={inspectId} onClose={() => setInspectId(null)} />}
    </div>
  );
};

export default SecurityStandardsTab;
