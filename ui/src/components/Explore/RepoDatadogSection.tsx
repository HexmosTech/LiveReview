import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Alert, Button, Input, Spinner, Toggle } from '../UIPrimitives';
import { useOrgContext } from '../../hooks/useOrgContext';
import { notify } from '../../utils/notify';
import { Repository } from '../../types/explore';
import { canAutoMap, MatchConfidence, suggestServicesForRepo } from '../../utils/datadogMatch';
import {
  DatadogOrgConfig,
  DatadogServiceLink,
  DatadogSignalsPage,
  getDatadogConfig,
  listDatadogServiceLinks,
  putDatadogServiceLink,
  deleteDatadogServiceLink,
  triggerDatadogBackfill,
  getDatadogRepoSignals,
} from '../../api/datadogIntegration';

const POLL_INTERVAL_MS = 5000;
const PER_PAGE = 20;

const MATCH_METHOD_LABEL: Record<DatadogServiceLink['match_method'], string> = {
  tag_match: 'Auto-linked (service-name match)',
  deploy_match: 'Auto-linked (deploy match)',
  manual: 'Manually linked',
  fuzzy_match: 'Auto-linked (name similarity)',
};

const CONFIDENCE_BADGE: Record<MatchConfidence, string> = {
  high: 'border-emerald-700/50 bg-emerald-900/30 text-emerald-300',
  medium: 'border-amber-700/50 bg-amber-900/20 text-amber-300',
  low: 'border-slate-600 bg-slate-800 text-slate-400',
};

const CORRELATION_BADGE: Record<string, string> = {
  file: 'bg-emerald-900/40 text-emerald-300 border-emerald-700/50',
  service: 'bg-amber-900/30 text-amber-300 border-amber-700/50',
  dependency: 'bg-slate-800 text-slate-300 border-slate-600',
};

const CORRELATION_LABEL: Record<string, string> = {
  file: 'Exact file',
  service: 'Service-level',
  dependency: 'Dependency',
};

// A repository commonly owns several Datadog services (API, worker, cache),
// and one service can be linked to several repositories (a shared service, or
// one split across repos). Most links are created automatically by the
// server-side discovery sweep (service-name match, then deploy-marker commit
// match); the picker here is the manual fallback.
const RepoDatadogSection: React.FC<{ repo: Repository }> = ({ repo }) => {
  const { currentOrg } = useOrgContext();
  const [config, setConfig] = useState<DatadogOrgConfig | null>(null);
  const [links, setLinks] = useState<DatadogServiceLink[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toggleBusy, setToggleBusy] = useState<Record<string, boolean>>({});
  const [triggering, setTriggering] = useState<Record<string, boolean>>({});
  const [linkingName, setLinkingName] = useState('');
  const [linking, setLinking] = useState(false);
  const [suggestionBusy, setSuggestionBusy] = useState<Record<string, boolean>>({});
  const [bulkLinking, setBulkLinking] = useState(false);
  const [signals, setSignals] = useState<DatadogSignalsPage | null>(null);
  const [signalsPage, setSignalsPage] = useState(1);
  const [signalsLoading, setSignalsLoading] = useState(false);
  const pollTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const linkKey = (l: DatadogServiceLink) => `${l.service_name}:${l.environment}`;

  const load = useCallback(async () => {
    if (!currentOrg) return;
    try {
      const [cfg, linkResp] = await Promise.all([
        getDatadogConfig(currentOrg.id),
        listDatadogServiceLinks(currentOrg.id, repo.id),
      ]);
      setConfig(cfg);
      setLinks(linkResp.service_links || []);
      setError('');
    } catch (e: any) {
      setError(e?.message || 'Failed to load Datadog configuration');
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
      const response = await getDatadogRepoSignals(currentOrg.id, repo.id, page, PER_PAGE);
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

  const onToggle = async (link: DatadogServiceLink, enabled: boolean) => {
    if (!currentOrg) return;
    setToggleBusy((prev) => ({ ...prev, [linkKey(link)]: true }));
    try {
      await putDatadogServiceLink(currentOrg.id, repo.id, {
        service_name: link.service_name,
        environment: link.environment,
        enabled,
      });
      await load();
    } catch {
      notify.error(`Failed to update Datadog status for ${link.service_name}`);
    } finally {
      setToggleBusy((prev) => ({ ...prev, [linkKey(link)]: false }));
    }
  };

  const onUnlink = async (link: DatadogServiceLink) => {
    if (!currentOrg) return;
    try {
      await deleteDatadogServiceLink(currentOrg.id, repo.id, link.service_name, link.environment);
      await load();
    } catch {
      notify.error(`Failed to unlink ${link.service_name}`);
    }
  };

  const onImportHistory = async (link: DatadogServiceLink) => {
    if (!currentOrg) return;
    setTriggering((prev) => ({ ...prev, [linkKey(link)]: true }));
    setError('');
    try {
      await triggerDatadogBackfill(currentOrg.id, repo.id, link.service_name, link.environment);
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to start the Datadog import');
    } finally {
      setTriggering((prev) => ({ ...prev, [linkKey(link)]: false }));
    }
  };

  const onLinkService = async () => {
    if (!currentOrg || !linkingName) return;
    setLinking(true);
    setError('');
    try {
      await putDatadogServiceLink(currentOrg.id, repo.id, { service_name: linkingName, environment: 'prod' });
      setLinkingName('');
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to link this service');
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
        <h2 className="text-lg font-semibold text-white">Datadog</h2>
        <Alert variant="info">
          Datadog isn't connected for this organization yet. Connect it under{' '}
          <Link to="/settings?section=datadog#integrations" className="font-semibold text-blue-400 hover:text-blue-300">
            Settings → Integrations
          </Link>{' '}
          to link Datadog services to this repository.
        </Alert>
      </div>
    );
  }

  const linkedKeys = new Set(links.map(linkKey));
  // config.service_links is the org-wide mapping. A Datadog service can
  // legitimately be linked to more than one repository (service definitions
  // support a list of repos, and a shared service can be emitted from several
  // repos), so only hide services already linked to *this* repository.
  const unlinkedServices = (config.datadog_services || []).filter(
    (name) => !linkedKeys.has(`${name}:prod`),
  );
  const suggestions = suggestServicesForRepo(repo, unlinkedServices);
  const autoLinkable = suggestions.filter(canAutoMap);

  const onLinkSuggested = async (serviceName: string, confidence: MatchConfidence) => {
    if (!currentOrg) return;
    setSuggestionBusy((prev) => ({ ...prev, [serviceName]: true }));
    setError('');
    try {
      await putDatadogServiceLink(currentOrg.id, repo.id, {
        service_name: serviceName,
        environment: 'prod',
        match_method: confidence === 'high' ? 'tag_match' : 'fuzzy_match',
      });
      await load();
    } catch (e: any) {
      setError(e?.message || `Failed to link ${serviceName}`);
    } finally {
      setSuggestionBusy((prev) => ({ ...prev, [serviceName]: false }));
    }
  };

  const onLinkAllSuggestions = async () => {
    if (!currentOrg || autoLinkable.length === 0) return;
    setBulkLinking(true);
    setError('');
    try {
      await Promise.all(
        autoLinkable.map((s) =>
          putDatadogServiceLink(currentOrg.id, repo.id, {
            service_name: s.service,
            environment: 'prod',
            match_method: s.confidence === 'high' ? 'tag_match' : 'fuzzy_match',
          }),
        ),
      );
      await load();
      notify.success(`Linked ${autoLinkable.length} service${autoLinkable.length === 1 ? '' : 's'} to this repository.`);
    } catch (e: any) {
      setError(e?.message || 'Failed to link the suggested services');
    } finally {
      setBulkLinking(false);
    }
  };

  return (
    <div className="p-6 space-y-6">
      <div>
        <h2 className="text-lg font-semibold text-white">Datadog</h2>
        <p className="text-sm text-slate-400">
          Service links feed production signals into the risk model. Every signal carries an explicit
          correlation level: only <span className="text-emerald-300">exact-file</span> evidence is ever attached to a
          changed line; <span className="text-amber-300">service-level</span> and{' '}
          <span className="text-slate-300">dependency</span> evidence stays context.
        </p>
      </div>

      {error && <Alert variant="error">{error}</Alert>}

      {suggestions.length > 0 && (
        <div className="overflow-hidden rounded-lg border border-slate-700">
          <div className="flex items-center justify-between gap-2 border-b border-slate-700 bg-slate-800/40 px-4 py-2.5">
            <div>
              <h3 className="text-sm font-semibold text-white">Suggested services</h3>
              <p className="text-xs text-slate-500">
                Matched by name — confirm to link. Nothing is linked without a click; a service can also stay
                linked to another repository.
              </p>
            </div>
            {autoLinkable.length > 0 && (
              <Button
                size="sm"
                variant="primary"
                onClick={onLinkAllSuggestions}
                isLoading={bulkLinking}
                disabled={bulkLinking}
              >
                Link all {autoLinkable.length}
              </Button>
            )}
          </div>
          <ul className="divide-y divide-slate-800">
            {suggestions.map((s) => (
              <li key={s.service} className="flex items-center justify-between gap-3 px-4 py-2.5">
                <div className="min-w-0">
                  <span className="text-sm font-mono text-slate-200">{s.service}</span>
                  <span className="ml-2 text-xs text-slate-500">{s.reason}</span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <span className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${CONFIDENCE_BADGE[s.confidence]}`}>
                    {s.confidence}
                  </span>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => onLinkSuggested(s.service, s.confidence)}
                    isLoading={suggestionBusy[s.service]}
                    disabled={suggestionBusy[s.service]}
                  >
                    Link
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </div>
      )}

      {links.length === 0 ? (
        <p className="text-sm text-slate-400">No Datadog services linked to this repository yet.</p>
      ) : (
        <div className="space-y-4">
          {links.map((link) => (
            <div key={linkKey(link)} className="rounded-lg border border-slate-700 p-4">
              <div className="flex items-center justify-between flex-wrap gap-2">
                <div>
                  <span className="text-sm font-medium text-white">{link.service_name}</span>
                  <span className="ml-2 text-xs text-slate-500">{link.environment}</span>
                  <p className="mt-0.5 text-xs text-slate-500">{MATCH_METHOD_LABEL[link.match_method]}</p>
                </div>
                <div className="flex items-center gap-3">
                  <Toggle
                    checked={link.enabled}
                    onChange={(enabled) => onToggle(link, enabled)}
                    isLoading={toggleBusy[linkKey(link)]}
                    aria-label={`Enable Datadog signals for ${link.service_name}`}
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
                    disabled={triggering[linkKey(link)]}
                    isLoading={triggering[linkKey(link)]}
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

      <div>
        <label className="block text-sm font-medium text-slate-300 mb-1">Link another service</label>
        <div className="flex items-center gap-3 max-w-md">
          <Input
            value={linkingName}
            onChange={(e) => setLinkingName(e.target.value)}
            placeholder="Service name, e.g. prodwatch-auth"
            list="repo-datadog-services"
          />
          <datalist id="repo-datadog-services">
            {unlinkedServices.map((name) => (
              <option key={name} value={name} />
            ))}
          </datalist>
          <Button size="sm" variant="outline" onClick={onLinkService} disabled={!linkingName || linking} isLoading={linking}>
            Link
          </Button>
        </div>
      </div>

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
                      <th className="py-2 pr-3">Service</th>
                      <th className="py-2 pr-3">Signal</th>
                      <th className="py-2 pr-3">Correlation</th>
                      <th className="py-2 pr-3">File / peer</th>
                      <th className="py-2 pr-3">Value</th>
                      <th className="py-2 pr-3">Events</th>
                      <th className="py-2 pr-3">Detail</th>
                    </tr>
                  </thead>
                  <tbody>
                    {signals.rows.map((row, i) => (
                      <tr key={`${row.service_name}-${row.signal_type}-${i}`} className="border-b border-slate-800 last:border-0">
                        <td className="py-2 pr-3 text-slate-300">{row.service_name}</td>
                        <td className="py-2 pr-3 text-slate-300">{row.signal_type}</td>
                        <td className="py-2 pr-3">
                          <span className={`inline-block rounded border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${CORRELATION_BADGE[row.correlation_level] || CORRELATION_BADGE.service}`}>
                            {CORRELATION_LABEL[row.correlation_level] || row.correlation_level}
                          </span>
                        </td>
                        <td className="py-2 pr-3 font-mono text-slate-400 truncate max-w-xs" title={row.file_path || row.peer_service}>
                          {row.file_path || (row.peer_service ? `→ ${row.peer_service}` : '-')}
                        </td>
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

export default RepoDatadogSection;
