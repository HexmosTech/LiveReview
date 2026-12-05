import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { Link } from 'react-router-dom';
import { SiDatadog } from 'react-icons/si';
import { LuChevronDown, LuSearch, LuX } from 'react-icons/lu';
import {
  ColumnDef,
  RowSelectionState,
  SortingState,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table';
import { Button, Alert, Select, Spinner, Input, Icons } from './UIPrimitives';
import { ClientTable } from './DataTable/ClientTable';
import { SortIcon, SortableHeaderLabel, HeaderFilterPopover } from './DataTable/HeaderControls';
import { useOrgContext } from '../hooks/useOrgContext';
import useEscapeKey from '../hooks/useEscapeKey';
import { notify } from '../utils/notify';
import {
  DatadogOrgConfig,
  DatadogServiceLink,
  DatadogSignalsPage,
  DatadogSite,
  getDatadogConfig,
  putDatadogConfig,
  testDatadogConfig,
  deleteDatadogConfig,
  syncDatadogNow,
  listAllDatadogServiceLinks,
  putDatadogServiceLink,
  deleteDatadogServiceLink,
  triggerDatadogBackfill,
  getDatadogRepoSignals,
} from '../api/datadogIntegration';
import { getRepositories } from '../api/repositories';
import { Repository } from '../types/explore';
import { bestRepoForService, canAutoMap, suggestServicesForRepo, MatchConfidence } from '../utils/datadogMatch';

const SITE_OPTIONS: { value: DatadogSite; label: string }[] = [
  { value: 'datadoghq.com', label: 'US1 — datadoghq.com' },
  { value: 'datadoghq.eu', label: 'EU — datadoghq.eu' },
  { value: 'us3.datadoghq.com', label: 'US3 — us3.datadoghq.com' },
  { value: 'us5.datadoghq.com', label: 'US5 — us5.datadoghq.com' },
  { value: 'ap1.datadoghq.com', label: 'AP1 — ap1.datadoghq.com' },
];

const siteLabel = (value?: string): string =>
  SITE_OPTIONS.find((option) => option.value === value)?.label || value || 'US1 — datadoghq.com';

// The Datadog web app host matches the API site with an `app.` prefix
// (datadoghq.com -> app.datadoghq.com, datadoghq.eu -> app.datadoghq.eu, ...).
const appBase = (site: DatadogSite): string => `https://app.${site}`;

// Application-key scopes the integration's read paths actually use. Datadog
// checks these on the key owner's role too, so the key alone is not enough.
const REQUIRED_SCOPES: { scope: string; why: string }[] = [
  { scope: 'apm_read', why: 'APM services, spans and service discovery' },
  { scope: 'error_tracking_read', why: 'Error Tracking issues and stack traces' },
  { scope: 'logs_read_data', why: 'Log-based error and latency signals' },
  { scope: 'logs_read_index_data', why: 'Read the indexed logs those queries run against' },
  { scope: 'metrics_read', why: 'Metric metadata' },
  { scope: 'timeseries_query', why: 'Latency and throughput metric values' },
  { scope: 'monitors_read', why: 'Monitor alert state' },
  { scope: 'slos_read', why: 'SLO status and history' },
  { scope: 'incident_read', why: 'Incidents' },
  { scope: 'events_read', why: 'Deployments and other change events' },
];

const CORRELATION_BADGE: Record<string, string> = {
  file: 'border-emerald-700/50 bg-emerald-900/30 text-emerald-300',
  service: 'border-amber-700/50 bg-amber-900/20 text-amber-300',
  dependency: 'border-slate-600 bg-slate-800 text-slate-300',
};

const formatDuration = (ms: number): string => {
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${minutes % 60}m`;
};

const autoMatchTitle = (link: DatadogServiceLink): string | null => {
  switch (link.match_method) {
    case 'tag_match':
      return 'Matched automatically by service name';
    case 'deploy_match':
      return 'Matched automatically by a deploy commit';
    case 'fuzzy_match':
      return 'Auto-mapped by name similarity';
    default:
      return null;
  }
};

// Org-level Datadog connection + org-wide service↔repository mapping. The
// per-repository detail lives in Explore → Repository settings → Datadog.
//
// Mapping is repository-centric like the New Relic tab, not service-centric:
// a repository owns one or more Datadog services (auth, billing, worker), so
// each row is a repository and the services appear as chips inside it. This
// keeps one place to look, sorts mapped repositories first, and lets the
// table search/sort/paginate instead of duplicating a repo name across rows.
const DatadogIntegration: React.FC = () => {
  const { currentOrg } = useOrgContext();
  const [config, setConfig] = useState<DatadogOrgConfig | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [disconnecting, setDisconnecting] = useState(false);
  const [showDisconnect, setShowDisconnect] = useState(false);
  const [purgeOnDisconnect, setPurgeOnDisconnect] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [editMode, setEditMode] = useState(false);

  const [apiKey, setApiKey] = useState('');
  const [appKey, setAppKey] = useState('');
  const [site, setSite] = useState<DatadogSite>('datadoghq.com');

  const [links, setLinks] = useState<DatadogServiceLink[]>([]);
  const [linksLoading, setLinksLoading] = useState(false);
  const [linksError, setLinksError] = useState<string | null>(null);
  const [repos, setRepos] = useState<Repository[]>([]);
  const [reposLoading, setReposLoading] = useState(false);
  const [reposError, setReposError] = useState<string | null>(null);
  const [linkRepoId, setLinkRepoId] = useState('');
  const [linkService, setLinkService] = useState('');
  const [linking, setLinking] = useState(false);
  const [manualOpen, setManualOpen] = useState(false);
  const [detailRepo, setDetailRepo] = useState<Repository | null>(null);
  const [rowBusy, setRowBusy] = useState<Record<number, boolean>>({});
  const [autoMapping, setAutoMapping] = useState(false);

  // Row-level multi-select assign popover (anchored, fixed-positioned so the
  // table's overflow can't clip it) and the bulk-assign dialog for selected rows.
  const [assignTarget, setAssignTarget] = useState<Repository | null>(null);
  const [assignAnchor, setAssignAnchor] = useState<{ top: number; left: number; width: number } | null>(null);
  const [assignSelection, setAssignSelection] = useState<Set<string>>(new Set());
  const [assignBusy, setAssignBusy] = useState(false);
  const [bulkAssignOpen, setBulkAssignOpen] = useState(false);
  const [bulkSelection, setBulkSelection] = useState<Set<string>>(new Set());
  const [bulkBusy, setBulkBusy] = useState(false);

  const [sorting, setSorting] = useState<SortingState>([{ id: 'services', desc: true }]);
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({});
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 });

  useEscapeKey(() => setShowDisconnect(false));
  useEscapeKey(() => setManualOpen(false));
  useEscapeKey(() => {
    setAssignTarget(null);
    setBulkAssignOpen(false);
  });

  // A fixed popover must not outlive the row it was opened from.
  useEffect(() => {
    if (!assignTarget) return;
    const close = () => setAssignTarget(null);
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    return () => {
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
    };
  }, [assignTarget]);

  const linkKey = (l: DatadogServiceLink) => `${l.repository_id}:${l.service_name}:${l.environment}`;

  const loadConfig = useCallback(async () => {
    if (!currentOrg) return;
    setLoading(true);
    setError(null);
    try {
      const response = await getDatadogConfig(currentOrg.id);
      setConfig(response);
      if (response.configured) {
        setSite(response.site || 'datadoghq.com');
      }
    } catch {
      setConfig({ configured: false });
    } finally {
      setLoading(false);
    }
  }, [currentOrg?.id]);

  const loadLinks = useCallback(async () => {
    if (!currentOrg) return;
    setLinksLoading(true);
    setLinksError(null);
    try {
      const response = await listAllDatadogServiceLinks(currentOrg.id);
      setLinks(response.service_links || []);
    } catch (e: any) {
      setLinksError(e?.message || 'Failed to load Datadog service mappings');
    } finally {
      setLinksLoading(false);
    }
  }, [currentOrg?.id]);

  const loadRepos = useCallback(async () => {
    setReposLoading(true);
    setReposError(null);
    try {
      const r = await getRepositories({ page: 1, perPage: 200 });
      setRepos(r.repositories || []);
    } catch (e: any) {
      setReposError(e?.message || 'Failed to load repositories');
    } finally {
      setReposLoading(false);
    }
  }, []);

  useEffect(() => {
    loadConfig();
  }, [loadConfig]);

  useEffect(() => {
    if (config?.configured) {
      loadLinks();
      loadRepos();
    }
  }, [config?.configured, loadLinks, loadRepos]);

  // Poll while any link's backfill is running; progress is written by the
  // backend at each pull stage, so a short interval keeps the bar/ETA moving.
  useEffect(() => {
    if (!links.some((l) => l.backfill_status === 'running')) return;
    const t = setTimeout(loadLinks, 3000);
    return () => clearTimeout(t);
  }, [links, loadLinks]);

  const linksByRepo = useMemo(() => {
    const map = new Map<number, DatadogServiceLink[]>();
    for (const link of links) {
      const existing = map.get(link.repository_id);
      if (existing) existing.push(link);
      else map.set(link.repository_id, [link]);
    }
    return map;
  }, [links]);

  // Datadog does not bind a service to one repository. A service definition
  // can list several repositories (schema v2 `repos`; v2.2/v3 `links` of type
  // `repo`), and a shared service can be emitted by more than one repo. So the
  // UI allows the same service on several repositories - only a service that
  // is already linked to *this* repo is hidden from its own dropdown.
  //
  // globallyUnlinkedServices is a stricter set used only by auto-map: it never
  // duplicates a service across repositories on its own. Linking a shared
  // service to an additional repository stays a manual action.
  const globallyUnlinkedServices = useMemo(() => {
    const linked = new Set(links.map((l) => l.service_name));
    return (config?.datadog_services || []).filter((service) => !linked.has(service));
  }, [config?.datadog_services, links]);

  const discoveredServices = useMemo(() => config?.datadog_services || [], [config?.datadog_services]);

  const selectedRepoIds = useMemo(
    () => Object.keys(rowSelection).filter((id) => rowSelection[id]).map(Number),
    [rowSelection],
  );

  // One confident assignment per globally-unlinked service: each service goes
  // to the repository that matches it best, and a repository can receive
  // several services. Borderline (medium) matches stay as inline suggestions,
  // and a service already linked anywhere is never auto-duplicated.
  const autoMapAssignments = useMemo(() => {
    const pool = selectedRepoIds.length > 0 ? repos.filter((r) => selectedRepoIds.includes(r.id)) : repos;
    const assignments: { repo: Repository; service: string; confidence: MatchConfidence }[] = [];
    for (const service of globallyUnlinkedServices) {
      const best = bestRepoForService(service, pool);
      if (best && canAutoMap(best)) {
        assignments.push({ repo: best.repo, service, confidence: best.confidence });
      }
    }
    return assignments;
  }, [globallyUnlinkedServices, repos, selectedRepoIds]);

  const setRepoBusy = useCallback((repoId: number, busy: boolean) => {
    setRowBusy((prev) => ({ ...prev, [repoId]: busy }));
  }, []);

  const onAddService = useCallback(
    async (repo: Repository, service: string, confidence?: MatchConfidence) => {
      if (!currentOrg) return;
      setRepoBusy(repo.id, true);
      try {
        await putDatadogServiceLink(currentOrg.id, repo.id, {
          service_name: service,
          environment: 'prod',
          match_method: confidence ? (confidence === 'high' ? 'tag_match' : 'fuzzy_match') : 'manual',
        });
        await loadLinks();
      } catch (e: any) {
        notify.error(e?.message || `Failed to link ${service} to ${repo.full_name}`);
      } finally {
        setRepoBusy(repo.id, false);
      }
    },
    [currentOrg, loadLinks, setRepoBusy],
  );

  const onToggleLink = useCallback(
    async (link: DatadogServiceLink, enabled: boolean) => {
      if (!currentOrg) return;
      setRepoBusy(link.repository_id, true);
      try {
        await putDatadogServiceLink(currentOrg.id, link.repository_id, {
          service_name: link.service_name,
          environment: link.environment,
          enabled,
        });
        await loadLinks();
      } catch (e: any) {
        notify.error(e?.message || `Failed to update ${link.service_name}`);
      } finally {
        setRepoBusy(link.repository_id, false);
      }
    },
    [currentOrg, loadLinks, setRepoBusy],
  );

  const onUnlinkLink = useCallback(
    async (link: DatadogServiceLink) => {
      if (!currentOrg) return;
      setRepoBusy(link.repository_id, true);
      try {
        await deleteDatadogServiceLink(currentOrg.id, link.repository_id, link.service_name, link.environment);
        await loadLinks();
      } catch (e: any) {
        notify.error(e?.message || `Failed to unlink ${link.service_name}`);
      } finally {
        setRepoBusy(link.repository_id, false);
      }
    },
    [currentOrg, loadLinks, setRepoBusy],
  );

  const onImportLinks = useCallback(
    async (repo: Repository, targets: DatadogServiceLink[]) => {
      if (!currentOrg) return;
      const runnable = targets.filter((l) => l.backfill_status !== 'running');
      if (runnable.length === 0) return;
      setRepoBusy(repo.id, true);
      try {
        await Promise.all(
          runnable.map((l) => triggerDatadogBackfill(currentOrg.id, l.repository_id, l.service_name, l.environment)),
        );
        await loadLinks();
      } catch (e: any) {
        notify.error(e?.message || `Failed to start the import for ${repo.full_name}`);
      } finally {
        setRepoBusy(repo.id, false);
      }
    },
    [currentOrg, loadLinks, setRepoBusy],
  );

  const onAutoMap = useCallback(async () => {
    if (!currentOrg || autoMapAssignments.length === 0) {
      notify.info('No confident automatic matches found.');
      return;
    }
    setAutoMapping(true);
    try {
      const results = await Promise.allSettled(
        autoMapAssignments.map((a) =>
          putDatadogServiceLink(currentOrg.id, a.repo.id, {
            service_name: a.service,
            environment: 'prod',
            match_method: a.confidence === 'high' ? 'tag_match' : 'fuzzy_match',
          }),
        ),
      );
      const succeeded = results.filter((r) => r.status === 'fulfilled').length;
      await loadLinks();
      setRowSelection({});
      if (succeeded > 0) {
        notify.success(`Linked ${succeeded} service${succeeded === 1 ? '' : 's'} automatically.`);
      }
      if (succeeded < autoMapAssignments.length) {
        notify.error(`${autoMapAssignments.length - succeeded} mapping${autoMapAssignments.length - succeeded === 1 ? '' : 's'} failed.`);
      }
    } finally {
      setAutoMapping(false);
    }
  }, [currentOrg, autoMapAssignments, loadLinks]);

  const suggestionsFor = useCallback(
    (repo: Repository) => {
      const current = linksByRepo.get(repo.id) || [];
      const currentNames = new Set(current.map((link) => link.service_name));
      const candidates = discoveredServices.filter((service) => !currentNames.has(service));
      return new Map(suggestServicesForRepo(repo, candidates).map((s) => [s.service, s]));
    },
    [discoveredServices, linksByRepo],
  );

  const otherRepoLabel = useCallback(
    (repoId: number, service: string): string | undefined => {
      const others = new Set(
        links.filter((link) => link.service_name === service && link.repository_id !== repoId).map((link) => link.repository_id),
      );
      if (others.size === 0) return undefined;
      return `also on ${others.size} other repo${others.size === 1 ? '' : 's'}`;
    },
    [links],
  );

  const openAssign = useCallback(
    (repo: Repository, event: React.MouseEvent<HTMLButtonElement>) => {
      const current = linksByRepo.get(repo.id) || [];
      const width = 360;
      const rect = event.currentTarget.getBoundingClientRect();
      setAssignAnchor({
        left: Math.max(8, Math.min(rect.left, window.innerWidth - width - 8)),
        top: Math.max(8, Math.min(rect.bottom + 6, window.innerHeight - 440)),
        width,
      });
      setAssignSelection(new Set(current.map((link) => link.service_name)));
      setAssignTarget(repo);
    },
    [linksByRepo],
  );

  const applyRowAssign = useCallback(async () => {
    if (!currentOrg || !assignTarget) return;
    const current = linksByRepo.get(assignTarget.id) || [];
    const currentNames = new Set(current.map((link) => link.service_name));
    const suggestions = suggestionsFor(assignTarget);
    const toAdd = [...assignSelection].filter((service) => !currentNames.has(service));
    const toRemove = current.filter((link) => !assignSelection.has(link.service_name));
    if (toAdd.length === 0 && toRemove.length === 0) {
      setAssignTarget(null);
      return;
    }
    setAssignBusy(true);
    try {
      await Promise.all([
        ...toAdd.map((service) =>
          putDatadogServiceLink(currentOrg.id, assignTarget.id, {
            service_name: service,
            environment: 'prod',
            match_method: suggestions.get(service)?.confidence === 'high' ? 'tag_match' : suggestions.has(service) ? 'fuzzy_match' : 'manual',
          }),
        ),
        ...toRemove.map((link) =>
          deleteDatadogServiceLink(currentOrg.id, assignTarget.id, link.service_name, link.environment),
        ),
      ]);
      await loadLinks();
      notify.success(
        `Updated ${assignTarget.full_name}: ${toAdd.length} added, ${toRemove.length} removed.`,
      );
      setAssignTarget(null);
    } catch (e: any) {
      notify.error(e?.message || 'Failed to update the service mapping');
    } finally {
      setAssignBusy(false);
    }
  }, [assignSelection, assignTarget, currentOrg, linksByRepo, loadLinks, suggestionsFor]);

  const applyBulkAssign = useCallback(async () => {
    if (!currentOrg || selectedRepoIds.length === 0 || bulkSelection.size === 0) return;
    setBulkBusy(true);
    try {
      const pairs: { repoId: number; service: string }[] = [];
      for (const service of bulkSelection) {
        for (const repoId of selectedRepoIds) {
          if (!links.some((link) => link.repository_id === repoId && link.service_name === service)) {
            pairs.push({ repoId, service });
          }
        }
      }
      await Promise.all(
        pairs.map((pair) =>
          putDatadogServiceLink(currentOrg.id, pair.repoId, {
            service_name: pair.service,
            environment: 'prod',
            match_method: 'manual',
          }),
        ),
      );
      await loadLinks();
      notify.success(
        `Linked ${pairs.length} service${pairs.length === 1 ? '' : 's'} across ${selectedRepoIds.length} repositor${selectedRepoIds.length === 1 ? 'y' : 'ies'}.`,
      );
      setBulkAssignOpen(false);
      setBulkSelection(new Set());
      setRowSelection({});
    } catch (e: any) {
      notify.error(e?.message || 'Failed to assign services to the selected repositories');
    } finally {
      setBulkBusy(false);
    }
  }, [bulkSelection, currentOrg, links, loadLinks, selectedRepoIds]);

  const onTest = async () => {
    if (!currentOrg) return;
    setTesting(true);
    setError(null);
    setSuccess(null);
    try {
      const result = await testDatadogConfig(currentOrg.id, {
        api_key: apiKey || undefined,
        app_key: appKey || undefined,
        site,
      });
      if (result.success) {
        setSuccess('Connected successfully.');
      } else {
        setError(result.message || 'Connection failed.');
      }
    } catch (e: any) {
      setError(e?.message || 'Connection failed.');
    } finally {
      setTesting(false);
    }
  };

  const onSave = async () => {
    if (!currentOrg) return;
    if (!apiKey) {
      setError('API key is required');
      return;
    }
    if (!appKey) {
      setError('Application key is required');
      return;
    }
    setSaving(true);
    setError(null);
    setSuccess(null);
    try {
      const response = await putDatadogConfig(currentOrg.id, { api_key: apiKey, app_key: appKey, site });
      setConfig(response);
      setLinks(response.service_links || []);
      setApiKey('');
      setAppKey('');
      setEditMode(false);
      setSuccess('Datadog connected. Discovery and first sync completed.');
    } catch (e: any) {
      setError(e?.message || 'Failed to save Datadog credentials');
    } finally {
      setSaving(false);
    }
  };

  const onSync = async () => {
    if (!currentOrg) return;
    setSyncing(true);
    setError(null);
    setSuccess(null);
    try {
      const response = await syncDatadogNow(currentOrg.id);
      setConfig(response);
      setLinks(response.service_links || []);
      const r = response.sync_result;
      setSuccess(
        `Synced ${r?.services_synced ?? 0} service(s), imported ${r?.events_imported ?? 0} event(s), matched ${r?.prs_matched ?? 0} PR(s).`,
      );
    } catch (e: any) {
      setError(e?.message || 'Failed to sync Datadog');
    } finally {
      setSyncing(false);
    }
  };

  const onDisconnect = async () => {
    if (!currentOrg) return;
    setDisconnecting(true);
    try {
      await deleteDatadogConfig(currentOrg.id, purgeOnDisconnect);
      setShowDisconnect(false);
      setPurgeOnDisconnect(false);
      await loadConfig();
      setLinks([]);
    } catch (e: any) {
      notify.error(e?.message || 'Failed to disconnect Datadog');
    } finally {
      setDisconnecting(false);
    }
  };

  const onLink = async () => {
    if (!currentOrg || !linkRepoId || !linkService) return;
    setLinking(true);
    setError(null);
    try {
      await putDatadogServiceLink(currentOrg.id, Number(linkRepoId), { service_name: linkService, environment: 'prod' });
      await loadLinks();
      setManualOpen(false);
      setLinkService('');
      setLinkRepoId('');
      notify.success('Service linked.');
    } catch (e: any) {
      notify.error(e?.message || 'Failed to link service');
    } finally {
      setLinking(false);
    }
  };

  const repoColumns = useMemo<ColumnDef<Repository>[]>(
    () => [
      {
        id: 'select',
        size: 32,
        enableSorting: false,
        header: ({ table }) => (
          <input
            type="checkbox"
            checked={table.getIsAllPageRowsSelected()}
            ref={(el) => {
              if (el) el.indeterminate = table.getIsSomePageRowsSelected() && !table.getIsAllPageRowsSelected();
            }}
            onChange={table.getToggleAllPageRowsSelectedHandler()}
            aria-label="Select all repositories on this page"
            className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
          />
        ),
        cell: ({ row }) => (
          <input
            type="checkbox"
            checked={row.getIsSelected()}
            onChange={row.getToggleSelectedHandler()}
            aria-label={`Select ${row.original.full_name}`}
            className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
          />
        ),
      },
      {
        id: 'repository',
        size: 260,
        accessorKey: 'full_name',
        filterFn: 'includesString',
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel label="Repository" onToggle={column.getToggleSortingHandler()} />
            <div className="flex items-center gap-2">
              <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
              <HeaderFilterPopover icon={LuSearch} label="Search repositories">
                <Input
                  placeholder="Search repositories..."
                  value={(column.getFilterValue() as string) ?? ''}
                  onChange={(e) => column.setFilterValue(e.target.value || undefined)}
                  aria-label="Search repositories"
                  className="text-sm"
                />
              </HeaderFilterPopover>
            </div>
          </div>
        ),
        cell: ({ row }) =>
          row.original.web_url ? (
            <a
              href={row.original.web_url}
              target="_blank"
              rel="noreferrer"
              className="text-slate-200 hover:text-blue-300 underline truncate block max-w-[18rem]"
              title={row.original.full_name}
            >
              {row.original.full_name}
            </a>
          ) : (
            <span className="text-slate-200 truncate block max-w-[18rem]" title={row.original.full_name}>
              {row.original.full_name}
            </span>
          ),
      },
      {
        id: 'services',
        size: 420,
        // Number of linked services; mapped repositories sort first with the
        // default descending sort, same convention as the New Relic table.
        accessorFn: (repo) => linksByRepo.get(repo.id)?.length || 0,
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel label="Datadog services" onToggle={column.getToggleSortingHandler()} />
            <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
          </div>
        ),
        cell: ({ row }) => {
          const repo = row.original;
          const repoLinks = linksByRepo.get(repo.id) || [];
          const busy = !!rowBusy[repo.id];
          // Everything discovered that isn't already on this repo - including
          // services linked to other repositories, since a Datadog service can
          // be backed by several repos.
          const assignable = discoveredServices.filter(
            (service) => !repoLinks.some((link) => link.service_name === service),
          );
          const suggestions = suggestServicesForRepo(repo, assignable).slice(0, 3);
          const otherRepoCount = (service: string): number =>
            new Set(
              links
                .filter((link) => link.service_name === service && link.repository_id !== repo.id)
                .map((link) => link.repository_id),
            ).size;
          return (
            <div className="space-y-1.5">
              {repoLinks.map((link) => (
                <div key={linkKey(link)} className="flex items-center gap-1.5 flex-wrap text-xs">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={link.enabled}
                    aria-label={`${link.enabled ? 'Disable' : 'Enable'} ${link.service_name}`}
                    title={link.enabled ? 'Signals enabled - click to disable' : 'Signals disabled - click to enable'}
                    disabled={busy}
                    onClick={() => onToggleLink(link, !link.enabled)}
                    className={`inline-flex h-4 w-4 flex-shrink-0 items-center justify-center rounded border transition-colors disabled:opacity-50 ${
                      link.enabled
                        ? 'border-emerald-500 bg-emerald-500/80 text-slate-900'
                        : 'border-slate-500 bg-slate-700 text-transparent'
                    }`}
                  >
                    <svg className="h-3 w-3" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                      <path
                        fillRule="evenodd"
                        d="M16.707 5.293a1 1 0 010 1.414l-8 8a1 1 0 01-1.414 0l-4-4a1 1 0 011.414-1.414L8 12.586l7.293-7.293a1 1 0 011.414 0z"
                        clipRule="evenodd"
                      />
                    </svg>
                  </button>
                  <span className="font-mono text-slate-200">{link.service_name}</span>
                  {link.environment !== 'prod' && (
                    <span className="rounded border border-slate-600 px-1 text-[10px] uppercase text-slate-400">
                      {link.environment}
                    </span>
                  )}
                  {autoMatchTitle(link) && (
                    <span
                      title={autoMatchTitle(link)!}
                      className="rounded border border-blue-700/50 bg-blue-900/30 px-1 text-[10px] text-blue-300"
                    >
                      auto
                    </span>
                  )}
                  <button
                    type="button"
                    title={`Unlink ${link.service_name}`}
                    aria-label={`Unlink ${link.service_name}`}
                    disabled={busy}
                    onClick={() => onUnlinkLink(link)}
                    className="text-slate-500 hover:text-red-300 disabled:opacity-50"
                  >
                    <LuX className="h-3 w-3" />
                  </button>
                </div>
              ))}

              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={(e) => openAssign(repo, e)}
                  disabled={busy}
                  aria-haspopup="dialog"
                  aria-label={`Assign Datadog services to ${repo.full_name}`}
                  className="inline-flex items-center gap-1.5 rounded-md border border-slate-600 bg-slate-700 px-2 py-1 text-xs font-medium text-slate-200 hover:border-slate-500 hover:bg-slate-600 disabled:cursor-not-allowed disabled:opacity-60"
                >
                  {repoLinks.length > 0 ? `Manage services (${repoLinks.length})` : 'Assign services'}
                  <LuChevronDown className="h-3 w-3" />
                </button>
                {busy && <Spinner size="sm" />}
              </div>

              {repoLinks.length === 0 &&
                suggestions.map((s) => (
                  <div key={s.service} className="text-[11px] text-slate-500">
                    Suggested:{' '}
                    <button
                      type="button"
                      className="text-blue-400 underline hover:text-blue-300"
                      onClick={() => onAddService(repo, s.service, s.confidence)}
                      disabled={busy}
                    >
                      {s.service}
                    </button>
                    {' '}— {s.reason}
                    {otherRepoCount(s.service) > 0 ? ' (already linked to another repository)' : ''}
                  </div>
                ))}
            </div>
          );
        },
      },
      {
        id: 'import',
        size: 240,
        // done > not started > failed is a rough "is it useful" order for sorting.
        accessorFn: (repo) => {
          const repoLinks = linksByRepo.get(repo.id) || [];
          if (repoLinks.length === 0) return 0;
          if (repoLinks.some((l) => l.backfill_status === 'done')) return 3;
          if (repoLinks.every((l) => l.backfill_status === 'error')) return 1;
          return 2;
        },
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel label="Import" onToggle={column.getToggleSortingHandler()} />
            <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
          </div>
        ),
        cell: ({ row }) => {
          const repo = row.original;
          const repoLinks = linksByRepo.get(repo.id) || [];
          const busy = !!rowBusy[repo.id];
          if (repoLinks.length === 0) {
            return <span className="text-xs text-slate-600">-</span>;
          }
          const running = repoLinks.filter((l) => l.backfill_status === 'running');
          if (running.length > 0) {
            const doneCount = repoLinks.filter((l) => l.backfill_status === 'done').length;
            // Overall progress across every linked service, so 3 done + 1 at
            // 50% reads as 88%, not 50%.
            const pct = Math.round(
              repoLinks.reduce(
                (sum, l) =>
                  sum +
                  (l.backfill_status === 'done' ? 100 : l.backfill_status === 'running' ? (l.backfill_progress ?? 0) : 0),
                0,
              ) / repoLinks.length,
            );
            const eventsSoFar = repoLinks.reduce((sum, l) => sum + l.events_imported, 0);
            const starts = running
              .map((l) => (l.backfill_started_at ? Date.parse(l.backfill_started_at) : NaN))
              .filter((n) => Number.isFinite(n)) as number[];
            const elapsedMs = starts.length > 0 ? Date.now() - Math.min(...starts) : 0;
            const etaMs = pct >= 5 && elapsedMs > 5000 ? (elapsedMs * (100 - pct)) / pct : null;
            const stages = Array.from(new Set(running.map((l) => l.backfill_stage).filter(Boolean))) as string[];
            return (
              <div className="space-y-1">
                <div className="flex items-center gap-1.5 text-[11px] text-blue-300">
                  <Spinner size="sm" />
                  <span className="font-medium">{pct}%</span>
                  <span className="text-slate-400">· {stages.length > 0 ? stages.slice(0, 2).join(', ') : 'finishing'}</span>
                </div>
                <div className="h-1.5 w-32 overflow-hidden rounded-full bg-slate-700" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
                  <div className="h-full rounded-full bg-blue-500 transition-all duration-500" style={{ width: `${Math.max(3, pct)}%` }} />
                </div>
                <div className="text-[10px] leading-relaxed text-slate-500">
                  {doneCount}/{repoLinks.length} done · {running.length} importing · {eventsSoFar} signal{eventsSoFar === 1 ? '' : 's'} so far
                  {elapsedMs > 0 ? ` · ${formatDuration(elapsedMs)} elapsed` : ''}
                  {etaMs !== null ? ` · ~${formatDuration(etaMs)} left` : ''}
                </div>
                <button
                  type="button"
                  className="text-[11px] text-blue-400 underline hover:text-blue-300"
                  onClick={() => setDetailRepo(repo)}
                >
                  Inspect partial import
                </button>
              </div>
            );
          }
          const errored = repoLinks.filter((l) => l.backfill_status === 'error');
          if (errored.length > 0) {
            const firstError = errored[0]?.backfill_error;
            return (
              <div className="space-y-0.5">
                <span className="text-xs text-red-300" title={errored.map((l) => `${l.service_name}: ${l.backfill_error || 'failed'}`).join('\n')}>
                  Failed
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => onImportLinks(repo, errored)}
                    className="ml-2 text-blue-400 underline hover:text-blue-300 disabled:opacity-50"
                  >
                    Retry
                  </button>
                </span>
                {firstError && (
                  <p className="max-w-[15rem] truncate text-[10px] text-red-300/80" title={firstError}>
                    {firstError}
                  </p>
                )}
              </div>
            );
          }
          const done = repoLinks.filter((l) => l.backfill_status === 'done');
          if (done.length === repoLinks.length) {
            const events = repoLinks.reduce((sum, l) => sum + l.events_imported, 0);
            const prs = repoLinks.reduce((sum, l) => sum + l.prs_matched, 0);
            return (
              <span className="text-xs text-green-300">
                Done ({events} signal{events === 1 ? '' : 's'} · {prs} PR{prs === 1 ? '' : 's'})
                <button
                  type="button"
                  className="ml-2 text-blue-400 underline hover:text-blue-300"
                  onClick={() => onImportLinks(repo, repoLinks)}
                >
                  Re-import
                </button>
                <button
                  type="button"
                  className="ml-2 text-blue-400 underline hover:text-blue-300"
                  onClick={() => setDetailRepo(repo)}
                >
                  Details
                </button>
              </span>
            );
          }
          return (
            <button
              type="button"
              disabled={busy}
              onClick={() => onImportLinks(repo, repoLinks)}
              className="text-xs font-medium text-blue-400 underline hover:text-blue-300 disabled:opacity-50"
            >
              Import history
            </button>
          );
        },
      },
    ],
    [links, linksByRepo, discoveredServices, rowBusy, onAddService, onToggleLink, onUnlinkLink, onImportLinks, openAssign],
  );

  const repoTable = useReactTable({
    data: repos,
    columns: repoColumns,
    getRowId: (repo) => String(repo.id),
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    enableRowSelection: true,
    state: { sorting, rowSelection, pagination },
    onSortingChange: setSorting,
    onRowSelectionChange: setRowSelection,
    onPaginationChange: setPagination,
  });

  if (loading) {
    return <div className="flex justify-center py-12"><Spinner /></div>;
  }

  const repoOptions = [
    { value: '', label: 'Select a repository...' },
    ...repos.map((r) => ({ value: String(r.id), label: r.full_name || r.name })),
  ];
  const manualSuggestion = linkService ? bestRepoForService(linkService, repos) : null;

  const assignRepoLinks = assignTarget ? linksByRepo.get(assignTarget.id) || [] : [];
  const assignCurrentNames = new Set(assignRepoLinks.map((link) => link.service_name));
  const assignSuggestions = assignTarget ? suggestionsFor(assignTarget) : new Map();
  const assignOptions = assignTarget
    ? Array.from(new Set([...discoveredServices, ...assignRepoLinks.map((link) => link.service_name)]))
        .map((name) => ({
          name,
          suggested: assignSuggestions.has(name),
          note: otherRepoLabel(assignTarget.id, name),
        }))
        .sort((a, b) => {
          const rank = (option: { name: string; suggested?: boolean }) =>
            assignCurrentNames.has(option.name) ? 0 : option.suggested ? 1 : 2;
          return rank(a) - rank(b) || a.name.localeCompare(b.name);
        })
    : [];
  const assignAddCount = assignTarget
    ? [...assignSelection].filter((service) => !assignCurrentNames.has(service)).length
    : 0;
  const assignRemoveCount = assignTarget
    ? assignRepoLinks.filter((link) => !assignSelection.has(link.service_name)).length
    : 0;
  const bulkOptions = discoveredServices
    .map((name) => {
      const have = selectedRepoIds.filter((repoId) =>
        links.some((link) => link.repository_id === repoId && link.service_name === name),
      ).length;
      return { name, note: have > 0 ? `on ${have} of ${selectedRepoIds.length} selected` : undefined };
    })
    .sort((a, b) => a.name.localeCompare(b.name));

  return (
    <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
      <div className="p-5">
        <div className="flex items-start space-x-4">
          <div className="flex-shrink-0 mt-1">
            <div className="w-10 h-10 rounded-lg bg-slate-900 flex items-center justify-center">
              <SiDatadog className="w-6 h-6 text-[#632CA6]" />
            </div>
          </div>
          <div className="flex-1 min-w-0">
            <div className="flex items-center justify-between">
              <div>
                <h4 className="text-white font-medium">Datadog</h4>
                <p className="text-sm text-slate-400">
                  Import errors, latency, incidents, SLOs and deploys from Datadog. Every signal is labeled
                  exact-file, service-level or dependency, so indirect evidence is never shown as a line-level finding.
                </p>
              </div>
              {!loading && (
                <div className="flex-shrink-0 ml-4">
                  {config?.configured ? (
                    <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                      Connected
                    </span>
                  ) : (
                    <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                      Not connected
                    </span>
                  )}
                </div>
              )}
            </div>

            {error && (
              <div className="mt-3">
                <Alert variant="error" onClose={() => setError(null)}>{error}</Alert>
              </div>
            )}
            {success && (
              <div className="mt-3">
                <Alert variant="success" onClose={() => setSuccess(null)}>{success}</Alert>
              </div>
            )}

            {config?.configured && !editMode ? (
              <div className="mt-3 flex items-center justify-between gap-3 flex-wrap">
                <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                  <span className="text-xs text-slate-500">
                    Region: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{siteLabel(config.site)}</code>
                  </span>
                  <span className="text-xs text-slate-500">
                    Last synced: {config.last_synced_at ? new Date(config.last_synced_at).toLocaleString() : 'Never'}
                  </span>
                  <span className="text-xs text-slate-500">
                    Lookback {config.lookback_days ?? 30}d · every {config.sync_interval_minutes ?? 60} min
                  </span>
                </div>
                <div className="flex items-center space-x-3">
                  <Button
                    size="sm"
                    variant="outline"
                    className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200"
                    onClick={() => setEditMode(true)}
                  >
                    Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200"
                    onClick={() => setShowDisconnect(true)}
                  >
                    Disconnect
                  </Button>
                </div>
              </div>
            ) : (
              <div className="mt-4 space-y-5">
                <div>
                  <label className="block text-sm font-semibold text-slate-200 mb-1">Region</label>
                  <p className="text-xs text-slate-400 leading-relaxed mb-2">
                    Where your Datadog organization lives - this changes which API host is used, not whether the
                    integration works. The API and application keys must belong to the same region.
                  </p>
                  <div className="grid gap-2 sm:grid-cols-2">
                    {SITE_OPTIONS.map((option) => (
                      <label key={option.value} className="flex items-center gap-2 text-sm text-slate-200">
                        <input
                          type="radio"
                          name="datadog-site"
                          checked={site === option.value}
                          onChange={() => setSite(option.value)}
                        />
                        {option.label}
                      </label>
                    ))}
                  </div>
                </div>
                <div>
                  <label className="block text-sm font-semibold text-slate-200 mb-1">API key</label>
                  <p className="text-xs text-slate-400 leading-relaxed mb-2">
                    Open{' '}
                    <a
                      href={`${appBase(site)}/organization-settings/api-keys`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="text-blue-400 hover:text-blue-300 underline font-medium"
                    >
                      Organization Settings → API Keys
                    </a>{' '}
                    in {siteLabel(site)} and create (or copy) an API key. It only identifies the organization - it
                    carries no permissions of its own.
                  </p>
                  <Input
                    type="password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                    placeholder="Datadog API key"
                  />
                </div>
                <div>
                  <label className="block text-sm font-semibold text-slate-200 mb-1">Application key</label>
                  <p className="text-xs text-slate-400 leading-relaxed mb-2">
                    Open{' '}
                    <a
                      href={`${appBase(site)}/organization-settings/application-keys`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="text-blue-400 hover:text-blue-300 underline font-medium"
                    >
                      Organization Settings → Application Keys
                    </a>{' '}
                    and create a key with the read scopes below. The app key is what grants access to Error Tracking,
                    logs, metrics, monitors, SLOs, incidents and change events.
                  </p>
                  <Input
                    type="password"
                    value={appKey}
                    onChange={(e) => setAppKey(e.target.value)}
                    placeholder="Datadog Application key"
                  />
                </div>

                <div className="rounded-lg border border-slate-700 bg-slate-900/40 p-3 space-y-2">
                  <p className="text-xs font-semibold text-slate-200">Required application-key scopes</p>
                  <div className="flex flex-wrap gap-1.5">
                    {REQUIRED_SCOPES.map(({ scope, why }) => (
                      <code
                        key={scope}
                        title={why}
                        className="cursor-help rounded border border-slate-600 bg-slate-800 px-1.5 py-0.5 text-[10px] text-slate-300"
                      >
                        {scope}
                      </code>
                    ))}
                  </div>
                  <p className="text-[11px] text-slate-500 leading-relaxed">
                    Hover a scope to see what it reads. Datadog also checks the permission on the user who owns the
                    application key, so their role must include these; otherwise the affected import (Error Tracking,
                    logs, metrics, monitors, SLOs, incidents, or deploys) returns 403.
                  </p>
                  <p className="text-[11px] text-slate-500">
                    Keys are region-specific - a key created in {siteLabel(site)} only works with that region.
                  </p>
                </div>

                <div className="flex items-center space-x-3">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={onTest}
                    isLoading={testing}
                    disabled={testing || saving || !apiKey || !appKey}
                  >
                    Test Connection
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={onSave}
                    isLoading={saving}
                    disabled={saving || testing || !apiKey || !appKey}
                  >
                    Save
                  </Button>
                  {editMode && (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        setEditMode(false);
                        setError(null);
                        setSuccess(null);
                        setApiKey('');
                        setAppKey('');
                        setSite(config?.site || 'datadoghq.com');
                      }}
                    >
                      Cancel
                    </Button>
                  )}
                </div>
                {saving && (
                  <p className="text-xs text-slate-400 flex items-center gap-1.5">
                    <Spinner size="sm" /> Saving credentials and running the first discovery sync - this can take a few seconds…
                  </p>
                )}
              </div>
            )}

            {config?.configured && !editMode && (
              <div className="mt-5 pt-4 border-t border-slate-700/60">
                <div className="flex items-start justify-between gap-3 flex-wrap mb-3">
                  <div>
                    <h5 className="text-sm font-semibold text-slate-200">Repository mapping</h5>
                    <p className="mt-1 text-xs text-slate-400 leading-relaxed max-w-xl">
                      Map each repository to one or more Datadog services to feed their production signals into the
                      risk model. A repository can own several services (auth, billing, worker), and a Datadog
                      service can be backed by more than one repository (a shared service, or one split across
                      repos) - linking it to another repo keeps the existing links. Rows map themselves
                      automatically where the service name matches the repository name, and auto-map never
                      duplicates a service across repositories on its own.
                    </p>
                    <p className="mt-1.5 text-xs text-amber-300/90 leading-relaxed max-w-xl">
                      Auto-matched rows are a best-effort aid, not a final statement - please verify them, especially
                      on an account with only a few services where a name-similarity match is weaker evidence.
                    </p>
                  </div>
                  <div className="flex items-center gap-2 flex-shrink-0">
                    <Button size="sm" variant="outline" className="!px-2 !py-1" onClick={onSync} isLoading={syncing}>
                      Sync now
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      className="!px-2 !py-1"
                      onClick={() => {
                        setLinkRepoId('');
                        setLinkService('');
                        setManualOpen(true);
                      }}
                    >
                      Assign manually
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200"
                      onClick={onAutoMap}
                      isLoading={autoMapping}
                      disabled={autoMapAssignments.length === 0 || reposLoading}
                    >
                      {selectedRepoIds.length > 0
                        ? `Auto-map selected (${selectedRepoIds.length})`
                        : autoMapAssignments.length > 0
                          ? `Auto-map ${autoMapAssignments.length} confident`
                          : 'Auto-map all unmapped'}
                    </Button>
                  </div>
                </div>

                {linksError && <Alert variant="error">{linksError}</Alert>}

                {selectedRepoIds.length > 0 && (
                  <div className="mb-3 flex items-center justify-between gap-3 flex-wrap rounded-md bg-blue-500/10 border border-blue-500/30 px-3 py-2 text-sm text-blue-200">
                    <span>
                      {selectedRepoIds.length} selected
                      {autoMapAssignments.length > 0 ? ` · ${autoMapAssignments.length} confident match${autoMapAssignments.length === 1 ? '' : 'es'}` : ''}
                    </span>
                    <div className="flex items-center gap-2 flex-wrap">
                      <Button
                        size="sm"
                        variant="outline"
                        className="!px-2 !py-1"
                        onClick={() => {
                          setBulkSelection(new Set());
                          setBulkAssignOpen(true);
                        }}
                      >
                        Assign services…
                      </Button>
                      <button
                        type="button"
                        className="underline hover:text-blue-100"
                        onClick={() => setRowSelection({})}
                      >
                        Clear selection
                      </button>
                    </div>
                  </div>
                )}

                {repoTable.getIsAllPageRowsSelected() &&
                  repoTable.getFilteredRowModel().rows.length > repoTable.getRowModel().rows.length && (
                    <div className="mb-3 text-xs text-slate-400">
                      All {repoTable.getRowModel().rows.length} repositories on this page are selected.{' '}
                      <button
                        type="button"
                        className="text-blue-400 hover:text-blue-300 underline"
                        onClick={() => {
                          const all: RowSelectionState = {};
                          repoTable.getFilteredRowModel().rows.forEach((r) => {
                            all[r.id] = true;
                          });
                          setRowSelection(all);
                        }}
                      >
                        Select all {repoTable.getFilteredRowModel().rows.length} repositories
                      </button>
                    </div>
                  )}

                <div className="mb-2 text-xs text-slate-500">
                  {links.length} service link{links.length === 1 ? '' : 's'} across {linksByRepo.size} repositor{linksByRepo.size === 1 ? 'y' : 'ies'}
                  {globallyUnlinkedServices.length > 0
                    ? ` · ${globallyUnlinkedServices.length} discovered service${globallyUnlinkedServices.length === 1 ? '' : 's'} still unlinked`
                    : ''}
                </div>

                <ClientTable
                  table={repoTable}
                  columnWidths={['3rem', '26%', '46%', '25%']}
                  loading={reposLoading || (linksLoading && links.length === 0)}
                  loadingLabel="Loading repositories..."
                  error={reposError}
                  onRetry={loadRepos}
                  isEmpty={repos.length === 0}
                  empty={{
                    title: 'No repositories yet',
                    description: 'Connect a Git provider under Git Providers first.',
                    action: (
                      <Link to="/git" className="text-blue-400 hover:text-blue-300 underline text-sm">
                        Git Providers
                      </Link>
                    ),
                  }}
                  pageSizeOptions={[10, 20, 50]}
                />
              </div>
            )}
          </div>
        </div>
      </div>

      {assignTarget && assignAnchor && createPortal(
        <div className="fixed inset-0 z-[9998]" onMouseDown={() => !assignBusy && setAssignTarget(null)}>
          <div
            style={{ position: 'fixed', top: assignAnchor.top, left: assignAnchor.left, width: assignAnchor.width }}
            onMouseDown={(e) => e.stopPropagation()}
            className="flex max-h-[70vh] flex-col overflow-hidden rounded-lg border border-slate-600 bg-slate-800 shadow-2xl"
            role="dialog"
            aria-label={`Assign services to ${assignTarget.full_name}`}
          >
            <div className="flex items-start justify-between gap-2 border-b border-slate-700 px-3 py-2">
              <div className="min-w-0">
                <p className="text-xs font-semibold text-white">Services for</p>
                <p className="truncate text-[11px] text-slate-400" title={assignTarget.full_name}>
                  {assignTarget.full_name}
                </p>
              </div>
              <button
                type="button"
                onClick={() => setAssignTarget(null)}
                aria-label="Close"
                className="text-slate-400 hover:text-slate-200"
              >
                <LuX className="h-3.5 w-3.5" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-2">
              <ServiceChecklist
                options={assignOptions}
                selected={assignSelection}
                onToggle={(name) => {
                  setAssignSelection((prev) => {
                    const next = new Set(prev);
                    if (next.has(name)) next.delete(name);
                    else next.add(name);
                    return next;
                  });
                }}
                emptyLabel="No discovered services match."
              />
            </div>
            <div className="space-y-2 border-t border-slate-700 p-2">
              <button
                type="button"
                className="text-[11px] text-blue-400 underline hover:text-blue-300"
                onClick={() => {
                  const repo = assignTarget;
                  setAssignTarget(null);
                  setLinkRepoId(String(repo.id));
                  setLinkService('');
                  setManualOpen(true);
                }}
              >
                Use a custom service name…
              </button>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] text-slate-400">
                  {assignAddCount} add · {assignRemoveCount} remove
                </span>
                <div className="flex items-center gap-2">
                  <Button size="sm" variant="ghost" onClick={() => setAssignTarget(null)} disabled={assignBusy}>
                    Cancel
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={applyRowAssign}
                    isLoading={assignBusy}
                    disabled={assignBusy || (assignAddCount === 0 && assignRemoveCount === 0)}
                  >
                    Apply
                  </Button>
                </div>
              </div>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {bulkAssignOpen && createPortal(
        <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => !bulkBusy && setBulkAssignOpen(false)} />
          <div className="relative flex max-h-[85vh] w-full max-w-lg flex-col rounded-lg border border-slate-600 bg-slate-800 shadow-2xl">
            <div className="flex items-center justify-between border-b border-slate-700 p-5">
              <div>
                <h2 className="text-lg font-semibold text-white">
                  Assign services to {selectedRepoIds.length} repositor{selectedRepoIds.length === 1 ? 'y' : 'ies'}
                </h2>
                <p className="mt-0.5 text-xs text-slate-400">
                  Every selected service is linked to every selected repository; existing links are left as they are.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setBulkAssignOpen(false)}
                aria-label="Close"
                className="text-slate-400 hover:text-slate-200"
              >
                <Icons.Close />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-4">
              <ServiceChecklist
                options={bulkOptions}
                selected={bulkSelection}
                onToggle={(name) => {
                  setBulkSelection((prev) => {
                    const next = new Set(prev);
                    if (next.has(name)) next.delete(name);
                    else next.add(name);
                    return next;
                  });
                }}
                emptyLabel="No discovered services."
              />
            </div>
            <div className="flex items-center justify-end gap-2 border-t border-slate-700 p-5">
              <Button variant="ghost" onClick={() => setBulkAssignOpen(false)} disabled={bulkBusy}>
                Cancel
              </Button>
              <Button
                variant="primary"
                onClick={applyBulkAssign}
                isLoading={bulkBusy}
                disabled={bulkBusy || bulkSelection.size === 0}
              >
                Assign {bulkSelection.size > 0 ? bulkSelection.size : ''} service{bulkSelection.size === 1 ? '' : 's'}
              </Button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {manualOpen && createPortal(
        <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => !linking && setManualOpen(false)} />
          <div className="relative w-full max-w-lg rounded-lg border border-slate-600 bg-slate-800 shadow-2xl">
            <div className="flex items-center justify-between border-b border-slate-700 p-5">
              <div>
                <h2 className="text-lg font-semibold text-white">Assign a Datadog service</h2>
                <p className="text-xs text-slate-400 mt-0.5">Link any service by name, including one discovery didn't match.</p>
              </div>
              <button
                type="button"
                onClick={() => setManualOpen(false)}
                aria-label="Close"
                className="text-slate-400 hover:text-slate-200"
              >
                <Icons.Close />
              </button>
            </div>
            <div className="p-5 space-y-4">
              <div>
                <label className="block text-sm font-semibold text-slate-200 mb-1">Repository</label>
                <Select value={linkRepoId} onChange={(e) => setLinkRepoId(e.target.value)} options={repoOptions} />
              </div>
              <div>
                <label className="block text-sm font-semibold text-slate-200 mb-1">Service name</label>
                <Input
                  value={linkService}
                  onChange={(e) => setLinkService(e.target.value)}
                  placeholder="Service name, e.g. prodwatch-auth"
                  list="datadog-service-names"
                />
                <datalist id="datadog-service-names">
                  {(config?.datadog_services || []).map((s) => (
                    <option key={s} value={s} />
                  ))}
                </datalist>
                <p className="mt-1 text-xs text-slate-500">
                  Use the exact name as it appears in Datadog APM. Discovery normally links obvious name matches
                  automatically; this is for the cases it missed.
                </p>
              </div>
              {manualSuggestion && (
                <p className="text-xs text-slate-500">
                  Suggested repository:{' '}
                  <button
                    type="button"
                    className="text-blue-400 hover:text-blue-300 underline"
                    onClick={() => setLinkRepoId(String(manualSuggestion.repo.id))}
                  >
                    {manualSuggestion.repo.full_name || manualSuggestion.repo.name}
                  </button>{' '}
                  — {manualSuggestion.reason}
                </p>
              )}
            </div>
            <div className="flex items-center justify-end gap-2 border-t border-slate-700 p-5">
              <Button variant="ghost" onClick={() => setManualOpen(false)} disabled={linking}>Cancel</Button>
              <Button
                variant="primary"
                onClick={onLink}
                disabled={!linkRepoId || !linkService || linking}
                isLoading={linking}
              >
                Link service
              </Button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {detailRepo && currentOrg && (
        <DatadogImportDetailModal
          repo={detailRepo}
          orgId={currentOrg.id}
          running={(linksByRepo.get(detailRepo.id) || []).some((l) => l.backfill_status === 'running')}
          onClose={() => setDetailRepo(null)}
        />
      )}

      {showDisconnect && createPortal(
        <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => !disconnecting && setShowDisconnect(false)} />
          <div className="relative w-full max-w-md rounded-lg border border-slate-600 bg-slate-800 p-5 space-y-4 shadow-2xl">
            <div className="flex items-center justify-between">
              <h4 className="text-base font-semibold text-white">Disconnect Datadog?</h4>
              <button
                type="button"
                onClick={() => setShowDisconnect(false)}
                aria-label="Close"
                className="text-slate-400 hover:text-slate-200"
              >
                <Icons.Close />
              </button>
            </div>
            <p className="text-sm text-slate-300">
              Syncs stop immediately. Existing production signals stay in the risk model unless you delete them.
            </p>
            <label className="flex items-start gap-2 text-sm text-slate-300">
              <input
                type="checkbox"
                className="mt-1"
                checked={purgeOnDisconnect}
                onChange={(e) => setPurgeOnDisconnect(e.target.checked)}
              />
              <span>Also delete imported Datadog signals and PR outcomes, and refit the risk model.</span>
            </label>
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setShowDisconnect(false)} disabled={disconnecting}>Cancel</Button>
              <Button variant="danger" onClick={onDisconnect} isLoading={disconnecting} disabled={disconnecting}>Disconnect</Button>
            </div>
          </div>
        </div>,
        document.body,
      )}
    </div>
  );
};

// "What was imported, and what has been learned" drill-in for one repo's Datadog import -
// the same modal the New Relic tab shows, so "Details" means the same thing in both.
const DatadogImportDetailModal: React.FC<{ repo: Repository; orgId: number; running?: boolean; onClose: () => void }> = ({ repo, orgId, running = false, onClose }) => {
  const [data, setData] = useState<DatadogSignalsPage | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEscapeKey(onClose);

  const load = useCallback(async () => {
    try {
      const res = await getDatadogRepoSignals(orgId, repo.id, 1, 50);
      setData(res);
      setError(null);
    } catch (e: any) {
      setError(e?.message || 'Failed to load imported signals');
    } finally {
      setLoading(false);
    }
  }, [orgId, repo.id]);

  useEffect(() => {
    setLoading(true);
    load();
  }, [load]);

  // A running import is useful to watch: the backend writes signals as it goes,
  // so refresh the partial view instead of making the user wait for "done".
  useEffect(() => {
    if (!running) return;
    const t = setInterval(load, 4000);
    return () => clearInterval(t);
  }, [running, load]);

  return createPortal(
    <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={onClose} />
      <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-4xl w-full max-h-[85vh] overflow-y-auto">
        <div className="flex items-center justify-between p-5 border-b border-slate-700">
          <div>
            <h2 className="text-lg font-semibold text-white">Datadog import: {repo.full_name}</h2>
            <p className="text-xs text-slate-400 mt-0.5">What was imported, and how it's being used.</p>
          </div>
          <button type="button" onClick={onClose} aria-label="Close" className="text-slate-400 hover:text-slate-200">
            <Icons.Close />
          </button>
        </div>
        <div className="p-5 space-y-6">
          {running && (
            <div className="flex items-start gap-2 rounded-md border border-blue-700/50 bg-blue-900/20 px-3 py-2 text-xs text-blue-200">
              <Spinner size="sm" />
              <span>
                Import is still running. This shows the signals received so far and refreshes every few seconds.
              </span>
            </div>
          )}
          {loading ? (
            <div className="flex justify-center py-10"><Spinner /></div>
          ) : error ? (
            <Alert variant="error">{error}</Alert>
          ) : (
            <>
              <div>
                <div className="flex items-center gap-2 mb-2">
                  <h3 className="text-sm font-semibold text-white">Imported signals ({data?.total ?? 0})</h3>
                  <span className="text-[11px] text-slate-500">
                    exact-file (L1) can attach to hunks; service (L2) and dependency (L3) are context only
                  </span>
                </div>
                {!data?.rows.length ? (
                  <p className="text-sm text-slate-400">No signals imported yet.</p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                          <th className="py-2 pr-3">Service</th>
                          <th className="py-2 pr-3">Signal</th>
                          <th className="py-2 pr-3">Level</th>
                          <th className="py-2 pr-3">File</th>
                          <th className="py-2 pr-3">Function</th>
                          <th className="py-2 pr-3">Value</th>
                          <th className="py-2 pr-3">Events</th>
                          <th className="py-2 pr-3">Detail</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.rows.map((row, i) => (
                          <tr key={`${row.service_name}-${row.signal_type}-${i}`} className="border-b border-slate-800 last:border-0">
                            <td className="py-2 pr-3 font-mono text-slate-300">{row.service_name}</td>
                            <td className="py-2 pr-3 text-slate-300">{row.signal_type.replace(/_/g, ' ')}</td>
                            <td className="py-2 pr-3">
                              <span className={`inline-block rounded border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${CORRELATION_BADGE[row.correlation_level] || CORRELATION_BADGE.service}`}>
                                {row.correlation_level}
                              </span>
                            </td>
                            <td className="py-2 pr-3 font-mono text-slate-300 truncate max-w-xs" title={row.file_path}>{row.file_path || '-'}</td>
                            <td className="py-2 pr-3 text-slate-400">{row.function_name || row.peer_service || '-'}</td>
                            <td className="py-2 pr-3 text-white">{row.value.toLocaleString(undefined, { maximumFractionDigits: 2 })}</td>
                            <td className="py-2 pr-3 text-white">{row.event_count}</td>
                            <td className="py-2 pr-3">
                              {row.detail_url ? (
                                <a href={row.detail_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                                  View
                                </a>
                              ) : (
                                '-'
                              )}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>

              <div>
                <h3 className="text-sm font-semibold text-white mb-2">Confirmed incidents ({data?.outcomes.length ?? 0})</h3>
                {!data?.outcomes.length ? (
                  <p className="text-sm text-slate-400">
                    None yet for this repo - that needs a PR here that shipped and was then tied to a real Datadog
                    regression. The signals above are already factored into every new PR's score either way.
                  </p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                          <th className="py-2 pr-3">PR</th>
                          <th className="py-2 pr-3">Service</th>
                          <th className="py-2 pr-3">What happened</th>
                          <th className="py-2 pr-3">When</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.outcomes.map((o, i) => (
                          <tr key={`${o.review_id}-${i}`} className="border-b border-slate-800 last:border-0">
                            <td className="py-2 pr-3">
                              <Link to={`/reviews/${o.review_id}`} className="text-blue-400 hover:text-blue-300 underline" onClick={onClose}>
                                #{o.review_id}
                              </Link>
                            </td>
                            <td className="py-2 pr-3 font-mono text-slate-300">{o.service_name || '-'}</td>
                            <td className="py-2 pr-3 text-slate-300">{o.reason || o.outcome_type}</td>
                            <td className="py-2 pr-3 text-slate-400">{new Date(o.created_at).toLocaleString()}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
};

// Searchable checkbox list shared by the per-row assign popover and the
// bulk-assign dialog. Unlike MultiSelectField's filter semantics (empty means
// "everything"), a checked box here literally means "this service is linked":
// the caller owns that selection state and applies the add/remove delta.
interface ServiceOption {
  name: string;
  suggested?: boolean;
  note?: string;
}

const ServiceChecklist: React.FC<{
  options: ServiceOption[];
  selected: Set<string>;
  onToggle: (name: string) => void;
  emptyLabel: string;
}> = ({ options, selected, onToggle, emptyLabel }) => {
  const [query, setQuery] = useState('');

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? options.filter((option) => option.name.toLowerCase().includes(q)) : options;
  }, [options, query]);

  return (
    <div className="space-y-2">
      <div className="relative">
        <LuSearch className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-500" />
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search services…"
          aria-label="Search services"
          className="w-full rounded border border-slate-700 bg-slate-900 py-1.5 pl-7 pr-2 text-xs text-slate-100 focus:outline-none focus:ring-2 focus:ring-blue-400"
        />
      </div>
      {filtered.length === 0 ? (
        <p className="px-1 py-2 text-xs text-slate-500">{emptyLabel}</p>
      ) : (
        <ul className="space-y-0.5">
          {filtered.map((option) => (
            <li key={option.name}>
              <label className="flex cursor-pointer items-start gap-2 rounded px-1.5 py-1.5 text-xs hover:bg-slate-700">
                <input
                  type="checkbox"
                  checked={selected.has(option.name)}
                  onChange={() => onToggle(option.name)}
                  className="mt-0.5 accent-blue-500"
                />
                <span className="min-w-0">
                  <span className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono text-slate-200">{option.name}</span>
                    {option.suggested && (
                      <span className="rounded border border-amber-700/50 bg-amber-900/20 px-1 text-[9px] font-semibold uppercase tracking-wide text-amber-300">
                        suggested
                      </span>
                    )}
                  </span>
                  {option.note && <span className="block text-[10px] text-slate-500">{option.note}</span>}
                </span>
              </label>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
};

export default DatadogIntegration;
