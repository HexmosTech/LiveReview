// Ported 1:1 from git-lrc:internal/staticserve/static/components/IssueFilterBar.js
// and its CSS (styles.css:4960-5460), as of the git-lrc HEAD current when this port
// was written. Structure, copy text, and hover-delay behavior match exactly:
//   .issue-filter-bar (sticky, own positioning)
//     .issue-filter-main-row: "Issue Filters" title + summary text  |  Open/Hide
//       Filters btn, Reset Filters btn, vote thumbs, Copy Visible Issues btn
//       (git-lrc keeps these inside IssueFilterBar itself, not the separate
//       Toolbar — see DiffViewerPanel.tsx's render order comment)
//     .issue-filter-secondary-row: always-visible "Severity" quick chips
//     .issue-filter-details: hover/focus-within/click-pinned expandable panel,
//       with its OWN header ("Issue Filters" + summary + hint text), opening on
//       hover with a 0.3s delay and closing with a 0.5s delay (not click-only).
// Colors use LiveReview's own Tailwind slate/blue palette rather than git-lrc's
// literal VS-Code rgba values (an agreed exception — everything else here,
// including the exact copy, spacing rhythm, and transition timing, is a direct port).
import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import classNames from 'classnames';
import { Button, Icons, Tooltip } from '../../UIPrimitives';
import { Link } from 'react-router-dom';
import { CategoryGroup, FacetOption, FilterFacets, hasActiveIssueFilters, IssueFilters } from './issueFilters';
import VoteButtons from './VoteButtons';

const CHIP_FOCUS_CLASS =
  'focus:outline-none focus-visible:ring-1 focus-visible:ring-slate-400/50';
const CHIP_BASE_CLASS =
  `inline-flex min-h-[30px] items-center gap-2 rounded-md border px-2.5 text-xs font-semibold transition-colors cursor-pointer ${CHIP_FOCUS_CLASS}`;
const CHIP_ACTIVE_CLASS =
  'border-slate-600/80 bg-slate-800/80 text-slate-100 hover:border-slate-500 hover:bg-slate-700/80 hover:text-white';
const CHIP_PARTIAL_CLASS =
  'border-slate-600/60 bg-slate-800/50 text-slate-300 hover:bg-slate-800/75';
const CHIP_SUB_ACTIVE_CLASS =
  'border-blue-500/40 bg-blue-500/10 text-blue-200 hover:border-blue-400/60 hover:bg-blue-500/20';
const CHIP_INACTIVE_CLASS =
  'border-slate-700/70 bg-slate-900/50 text-slate-400 opacity-60 hover:opacity-90 hover:border-slate-600 hover:bg-slate-800/60 hover:text-slate-200';
const CHIP_PILL_ACTIVE_CLASS = 'bg-white/10 text-current';
const CHIP_PILL_INACTIVE_CLASS = 'bg-slate-800/80 text-slate-400';

const SEVERITY_ACTIVE_CLASSES: Record<string, string> = {
  critical: 'border-red-400/50 bg-red-500/[0.15] text-red-200 hover:bg-red-500/20',
  warning: 'border-amber-400/50 bg-amber-500/[0.15] text-amber-200 hover:bg-amber-500/20',
  info: 'border-sky-400/50 bg-sky-500/[0.15] text-sky-200 hover:bg-sky-500/20',
};

const SEVERITY_INACTIVE_CLASSES: Record<string, string> = {
  critical: CHIP_INACTIVE_CLASS,
  warning: CHIP_INACTIVE_CLASS,
  info: CHIP_INACTIVE_CLASS,
};

const FilterIcon: React.FC<{ size?: number }> = ({ size = 13 }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
    <path d="M22 3H2l8 9.46V19l4 2v-8.54L22 3z" />
  </svg>
);

const XIcon: React.FC<{ size?: number }> = ({ size = 13 }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
    <path d="M6 6l12 12M18 6L6 18" />
  </svg>
);

const Chip: React.FC<{ option: FacetOption; onClick: () => void; severityClass?: string }> = ({ option, onClick, severityClass }) => (
  <button
    type="button"
    onClick={onClick}
    aria-pressed={option.active}
    title={`Toggle ${option.label}`}
    className={classNames(
      CHIP_BASE_CLASS,
      option.active
        ? severityClass || CHIP_ACTIVE_CLASS
        : severityClass || CHIP_INACTIVE_CLASS
    )}
  >
    <span className="max-w-[240px] truncate">{option.label}</span>
    <span
      className={classNames(
        'inline-flex h-5 min-w-[20px] items-center justify-center rounded-full px-1.5 text-[11px] font-bold',
        option.active ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
      )}
    >
      {option.count}
    </span>
  </button>
);

const FILTER_ROW_GRID_CLASS = 'grid grid-cols-[136px_1fr] items-start gap-3';
const FILTER_ROW_LABEL_CLASS = 'pt-1.5 text-[11px] font-bold uppercase tracking-wide text-slate-500';

const FacetSection: React.FC<{ title: string; options: FacetOption[]; onToggle: (value: string) => void }> = ({ title, options, onToggle }) => {
  if (options.length === 0) return null;
  return (
    <div className={FILTER_ROW_GRID_CLASS}>
      <span className={FILTER_ROW_LABEL_CLASS}>{title}</span>
      <div className="flex flex-wrap gap-1.5">
        {options.map((opt) => <Chip key={opt.value} option={opt} onClick={() => onToggle(opt.value)} />)}
      </div>
    </div>
  );
};

interface ToolCategoryGroup {
  category: string;
  count: number;
  tools: FacetOption[];
}

function sortByCountDesc<T extends { count: number }>(items: T[], getLabel: (item: T) => string): T[] {
  return [...items].sort((a, b) => b.count - a.count || getLabel(a).localeCompare(getLabel(b)));
}

function getColumnCountFromWidth(): number {
  if (typeof window === 'undefined') return 2;
  return window.innerWidth >= 768 ? 2 : 1;
}

function useResponsiveColumnCount(): number {
  const [cols, setCols] = useState<number>(getColumnCountFromWidth);
  useEffect(() => {
    const onResize = () => setCols(getColumnCountFromWidth());
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  return cols;
}

function balanceIntoColumns<T>(items: T[], colCount: number, getWeight: (item: T) => number): T[][] {
  const effectiveCols = Math.max(1, Math.min(colCount, items.length));
  const columns: T[][] = Array.from({ length: effectiveCols }, (): T[] => []);
  const weights = new Array<number>(effectiveCols).fill(0);

  items.forEach((item) => {
    let minIdx = 0;
    for (let i = 1; i < effectiveCols; i++) {
      if (weights[i] < weights[minIdx]) {
        minIdx = i;
      }
    }
    columns[minIdx].push(item);
    weights[minIdx] += getWeight(item);
  });

  return columns;
}

const SourceSection: React.FC<{
  tools: FacetOption[];
  onToggleTool: (value: string) => void;
  onToggleTools?: (values: string[], active: boolean) => void;
}> = ({ tools, onToggleTool, onToggleTools }) => {
  if (tools.length === 0) return null;

  const aiOption = tools.find((t) => t.value === 'ai');
  const staticTools = tools.filter((t) => t.value !== 'ai');
  if (staticTools.length === 0) return null;

  const groupsMap = new Map<string, ToolCategoryGroup>();
  staticTools.forEach((tool) => {
    const cat = tool.category?.trim() || 'SAST Tools';
    const group = groupsMap.get(cat) || { category: cat, count: 0, tools: [] };
    group.count += tool.count;
    group.tools.push(tool);
    groupsMap.set(cat, group);
  });

  const orderedCategories = sortByCountDesc(
    [...groupsMap.values()].map((group) => ({
      ...group,
      tools: sortByCountDesc(group.tools, (t) => t.label),
    })),
    (g) => g.category
  );

  const totalStaticCount = staticTools.reduce((acc, t) => acc + t.count, 0);
  const isAllStaticActive = staticTools.length > 0 && staticTools.every((t) => t.active);
  const isAnyStaticActive = staticTools.some((t) => t.active);

  const toggleAllStatic = () => {
    const targetState = !isAllStaticActive;
    if (onToggleTools) {
      onToggleTools(staticTools.map((t) => t.value), targetState);
      return;
    }
    staticTools.forEach((t) => {
      if (t.active !== targetState) {
        onToggleTool(t.value);
      }
    });
  };

  const toggleCategoryGroup = (groupTools: FacetOption[]) => {
    const allActive = groupTools.every((t) => t.active);
    const targetState = !allActive;
    if (onToggleTools) {
      onToggleTools(groupTools.map((t) => t.value), targetState);
      return;
    }
    groupTools.forEach((t) => {
      if (t.active !== targetState) {
        onToggleTool(t.value);
      }
    });
  };

  const colCount = useResponsiveColumnCount();
  const sastColumns = balanceIntoColumns(orderedCategories, colCount, (g) => 2 + g.tools.length);

  return (
    <div className={classNames(FILTER_ROW_GRID_CLASS, 'pt-1.5')}>
      <span className={FILTER_ROW_LABEL_CLASS}>Source</span>
      <div className="grid gap-2.5">
        {/* Line 1: AI Review */}
        {aiOption && (
          <div className="flex items-center">
            <button
              type="button"
              onClick={() => onToggleTool('ai')}
              aria-pressed={aiOption.active}
              title={aiOption.active ? 'Disable AI Review comments' : 'Enable AI Review comments'}
              className={classNames(
                'inline-flex min-h-[32px] items-center gap-2 rounded-md border px-3 text-[13px] font-bold transition-colors cursor-pointer',
                CHIP_FOCUS_CLASS,
                aiOption.active ? CHIP_ACTIVE_CLASS : CHIP_INACTIVE_CLASS
              )}
            >
              <span>AI Review</span>
              <span
                className={classNames(
                  'inline-flex h-5 min-w-[20px] items-center justify-center rounded-full px-1.5 text-[11px] font-bold tabular-nums',
                  aiOption.active ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                )}
              >
                {aiOption.count}
              </span>
            </button>
          </div>
        )}

        {/* Line 2: SAST Tools */}
        <div className="grid gap-2.5">
          <div className="flex items-center">
            <button
              type="button"
              onClick={toggleAllStatic}
              aria-pressed={isAllStaticActive}
              title={isAllStaticActive ? 'Disable all SAST tools' : 'Enable all SAST tools'}
              className={classNames(
                'inline-flex min-h-[32px] items-center gap-2 rounded-md border px-3 text-[13px] font-bold transition-colors cursor-pointer',
                CHIP_FOCUS_CLASS,
                isAllStaticActive
                  ? CHIP_ACTIVE_CLASS
                  : isAnyStaticActive
                  ? CHIP_PARTIAL_CLASS
                  : CHIP_INACTIVE_CLASS
              )}
            >
              <span>SAST Tools</span>
              <span
                className={classNames(
                  'inline-flex h-5 min-w-[20px] items-center justify-center rounded-full px-1.5 text-[11px] font-bold tabular-nums',
                  isAnyStaticActive ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                )}
              >
                {totalStaticCount}
              </span>
            </button>
          </div>

          {/* Level 2: SAST categories indented under Level 1 SAST Tools */}
          <div
            className="ml-2 grid items-start gap-x-6 gap-y-3 border-l border-slate-700/60 pl-3"
            style={{ gridTemplateColumns: `repeat(${sastColumns.length}, minmax(0, 1fr))` }}
          >
            {sastColumns.map((col, colIdx) => (
              <div key={colIdx} className="grid gap-3.5">
                {col.map((catGroup) => {
                  const isCatAllActive = catGroup.tools.every((t) => t.active);
                  const isCatAnyActive = catGroup.tools.some((t) => t.active);

                  return (
                    <div key={catGroup.category} className="grid content-start gap-1.5">
                      <button
                        type="button"
                        onClick={() => toggleCategoryGroup(catGroup.tools)}
                        aria-pressed={isCatAllActive}
                        title={`Toggle all ${catGroup.category} tools`}
                        className={classNames(
                          'inline-flex w-fit min-h-[24px] items-center gap-1.5 rounded-md border px-2 text-xs font-semibold transition-colors cursor-pointer',
                          CHIP_FOCUS_CLASS,
                          isCatAllActive
                            ? CHIP_ACTIVE_CLASS
                            : isCatAnyActive
                            ? CHIP_PARTIAL_CLASS
                            : CHIP_INACTIVE_CLASS
                        )}
                      >
                        <span>{catGroup.category}</span>
                        <span
                          className={classNames(
                            'inline-flex h-4 min-w-[16px] items-center justify-center rounded-full px-1 text-[10px] font-bold tabular-nums',
                            isCatAnyActive ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                          )}
                        >
                          {catGroup.count}
                        </span>
                      </button>

                      {/* Level 3: Individual SAST tools indented under Level 2 category */}
                      <div className="ml-1 flex flex-wrap gap-1 border-l border-slate-700/50 pl-2">
                        {catGroup.tools.map((tool) => (
                          <button
                            key={tool.value}
                            type="button"
                            onClick={() => onToggleTool(tool.value)}
                            aria-pressed={tool.active}
                            title={`Toggle ${tool.label}`}
                            className={classNames(
                              'inline-flex min-h-[20px] items-center gap-1 rounded-full border px-1.5 text-[11px] font-semibold transition-colors cursor-pointer',
                              CHIP_FOCUS_CLASS,
                              tool.active ? CHIP_SUB_ACTIVE_CLASS : CHIP_INACTIVE_CLASS
                            )}
                          >
                            <span>{tool.label}</span>
                            <span
                              className={classNames(
                                'inline-flex h-3.5 min-w-[14px] items-center justify-center rounded-full px-1 text-[10px] font-bold tabular-nums',
                                tool.active ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                              )}
                            >
                              {tool.count}
                            </span>
                          </button>
                        ))}
                      </div>
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
};

const CategoryTree: React.FC<{
  groups: CategoryGroup[];
  onToggleCategory: (value: string, childSubcategories: string[]) => void;
  onToggleSubcategory: (value: string) => void;
}> = ({ groups, onToggleCategory, onToggleSubcategory }) => {
  const colCount = useResponsiveColumnCount();
  if (groups.length === 0) return null;
  const orderedGroups = sortByCountDesc(
    groups.map((group) => ({
      ...group,
      subcategories: sortByCountDesc(group.subcategories, (s) => s.label),
    })),
    (g) => g.label
  );
  const categoryColumns = balanceIntoColumns(orderedGroups, colCount, (g) => 2 + Math.ceil(g.subcategories.length / 3));

  return (
    <div className={classNames(FILTER_ROW_GRID_CLASS, 'pt-1.5')}>
      <span className={FILTER_ROW_LABEL_CLASS}>Classification</span>
      <div
        className="grid items-start gap-x-6 gap-y-2.5"
        style={{ gridTemplateColumns: `repeat(${categoryColumns.length}, minmax(0, 1fr))` }}
      >
        {categoryColumns.map((col, colIdx) => (
          <div key={colIdx} className="grid gap-3">
            {col.map((group) => {
              const hasSubs = group.subcategories.length > 0;
              const isAllSubsActive = !hasSubs || group.subcategories.every((s) => s.active);
              const isAnySubActive = !hasSubs || group.subcategories.some((s) => s.active);
              const isCatActive = group.active && isAnySubActive;
              return (
              <div key={group.value} className="grid content-start gap-1.5">
                <button
                  type="button"
                  onClick={() => onToggleCategory(group.value, group.subcategories.map((s) => s.value))}
                  aria-pressed={isCatActive}
                  title={`Toggle main category ${group.label}`}
                  className={classNames(
                    'inline-flex w-fit min-h-[24px] items-center gap-1.5 rounded-md border px-2 text-xs font-bold transition-colors cursor-pointer',
                    CHIP_FOCUS_CLASS,
                    !isCatActive
                      ? CHIP_INACTIVE_CLASS
                      : isAllSubsActive
                      ? CHIP_ACTIVE_CLASS
                      : CHIP_PARTIAL_CLASS
                  )}
                >
                  <span>{group.label}</span>
                  <span
                    className={classNames(
                      'inline-flex h-4 min-w-[16px] items-center justify-center rounded-full px-1 text-[10px] font-bold tabular-nums',
                      isCatActive ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                    )}
                  >
                    {group.count}
                  </span>
                </button>
                {group.subcategories.length > 0 && (
                  <div className="flex flex-wrap gap-1 border-l border-slate-700/50 pl-2">
                    {group.subcategories.map((sub) => (
                      <button
                        key={sub.value}
                        type="button"
                        onClick={() => onToggleSubcategory(sub.value)}
                        aria-pressed={sub.active}
                        title={`Toggle subcategory ${sub.label}`}
                        className={classNames(
                          'inline-flex min-h-[20px] items-center gap-1 rounded-full border px-1.5 text-[11px] font-semibold transition-colors cursor-pointer',
                          CHIP_FOCUS_CLASS,
                          sub.active ? CHIP_SUB_ACTIVE_CLASS : CHIP_INACTIVE_CLASS
                        )}
                      >
                        <span>{sub.label}</span>
                        <span
                          className={classNames(
                            'inline-flex h-3.5 min-w-[14px] items-center justify-center rounded-full px-1 text-[10px] font-bold tabular-nums',
                            sub.active ? CHIP_PILL_ACTIVE_CLASS : CHIP_PILL_INACTIVE_CLASS
                          )}
                        >
                          {sub.count}
                        </span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
              );
            })}
          </div>
        ))}
      </div>
    </div>
  );
};

export interface DeliveryControlProps {
  active: 'all' | 'posted' | 'withheld' | 'none';
  counts: { posted: number; withheld: number };
  skipCount: number;
  onToggle: (bucket: 'posted' | 'withheld') => void;
  onClearSkip: () => void;
}

interface IssueFilterBarProps {
  reviewId: number;
  filters: IssueFilters;
  facets: FilterFacets;
  deliveryControl?: DeliveryControlProps;
  onToggleSeverity: (value: string) => void;
  onToggleConfidence: (value: string) => void;
  onToggleType: (value: string) => void;
  onToggleCategory: (value: string, childSubcategories: string[]) => void;
  onToggleSubcategory: (value: string) => void;
  onToggleTool: (value: string) => void;
  onToggleTools?: (values: string[], active: boolean) => void;
  onReset: () => void;
  onCopyVisibleIssues: () => void;
  copyStatus: 'idle' | 'copied' | 'empty';
}

const HOVER_OPEN_DELAY_MS = 300;
const HOVER_CLOSE_DELAY_MS = 300;

const IssueFilterBar: React.FC<IssueFilterBarProps> = ({
  reviewId, filters, facets, deliveryControl, onToggleSeverity, onToggleConfidence, onToggleType,
  onToggleCategory, onToggleSubcategory, onToggleTool, onToggleTools, onReset, onCopyVisibleIssues, copyStatus,
}) => {
  const [openMode, setOpenMode] = useState<'hover' | 'click' | null>(null);
  const [suppressHover, setSuppressHover] = useState(false);
  const [hasMoreBelow, setHasMoreBelow] = useState(false);
  const [isAtStickyTop, setIsAtStickyTop] = useState(true);
  const isPinnedOpen = openMode !== null;
  const isClickOpen = openMode === 'click';
  const barRef = useRef<HTMLDivElement>(null);
  const detailsInnerRef = useRef<HTMLDivElement>(null);
  const hoverOpenTimerRef = useRef<number | null>(null);
  const hoverCloseTimerRef = useRef<number | null>(null);

  const clearHoverOpenTimer = () => {
    if (hoverOpenTimerRef.current !== null) {
      window.clearTimeout(hoverOpenTimerRef.current);
      hoverOpenTimerRef.current = null;
    }
  };

  const clearHoverCloseTimer = () => {
    if (hoverCloseTimerRef.current !== null) {
      window.clearTimeout(hoverCloseTimerRef.current);
      hoverCloseTimerRef.current = null;
    }
  };

  const clearHoverTimers = () => {
    clearHoverOpenTimer();
    clearHoverCloseTimer();
  };

  useEffect(() => clearHoverTimers, []);

  useEffect(() => {
    if (!isPinnedOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        clearHoverTimers();
        setOpenMode(null);
        setSuppressHover(true);
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [isPinnedOpen]);

  const computeHasMoreBelow = () => {
    const scroller = detailsInnerRef.current;
    if (!scroller || !isPinnedOpen) return false;
    const remaining = scroller.scrollHeight - (scroller.scrollTop + scroller.clientHeight);
    return scroller.scrollHeight > scroller.clientHeight + 4 && remaining > 8;
  };

  useLayoutEffect(() => {
    setHasMoreBelow(computeHasMoreBelow());
  }, [isPinnedOpen, facets]);

  useEffect(() => {
    if (!isPinnedOpen) {
      setHasMoreBelow(false);
      setIsAtStickyTop(true);
      return;
    }

    const canScrollPageDown = () => {
      const doc = document.documentElement;
      return window.scrollY + window.innerHeight < doc.scrollHeight - 2;
    };

    const checkAtStickyTop = () => {
      const barEl = barRef.current;
      if (!barEl) return true;
      const stickyTopPx = parseFloat(window.getComputedStyle(barEl).top) || 64;
      return barEl.getBoundingClientRect().top <= stickyTopPx + 4 || !canScrollPageDown();
    };

    const syncStickyPosition = () => {
      const next = checkAtStickyTop();
      setIsAtStickyTop((prev) => (prev === next ? prev : next));
    };

    const syncScrollMore = () => {
      requestAnimationFrame(() => setHasMoreBelow(computeHasMoreBelow()));
    };

    syncStickyPosition();
    syncScrollMore();
    window.addEventListener('scroll', syncStickyPosition, { passive: true });
    window.addEventListener('resize', syncStickyPosition);
    window.addEventListener('resize', syncScrollMore);

    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined' && detailsInnerRef.current) {
      observer = new ResizeObserver(syncScrollMore);
      observer.observe(detailsInnerRef.current);
    }

    const normalizeWheelDeltaY = (e: WheelEvent) => {
      if (e.deltaMode === 1) return e.deltaY * 40;
      if (e.deltaMode === 2) return e.deltaY * (window.innerHeight || 600);
      return e.deltaY;
    };

    const barEl = barRef.current;
    const handleWheel = (e: WheelEvent) => {
      const scroller = detailsInnerRef.current;
      if (!scroller) return;

      // Before the filter bar reaches sticky top-16 (while the page can still scroll down),
      // let native browser wheel/trackpad momentum scroll the page up smoothly to top-16.
      if (e.deltaY > 0 && !checkAtStickyTop()) {
        return;
      }

      const maxScrollTop = scroller.scrollHeight - scroller.clientHeight;
      // When all filter options already fit without internal overflow, never block page scrolling.
      if (maxScrollTop <= 1) {
        return;
      }

      const atTop = scroller.scrollTop <= 0 && e.deltaY < 0;
      const atBottom = scroller.scrollTop >= maxScrollTop - 1 && e.deltaY > 0;
      if (atTop || atBottom) {
        return;
      }

      const targetInScroller = e.target instanceof Node && scroller.contains(e.target);
      const isScrollerOverflowAuto = window.getComputedStyle(scroller).overflowY !== 'hidden';
      if (!targetInScroller || !isScrollerOverflowAuto) {
        e.preventDefault();
        scroller.scrollTop += normalizeWheelDeltaY(e);
        syncScrollMore();
      }
    };

    barEl?.addEventListener('wheel', handleWheel, { passive: false });
    return () => {
      window.removeEventListener('scroll', syncStickyPosition);
      window.removeEventListener('resize', syncStickyPosition);
      window.removeEventListener('resize', syncScrollMore);
      observer?.disconnect();
      barEl?.removeEventListener('wheel', handleWheel);
    };
  }, [isPinnedOpen, facets]);

  const handleDetailsScroll = () => setHasMoreBelow(computeHasMoreBelow());

  const handleScrollMore = () => {
    const scroller = detailsInnerRef.current;
    if (!scroller) return;
    const step = Math.max(160, Math.round(scroller.clientHeight * 0.7));
    if (typeof scroller.scrollBy === 'function') {
      scroller.scrollBy({ top: step, behavior: 'smooth' });
    } else {
      scroller.scrollTop += step;
    }
  };

  if (facets.total === 0 && !deliveryControl) return null;
  const hasActiveFilters =
    hasActiveIssueFilters(filters) ||
    (!!deliveryControl && (deliveryControl.active !== 'all' || deliveryControl.skipCount > 0));
  const filterLabel = facets.visible === facets.total ? `${facets.total} issues visible` : `${facets.visible} of ${facets.total} visible`;

  const openFilters = (mode: 'hover' | 'click') => {
    clearHoverTimers();
    setOpenMode(mode);
    setSuppressHover(false);
  };

  const closeFilters = (target?: HTMLButtonElement | null) => {
    clearHoverTimers();
    setOpenMode(null);
    setSuppressHover(true);
    target?.blur();
  };

  const handleMouseEnter = () => {
    clearHoverCloseTimer();
    if (isPinnedOpen || suppressHover) return;
    clearHoverOpenTimer();
    hoverOpenTimerRef.current = window.setTimeout(() => {
      hoverOpenTimerRef.current = null;
      openFilters('hover');
    }, HOVER_OPEN_DELAY_MS);
  };

  const handleMouseLeave = () => {
    clearHoverOpenTimer();
    setSuppressHover(false);
    if (openMode === 'hover') {
      clearHoverCloseTimer();
      hoverCloseTimerRef.current = window.setTimeout(() => {
        hoverCloseTimerRef.current = null;
        setOpenMode((prev) => (prev === 'hover' ? null : prev));
      }, HOVER_CLOSE_DELAY_MS);
    }
  };

  const handleToggleOpen = (e: React.MouseEvent<HTMLButtonElement>) => {
    if (!isClickOpen) {
      openFilters('click');
      return;
    }
    closeFilters(e.currentTarget);
  };

  return (
    <div
      ref={barRef}
      data-issue-filter-bar
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
      className={classNames(
        'issue-filter-bar sticky top-16 z-40 flex flex-col gap-3 rounded-md border border-slate-700 bg-slate-800/95 px-3 py-2.5 shadow-lg backdrop-blur',
        isClickOpen && 'expanded',
        openMode === 'hover' && 'hover-open',
        isPinnedOpen && 'rounded-b-none border-b-0 shadow-[0_14px_28px_rgba(0,0,0,0.28)]',
        suppressHover && 'suppress-hover'
      )}
    >
      <div className="flex min-w-0 items-center justify-between gap-3">
        <div className="flex shrink-0 flex-wrap items-center gap-2.5">
          <span className="text-xs font-bold uppercase tracking-wide text-slate-200">Issue Filters</span>
          <span className="text-[13px] text-slate-400">{filterLabel}</span>
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          <button
            type="button"
            onClick={handleToggleOpen}
            onMouseEnter={clearHoverOpenTimer}
            aria-expanded={isClickOpen}
            title={isClickOpen ? 'Hide filter options' : 'Open filter options'}
            className={classNames(
              'inline-flex min-h-[32px] items-center gap-1.5 rounded-md border px-3 text-xs font-semibold cursor-pointer transition-colors',
              CHIP_FOCUS_CLASS,
              isClickOpen
                ? 'border-blue-400/50 bg-blue-500/[0.16] text-blue-200 hover:bg-blue-500/20'
                : 'border-slate-700/80 bg-slate-800/50 text-slate-300 hover:border-slate-600 hover:bg-slate-800/80 hover:text-slate-100'
            )}
          >
            <FilterIcon />
            <span>{isClickOpen ? 'Hide Filters' : 'Open Filters'}</span>
          </button>
          {hasActiveFilters && (
            <button
              type="button"
              onClick={onReset}
              title="Reset all issue filters"
              className={classNames(
                'inline-flex min-h-[32px] items-center gap-1.5 rounded-md border border-slate-700/80 bg-slate-800/50 px-3 text-xs font-semibold text-slate-300 hover:bg-slate-800 hover:text-slate-100 cursor-pointer transition-colors',
                CHIP_FOCUS_CLASS
              )}
            >
              <XIcon />
              <span>Reset Filters</span>
            </button>
          )}
          <div className="flex items-center gap-1">
            <VoteButtons reviewId={reviewId} sourceType="pr_level" size="sm" />
          </div>
          <Button
            variant="outline"
            size="sm"
            onClick={onCopyVisibleIssues}
            title="Copy all visible issues to clipboard"
            className={
              copyStatus === 'empty'
                ? '!border-amber-500/50 !bg-amber-500/15 !text-amber-200 hover:!bg-amber-500/20 focus:!ring-amber-400/50'
                : undefined
            }
          >
            {copyStatus === 'copied' ? 'Copied!' : copyStatus === 'empty' ? 'No Visible Issues' : 'Copy Visible Issues'}
          </Button>
        </div>
      </div>

      {deliveryControl && (
        <div className={FILTER_ROW_GRID_CLASS}>
          <div className="flex min-h-[30px] items-center gap-1.5 whitespace-nowrap">
            <span className="text-[11px] font-bold uppercase tracking-wide text-slate-500">Comment Status</span>
            <Tooltip
              content="Filter by whether comments were posted to the PR or withheld in LiveReview by your PR Comments rules."
              position="right"
            >
              <span
                role="img"
                tabIndex={0}
                aria-label="Filter by comment status"
                className="inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-slate-600 bg-slate-800/80 text-[10px] font-semibold text-slate-400 focus:outline-none focus-visible:ring-1 focus-visible:ring-blue-400"
              >
                i
              </span>
            </Tooltip>
          </div>
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <Chip
                option={{
                  value: 'posted',
                  label: 'Posted to PR',
                  count: deliveryControl.counts.posted,
                  active: deliveryControl.active === 'all' || deliveryControl.active === 'posted',
                }}
                onClick={() => deliveryControl.onToggle('posted')}
              />
              <Chip
                option={{
                  value: 'withheld',
                  label: 'Withheld',
                  count: deliveryControl.counts.withheld,
                  active: deliveryControl.active === 'all' || deliveryControl.active === 'withheld',
                }}
                onClick={() => deliveryControl.onToggle('withheld')}
              />
              {deliveryControl.active === 'withheld' && deliveryControl.skipCount > 0 && (
                <button
                  type="button"
                  onClick={deliveryControl.onClearSkip}
                  aria-label={`Remove Skipping first ${deliveryControl.skipCount} withheld filter`}
                  className={classNames(
                    CHIP_BASE_CLASS,
                    'border-blue-400/50 bg-blue-500/20 text-blue-100 hover:bg-blue-500/30 hover:text-white'
                  )}
                >
                  <span>Skipping first {deliveryControl.skipCount}</span>
                  <Icons.Close />
                </button>
              )}
            </div>
            <Link
              to="/settings#pr-comments"
              title="Configure PR comment withholding rules"
              className="inline-flex min-h-[30px] items-center gap-1.5 rounded-md border border-slate-700 bg-slate-900/70 px-2.5 text-xs font-medium text-slate-300 transition-colors hover:border-slate-500 hover:bg-slate-800 hover:text-white"
            >
              <Icons.Settings />
              <span>Settings</span>
            </Link>
          </div>
        </div>
      )}

      <div className={FILTER_ROW_GRID_CLASS}>
        <span className={FILTER_ROW_LABEL_CLASS}>Severity</span>
        <div className="flex min-w-0 flex-wrap gap-1.5">
          {facets.severities.map((opt) => (
            <Chip
              key={opt.value}
              option={opt}
              onClick={() => onToggleSeverity(opt.value)}
              severityClass={opt.active ? SEVERITY_ACTIVE_CLASSES[opt.value] : SEVERITY_INACTIVE_CLASSES[opt.value]}
            />
          ))}
        </div>
      </div>

      <div
        className={classNames(
          'issue-filter-details grid pt-0',
          isPinnedOpen
            ? 'pointer-events-auto absolute -left-px -right-px top-full z-40 grid-rows-[1fr] rounded-b-md border border-t-0 border-slate-700 bg-slate-800/[0.99] px-3 pb-2 pt-1 opacity-100 shadow-[0_18px_36px_rgba(0,0,0,0.45)] backdrop-blur-md'
            : 'pointer-events-none grid-rows-[0fr] opacity-0'
        )}
      >
        <div
          ref={detailsInnerRef}
          onScroll={handleDetailsScroll}
          className={classNames(
            'issue-filter-details-inner grid min-h-0 gap-3 pt-0.5',
            isPinnedOpen
              ? classNames(
                  'max-h-[calc(80vh-5rem)] pr-1.5 [scrollbar-gutter:stable] [&::-webkit-scrollbar-button]:hidden',
                  isAtStickyTop ? 'overflow-y-auto' : 'overflow-y-hidden'
                )
              : 'overflow-hidden'
          )}
        >
          <FacetSection title="Confidence" options={facets.confidences} onToggle={onToggleConfidence} />
          <FacetSection title="Type" options={facets.types} onToggle={onToggleType} />
          <CategoryTree groups={facets.categoryGroups} onToggleCategory={onToggleCategory} onToggleSubcategory={onToggleSubcategory} />
          {facets.tools.length > 0 && (
            <SourceSection tools={facets.tools} onToggleTool={onToggleTool} onToggleTools={onToggleTools} />
          )}
          <div className="-mt-6 flex justify-end">
            <button
              type="button"
              onClick={(e) => closeFilters(e.currentTarget)}
              className={classNames(
                'inline-flex items-center gap-1.5 rounded-md border border-slate-700/80 bg-slate-800/60 px-2.5 py-1 text-xs font-semibold text-slate-300 hover:bg-slate-700/70 hover:text-white cursor-pointer transition-colors',
                CHIP_FOCUS_CLASS
              )}
            >
              <span>Collapse Filters</span>
            </button>
          </div>
        </div>
        {isPinnedOpen && hasMoreBelow && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 flex items-end justify-end rounded-b-md bg-gradient-to-t from-slate-900/95 via-slate-900/75 to-transparent pl-4 pr-5 pb-2.5 pt-8">
            <button
              type="button"
              onClick={handleScrollMore}
              className={classNames(
                'pointer-events-auto inline-flex items-center gap-1 rounded-full border border-blue-400/50 bg-slate-900/95 px-2.5 py-1 text-[11px] font-semibold text-blue-200 shadow-lg hover:border-blue-400 hover:bg-slate-800 hover:text-white cursor-pointer transition-colors',
                CHIP_FOCUS_CLASS
              )}
            >
              <span>More filters</span>
              <svg className="h-3 w-3" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
                <path d="M4 6l4 4 4-4" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </button>
          </div>
        )}
      </div>
    </div>
  );
};

export default IssueFilterBar;
