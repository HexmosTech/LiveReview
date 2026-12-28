// Ported from git-lrc:internal/staticserve/static/app.js and Toolbar.js.
// Layout: sidebar (left, sticky) | main-content (flex-1) | comment nav (floating).
//
// Navigation (file/hunk/comment jumps) uses react-router's own useSearchParams
// rather than writing to location.hash directly — LiveReview's HashRouter
// already owns location.hash for page routing (#/reviews/82), so a second,
// competing hash write there would corrupt route navigation. Search params
// live inside the router's own owned URL space (#/reviews/82?to=...), so this
// is entirely router-native: it shows up in the URL bar, survives reload
// (real deep-linking — a step beyond git-lrc's own behavior, which doesn't
// read location.hash on initial mount either), and works with the browser
// Back/Forward buttons via the router's normal history subscription.
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import classNames from 'classnames';
import { useSearchParams } from 'react-router-dom';
import { Alert, Button, EmptyState, Icons, Spinner } from '../../UIPrimitives';
import { getDiffReview, getReviewEvents, postRemainingReviewComments } from '../../../api/reviews';
import { getGitHubAppInstallCheck, startGitHubAppConnect } from '../../../api/githubApp';
import { showRedirectOverlay } from '../../../utils/redirectOverlay';
import { notify } from '../../../utils/notify';
import { isProviderOverloadError, ProviderIssue } from '../../../utils/aiProviderErrors';
import { BlastRadiusReport, DiffReviewComment, DiffReviewFile, DiffReviewStatusResponse } from '../../../types/reviews';
import {
  appendStreamedCommentsToFiles,
  EVENTS_POLL_LIMIT,
  extractExternalCommentsFromEvents,
  extractNewEvents,
  inferReviewStatusFromEvents,
  shouldClearStreamedComments,
  sinceWithOverlap,
} from './reviewStreamState';
import type { RiskScore } from '../RiskAssessment';
import { attachBlastData, buildBlastLookup, flattenFilesByRisk, hasBlastRadiusData, sortFilesByBlastRadius } from '../../../lib/blastRadius';
import { commentDomId, fileNavId, scrollElementIntoViewBelowStickyBars } from './diffUtils';
import {
  buildFilterFacets,
  commentMatchesFilters,
  countFileVisibleComments,
  createDefaultIssueFilters,
  IssueFilters,
  toggleCategoryFilter,
  toggleConfidenceFilter,
  toggleSeverityFilter,
  toggleSubcategoryFilter,
  toggleTypeFilter,
  toggleToolFilter,
  setToolsFilter,
} from './issueFilters';
import FileBlock from './FileBlock';
import Sidebar, { HunkNav } from './Sidebar';
import IssueFilterBar from './IssueFilterBar';
import CommentNav, { NavComment } from './CommentNav';
import { HiddenCommentsContext } from './CommentThread';
import SummaryPanel from './SummaryPanel';
import { buildPerformanceSnapshot, getFirstRenderTime, getPerformanceNow, recordFirstRenderTime } from './reviewPerformance';
import { buildFilterTreeFromFiles } from './filterTreeBuilder';
import {
  computeScopedHiddenIndexes,
  encodeFiltersToTreeHide,
  encodeHideToken,
  isFilterViewEmpty,
  resolveFilterViewFromParams,
  ResolvedFilterView,
  saveFilterViewToStorage,
  SortMode,
} from './filterUrlState';

interface DiffViewerPanelProps {
  reviewId: number;
  // Optional static fixture data (e.g. /reviews/test UI sandbox); skips all API calls when provided.
  initialData?: DiffReviewStatusResponse;
  // Fetched by the review page, which also shows the "skipped" alert at the top.
  blastReport?: BlastRadiusReport;
  // Receives each scored change's badge score (blended with its findings) for the page header.
  onRiskScores?: (scores: RiskScore[]) => void;
  // Receives the live (filter-applied) total comment count, so the page
  // header can show it instead of this panel rendering its own line.
  onCommentCount?: (count: number) => void;
  // The review's real wall-clock start time (ISO string), used to seed the
  // "Elapsed"/"time to first comment" baseline so it reflects when the review
  // actually started rather than resetting to "now" on every page refresh.
  reviewStartedAt?: string;
  // Whether the review failed because its AI provider was overloaded (found in its error events), and what to call
  // its model. The page computes it from the events it already has.
  providerIssue?: ProviderIssue;
  // Opens the Events tab on the failure (the "Click here to view detail." link of a failed review).
  onViewFailureDetail?: () => void;
  // Terminal status from parent review record so event polling stops even if completion event was missed.
  reviewStatus?: string;
}

// Translates a wall-clock timestamp into the same domain as getPerformanceNow()
// (which is performance.now() - monotonic since page load, not wall-clock), so
// the elapsed-time baseline survives a refresh instead of resetting to "now".
function baselineFromStartedAt(reviewStartedAt: string | undefined): number {
  if (reviewStartedAt) {
    const startedMs = new Date(reviewStartedAt).getTime();
    if (Number.isFinite(startedMs)) {
      return startedMs - Date.now() + getPerformanceNow();
    }
  }
  return getPerformanceNow();
}

// Mirrors git-lrc's SORT_MODE_RISK_FLAT / SORT_MODE_RISK_FILE / SORT_MODE_DIFF
// exactly (Toolbar.js's SORT_MODE_OPTIONS), including labels/titles.
const SORT_MODE_OPTIONS: { mode: SortMode; label: string; title: string }[] = [
  { mode: 'risk-flat', label: 'Score: Whole', title: 'One ranked stream: every hunk across the whole diff ordered by risk score, highest first' },
  { mode: 'risk-file', label: 'Score: Per file', title: 'Keep files together; order hunks inside each file by risk score' },
  { mode: 'diff', label: 'Diff order', title: 'Original diff order: files and hunks as they appear in the diff' },
];

function buildVisibleCommentNav(files: DiffReviewFile[], filters: IssueFilters): NavComment[] {
  const nav: NavComment[] = [];
  files.forEach((file) => {
    (file.comments || []).forEach((comment, idx) => {
      if (commentMatchesFilters(comment, filters)) {
        nav.push({ id: commentDomId(file.file_path, comment, idx), filePath: file.file_path });
      }
    });
  });
  return nav;
}

// Ported from git-lrc:app.js's hunkNav construction. In the whole-diff risk
// view a file's hunks are scattered through the ranked stream, so the
// sidebar (which always shows the real, unflattened file list — see
// Sidebar.js's own comment) needs a lookup from real file_path to each of
// that file's hunks' position in the flattened stream, to render a "Hunk n"
// submenu. Outside that view this stays empty — hunks are already visible
// directly under their file, no submenu needed (Sidebar.js:11-20).
function buildHunkNav(flatFiles: DiffReviewFile[], filters: IssueFilters): HunkNav {
  const nav: HunkNav = {};
  flatFiles.forEach((entry) => {
    if (typeof entry.sourceHunkNumber !== 'number') return;
    const list = nav[entry.file_path] || (nav[entry.file_path] = []);
    list.push({
      targetId: fileNavId(entry),
      hunkNum: entry.sourceHunkNumber,
      score: typeof entry.hunks[0]?.BlastRadius === 'number' ? entry.hunks[0].BlastRadius : null,
      commentCount: countFileVisibleComments(entry, filters),
    });
  });
  Object.values(nav).forEach((list) => list.sort((a, b) => a.hunkNum - b.hunkNum));
  return nav;
}

function buildCopyText(files: DiffReviewFile[], filters: IssueFilters, hiddenIds?: Set<string>): string {
  const lines: string[] = [];
  let counter = 1;
  files.forEach((file) => {
    (file.comments || []).forEach((comment, idx) => {
      if (!commentMatchesFilters(comment, filters)) return;
      if (hiddenIds && hiddenIds.has(commentDomId(file.file_path, comment, idx))) return;
      lines.push(`${counter}. ${file.file_path}:${comment.line} [${(comment.severity || 'info').toUpperCase()}] ${comment.content}`);
      counter++;
    });
  });
  return lines.join('\n\n');
}

// The DOM id to scroll to, plus (when jumping into a hunk/comment) the
// file_path that must be expanded first for that element to exist at all.
interface DiffNavTarget {
  to: string;
  file?: string;
}

const ViewDetailLink: React.FC<{ onViewFailureDetail?: () => void }> = ({ onViewFailureDetail }) =>
  onViewFailureDetail ? (
    <button
      type="button"
      onClick={onViewFailureDetail}
      className="font-medium underline underline-offset-2 hover:text-white"
    >
      Click here to view detail.
    </button>
  ) : (
    <>The Events tab has the full detail.</>
  );

const DiffViewerPanel: React.FC<DiffViewerPanelProps> = ({
  reviewId,
  initialData,
  blastReport,
  onRiskScores,
  onCommentCount,
  reviewStartedAt,
  providerIssue,
  onViewFailureDetail,
  reviewStatus,
}) => {
  const [data, setData] = useState<DiffReviewStatusResponse | null>(initialData ?? null);
  const [loading, setLoading] = useState(!initialData);
  const [error, setError] = useState<string | null>(null);
  // Comments streamed in live via batch events while the review is still
  // running (see reviewStreamState.ts). Cleared once the final, authoritative
  // getDiffReview fetch lands on completion -- that response already carries
  // the real (possibly helper-polished) comments, so there's nothing left to
  // merge on top of it.
  const [streamedComments, setStreamedComments] = useState<(DiffReviewComment & { file_path: string })[]>([]);
  const seenEventIdsRef = React.useRef<Set<string>>(new Set());
  const lastEventTimeRef = React.useRef<string | null>(null);
  // Time-to-first-comment tracking (ported from git-lrc's review_performance_state.mjs -
  // see reviewPerformance.ts). baselineMs is set once, when this panel first mounts for
  // this review; commentRenderTimes records the first moment each individual comment
  // (by its stable DOM id) actually renders, streamed or final.
  const baselineMsRef = useRef<number>(baselineFromStartedAt(reviewStartedAt));
  const [commentRenderTimes, setCommentRenderTimes] = useState<Record<string, number>>({});
  const recordCommentRendered = useCallback((commentKey: string) => {
    setCommentRenderTimes((prev) => recordFirstRenderTime(prev, commentKey, getPerformanceNow()));
  }, []);
  // Ticks the "Elapsed Xs" banner text forward once a second while waiting
  // for the first comment - without this, it would only update whenever a
  // poll happens to bring new events, and otherwise sit frozen.
  const [, forcePerfTick] = useState(0);
  const hasFirstComment = getFirstRenderTime(commentRenderTimes) !== null;
  useEffect(() => {
    if (hasFirstComment || data?.status === 'completed' || data?.status === 'failed') return;
    const tick = setInterval(() => forcePerfTick((n) => n + 1), 1000);
    return () => clearInterval(tick);
  }, [hasFirstComment, data?.status]);
  const blastLookup = useMemo(() => (blastReport ? buildBlastLookup(blastReport) : undefined), [blastReport]);
  const [expandedFiles, setExpandedFiles] = useState<Record<string, boolean>>(() => {
    const initial: Record<string, boolean> = {};
    (initialData?.files || []).forEach((f) => {
      initial[f.file_path] = true;
    });
    return initial;
  });
  const [searchParams, setSearchParams] = useSearchParams();
  const [activeFileId, setActiveFileId] = useState<string | null>(null);
  const [copyStatus, setCopyStatus] = useState<'idle' | 'copied' | 'empty'>('idle');
  const [hiddenCommentIds, setHiddenCommentIds] = useState<Set<string>>(() => new Set());
  const setCommentHidden = useCallback((domId: string, hidden: boolean) => {
    setHiddenCommentIds((prev) => {
      const next = new Set(prev);
      if (hidden) next.add(domId);
      else next.delete(domId);
      return next;
    });
  }, []);
  const hiddenCommentsValue = useMemo(
    () => ({ hiddenIds: hiddenCommentIds, setHidden: setCommentHidden }),
    [hiddenCommentIds, setCommentHidden]
  );
  const [installing, setInstalling] = useState(false);
  const triggeredActionRef = useRef<string | null>(null);

  const filterTree = useMemo(
    () => (data?.filter_tree && data.filter_tree.length > 0 ? data.filter_tree : buildFilterTreeFromFiles(data?.files)),
    [data?.filter_tree, data?.files]
  );
  const resolvedView = useMemo(
    () => resolveFilterViewFromParams(reviewId, searchParams, filterTree),
    [reviewId, searchParams, filterTree]
  );
  const { deliveryView, viewWithheld, skipCount, sortMode, filters, scopedPairs } = resolvedView;
  const actionParam = searchParams.get('action');

  const updateFilterViewInUrl = useCallback(
    (updater: (curr: ResolvedFilterView) => ResolvedFilterView) => {
      React.startTransition(() => {
        setSearchParams((prev) => {
          const curr = resolveFilterViewFromParams(reviewId, prev, filterTree);
          const updated = updater(curr);
          const next = new URLSearchParams(prev);
          for (const k of [
            'id',
            'fid',
            'f',
            'hide',
            'view',
            'skip',
            'sort',
            'hide_severity',
            'hide_confidence',
            'hide_type',
            'hide_category',
            'hide_subcategory',
            'hide_tool',
          ]) {
            next.delete(k);
          }
          if (filterTree && filterTree.length > 0) {
            const hideTokens = encodeFiltersToTreeHide(filterTree, updated.filters);
            const numericIds: number[] = [];
            const nonNumericTokens: string[] = [];
            for (const tok of hideTokens) {
              const parsed = parseInt(tok, 10);
              if (/^\d+$/.test(tok) && Number.isFinite(parsed)) {
                numericIds.push(parsed);
              } else {
                nonNumericTokens.push(tok);
              }
            }
            if (updated.scopedPairs && updated.scopedPairs.length > 0) {
              nonNumericTokens.push(...updated.scopedPairs);
            }
            if (nonNumericTokens.length > 0) {
              next.set('hide', [...numericIds.map(String), ...nonNumericTokens].join(','));
              if (updated.deliveryView !== 'all') {
                next.set('view', updated.deliveryView);
              }
              if (updated.deliveryView === 'withheld' && updated.skipCount > 0) {
                next.set('skip', String(updated.skipCount));
              }
            } else {
              const token = encodeHideToken(numericIds, updated.deliveryView, updated.skipCount);
              if (token) next.set('hide', token);
            }
            if (updated.sortMode !== 'risk-flat') {
              next.set('sort', updated.sortMode);
            }
          } else if (!isFilterViewEmpty(updated)) {
            const id = saveFilterViewToStorage(reviewId, updated);
            next.set('id', id);
          }
          return next;
        });
      });
    },
    [reviewId, setSearchParams, filterTree]
  );

  const setSortMode = useCallback(
    (mode: SortMode) => {
      updateFilterViewInUrl((curr) => ({ ...curr, sortMode: mode }));
    },
    [updateFilterViewInUrl]
  );

  const updateFiltersInUrl = useCallback(
    (updater: (curr: IssueFilters) => IssueFilters) => {
      updateFilterViewInUrl((curr) => ({ ...curr, filters: updater(curr.filters) }));
    },
    [updateFilterViewInUrl]
  );

  useEffect(() => {
    if (actionParam !== 'post-remaining' || !reviewId) return;
    const key = `${reviewId}:${actionParam}`;
    if (triggeredActionRef.current === key) return;
    triggeredActionRef.current = key;

    let cancelled = false;
    postRemainingReviewComments(reviewId)
      .then((res) => {
        if (cancelled) return;
        if (res.status === 'nothing_withheld') {
          notify.info('All findings have already been posted to the pull request.');
        } else {
          notify.success(
            `Queued ${res.withheld_count} remaining ${res.withheld_count === 1 ? 'comment' : 'comments'} to post on the pull request.`
          );
        }
      })
      .catch((err) => {
        if (cancelled) return;
        notify.error(err instanceof Error ? err.message : 'Failed to queue remaining comments.');
      })
      .finally(() => {
        if (cancelled) return;
        setSearchParams((prev) => {
          const next = new URLSearchParams(prev);
          next.delete('action');
          return next;
        }, { replace: true });
      });
    return () => {
      cancelled = true;
    };
  }, [actionParam, reviewId, setSearchParams]);

  const setDeliveryView = useCallback(
    (nextView: 'all' | 'posted' | 'withheld') => {
      updateFilterViewInUrl((curr) => ({
        ...curr,
        deliveryView: nextView,
        viewWithheld: nextView === 'withheld',
        skipCount: nextView === 'withheld' && curr.deliveryView === 'withheld' ? curr.skipCount : 0,
      }));
    },
    [updateFilterViewInUrl]
  );

  const toggleDeliveryBucket = useCallback(
    (bucket: 'posted' | 'withheld') => {
      updateFilterViewInUrl((curr) => {
        const hasPosted = curr.deliveryView === 'all' || curr.deliveryView === 'posted';
        const hasWithheld = curr.deliveryView === 'all' || curr.deliveryView === 'withheld';
        const nextPosted = bucket === 'posted' ? !hasPosted : hasPosted;
        const nextWithheld = bucket === 'withheld' ? !hasWithheld : hasWithheld;
        const nextView: 'all' | 'posted' | 'withheld' | 'none' =
          nextPosted && nextWithheld
            ? 'all'
            : nextPosted
            ? 'posted'
            : nextWithheld
            ? 'withheld'
            : 'none';
        return {
          ...curr,
          deliveryView: nextView,
          viewWithheld: nextView === 'withheld',
          skipCount: nextView === 'withheld' && curr.deliveryView === 'withheld' ? curr.skipCount : 0,
        };
      });
    },
    [updateFilterViewInUrl]
  );

  const clearWithheldView = useCallback(() => {
    setDeliveryView('all');
  }, [setDeliveryView]);

  const clearSkipOnly = useCallback(() => {
    updateFilterViewInUrl((curr) => ({ ...curr, skipCount: 0 }));
  }, [updateFilterViewInUrl]);

  // "Install now": leave for GitHub and come back to this review, still signed in as the same user (the round trip
  // is bound to this session and org on the server).
  const installNow = async () => {
    setInstalling(true);
    // Open GitHub's install page already on the repository's owner; without the id it lists the accounts instead.
    let targetId: number | undefined;
    const repository = data?.comments_not_posted?.repository;
    if (repository) {
      try {
        targetId = (await getGitHubAppInstallCheck({ repo: repository })).target_id;
      } catch (err) {
        console.error('GitHub App install check failed:', err);
      }
    }
    let target: string;
    try {
      target = await startGitHubAppConnect('install', 'review', `review/${reviewId}`, targetId);
    } catch (err: any) {
      setInstalling(false);
      notify.error(err?.message || 'Could not start connecting to GitHub. Please try again.');
      return;
    }
    showRedirectOverlay('Taking you to GitHub…');
    window.location.assign(target);
  };

  useEffect(() => {
    if (initialData) {
      setData(initialData);
      setLoading(false);
      setError(null);
      const expanded: Record<string, boolean> = {};
      (initialData.files || []).forEach((f) => { expanded[f.file_path] = true; });
      setExpandedFiles(expanded);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    setStreamedComments([]);
    seenEventIdsRef.current = new Set();
    lastEventTimeRef.current = null;
    baselineMsRef.current = baselineFromStartedAt(reviewStartedAt);
    setCommentRenderTimes({});
    getDiffReview(reviewId)
      .then((res) => {
        if (cancelled) return;
        setData(res);
        const expanded: Record<string, boolean> = {};
        (res.files || []).forEach((f) => { expanded[f.file_path] = true; });
        setExpandedFiles(expanded);
      })
      .catch((err) => {
        if (cancelled) return;
        // A review triggered outside the CLI/diff-review flow (e.g. a plain
        // git-host webhook) never had structured diff data to begin with —
        // treat 404 as "nothing to show", not an error banner.
        if ((err as any)?.status === 404) {
          setData(null);
        } else {
          setError(err instanceof Error ? err.message : 'Failed to load diff');
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [reviewId, initialData]);

  // While the review is still running, poll the same events endpoint
  // git-lrc's local review UI polls, merge each batch's streamed comments
  // into the file list as they land (see reviewStreamState.ts), and do one
  // final authoritative getDiffReview fetch once events report completion —
  // this is the only point where a finding's text can change (the helper
  // "polish" stage only rewords, it never adds/drops/moves a finding; see
  // the incremental-findings plan for why this is a safe reconciliation).
  useEffect(() => {
    if (!data || data.status === 'completed' || data.status === 'failed') {
      return;
    }
    let cancelled = false;
    if (reviewStatus === 'completed' || reviewStatus === 'failed') {
      getDiffReview(reviewId)
        .then((finalRes) => {
          if (cancelled) return;
          setData(finalRes);
          if (shouldClearStreamedComments(finalRes.status === 'completed' ? 'completed' : 'failed')) {
            setStreamedComments([]);
          }
        })
        .catch(() => {});
      return () => {
        cancelled = true;
      };
    }

    const poll = () => {
      getReviewEvents(reviewId, sinceWithOverlap(lastEventTimeRef.current), EVENTS_POLL_LIMIT)
        .then((res) => {
          if (cancelled) return;
          const { newEvents, nextSeenEventIds, lastSeenAt } = extractNewEvents(res.events, seenEventIdsRef.current);
          seenEventIdsRef.current = nextSeenEventIds;
          if (lastSeenAt) lastEventTimeRef.current = lastSeenAt;

          const newComments = extractExternalCommentsFromEvents(newEvents);
          if (newComments.length > 0) {
            setStreamedComments((prev) => [...prev, ...newComments]);
          }

          const inferredStatus = inferReviewStatusFromEvents(newEvents);
          if (inferredStatus === 'completed' || inferredStatus === 'failed') {
            getDiffReview(reviewId)
              .then((finalRes) => {
                if (cancelled) return;
                setData(finalRes);
                // Only clear streamed comments once the backend row itself is terminal
                // 'completed' (never while finalRes.status is still 'in_progress' or 'failed').
                if (shouldClearStreamedComments(finalRes.status === 'completed' ? 'completed' : 'failed')) {
                  setStreamedComments([]);
                }
              })
              .catch(() => {});
          }
        })
        .catch(() => {});
    };

    poll();
    const interval = setInterval(poll, 1000);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reviewId, data?.status, reviewStatus]);

  // Merges in-flight streamedComments on top of whatever getDiffReview last
  // returned. Once the review completes, streamedComments is cleared (see
  // the polling effect above) and this is just the final response's files.
  const rawFiles = useMemo(
    () => appendStreamedCommentsToFiles(data?.files, streamedComments),
    [data?.files, streamedComments]
  );
  // Attached once here (not per-render inside FileBlock/HunkBlock) so
  // sortFilesByBlastRadius/flattenFilesByRisk/hasBlastRadiusData all see
  // hunk.BlastRadius already in place — see attachBlastData's doc comment.
  const enrichedFiles = useMemo(() => attachBlastData(rawFiles, blastLookup || new Map()), [rawFiles, blastLookup]);
  const totalFindingsCount = useMemo(() => {
    let count = 0;
    for (const f of enrichedFiles) {
      count += (f.comments || []).length;
    }
    return count;
  }, [enrichedFiles]);

  const scopedHiddenSet = useMemo(
    () => computeScopedHiddenIndexes(filterTree, scopedPairs),
    [filterTree, scopedPairs]
  );

  const deliveryCounts = useMemo(() => {
    let all = 0;
    let posted = 0;
    let withheld = 0;
    let hasAnyWithheld = false;
    let globalIdx = 0;
    for (const f of enrichedFiles) {
      const fileComments = f.comments || [];
      for (let fileIdx = 0; fileIdx < fileComments.length; fileIdx++) {
        const c = fileComments[fileIdx];
        const currentIdx = globalIdx++;
        if (c.delivery_status === 'withheld') hasAnyWithheld = true;
        if (scopedHiddenSet.has(currentIdx)) continue;
        if (hiddenCommentIds.has(commentDomId(f.file_path, c, fileIdx))) continue;
        if (!commentMatchesFilters(c, filters)) continue;
        all += 1;
        if (c.delivery_status === 'withheld') withheld += 1;
        else posted += 1;
      }
    }
    return { all, posted, withheld, hasAnyWithheld };
  }, [enrichedFiles, filters, scopedHiddenSet, hiddenCommentIds]);

  const viewFilteredFiles = useMemo(() => {
    if (deliveryView === 'all' && skipCount === 0 && scopedHiddenSet.size === 0) return enrichedFiles;
    if (deliveryView === 'none') {
      return enrichedFiles.map((f) => ({ ...f, comments: [] as DiffReviewComment[] }));
    }
    let remainingSkip = deliveryView === 'withheld' ? skipCount : 0;
    let globalIdx = 0;
    const out: DiffReviewFile[] = [];
    for (const f of enrichedFiles) {
      const keptInFile: DiffReviewComment[] = [];
      for (const c of f.comments || []) {
        const currentIdx = globalIdx++;
        if (scopedHiddenSet.has(currentIdx)) continue;
        if (deliveryView === 'withheld' && c.delivery_status !== 'withheld') continue;
        if (deliveryView === 'posted' && c.delivery_status === 'withheld') continue;
        if (remainingSkip > 0) {
          remainingSkip -= 1;
          continue;
        }
        keptInFile.push(c);
      }
      out.push({ ...f, comments: keptInFile });
    }
    return out;
  }, [enrichedFiles, deliveryView, skipCount, scopedHiddenSet]);

  const countableViewFiles = useMemo(() => {
    if (hiddenCommentIds.size === 0) return viewFilteredFiles;
    return viewFilteredFiles.map((f) => ({
      ...f,
      comments: (f.comments || []).filter((c, idx) => !hiddenCommentIds.has(commentDomId(f.file_path, c, idx))),
    }));
  }, [viewFilteredFiles, hiddenCommentIds]);

  const sidebarFiles = useMemo(() => {
    if (deliveryView === 'all' && skipCount === 0 && scopedHiddenSet.size === 0 && hiddenCommentIds.size === 0) {
      return enrichedFiles;
    }
    const filteredCommentsByPath = new Map<string, DiffReviewComment[]>();
    for (const f of countableViewFiles) {
      filteredCommentsByPath.set(f.file_path, f.comments || []);
    }
    return enrichedFiles.map((f) => ({
      ...f,
      comments: filteredCommentsByPath.get(f.file_path) || [],
    }));
  }, [enrichedFiles, countableViewFiles, deliveryView, skipCount, scopedHiddenSet, hiddenCommentIds]);

  const canSortByRisk = useMemo(() => hasBlastRadiusData(viewFilteredFiles), [viewFilteredFiles]);
  useEffect(() => {
    // Also gated on `data` (not just blastReport): before the diff itself has
    // loaded, enrichedFiles is `[]` purely because rawFiles is still empty,
    // not because there are genuinely zero scored hunks. Reporting that
    // premature `[]` up would show a confident-but-wrong "Minimal risk" in
    // the page header for a moment before correcting to the real score once
    // data arrives -- the same class of flicker this callback exists to
    // avoid downstream (see ReviewDetail's riskScores state comment).
    if (!blastReport || !onRiskScores || !data) return;
    onRiskScores(enrichedFiles.flatMap((f) => (f.hunks || [])
      .filter((h) => typeof h.BlastRadius === 'number')
      .map((h) => ({ path: f.file_path, score: h.BlastRadius as number }))));
  }, [enrichedFiles, blastReport, onRiskScores, data]);
  const files = useMemo(() => {
    if (!canSortByRisk) return viewFilteredFiles;
    if (sortMode === 'risk-flat') return flattenFilesByRisk(viewFilteredFiles);
    if (sortMode === 'risk-file') return sortFilesByBlastRadius(viewFilteredFiles);
    return viewFilteredFiles;
  }, [viewFilteredFiles, sortMode, canSortByRisk]);

  const countableFiles = useMemo(() => {
    if (hiddenCommentIds.size === 0) return files;
    return files.map((f) => ({
      ...f,
      comments: (f.comments || []).filter((c, idx) => !hiddenCommentIds.has(commentDomId(f.file_path, c, idx))),
    }));
  }, [files, hiddenCommentIds]);

  const facets = useMemo(() => buildFilterFacets(countableViewFiles, filters), [countableViewFiles, filters]);
  const navComments = useMemo(() => buildVisibleCommentNav(countableFiles, filters), [countableFiles, filters]);
  useEffect(() => {
    onCommentCount?.(navComments.length);
  }, [navComments, onCommentCount]);

  // Ensure files default to expanded so diff hunks are immediately visible on page load
  useEffect(() => {
    if (!files || files.length === 0) return;
    setExpandedFiles((prev) => {
      let changed = false;
      const next = { ...prev };
      files.forEach((f) => {
        if (next[f.file_path] === undefined) {
          next[f.file_path] = true;
          changed = true;
        }
      });
      return changed ? next : prev;
    });
  }, [files]);

  const allExpanded = files.length > 0 && files.every((f) => !!expandedFiles[f.file_path]);
  // Sidebar always shows the real, unflattened file list (git-lrc's
  // Sidebar.js receives `filesInDiffOrder`, never the sort-mode-dependent
  // `files`) — only the main content area's ordering changes with sortMode.
  const hunkNav = useMemo(
    () => (sortMode === 'risk-flat' ? buildHunkNav(files, filters) : {}),
    [files, sortMode, filters]
  );

  const toggleFile = (filePath: string) => {
    setExpandedFiles((prev) => ({ ...prev, [filePath]: !prev[filePath] }));
  };

  const toggleAll = () => {
    const next: Record<string, boolean> = {};
    const willExpand = !allExpanded;
    files.forEach((f) => { next[f.file_path] = willExpand; });
    setExpandedFiles(next);
  };

  const copyVisibleIssues = () => {
    const text = buildCopyText(files, filters, hiddenCommentIds);
    if (!text) {
      setCopyStatus('empty');
      window.setTimeout(() => setCopyStatus('idle'), 2000);
      return;
    }
    navigator.clipboard.writeText(text).then(() => {
      setCopyStatus('copied');
      window.setTimeout(() => setCopyStatus('idle'), 2000);
    });
  };

  const navigateTo = (target: DiffNavTarget) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      next.set('to', target.to);
      if (target.file) next.set('file', target.file);
      else next.delete('file');
      return next;
    });
  };

  // Single effect drives every scroll/expand from the URL's own state — it
  // fires identically whether `to`/`file` changed because the user clicked a
  // sidebar row (navigateTo -> setSearchParams push), because they hit
  // Back/Forward (the router's own popstate handling updates searchParams),
  // or because the page loaded with a link that already had them (real
  // deep-linking).
  useEffect(() => {
    const to = searchParams.get('to');
    if (!to) return;
    const file = searchParams.get('file');
    setActiveFileId(to);
    if (file) {
      setExpandedFiles((prev) => (prev[file] ? prev : { ...prev, [file]: true }));
    }
    requestAnimationFrame(() => {
      // In "Score: Whole" mode a real file's plain navId never appears in
      // the DOM — the main content renders each of its hunks as its own
      // separately-ided block (`${navId}--hunk-N-M`). Falls back to the
      // first (highest-ranked) one, matching git-lrc's handleFileClick
      // fallback exactly (app.js:632-634).
      const el = document.getElementById(to) || document.querySelector(`[id^="${to}--hunk-"]`);
      scrollElementIntoViewBelowStickyBars(el as HTMLElement | null);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [searchParams]);

  // (navId, filePath) — always force-expands the target file too, matching
  // git-lrc's handleFileClick (app.js:614-626), which unconditionally adds
  // fileId to expandedFiles regardless of whether it came from a plain file
  // row or (via handleHunkClick) a hunk submenu entry.
  const jumpToFile = (navId: string, filePath: string) => navigateTo({ to: navId, file: filePath });
  // Matches git-lrc's handleHunkClick(targetId, expandKey) param order —
  // expandKey is the real file's file_path (expand/collapse state is keyed
  // by the real file, never by a synthetic per-hunk entry).
  const jumpToHunk = (targetId: string, expandKey: string) => navigateTo({ to: targetId, file: expandKey });
  const jumpToComment = (comment: NavComment) => navigateTo({ to: comment.id, file: comment.filePath });

  // git-lrc's enhanceTextWithFileChips resolves a `path:line` token from
  // summary markdown to a diff-viewer jump (Summary.js's
  // onOpenFileFromSlide) — this is the file-level equivalent (line-precise
  // scrolling would need a line->hunk lookup this port doesn't have yet).
  const jumpToFileByPath = (filePath: string) => {
    const file = files.find((f) => f.file_path === filePath);
    if (file) jumpToFile(fileNavId(file), file.file_path);
  };

  if (loading) {
    return (
      <div className="flex items-center justify-center py-10">
        <Spinner />
      </div>
    );
  }

  if (error) {
    return (
      <EmptyState
        icon={<Icons.Error />}
        title="Couldn't load the diff"
        description={error}
      />
    );
  }

  if (!data) {
    return (
      <EmptyState
        icon={<Icons.Reviews />}
        title="No diff data for this review"
        description="This review has no structured diff/findings data — most likely it wasn’t triggered via the diff-review flow."
      />
    );
  }

  // A failure with nothing streamed in yet has nothing to show; a failure
  // partway through a batch still has real findings worth keeping visible
  // (handled below, alongside the in-progress case) rather than discarding
  // them behind this empty state.
  // When the AI provider failed the review, say so (and which model), so it isn't taken for a LiveReview fault.
  // The detail, and the way to switch models, are on the Events tab.
  const providerFailed = data.status === 'failed' && (!!providerIssue?.overloaded || isProviderOverloadError(data.message));
  const modelLabel = providerIssue?.modelLabel || 'your AI model';
  const failureText = providerFailed
    ? `The AI provider returned an error for ${modelLabel}, so this review couldn't finish.`
    : data.message || 'The review did not complete.';

  if (data.status === 'failed' && enrichedFiles.length === 0) {
    return (
      <EmptyState
        icon={<Icons.Error />}
        title="This review failed"
        description={failureText}
        action={(
          <div className="text-sm text-slate-300">
            <ViewDetailLink onViewFailureDetail={onViewFailureDetail} />
          </div>
        )}
      />
    );
  }

  const quiz = data.quiz || [];
  const isRunning = data.status === 'created' || data.status === 'in_progress';

  if (enrichedFiles.length === 0) {
    if (isRunning) {
      return (
        <EmptyState
          icon={<Icons.Reviews />}
          title="Preparing the diff…"
          description="This review is still starting up. The file list and findings will appear here as soon as they're ready — no need to switch tabs."
        />
      );
    }
    return <EmptyState icon={<Icons.Reviews />} title="No files changed" />;
  }

  return (
    <div className="flex items-start gap-4">
      <Sidebar
        files={sidebarFiles}
        hunkNav={hunkNav}
        activeFileId={activeFileId}
        filters={filters}
        onFileClick={jumpToFile}
        onHunkClick={jumpToHunk}
      />
      <div className="min-w-0 flex-1 space-y-4">
        {isRunning && (() => {
          const firstCommentMs = getFirstRenderTime(commentRenderTimes);
          const snapshot = buildPerformanceSnapshot({
            baselineMs: baselineMsRef.current,
            nowMs: getPerformanceNow(),
            firstCommentMs,
            totalComments: navComments.length,
          });
          return (
            <Alert variant="info" title="Review in progress" icon={<Icons.Reviews />}>
              <p className="text-sm">
                {firstCommentMs === null
                  ? `Elapsed ${snapshot.elapsedLabel} • waiting for first result`
                  : `First result in ${snapshot.firstCommentLabel} • ${navComments.length} so far`}
                {' '}Findings are streaming in as each batch of files finishes and will keep growing until the review completes.
              </p>
            </Alert>
          );
        })()}
        {data.status === 'failed' && (
          <Alert variant="warning" title="This review failed before finishing" icon={<Icons.Warning />}>
            <p className="text-sm">
              {failureText}{' '}
              {navComments.length > 0 && <>Showing the {navComments.length} finding(s) found before it failed. </>}
              <ViewDetailLink onViewFailureDetail={onViewFailureDetail} />
            </p>
          </Alert>
        )}
        {data.comments_not_posted && (
          <Alert variant="warning" title={data.comments_not_posted.title || "Comments weren't posted to the pull request"} icon={<Icons.Warning />}>
            <p className="text-sm">{data.comments_not_posted.message}</p>
            {data.comments_not_posted.can_install && (
              <Button className="mt-3" size="sm" icon={<Icons.GitHub />} onClick={installNow} isLoading={installing}>
                Install now
              </Button>
            )}
          </Alert>
        )}
        <SummaryPanel reviewId={reviewId} summary={data.summary} files={files} quiz={quiz} onOpenFile={jumpToFileByPath} />

        {/* Toolbar row (sort mode + Expand All) — NOT sticky, matching
            git-lrc: only IssueFilterBar itself is sticky (styles.css:4969),
            the Toolbar above it just scrolls away normally. */}
        <div className="flex flex-wrap items-center justify-end gap-3">
          {canSortByRisk && (
            <div className="flex items-center gap-0.5 rounded-full border border-slate-700 bg-slate-900/80 p-0.5 text-xs">
              <span className="px-2 text-slate-500">Order By</span>
              {SORT_MODE_OPTIONS.map((opt) => (
                <button
                  key={opt.mode}
                  type="button"
                  onClick={() => setSortMode(opt.mode)}
                  title={opt.title}
                  className={classNames('rounded-full px-3 py-1', sortMode === opt.mode ? 'bg-emerald-500/20 font-semibold text-emerald-300' : 'text-slate-400 hover:text-slate-200')}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          )}
          <Button variant="outline" size="sm" onClick={toggleAll}>
            {allExpanded ? 'Collapse All' : 'Expand All'}
          </Button>
        </div>

        {/* git-lrc keeps Copy Visible Issues + the vote thumbs inside
            IssueFilterBar itself (IssueFilterBar.js's toolbar-actions row),
            not the Toolbar above — see IssueFilterBar.tsx's header comment. */}
        <IssueFilterBar
          reviewId={reviewId}
          filters={filters}
          facets={facets}
          deliveryControl={
            deliveryCounts.hasAnyWithheld || deliveryView !== 'all'
              ? {
                  active: deliveryView,
                  counts: { posted: deliveryCounts.posted, withheld: deliveryCounts.withheld },
                  skipCount,
                  onToggle: toggleDeliveryBucket,
                  onClearSkip: clearSkipOnly,
                }
              : undefined
          }
          onToggleSeverity={(v) => updateFiltersInUrl((f) => toggleSeverityFilter(f, v))}
          onToggleConfidence={(v) => updateFiltersInUrl((f) => toggleConfidenceFilter(f, v))}
          onToggleType={(v) => updateFiltersInUrl((f) => toggleTypeFilter(f, v))}
          onToggleCategory={(v, children) => updateFiltersInUrl((f) => toggleCategoryFilter(f, v, children))}
          onToggleSubcategory={(v) => updateFiltersInUrl((f) => toggleSubcategoryFilter(f, v))}
          onToggleTool={(v) => updateFiltersInUrl((f) => toggleToolFilter(f, v))}
          onToggleTools={(values, active) => updateFiltersInUrl((f) => setToolsFilter(f, values, active))}
          onReset={() =>
            updateFilterViewInUrl((curr) => ({
              ...curr,
              deliveryView: 'all',
              viewWithheld: false,
              skipCount: 0,
              filters: createDefaultIssueFilters(),
              scopedPairs: [],
            }))
          }
          onCopyVisibleIssues={copyVisibleIssues}
          copyStatus={copyStatus}
        />
        {!!data.excluded_files?.length && (
          <p className="text-xs text-slate-500">{data.excluded_files.length} file(s) excluded from review.</p>
        )}
        <div className="space-y-3">
          <HiddenCommentsContext.Provider value={hiddenCommentsValue}>
            {files.map((file) => (
              <FileBlock
                key={fileNavId(file)}
                reviewId={reviewId}
                file={file}
                expanded={!!expandedFiles[file.file_path]}
                onToggle={() => toggleFile(file.file_path)}
                filters={filters}
                baselineMs={baselineMsRef.current}
                commentRenderTimes={commentRenderTimes}
                onCommentRendered={recordCommentRendered}
              />
            ))}
          </HiddenCommentsContext.Provider>
        </div>
      </div>
      <CommentNav comments={navComments} active onNavigate={jumpToComment} />
    </div>
  );
};

export default DiffViewerPanel;
