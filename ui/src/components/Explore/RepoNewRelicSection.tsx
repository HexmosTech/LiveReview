import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Alert, Button, Select, Spinner, Toggle } from '../UIPrimitives';
import { useOrgContext } from '../../hooks/useOrgContext';
import { notify } from '../../utils/notify';
import { Repository } from '../../types/explore';
import {
  NewRelicOrgConfig,
  NewRelicEntityLink,
  NewRelicSignalsPage,
  getNewRelicConfig,
  listNewRelicEntityLinks,
  putNewRelicEntityLink,
  deleteNewRelicEntityLink,
  triggerNewRelicBackfill,
  getNewRelicRepoSignals,
} from '../../api/newrelicIntegration';

const POLL_INTERVAL_MS = 5000;
const PER_PAGE = 20;

const MATCH_METHOD_LABEL: Record<NewRelicEntityLink['match_method'], string> = {
  tag_match: 'Auto-linked (tag match)',
  deploy_match: 'Auto-linked (deploy match)',
  manual: 'Manually linked',
};

// Unlike Sentry's single project-per-repo link, a repo can have several linked New Relic
// entities (an APM service AND its Kubernetes workload AND a Browser app, for example) - and
// most should already be linked by the time anyone looks here, via the server-side discovery
// sweep's tag-match/deploy-match tiers (internal/newrelicintegration/sync.go). This view lists
// whatever's linked (showing which tier created each link) plus a manual "link another entity"
// fallback for whatever the sweep couldn't resolve on its own.
const RepoNewRelicSection: React.FC<{ repo: Repository }> = ({ repo }) => {
  const { currentOrg } = useOrgContext();
  const [config, setConfig] = useState<NewRelicOrgConfig | null>(null);
  const [links, setLinks] = useState<NewRelicEntityLink[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toggleBusy, setToggleBusy] = useState<Record<string, boolean>>({});
  const [triggering, setTriggering] = useState<Record<string, boolean>>({});
  const [linkingGuid, setLinkingGuid] = useState('');
  const [linking, setLinking] = useState(false);
  const [signals, setSignals] = useState<NewRelicSignalsPage | null>(null);
  const [signalsPage, setSignalsPage] = useState(1);
  const [signalsLoading, setSignalsLoading] = useState(false);
  const pollTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const load = useCallback(async () => {
    if (!currentOrg) return;
    try {
      const [cfg, linkResp] = await Promise.all([
        getNewRelicConfig(currentOrg.id),
        listNewRelicEntityLinks(currentOrg.id, repo.id),
      ]);
      setConfig(cfg);
      setLinks(linkResp.entity_links || []);
      setError('');
    } catch (e: any) {
      setError(e?.message || 'Failed to load New Relic configuration');
    } finally {
      setLoading(false);
    }
  }, [currentOrg?.id, repo.id]);

  useEffect(() => {
    load();
  }, [load]);

  const anyRunning = links.some((l) => l.backfill_status === 'running');
  useEffect(() => {
    const clearTimer = () => {
      if (pollTimer.current) {
        clearTimeout(pollTimer.current);
        pollTimer.current = null;
      }
    };
    if (anyRunning) {
      pollTimer.current = setTimeout(load, POLL_INTERVAL_MS);
    } else {
      clearTimer();
    }
    return clearTimer;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [anyRunning, load]);

  const loadSignals = useCallback(async (page: number) => {
    if (!currentOrg || links.length === 0) return;
    setSignalsLoading(true);
    try {
      const response = await getNewRelicRepoSignals(currentOrg.id, repo.id, page, PER_PAGE);
      setSignals(response);
      setSignalsPage(page);
    } catch {
      // Non-fatal: leave the previous page of signals (if any) in place.
    } finally {
      setSignalsLoading(false);
    }
  }, [currentOrg?.id, repo.id, links.length]);

  useEffect(() => {
    if (links.length > 0) {
      loadSignals(1);
    } else {
      setSignals(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [links.length]);

  const onToggle = async (link: NewRelicEntityLink, enabled: boolean) => {
    if (!currentOrg) return;
    setToggleBusy((prev) => ({ ...prev, [link.entity_guid]: true }));
    try {
      await putNewRelicEntityLink(currentOrg.id, repo.id, {
        entity_guid: link.entity_guid,
        entity_name: link.entity_name,
        entity_type: link.entity_type,
        enabled,
      });
      await load();
    } catch {
      notify.error(`Failed to update New Relic status for ${link.entity_name}`);
    } finally {
      setToggleBusy((prev) => ({ ...prev, [link.entity_guid]: false }));
    }
  };

  const onUnlink = async (link: NewRelicEntityLink) => {
    if (!currentOrg) return;
    try {
      await deleteNewRelicEntityLink(currentOrg.id, repo.id, link.entity_guid);
      await load();
    } catch {
      notify.error(`Failed to unlink ${link.entity_name}`);
    }
  };

  const onImportHistory = async (link: NewRelicEntityLink) => {
    if (!currentOrg) return;
    setTriggering((prev) => ({ ...prev, [link.entity_guid]: true }));
    setError('');
    try {
      await triggerNewRelicBackfill(currentOrg.id, repo.id, link.entity_guid);
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to start the New Relic import');
    } finally {
      setTriggering((prev) => ({ ...prev, [link.entity_guid]: false }));
    }
  };

  const onLinkEntity = async () => {
    if (!currentOrg || !linkingGuid) return;
    const entity = (config?.newrelic_entities || []).find((e) => e.guid === linkingGuid);
    if (!entity) return;
    setLinking(true);
    setError('');
    try {
      await putNewRelicEntityLink(currentOrg.id, repo.id, {
        entity_guid: entity.guid,
        entity_name: entity.name,
        entity_type: entity.type as NewRelicEntityLink['entity_type'],
      });
      setLinkingGuid('');
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to link this entity');
    } finally {
      setLinking(false);
    }
  };

  if (loading) {
    return <div className="flex justify-center py-16"><Spinner /></div>;
  }

  if (!config?.configured) {
    return (
      <div className="p-6 space-y-3">
        <h2 className="text-lg font-semibold text-white">New Relic</h2>
        <Alert variant="info">
          New Relic isn't connected for this organization yet. Connect it under{' '}
          <Link to="/settings#integrations" className="font-semibold text-blue-400 hover:text-blue-300">
            Settings → Integrations
          </Link>{' '}
          to link New Relic entities to this repository.
        </Alert>
      </div>
    );
  }

  const linkedGuids = new Set(links.map((l) => l.entity_guid));
  const unlinkedEntities = (config.newrelic_entities || []).filter((e) => !linkedGuids.has(e.guid));
  const entityOptions = [
    { value: '', label: 'Select an entity to link...' },
    ...unlinkedEntities.map((e) => ({ value: e.guid, label: `${e.name} (${e.type})` })),
  ];

  return (
    <div className="p-6 space-y-6">
      <div>
        <h2 className="text-lg font-semibold text-white">New Relic</h2>
        <p className="text-sm text-slate-400">
          Entities linked to this repository feed production signals into the risk model. Most link themselves automatically on sync (tag match, then deploy-marker commit match); use the picker below only for whatever that couldn't resolve.
        </p>
      </div>

      {error && <Alert variant="error">{error}</Alert>}

      {links.length === 0 ? (
        <p className="text-sm text-slate-400">No New Relic entities linked to this repository yet.</p>
      ) : (
        <div className="space-y-4">
          {links.map((link) => (
            <div key={link.entity_guid} className="rounded-lg border border-slate-700 p-4">
              <div className="flex items-center justify-between flex-wrap gap-2">
                <div>
                  <span className="text-sm font-medium text-white">{link.entity_name}</span>
                  <span className="ml-2 text-xs text-slate-500">{link.entity_type}</span>
                  <p className="mt-0.5 text-xs text-slate-500">{MATCH_METHOD_LABEL[link.match_method]}</p>
                </div>
                <div className="flex items-center gap-3">
                  <Toggle
                    checked={link.enabled}
                    onChange={(enabled) => onToggle(link, enabled)}
                    isLoading={toggleBusy[link.entity_guid]}
                    aria-label={`Enable New Relic signals for ${link.entity_name}`}
                  />
                  <span className="text-sm text-slate-200">{link.enabled ? 'Enabled' : 'Paused'}</span>
                  <Button size="sm" variant="ghost" onClick={() => onUnlink(link)}>Unlink</Button>
                </div>
              </div>

              <div className="mt-3">
                {link.backfill_status === 'running' ? (
                  <div className="flex items-center gap-2 text-sm text-slate-300">
                    <Spinner size="sm" />
                    <span>Importing… {link.events_imported} event{link.events_imported === 1 ? '' : 's'} processed</span>
                  </div>
                ) : (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => onImportHistory(link)}
                    disabled={triggering[link.entity_guid]}
                    isLoading={triggering[link.entity_guid]}
                  >
                    Import history
                  </Button>
                )}
                {link.backfill_status === 'error' && link.backfill_error && (
                  <p className="mt-1 text-xs text-red-400">{link.backfill_error}</p>
                )}
                {link.backfill_status === 'done' && (
                  <p className="mt-1 text-xs text-slate-500">
                    Last import: {link.events_imported} event{link.events_imported === 1 ? '' : 's'} imported, {link.prs_matched} PR{link.prs_matched === 1 ? '' : 's'} matched.
                  </p>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      {unlinkedEntities.length > 0 && (
        <div>
          <label className="block text-sm font-medium text-slate-300 mb-1">Link another entity</label>
          <div className="flex items-center gap-3 max-w-md">
            <Select value={linkingGuid} onChange={(e) => setLinkingGuid(e.target.value)} options={entityOptions} />
            <Button size="sm" variant="outline" onClick={onLinkEntity} disabled={!linkingGuid || linking} isLoading={linking}>
              Link
            </Button>
          </div>
        </div>
      )}

      {links.length > 0 && signals && (
        <div className="space-y-6">
          <div>
            <h3 className="text-sm font-semibold text-white mb-2">Imported signals</h3>
            {signals.rows.length === 0 ? (
              <p className="text-sm text-slate-400">No signals imported yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                      <th className="py-2 pr-3">Entity</th>
                      <th className="py-2 pr-3">Signal</th>
                      <th className="py-2 pr-3">File</th>
                      <th className="py-2 pr-3">Value</th>
                      <th className="py-2 pr-3">Events</th>
                      <th className="py-2 pr-3">Detail</th>
                    </tr>
                  </thead>
                  <tbody>
                    {signals.rows.map((row, i) => (
                      <tr key={`${row.entity_guid}-${row.signal_type}-${i}`} className="border-b border-slate-800 last:border-0">
                        <td className="py-2 pr-3 text-slate-300">{row.entity_type}</td>
                        <td className="py-2 pr-3 text-slate-300">{row.signal_type}</td>
                        <td className="py-2 pr-3 font-mono text-slate-400 truncate max-w-xs" title={row.file_path}>{row.file_path || '-'}</td>
                        <td className="py-2 pr-3 text-white">{row.value}</td>
                        <td className="py-2 pr-3 text-white">{row.event_count}</td>
                        <td className="py-2 pr-3">
                          {row.detail_url ? (
                            <a href={row.detail_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
                          ) : '-'}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {signals.total > PER_PAGE && (
              <div className="flex items-center justify-between mt-3 text-xs text-slate-400">
                <Button size="sm" variant="ghost" disabled={signalsLoading || signalsPage <= 1} onClick={() => loadSignals(signalsPage - 1)}>Previous</Button>
                <span>Page {signalsPage} of {Math.max(1, Math.ceil(signals.total / PER_PAGE))}</span>
                <Button size="sm" variant="ghost" disabled={signalsLoading || signalsPage * PER_PAGE >= signals.total} onClick={() => loadSignals(signalsPage + 1)}>Next</Button>
              </div>
            )}
          </div>

          <div>
            <h3 className="text-sm font-semibold text-white mb-2">PR outcomes</h3>
            {signals.outcomes.length === 0 ? (
              <p className="text-sm text-slate-400">No PR outcomes recorded yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                      <th className="py-2 pr-3">PR</th>
                      <th className="py-2 pr-3">Outcome</th>
                      <th className="py-2 pr-3">Reason</th>
                      <th className="py-2 pr-3">When</th>
                    </tr>
                  </thead>
                  <tbody>
                    {signals.outcomes.map((o, i) => (
                      <tr key={`${o.review_id}-${i}`} className="border-b border-slate-800 last:border-0">
                        <td className="py-2 pr-3">
                          <Link to={`/reviews/${o.review_id}`} className="text-blue-400 hover:text-blue-300 underline">#{o.review_id}</Link>
                        </td>
                        <td className="py-2 pr-3 text-slate-300">{o.outcome_type}</td>
                        <td className="py-2 pr-3 text-slate-400 truncate max-w-xs" title={o.reason}>{o.reason}</td>
                        <td className="py-2 pr-3 text-slate-400">{new Date(o.created_at).toLocaleString()}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
};

export default RepoNewRelicSection;
