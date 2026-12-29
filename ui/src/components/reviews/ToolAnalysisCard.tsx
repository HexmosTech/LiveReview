import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Link } from 'react-router-dom';
import { ToolsConfigSource } from '../../types/reviews';
import { isSafeExternalUrl } from '../../pages/Reviews/reviewDetailHelpers';

export interface ToolBreakdownItem {
  toolName: string;
  creditsUsed: number;
  commentsGenerated: number;
  status: 'pending' | 'running' | 'clean' | 'completed' | 'failed' | 'partial' | string;
}

export interface ToolAccountingData {
  totalToolCredits: number;
  toolsExecuted: number;
  totalCommentsGenerated: number;
  toolBreakdown: ToolBreakdownItem[];
}

export interface ToolAnalysisRepoContext {
  repository?: string;
  branch?: string;
  prMrUrl?: string;
  provider?: string;
}

interface ToolAnalysisCardProps {
  data: ToolAccountingData;
  configSource?: ToolsConfigSource | null;
  repoContext?: ToolAnalysisRepoContext;
  embedded?: boolean;
  isExpanded?: boolean;
  onToggle?: () => void;
  hideSummary?: boolean;
  onToolSelect?: (item: ToolBreakdownItem) => void;
}

const formatConfigSourceName = (source: string, lrcPolicyPath?: string): string => {
  switch (source) {
    case 'org':
      return 'Org Settings';
    case 'repo_ui':
      return 'Repository Settings';
    case 'lrc_policy':
      return lrcPolicyPath || '.lrc/policy/sast.toml';
    default:
      return source;
  }
};

const formatShortConfigTimestamp = (iso?: string): string => {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString([], {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
};

interface AppliedToolsConfig {
  source: string;
  label: string;
  updatedAt?: string;
}

const resolveAppliedToolsConfig = (configSource?: ToolsConfigSource | null): AppliedToolsConfig | null => {
  const sources = configSource?.sources;
  if (!sources || sources.length === 0) return null;

  let applied = configSource.conflict_winner;
  if (!applied) {
    if (sources.includes('lrc_policy')) {
      applied = 'lrc_policy';
    } else if (sources.includes('repo_ui')) {
      applied = 'repo_ui';
    } else {
      applied = sources[0];
    }
  }

  const rawTimestamp =
    applied === 'repo_ui'
      ? configSource.repo_updated_at
      : applied === 'lrc_policy'
      ? configSource.lrc_updated_at
      : undefined;

  return {
    source: applied,
    label: formatConfigSourceName(applied, configSource.lrc_policy_path),
    updatedAt: rawTimestamp ? formatShortConfigTimestamp(rawTimestamp) : undefined,
  };
};

interface ConfigLayerRow {
  source: string;
  label: string;
  timestamp?: string;
  roleLabel: string;
  isApplied: boolean;
  internalTo?: string;
  externalHref?: string;
}

const deriveRepoWebBaseUrl = (repoContext?: ToolAnalysisRepoContext): string | undefined => {
  const candidates = [repoContext?.repository, repoContext?.prMrUrl];
  for (const raw of candidates) {
    if (!raw || !isSafeExternalUrl(raw)) continue;
    try {
      const parsed = new URL(raw);
      const cleanPath = parsed.pathname
        .replace(/\/-\/merge_requests\/\d+.*$/, '')
        .replace(/\/pull\/\d+.*$/, '')
        .replace(/\/pull-requests\/\d+.*$/, '')
        .replace(/\/pulls\/\d+.*$/, '')
        .replace(/\/+$/, '');
      if (cleanPath && cleanPath !== '/') {
        return `${parsed.origin}${cleanPath}`;
      }
    } catch {
      // Ignore malformed URLs and try next candidate
    }
  }
  return undefined;
};

const buildLrcPolicyExternalUrl = (repoContext?: ToolAnalysisRepoContext, lrcPolicyPath?: string): string | undefined => {
  const baseUrl = deriveRepoWebBaseUrl(repoContext);
  if (!baseUrl) return undefined;
  const branchPath = (repoContext?.branch || 'HEAD')
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/');
  const policyPath = (lrcPolicyPath || '.lrc/policy/sast.toml').replace(/^\/+/, '');
  const provider = (repoContext?.provider || '').toLowerCase();
  const host = baseUrl.toLowerCase();
  let candidate = `${baseUrl}/blob/${branchPath}/${policyPath}`;
  if (provider.startsWith('gitlab') || host.includes('gitlab')) {
    candidate = `${baseUrl}/-/blob/${branchPath}/${policyPath}`;
  } else if (provider.startsWith('bitbucket') || host.includes('bitbucket.org')) {
    candidate = `${baseUrl}/src/${branchPath}/${policyPath}`;
  } else if (provider.startsWith('gitea') || host.includes('gitea')) {
    candidate = `${baseUrl}/src/branch/${branchPath}/${policyPath}`;
  }
  return isSafeExternalUrl(candidate) ? candidate : undefined;
};

const resolveConfigLayerLinks = (
  src: string,
  configSource: ToolsConfigSource,
  repoContext?: ToolAnalysisRepoContext,
): { internalTo?: string; externalHref?: string } => {
  if (src === 'org') {
    return { internalTo: '/settings#sast-tools' };
  }
  if (src === 'repo_ui') {
    return {
      internalTo: configSource.repository_id
        ? `/explore/repositories/${configSource.repository_id}/settings#sast-tools`
        : '/explore/repositories',
    };
  }
  if (src === 'lrc_policy') {
    return { externalHref: buildLrcPolicyExternalUrl(repoContext, configSource.lrc_policy_path) };
  }
  return {};
};

const buildConfigLayerRows = (
  configSource: ToolsConfigSource,
  appliedSource: string,
  repoContext?: ToolAnalysisRepoContext,
): ConfigLayerRow[] => {
  const sources = configSource.sources ?? [];
  const rows: ConfigLayerRow[] = [];
  const ordered = ['repo_ui', 'lrc_policy', 'org'].filter((s) => sources.includes(s));
  for (const s of sources) {
    if (!ordered.includes(s)) ordered.push(s);
  }

  for (const src of ordered) {
    const isApplied = src === appliedSource;
    const rawTs =
      src === 'repo_ui'
        ? configSource.repo_updated_at
        : src === 'lrc_policy'
        ? configSource.lrc_updated_at
        : undefined;
    const roleLabel = isApplied
      ? 'Applied'
      : src === 'org'
      ? 'Base default'
      : 'Overridden';

    const { internalTo, externalHref } = resolveConfigLayerLinks(src, configSource, repoContext);

    rows.push({
      source: src,
      label: formatConfigSourceName(src, configSource.lrc_policy_path),
      timestamp: rawTs ? formatShortConfigTimestamp(rawTs) : undefined,
      roleLabel,
      isApplied,
      internalTo,
      externalHref,
    });
  }
  return rows;
};

const ConfigSourceInfoPopover: React.FC<{
  configSource: ToolsConfigSource;
  applied: AppliedToolsConfig;
  repoContext?: ToolAnalysisRepoContext;
}> = ({ configSource, applied, repoContext }) => {
  const [isHovered, setIsHovered] = useState(false);
  const [isPinned, setIsPinned] = useState(false);
  const [coords, setCoords] = useState<{ top: number; left: number }>({ top: 0, left: 0 });
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const closeTimerRef = useRef<number | null>(null);
  const isOpen = isHovered || isPinned;

  const cancelScheduledClose = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const scheduleHoverClose = useCallback(() => {
    cancelScheduledClose();
    closeTimerRef.current = window.setTimeout(() => {
      setIsHovered(false);
    }, 100);
  }, [cancelScheduledClose]);

  const openOnHover = useCallback(() => {
    cancelScheduledClose();
    setIsHovered(true);
  }, [cancelScheduledClose]);

  const updatePopoverPosition = useCallback(() => {
    const trigger = buttonRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const width = 288; // w-72
    const edge = 12;
    const left = Math.max(edge, Math.min(rect.right - width, window.innerWidth - width - edge));
    const top = rect.bottom + 8;
    setCoords({ top, left });
  }, []);

  useEffect(() => {
    if (!isOpen) return;
    updatePopoverPosition();
    const handleReposition = () => updatePopoverPosition();
    window.addEventListener('scroll', handleReposition, true);
    window.addEventListener('resize', handleReposition);
    return () => {
      window.removeEventListener('scroll', handleReposition, true);
      window.removeEventListener('resize', handleReposition);
    };
  }, [isOpen, updatePopoverPosition]);

  useEffect(() => {
    if (!isPinned) return;
    const handleOutside = (event: MouseEvent) => {
      const target = event.target as Node;
      if (
        !rootRef.current?.contains(target) &&
        !popoverRef.current?.contains(target)
      ) {
        setIsPinned(false);
      }
    };
    const handleEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setIsPinned(false);
        setIsHovered(false);
      }
    };
    document.addEventListener('mousedown', handleOutside);
    document.addEventListener('keydown', handleEscape);
    return () => {
      document.removeEventListener('mousedown', handleOutside);
      document.removeEventListener('keydown', handleEscape);
    };
  }, [isPinned]);

  useEffect(() => () => cancelScheduledClose(), [cancelScheduledClose]);

  const rows = buildConfigLayerRows(configSource, applied.source, repoContext);
  const hasConflict = Boolean(configSource.conflict_winner);

  const closePopover = () => {
    cancelScheduledClose();
    setIsPinned(false);
    setIsHovered(false);
  };

  return (
    <div
      ref={rootRef}
      className="relative inline-flex items-center"
      onMouseEnter={openOnHover}
      onMouseLeave={scheduleHoverClose}
    >
      <button
        ref={buttonRef}
        type="button"
        aria-label="Inspect config source details"
        aria-expanded={isOpen}
        onClick={(e) => {
          e.stopPropagation();
          setIsPinned((prev) => !prev);
        }}
        onFocus={openOnHover}
        onBlur={(e) => {
          const related = e.relatedTarget as Node | null;
          if (!rootRef.current?.contains(related) && !popoverRef.current?.contains(related)) {
            setIsHovered(false);
          }
        }}
        className={`inline-flex h-4 w-4 items-center justify-center rounded-full border text-[10px] font-semibold transition-colors cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 ${
          isOpen
            ? 'bg-blue-500/20 text-blue-200 border-blue-400/60'
            : 'bg-slate-800/70 text-slate-400 border-slate-700/80 hover:text-white hover:border-slate-500'
        }`}
      >
        i
      </button>

      {isOpen &&
        createPortal(
          <div
            ref={popoverRef}
            role="dialog"
            aria-label="Configuration source details"
            style={{ position: 'fixed', top: coords.top, left: coords.left }}
            onMouseEnter={openOnHover}
            onMouseLeave={scheduleHoverClose}
            className="z-[9999] w-72 rounded-xl border border-slate-700 bg-slate-900/95 p-3.5 shadow-2xl backdrop-blur-md text-left"
          >
            <div className="text-xs font-semibold text-white">SAST Config Source</div>
            <div className="mt-2.5 space-y-2">
              {rows.map((row) => {
                const linkClass = `inline-flex items-center gap-1 underline decoration-slate-600 underline-offset-2 transition-colors hover:text-blue-300 hover:decoration-blue-400 ${
                  row.isApplied ? 'text-slate-100 font-medium' : 'text-slate-300'
                }`;
                return (
                  <div key={row.source} className="flex items-start justify-between gap-2 text-[11px]">
                    <div className="min-w-0">
                      <div>
                        {row.internalTo ? (
                          <Link to={row.internalTo} onClick={closePopover} className={linkClass}>
                            <span>{row.label}</span>
                            <svg className="w-3 h-3 shrink-0 text-slate-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
                              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 5l7 7-7 7" />
                            </svg>
                          </Link>
                        ) : row.externalHref ? (
                          <a
                            href={row.externalHref}
                            target="_blank"
                            rel="noopener noreferrer"
                            onClick={closePopover}
                            className={linkClass}
                          >
                            <span>{row.label}</span>
                            <svg className="w-3 h-3 shrink-0 text-slate-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
                              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14" />
                            </svg>
                          </a>
                        ) : (
                          <span className={row.isApplied ? 'text-slate-100 font-medium' : 'text-slate-400'}>
                            {row.label}
                          </span>
                        )}
                      </div>
                      {row.timestamp && (
                        <div className="text-[10px] text-slate-500 tabular-nums">
                          Updated {row.timestamp}
                        </div>
                      )}
                    </div>
                    <span
                      className={`shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                        row.isApplied
                          ? 'border-blue-400/50 bg-blue-500/15 text-blue-200'
                          : 'border-slate-700 bg-slate-800 text-slate-400'
                      }`}
                    >
                      {row.roleLabel}
                    </span>
                  </div>
                );
              })}
            </div>
            {hasConflict && (
              <p className="mt-2.5 pt-2 border-t border-slate-800 text-[10px] text-slate-400 leading-relaxed">
                Latest update wins conflicts between Repository Settings and {configSource.lrc_policy_path || '.lrc/policy/sast.toml'}.
              </p>
            )}
          </div>,
          document.body,
        )}
    </div>
  );
};

export const formatToolsConfigSummary = (configSource?: ToolsConfigSource | null): string => {
  const applied = resolveAppliedToolsConfig(configSource);
  if (!applied) return '';
  return applied.updatedAt
    ? `Used ${applied.label} (latest updated at ${applied.updatedAt})`
    : `Used ${applied.label}`;
};

const isToolClean = (item: ToolBreakdownItem): boolean =>
  item.commentsGenerated === 0 &&
  item.status !== 'failed' &&
  item.status !== 'running' &&
  item.status !== 'pending' &&
  item.status !== 'partial';

const sortByImpact = (items: ToolBreakdownItem[]): ToolBreakdownItem[] =>
  [...items].sort((a, b) => {
    const getPriority = (item: ToolBreakdownItem) => {
      if (item.status === 'failed') return 1;
      if (item.commentsGenerated > 0) return 2;
      if (item.status === 'partial') return 3;
      if (item.status === 'running') return 4;
      if (item.status === 'pending') return 5;
      return 6;
    };
    const pDiff = getPriority(a) - getPriority(b);
    if (pDiff !== 0) return pDiff;
    if (a.commentsGenerated !== b.commentsGenerated) {
      return b.commentsGenerated - a.commentsGenerated;
    }
    return a.toolName.localeCompare(b.toolName);
  });

const safeCredits = (credits: unknown): number =>
  typeof credits === 'number' && Number.isFinite(credits) ? credits : 0;

const sumGroupCredits = (items: ToolBreakdownItem[]): number =>
  items.reduce((sum, item) => sum + safeCredits(item.creditsUsed), 0);

const PAGE_SIZE = 15;

export const ToolAnalysisCard: React.FC<ToolAnalysisCardProps> = ({
  data,
  configSource,
  repoContext,
  embedded = false,
  isExpanded,
  onToggle,
  hideSummary = false,
  onToolSelect,
}) => {
  const [internalExpanded, setInternalExpanded] = useState(false);
  const [page, setPage] = useState(0);
  const expanded = isExpanded !== undefined ? isExpanded : internalExpanded;
  const handleToggle = () => (onToggle !== undefined ? onToggle() : setInternalExpanded((prev) => !prev));

  const breakdown = data?.toolBreakdown ?? [];
  const totalComments = data?.totalCommentsGenerated ?? 0;
  const totalTools = breakdown.length || (data?.toolsExecuted ?? 0);
  const activeRunningTools = breakdown.filter((t) => t.status === 'running');
  const startingTools = breakdown.filter((t) => t.status === 'pending');
  const completedTools = breakdown.filter((t) => t.status !== 'running' && t.status !== 'pending');

  const isRunning = activeRunningTools.length > 0;
  const isStarting = startingTools.length > 0 && activeRunningTools.length === 0;
  const hasFindings = totalComments > 0;
  const hasFailures = breakdown.some((item) => item.status === 'failed');
  const hasPartial = breakdown.some((item) => item.status === 'partial');

  // Group tools by outcome and order by impact, then paginate at PAGE_SIZE so 100+ tools stay bounded without scrolling
  const failedAll = sortByImpact(breakdown.filter((t) => t.status === 'failed'));
  const inProgressAll = sortByImpact(
    breakdown.filter((t) => t.status === 'running' || t.status === 'pending')
  );
  const findingsAll = sortByImpact(
    breakdown.filter(
      (t) =>
        t.status !== 'failed' &&
        t.status !== 'running' &&
        t.status !== 'pending' &&
        (t.commentsGenerated > 0 || t.status === 'partial')
    )
  );
  const cleanAll = sortByImpact(
    breakdown.filter(
      (t) =>
        t.status !== 'failed' &&
        t.status !== 'running' &&
        t.status !== 'pending' &&
        isToolClean(t)
    )
  );

  const orderedTools = [...failedAll, ...inProgressAll, ...findingsAll, ...cleanAll];
  const totalItems = orderedTools.length;
  const totalPages = Math.max(1, Math.ceil(totalItems / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages - 1);
  const startIdx = currentPage * PAGE_SIZE;
  const endIdx = Math.min(startIdx + PAGE_SIZE, totalItems);
  const pageItems = orderedTools.slice(startIdx, endIdx);

  const failedGroup = pageItems.filter((t) => t.status === 'failed');
  const inProgressGroup = pageItems.filter((t) => t.status === 'running' || t.status === 'pending');
  const findingsGroup = pageItems.filter(
    (t) =>
      t.status !== 'failed' &&
      t.status !== 'running' &&
      t.status !== 'pending' &&
      (t.commentsGenerated > 0 || t.status === 'partial')
  );
  const cleanGroup = pageItems.filter(
    (t) =>
      t.status !== 'failed' &&
      t.status !== 'running' &&
      t.status !== 'pending' &&
      isToolClean(t)
  );

  const formatGroupCount = (visibleCount: number, totalGroupCount: number) =>
    visibleCount < totalGroupCount ? `${visibleCount} of ${totalGroupCount}` : `${totalGroupCount}`;

  const renderStatusDot = (item: ToolBreakdownItem) => {
    if (item.status === 'failed') {
      return <span className="w-2 h-2 rounded-full bg-red-400 shrink-0" aria-hidden="true" />;
    }
    if (item.status === 'running') {
      return <span className="w-2 h-2 rounded-full bg-blue-400 animate-pulse motion-reduce:animate-none shrink-0" aria-hidden="true" />;
    }
    if (item.commentsGenerated > 0 || item.status === 'partial') {
      return <span className="w-2 h-2 rounded-full bg-blue-400 shrink-0" aria-hidden="true" />;
    }
    if (item.status === 'pending') {
      return <span className="w-2 h-2 rounded-full bg-slate-500 shrink-0" aria-hidden="true" />;
    }
    return <span className="w-2 h-2 rounded-full bg-emerald-400/75 shrink-0" aria-hidden="true" />;
  };

  const renderTileOutcome = (item: ToolBreakdownItem) => {
    if (item.status === 'running') {
      return (
        <span className="inline-flex items-center gap-1.5 text-xs font-medium text-blue-400">
          <svg className="w-3.5 h-3.5 animate-spin motion-reduce:animate-none" fill="none" viewBox="0 0 24 24">
            <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
            <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z" />
          </svg>
          Running
        </span>
      );
    }
    if (item.status === 'pending') {
      return <span className="text-xs text-slate-400">Starting</span>;
    }
    if (item.status === 'failed') {
      return <span className="text-xs font-medium text-red-400">Failed</span>;
    }
    if (item.status === 'partial') {
      return (
        <span className="text-xs text-slate-300 tabular-nums" title="Diff was truncated/capped at limits">
          {item.commentsGenerated > 0 ? (
            <>
              <span className="text-slate-100 font-semibold">{item.commentsGenerated}</span>{' '}
              <span className="text-slate-400">partial</span>
            </>
          ) : (
            'Partial'
          )}
        </span>
      );
    }
    return (
      <span className="text-xs tabular-nums">
        <span className="text-slate-100 font-semibold">{item.commentsGenerated}</span>{' '}
        <span className="text-slate-400">{item.commentsGenerated === 1 ? 'finding' : 'findings'}</span>
      </span>
    );
  };

  const renderTile = (item: ToolBreakdownItem, tone: 'danger' | 'primary', idx: number) => {
    const clickable = Boolean(onToolSelect);
    const cardClass =
      tone === 'danger'
        ? 'bg-red-950/25 border-red-900/50 hover:border-red-800/70'
        : 'bg-slate-900/80 border-slate-700/60 hover:border-slate-600/80';

    return (
      <div
        key={`${item.toolName}-${idx}`}
        onClick={clickable ? () => onToolSelect?.(item) : undefined}
        className={`border rounded-lg px-4 py-3 transition-colors ${cardClass} ${
          clickable ? 'cursor-pointer' : ''
        }`}
        title={
          item.status === 'partial'
            ? `${item.toolName} · Diff truncated/capped at limits`
            : `${item.toolName} · ${safeCredits(item.creditsUsed).toFixed(1)} credits`
        }
      >
        <div className="flex items-center gap-2 min-w-0">
          {renderStatusDot(item)}
          <span className="text-[13px] font-semibold text-slate-100 truncate">
            {item.toolName}
          </span>
        </div>
        <div className="mt-1.5 flex items-baseline gap-1.5 text-xs tabular-nums">
          {renderTileOutcome(item)}
          <span className="text-slate-600" aria-hidden="true">·</span>
          <span className="text-slate-400 tabular-nums">
            {safeCredits(item.creditsUsed).toFixed(1)} cr
          </span>
        </div>
      </div>
    );
  };

  const hasPrimaryGroups = failedGroup.length > 0 || inProgressGroup.length > 0 || findingsGroup.length > 0;

  return (
    <div
      className={`w-full ${
        embedded
          ? 'flex-1 flex flex-col'
          : 'bg-slate-900/90 border border-slate-700/80 rounded-xl p-4 shadow-xl text-xs overflow-hidden transition-all duration-200'
      }`}
    >
      {/* Standalone summary bar when rendered outside ReviewDetailHeader */}
      {!hideSummary && (
        <div
          className="flex flex-wrap items-center justify-between gap-3 select-none cursor-pointer"
          onClick={handleToggle}
        >
          <div className="flex items-center gap-2.5">
            <span
              className={`w-2 h-2 rounded-full ${
                isRunning
                  ? 'bg-blue-400 animate-pulse motion-reduce:animate-none'
                  : isStarting
                  ? 'bg-slate-500'
                  : hasFailures
                  ? 'bg-red-400'
                  : hasFindings || hasPartial
                  ? 'bg-blue-400'
                  : 'bg-emerald-400'
              }`}
            />
            <h2 className="text-sm font-semibold text-white tracking-wide">SAST Tools</h2>
            <span className="text-xs text-slate-400">
              {isRunning
                ? `Running ${completedTools.length}/${totalTools}`
                : isStarting
                ? `Starting 0/${totalTools}`
                : hasFailures
                ? 'Failed'
                : hasFindings
                ? `${totalComments} ${totalComments === 1 ? 'finding' : 'findings'}`
                : 'All clean'}
            </span>
          </div>

          <div className="flex items-center gap-3 text-xs text-slate-400 tabular-nums">
            <span>
              <strong className="text-slate-200">{totalTools}</strong> {totalTools === 1 ? 'tool' : 'tools'}
            </span>
            <span className="text-slate-600">·</span>
            <span>{safeCredits(data?.totalToolCredits).toFixed(1)} cr</span>
          </div>
        </div>
      )}

      {expanded && (
        <div
          className={`w-full ${
            embedded ? 'flex-1 flex flex-col justify-between gap-3' : 'space-y-3'
          } ${hideSummary ? '' : 'mt-3 pt-3 border-t border-slate-800'}`}
        >
          <div className="space-y-2.5">
          {(() => {
            const applied = resolveAppliedToolsConfig(configSource);
            if (!applied || !configSource) return null;
            const { internalTo, externalHref } = resolveConfigLayerLinks(applied.source, configSource, repoContext);
            const labelEl = internalTo ? (
              <Link
                to={internalTo}
                className="font-medium text-blue-300 hover:text-blue-200 hover:underline underline-offset-2"
              >
                {applied.label}
              </Link>
            ) : externalHref ? (
              <a
                href={externalHref}
                target="_blank"
                rel="noopener noreferrer"
                className="font-medium text-blue-300 hover:text-blue-200 hover:underline underline-offset-2"
              >
                {applied.label}
              </a>
            ) : (
              <strong className="font-medium text-blue-300">{applied.label}</strong>
            );
            return (
              <div className="flex items-center justify-end gap-1.5 pb-2 border-b border-slate-800/80 text-[11px] text-slate-400">
                <span>
                  Used {labelEl}
                  {applied.updatedAt && (
                    <>
                      {' '}
                      (latest updated at <span className="tabular-nums text-slate-300">{applied.updatedAt}</span>)
                    </>
                  )}
                </span>
                <ConfigSourceInfoPopover configSource={configSource} applied={applied} repoContext={repoContext} />
              </div>
            );
          })()}

          {totalItems === 0 && (
            <p className="text-xs text-slate-400 py-2">
              No static analysis tools matched this diff under the active configuration.
            </p>
          )}

          {failedGroup.length > 0 && (
            <section>
              <div className="flex items-center justify-between mb-1.5">
                <span className="inline-flex items-center gap-1.5 text-[10px] font-semibold text-red-300 uppercase tracking-widest">
                  <span className="w-1.5 h-1.5 rounded-full bg-red-400" aria-hidden="true" />
                  Failed ({formatGroupCount(failedGroup.length, failedAll.length)})
                </span>
                <span className="text-[11px] text-slate-400 tabular-nums">
                  {sumGroupCredits(failedAll).toFixed(1)} cr
                </span>
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 gap-2.5">
                {failedGroup.map((item, idx) => renderTile(item, 'danger', idx))}
              </div>
            </section>
          )}

          {inProgressGroup.length > 0 && (
            <section>
              <div className="flex items-center justify-between mb-1.5">
                <span className="inline-flex items-center gap-1.5 text-[10px] font-semibold text-slate-400 uppercase tracking-widest">
                  <span className="w-1.5 h-1.5 rounded-full bg-blue-400 animate-pulse motion-reduce:animate-none" aria-hidden="true" />
                  In Progress ({formatGroupCount(inProgressGroup.length, inProgressAll.length)})
                </span>
                <span className="text-[11px] text-slate-400 tabular-nums">
                  {activeRunningTools.length} running · {startingTools.length} starting
                </span>
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 gap-2.5">
                {inProgressGroup.map((item, idx) => renderTile(item, 'primary', idx))}
              </div>
            </section>
          )}

          {findingsGroup.length > 0 && (
            <section>
              <div className="flex items-center justify-between mb-1.5">
                <span className="text-[10px] font-semibold text-slate-400 uppercase tracking-widest">
                  {findingsAll.some((t) => t.status === 'partial' && t.commentsGenerated === 0)
                    ? `Findings & Partial (${formatGroupCount(findingsGroup.length, findingsAll.length)})`
                    : `With Findings (${formatGroupCount(findingsGroup.length, findingsAll.length)})`}
                </span>
                <span className="text-[11px] text-slate-400 tabular-nums">
                  {totalComments} {totalComments === 1 ? 'finding' : 'findings'} ·{' '}
                  {sumGroupCredits(findingsAll).toFixed(1)} cr
                </span>
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 gap-2.5">
                {findingsGroup.map((item, idx) => renderTile(item, 'primary', idx))}
              </div>
            </section>
          )}

          {cleanGroup.length > 0 && (
            <section className={hasPrimaryGroups ? 'pt-3 border-t border-slate-800/70' : ''}>
              <div className="flex items-center justify-between mb-2">
                <span className="text-[10px] font-semibold text-slate-400 uppercase tracking-widest">
                  Clean ({formatGroupCount(cleanGroup.length, cleanAll.length)})
                </span>
                <span className="text-[11px] text-slate-400 tabular-nums">
                  {sumGroupCredits(cleanAll).toFixed(1)} cr
                </span>
              </div>
              <div className="flex flex-wrap gap-2.5">
                {cleanGroup.map((item, idx) => {
                  const clickable = Boolean(onToolSelect);
                  return (
                    <div
                      key={`${item.toolName}-${idx}`}
                      onClick={clickable ? () => onToolSelect?.(item) : undefined}
                      className={`inline-flex items-center gap-2 bg-slate-900/50 border border-slate-800/90 hover:border-slate-700 rounded-lg px-3.5 py-2 transition-colors ${
                        clickable ? 'cursor-pointer' : ''
                      }`}
                      title={`${item.toolName} · Clean · ${safeCredits(item.creditsUsed).toFixed(1)} credits`}
                    >
                      {renderStatusDot(item)}
                      <span className="text-xs font-medium text-slate-200">
                        {item.toolName}
                      </span>
                      <span className="text-slate-600 text-xs" aria-hidden="true">·</span>
                      <span className="text-xs text-slate-400 tabular-nums">
                        {safeCredits(item.creditsUsed).toFixed(1)} cr
                      </span>
                    </div>
                  );
                })}
              </div>
            </section>
          )}
          </div>

          {totalPages > 1 && (
            <div className="flex flex-wrap items-center justify-between gap-3 pt-3 border-t border-slate-800/70 text-[11px]">
              <span className="text-slate-400 tabular-nums">
                Showing {startIdx + 1}–{endIdx} of {totalItems} tools
              </span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  aria-label="Previous page of tools"
                  onClick={() => setPage((p) => Math.max(0, p - 1))}
                  disabled={currentPage === 0}
                  className="px-2.5 py-1 rounded border border-slate-700/70 bg-slate-900/70 text-slate-300 hover:border-slate-500 hover:text-white disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                >
                  ← Prev
                </button>
                <span className="px-2 text-slate-300 tabular-nums">
                  {currentPage + 1} / {totalPages}
                </span>
                <button
                  type="button"
                  aria-label="Next page of tools"
                  onClick={() => setPage((p) => Math.min(totalPages - 1, p + 1))}
                  disabled={currentPage >= totalPages - 1}
                  className="px-2.5 py-1 rounded border border-slate-700/70 bg-slate-900/70 text-slate-300 hover:border-slate-500 hover:text-white disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                >
                  Next →
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
