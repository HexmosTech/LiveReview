import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Alert, Button, Select, Spinner, Toggle } from '../UIPrimitives';
import { useOrgContext } from '../../hooks/useOrgContext';
import { notify } from '../../utils/notify';
import { Repository } from '../../types/explore';
import { bestMatch } from '../../utils/fuzzyMatch';
import {
  SentryOrgConfig,
  SentryProjectLink,
  SentrySignalsPage,
  getSentryConfig,
  getSentryRepoSignals,
  putSentryProjectLink,
  deleteSentryProjectLink,
  triggerSentryBackfill,
} from '../../api/sentryIntegration';

const POLL_INTERVAL_MS = 5000;
const PER_PAGE = 20;

const RepoSentrySection: React.FC<{ repo: Repository }> = ({ repo }) => {
  const { currentOrg } = useOrgContext();
  const [config, setConfig] = useState<SentryOrgConfig | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectSaving, setSelectSaving] = useState(false);
  const [toggleBusy, setToggleBusy] = useState(false);
  const [triggering, setTriggering] = useState(false);
  const [signals, setSignals] = useState<SentrySignalsPage | null>(null);
  const [signalsPage, setSignalsPage] = useState(1);
  const [signalsLoading, setSignalsLoading] = useState(false);
  const pollTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const link: SentryProjectLink | undefined = config?.sentry_project_links?.find(
    (l) => l.repository_id === repo.id,
  );

  const load = useCallback(async () => {
    if (!currentOrg) return;
    try {
      const response = await getSentryConfig(currentOrg.id);
      setConfig(response);
      setError('');
    } catch (e: any) {
      setError(e?.message || 'Failed to load Sentry configuration');
    } finally {
      setLoading(false);
    }
  }, [currentOrg?.id]);

  useEffect(() => {
    load();
  }, [load]);

  // Poll while a backfill is running for this repo's link, stop otherwise. Also listen for the
  // `sentry-backfill-finished` event (dispatched below, and potentially by other components such
  // as IntegrationsTab) so both stay in sync without both polling in lockstep.
  useEffect(() => {
    const clearTimer = () => {
      if (pollTimer.current) {
        clearTimeout(pollTimer.current);
        pollTimer.current = null;
      }
    };
    if (link?.backfill_status === 'running') {
      pollTimer.current = setTimeout(load, POLL_INTERVAL_MS);
    } else {
      clearTimer();
    }
    return clearTimer;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [link?.backfill_status, load]);

  const prevStatusRef = useRef<SentryProjectLink['backfill_status'] | undefined>(undefined);
  useEffect(() => {
    const prev = prevStatusRef.current;
    if (prev === 'running' && link?.backfill_status === 'done') {
      notify.success(
        `Sentry import finished: ${link.events_imported} issue${link.events_imported === 1 ? '' : 's'} imported, ${link.prs_matched} PR${link.prs_matched === 1 ? '' : 's'} matched.`,
      );
      window.dispatchEvent(new Event('sentry-backfill-finished'));
    }
    prevStatusRef.current = link?.backfill_status;
  }, [link?.backfill_status, link?.events_imported, link?.prs_matched]);

  useEffect(() => {
    const onBackfillFinished = () => load();
    window.addEventListener('sentry-backfill-finished', onBackfillFinished);
    return () => window.removeEventListener('sentry-backfill-finished', onBackfillFinished);
  }, [load]);

  // Suggested project while this repo has no mapping yet, matched against both the project
  // slug and name (whichever scores higher) once the project list has loaded.
  const suggestion = !link?.sentry_project_slug && config?.sentry_projects?.length
    ? bestMatch(repo.name, config.sentry_projects, (p) => p.slug) ||
      bestMatch(repo.name, config.sentry_projects, (p) => p.name)
    : null;

  const loadSignals = useCallback(async (page: number) => {
    if (!currentOrg || !link?.sentry_project_slug) return;
    setSignalsLoading(true);
    try {
      const response = await getSentryRepoSignals(currentOrg.id, repo.id, page, PER_PAGE);
      setSignals(response);
      setSignalsPage(page);
    } catch {
      // Non-fatal: leave the previous page of signals (if any) in place.
    } finally {
      setSignalsLoading(false);
    }
  }, [currentOrg?.id, repo.id, link?.sentry_project_slug]);

  useEffect(() => {
    if (link?.sentry_project_slug) {
      loadSignals(1);
    } else {
      setSignals(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [link?.sentry_project_slug]);

  const onProjectChange = async (slug: string) => {
    if (!currentOrg) return;
    setSelectSaving(true);
    setError('');
    try {
      if (slug) {
        await putSentryProjectLink(currentOrg.id, repo.id, { sentry_project_slug: slug });
      } else {
        await deleteSentryProjectLink(currentOrg.id, repo.id);
      }
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to update the Sentry project mapping');
    } finally {
      setSelectSaving(false);
    }
  };

  const onToggle = async (enabled: boolean) => {
    if (!currentOrg) return;
    setToggleBusy(true);
    try {
      await putSentryProjectLink(currentOrg.id, repo.id, {
        sentry_project_slug: link?.sentry_project_slug ?? null,
        enabled,
      });
      await load();
    } catch {
      notify.error(`Failed to update Sentry status for ${repo.full_name}`);
    } finally {
      setToggleBusy(false);
    }
  };

  const onImportHistory = async () => {
    if (!currentOrg) return;
    setTriggering(true);
    setError('');
    try {
      await triggerSentryBackfill(currentOrg.id, repo.id);
      await load();
    } catch (e: any) {
      setError(e?.message || 'Failed to start the Sentry import');
    } finally {
      setTriggering(false);
    }
  };

  if (loading) {
    return <div className="flex justify-center py-16"><Spinner /></div>;
  }

  if (!config?.configured) {
    return (
      <div className="p-6 space-y-3">
        <h2 className="text-lg font-semibold text-white">Sentry</h2>
        <Alert variant="info">
          Sentry isn't connected for this organization yet. Connect it under{' '}
          <Link to="/settings#integrations" className="font-semibold text-blue-400 hover:text-blue-300">
            Settings → Integrations
          </Link>{' '}
          to map this repository to a Sentry project.
        </Alert>
      </div>
    );
  }

  const projectOptions = [
    { value: '', label: 'Unmapped' },
    ...(config.sentry_projects || []).map((p) => ({ value: p.slug, label: p.name || p.slug })),
  ];

  const hasFixability = (signals?.rows || []).some((r) => r.seer_fixability != null);

  return (
    <div className="p-6 space-y-6">
      <div>
        <h2 className="text-lg font-semibold text-white">Sentry</h2>
        <p className="text-sm text-slate-400">Map this repository to a Sentry project to feed production error outcomes into the risk model.</p>
      </div>

      {error && <Alert variant="error">{error}</Alert>}

      <div>
        <label className="block text-sm font-medium text-slate-300 mb-1">Sentry project</label>
        <div className="flex items-center gap-3 max-w-sm">
          <Select
            value={link?.sentry_project_slug || ''}
            onChange={(e) => onProjectChange(e.target.value)}
            disabled={selectSaving}
            options={projectOptions}
          />
          {selectSaving && <Spinner size="sm" />}
        </div>
        {suggestion && (
          <p className="mt-1 text-xs text-slate-500">
            Suggested match: <button type="button" className="text-blue-400 hover:text-blue-300 underline" onClick={() => onProjectChange(suggestion.slug)}>{suggestion.name || suggestion.slug}</button>
          </p>
        )}
      </div>

      <div>
        <div className="flex items-center gap-3">
          <Toggle checked={!!link?.enabled} onChange={onToggle} isLoading={toggleBusy} disabled={!link?.sentry_project_slug} aria-label="Enable Sentry signals for this repository" />
          <span className="text-sm text-slate-200">{link?.enabled ? 'Enabled' : 'Paused'}</span>
        </div>
        <p className="mt-1 text-xs text-slate-500">
          Pausing stops new signals from this repo. Signals already learned from it remain part of the risk model.
        </p>
      </div>

      {link?.sentry_project_slug && (
        <div>
          {link.backfill_status === 'running' ? (
            <div className="flex items-center gap-2 text-sm text-slate-300">
              <Spinner size="sm" />
              <span>Importing last 90 days… {link.events_imported} issue{link.events_imported === 1 ? '' : 's'} processed</span>
            </div>
          ) : (
            <Button size="sm" variant="outline" onClick={onImportHistory} disabled={triggering} isLoading={triggering}>
              Import history
            </Button>
          )}
          {link.backfill_status === 'error' && link.backfill_error && (
            <p className="mt-1 text-xs text-red-400">{link.backfill_error}</p>
          )}
          {link.backfill_status === 'done' && (
            <p className="mt-1 text-xs text-slate-500">
              Last import: {link.events_imported} issue{link.events_imported === 1 ? '' : 's'} imported, {link.prs_matched} PR{link.prs_matched === 1 ? '' : 's'} matched.
            </p>
          )}
        </div>
      )}

      {link?.sentry_project_slug && signals && (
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
                      <th className="py-2 pr-3">File</th>
                      <th className="py-2 pr-3">Function</th>
                      <th className="py-2 pr-3">Errors</th>
                      <th className="py-2 pr-3">Blast radius</th>
                      {hasFixability && <th className="py-2 pr-3">Seer fixability</th>}
                      <th className="py-2 pr-3">Issue</th>
                    </tr>
                  </thead>
                  <tbody>
                    {signals.rows.map((row, i) => (
                      <tr key={`${row.file_path}-${i}`} className="border-b border-slate-800 last:border-0">
                        <td className="py-2 pr-3 font-mono text-slate-300 truncate max-w-xs" title={row.file_path}>{row.file_path}</td>
                        <td className="py-2 pr-3 text-slate-400">{row.function_name || '-'}</td>
                        <td className="py-2 pr-3 text-white">{row.error_count}</td>
                        <td className="py-2 pr-3 text-white">{row.blast_radius}</td>
                        {hasFixability && (
                          <td className="py-2 pr-3 text-slate-300">
                            {row.seer_fixability != null ? `${Math.round(row.seer_fixability * 100)}%` : '-'}
                          </td>
                        )}
                        <td className="py-2 pr-3">
                          {row.sentry_issue_url ? (
                            <a href={row.sentry_issue_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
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
                      <th className="py-2 pr-3">Issue</th>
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
                        <td className="py-2 pr-3">
                          {o.sentry_issue_url ? (
                            <a href={o.sentry_issue_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
                          ) : '-'}
                        </td>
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

export default RepoSentrySection;
