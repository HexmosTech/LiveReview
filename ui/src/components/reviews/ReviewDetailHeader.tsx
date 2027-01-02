import React, { useState } from 'react';
import { Link } from 'react-router-dom';
import { Review, ReviewCommit, ReviewEvent, ReviewSummary, ToolsConfigSource } from '../../types/reviews';
import { ToolAnalysisCard, ToolAccountingData, formatToolsConfigSummary } from './ToolAnalysisCard';
import { reviewStatusBadge, SourceIcon } from '../../utils/reviewDisplay';
import { getStatusText } from '../../api/reviews';
import { RelativeTime, Icons, Tooltip } from '../UIPrimitives';
import { RiskAssessment, RiskAssessmentDetails } from './RiskAssessment';
import { ProductionSignals, SentrySignalsArtifact, NewRelicSignalsArtifact, DatadogSignalsArtifact } from './ProductionSignals';
import {
    COMMITS_PREVIEW_LIMIT,
    formatDuration,
    isSafeExternalUrl,
} from '../../pages/Reviews/reviewDetailHelpers';

// One consolidated "Production signals" stat instead of one per integration:
// a logo + total per provider keeps the header row scannable at a glance,
// and the tooltip carries the exact per-provider breakdown (including
// Datadog's file/service split) for anyone who wants the numbers spelled out.
const ProductionSignalsHeaderStat: React.FC<{
    sentryFiles: number | null;
    newrelicFiles: number | null;
    datadogFiles: number | null;
    datadogServices: number | null;
}> = ({ sentryFiles, newrelicFiles, datadogFiles, datadogServices }) => {
    const sentry = sentryFiles || 0;
    const newrelic = newrelicFiles || 0;
    const datadogFilesCount = datadogFiles || 0;
    const datadogServicesCount = datadogServices || 0;
    const datadog = datadogFilesCount + datadogServicesCount;

    if (!sentry && !newrelic && !datadog) return null;

    const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;
    const detail: string[] = [];
    if (sentry) detail.push(`Sentry — ${plural(sentry, 'file')} with production errors`);
    if (newrelic) detail.push(`New Relic — ${plural(newrelic, 'file')} with production signals`);
    if (datadog) {
        const parts: string[] = [];
        if (datadogFilesCount) parts.push(`${plural(datadogFilesCount, 'exact-file signal')}`);
        if (datadogServicesCount) parts.push(`${plural(datadogServicesCount, 'service signal')}`);
        detail.push(`Datadog — ${parts.join(' + ')}`);
    }

    return (
        <div className="shrink-0 flex flex-col justify-center leading-tight">
            <span className="text-[11px] text-slate-400 whitespace-nowrap">Production signals</span>
            <Tooltip
                position="bottom-left"
                content={
                    <div className="space-y-0.5 text-left">
                        {detail.map((line) => (
                            <div key={line}>{line}</div>
                        ))}
                    </div>
                }
            >
                {/* No native title= on the individual marks: it would race the
                    custom popover above and show a second, plain tooltip. The
                    popover (with the per-provider breakdown) is the only
                    hover affordance; aria-label keeps the counts readable to
                    screen readers without a native tooltip. */}
                <span
                    className="flex items-center gap-2.5 text-xs font-medium text-white whitespace-nowrap"
                    aria-label={detail.join('; ')}
                >
                    {sentry > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.Sentry className="w-3.5 h-3.5 text-white" />
                            <span>{sentry}</span>
                        </span>
                    )}
                    {newrelic > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.NewRelic className="w-3.5 h-3.5" />
                            <span>{newrelic}</span>
                        </span>
                    )}
                    {datadog > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.Datadog className="w-3.5 h-3.5 text-[#A98BDE]" />
                            <span>{datadog}</span>
                        </span>
                    )}
                </span>
            </Tooltip>
        </div>
    );
};

export type HeaderDrawerPanel = 'details' | 'signals' | 'tools';

export interface ReviewDetailHeaderProps {
    reviewId?: number;
    review: Review;
    summary: ReviewSummary | null;
    events: ReviewEvent[];
    eventSeverityCounts: { high: number; medium: number; low: number };
    risk: RiskAssessment;
    policyApproved: boolean | null;
    sentrySignalsCount?: number | null;
    newrelicSignalsCount?: number | null;
    datadogSignalsCount?: number | null;
    datadogServiceSignalsCount?: number | null;
    commits: ReviewCommit[];
    commitsLoaded: boolean;
    githubBaseUrl: string | null;
    showToolsDropdown: boolean;
    effectiveToolAccounting: ToolAccountingData | null;
    onViewAllEvents: () => void;
    securityHeaderStat?: React.ReactNode;
    repositoryBlock?: React.ReactNode;
    securityDetailsPanel?: React.ReactNode;
    readOnly?: boolean;
    onShare?: () => void;
    initialProductionSignals?: {
        sentry?: SentrySignalsArtifact | null;
        newrelic?: NewRelicSignalsArtifact | null;
        datadog?: DatadogSignalsArtifact | null;
    };
    defaultDetailsExpanded?: boolean;
    defaultExpandedPanel?: HeaderDrawerPanel | null;
}

export const ReviewDetailHeader: React.FC<ReviewDetailHeaderProps> = ({
    reviewId,
    review,
    summary,
    events,
    eventSeverityCounts,
    risk,
    policyApproved,
    sentrySignalsCount = null,
    newrelicSignalsCount = null,
    datadogSignalsCount = null,
    datadogServiceSignalsCount = null,
    commits,
    commitsLoaded,
    githubBaseUrl,
    showToolsDropdown,
    effectiveToolAccounting,
    onViewAllEvents,
    securityHeaderStat,
    repositoryBlock,
    securityDetailsPanel,
    readOnly = false,
    onShare,
    initialProductionSignals,
    defaultDetailsExpanded = false,
    defaultExpandedPanel = null,
}) => {
    const [expandedPanel, setExpandedPanel] = useState<HeaderDrawerPanel | null>(
        defaultExpandedPanel ?? (defaultDetailsExpanded ? 'details' : null)
    );
    const [allCommitsShown, setAllCommitsShown] = useState(false);

    const togglePanel = (panel: HeaderDrawerPanel) => {
        setExpandedPanel((prev) => (prev === panel ? null : panel));
    };

    const detailsExpanded = expandedPanel === 'details';
    const signalsExpanded = expandedPanel === 'signals';
    const toolExpanded = expandedPanel === 'tools';

    const hasProductionSignals =
        (sentrySignalsCount || 0) +
        (newrelicSignalsCount || 0) +
        (datadogSignalsCount || 0) +
        (datadogServiceSignalsCount || 0) > 0;

    const statusBadge = reviewStatusBadge(review.status);
    const toolsConfigSource = review.metadata?.tools_config_source as ToolsConfigSource | undefined;
    const toolsConfigTitle = formatToolsConfigSummary(toolsConfigSource);
    const hasToolsDrawerContent = (effectiveToolAccounting?.toolBreakdown?.length ?? 0) > 0 || Boolean(toolsConfigSource?.sources?.length);
    const hasToolPagination = (effectiveToolAccounting?.toolBreakdown?.length ?? 0) > 15;
    const drawerContainerClass = `border-t border-slate-700/50 bg-slate-900/30 flex flex-col ${
        risk?.kind === 'ready' || hasToolPagination ? 'md:min-h-[344px]' : 'md:min-h-[304px]'
    }`;
    const toolsDrawerContainerClass = `border-t border-slate-700/50 bg-slate-900/30 flex flex-col ${
        hasToolPagination ? 'md:min-h-[344px]' : ''
    }`;
    const signalsDrawerContainerClass = 'border-t border-slate-700/50 bg-slate-900/30 flex flex-col';

    return (
        <div className="mb-4 bg-slate-800/80 rounded-xl border border-slate-700/70 overflow-hidden">
            <div className="flex items-stretch min-h-[52px]">
                {/* Back button */}
                {!readOnly && (
                    <Link
                        to="/reviews"
                        className="shrink-0 self-stretch flex items-center px-3.5 text-xs font-medium text-slate-300 hover:text-white hover:bg-slate-700/40 transition-colors no-underline"
                        title="Back to Reviews"
                    >
                        ← Back
                    </Link>
                )}

                {/* Title, Branch & Provider Logo */}
                {(() => {
                    const hasSafePrUrl = isSafeExternalUrl(review.prMrUrl);
                    const innerContent = (
                        <>
                            <div className="shrink-0 min-w-0 max-w-[240px]">
                                <h1 className="text-base font-bold text-white leading-5 truncate">
                                    {review.repository.split('/').pop() || review.repository}
                                </h1>
                                {review.branch && (
                                    <p className="text-[11px] text-slate-400 leading-4 truncate">
                                        {review.branch}
                                    </p>
                                )}
                            </div>

                            <div className="shrink-0">
                                <div className="relative inline-flex items-center justify-center p-1.5 rounded-md border border-slate-700/80 bg-slate-900/60 text-slate-200 leading-none">
                                    <SourceIcon provider={review.provider} triggerType={review.triggerType} />
                                    {hasSafePrUrl && (
                                        <svg
                                            className="pointer-events-none absolute -top-1 -right-1 h-3 w-3 rounded-full bg-slate-900 text-slate-300 ring-1 ring-slate-700 p-[1px]"
                                            viewBox="0 0 12 12"
                                            fill="none"
                                            stroke="currentColor"
                                            strokeWidth="1.5"
                                            aria-hidden="true"
                                        >
                                            <path d="M3.5 8.5L8.5 3.5M4.5 3.5h4v4" strokeLinecap="round" strokeLinejoin="round" />
                                        </svg>
                                    )}
                                </div>
                            </div>
                        </>
                    );

                    if (hasSafePrUrl) {
                        return (
                            <a
                                href={review.prMrUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="group shrink-0 flex items-center gap-2.5 px-3.5 self-stretch transition-colors cursor-pointer hover:bg-slate-700/40 no-underline"
                                title={`Open PR/MR: ${review.prMrUrl}`}
                            >
                                {innerContent}
                            </a>
                        );
                    }

                    return (
                        <div
                            className="shrink-0 flex items-center gap-2.5 px-3.5 self-stretch"
                            title={review.repository}
                        >
                            {innerContent}
                        </div>
                    );
                })()}

                {/* Details toggle */}
                <div
                    onClick={() => togglePanel('details')}
                    onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            togglePanel('details');
                        }
                    }}
                    role="button"
                    tabIndex={0}
                    aria-expanded={detailsExpanded}
                    aria-label="Toggle review details"
                    className={`shrink-0 flex items-center gap-2.5 px-3.5 self-stretch cursor-pointer group select-none transition-colors focus:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-slate-500/60 ${detailsExpanded ? 'bg-slate-700/35' : 'hover:bg-slate-700/30'}`}
                    title="Toggle review details"
                >
                    <p className="text-xs text-slate-300 whitespace-nowrap">
                        <span className="font-semibold text-white">{review.userEmail?.split('@')[0] || 'Someone'}</span>
                        {' '}created{' '}
                        <span className="text-slate-400 inline-block min-w-[6rem]">
                            <RelativeTime timestamp={review.createdAt} />
                        </span>
                    </p>

                    <span className="text-slate-600 select-none">|</span>

                    <div className="shrink-0 flex items-center gap-2 text-xs text-slate-400">
                        <span><strong className="font-medium text-slate-200">{eventSeverityCounts.high}</strong> High</span>
                        <span className="text-slate-700">·</span>
                        <span><strong className="font-medium text-slate-200">{eventSeverityCounts.medium}</strong> Med</span>
                        <span className="text-slate-700">·</span>
                        <span><strong className="font-medium text-slate-200">{eventSeverityCounts.low}</strong> Low</span>
                    </div>

                    <span className="text-slate-600 select-none">|</span>

                    <div className="shrink-0 flex flex-col justify-center leading-tight">
                        <span className="text-[11px] text-slate-400 whitespace-nowrap">Risk assessment</span>
                        <span className={`text-xs font-medium whitespace-nowrap ${risk.tone}`}>{risk.value}</span>
                    </div>

                    {securityHeaderStat}
                    {(review.metadata?.pr_link_policy || review.prMrUrl) && (
                        <div className="shrink-0 flex flex-col justify-center leading-tight">
                            <span className="text-[11px] text-slate-400 whitespace-nowrap">Auto-approve</span>
                            <span className={`text-xs font-medium whitespace-nowrap ${!review.metadata?.pr_link_policy ? 'text-red-400' : policyApproved === null ? 'text-slate-400' : policyApproved ? 'text-green-400' : 'text-red-400'}`}>
                                {!review.metadata?.pr_link_policy ? 'Not evaluated' : policyApproved === null ? 'Pending' : policyApproved ? 'Approved' : 'Not approved'}
                            </span>
                        </div>
                    )}

                    <svg
                        className={`w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 transition-all duration-200 ${detailsExpanded ? 'rotate-180' : 'rotate-0'}`}
                        fill="none" stroke="currentColor" viewBox="0 0 24 24"
                    >
                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
                    </svg>
                </div>

                {/* Right-side drawer toggles + status badge */}
                <div className="ml-auto shrink-0 flex items-stretch">
                    {/* Production Signals toggle */}
                    {hasProductionSignals && (
                        <div
                            onClick={() => togglePanel('signals')}
                            onKeyDown={(e) => {
                                if (e.key === 'Enter' || e.key === ' ') {
                                    e.preventDefault();
                                    togglePanel('signals');
                                }
                            }}
                            role="button"
                            tabIndex={0}
                            aria-expanded={signalsExpanded}
                            aria-label="Toggle production signals"
                            className={`shrink-0 flex items-center gap-2 px-3.5 self-stretch cursor-pointer group select-none border-l border-slate-700/40 transition-colors focus:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-slate-500/60 ${signalsExpanded ? 'bg-slate-700/35' : 'hover:bg-slate-700/30'}`}
                        >
                            <ProductionSignalsHeaderStat
                                sentryFiles={sentrySignalsCount}
                                newrelicFiles={newrelicSignalsCount}
                                datadogFiles={datadogSignalsCount}
                                datadogServices={datadogServiceSignalsCount}
                            />
                            <svg
                                className={`w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 transition-all duration-200 ${signalsExpanded ? 'rotate-180' : 'rotate-0'}`}
                                fill="none" stroke="currentColor" viewBox="0 0 24 24"
                            >
                                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
                            </svg>
                        </div>
                    )}

                    {/* Static Analysis tools summary toggle */}
                    {showToolsDropdown && (
                        <div
                            onClick={() => togglePanel('tools')}
                            onKeyDown={(e) => {
                                if (e.key === 'Enter' || e.key === ' ') {
                                    e.preventDefault();
                                    togglePanel('tools');
                                }
                            }}
                            role="button"
                            tabIndex={0}
                            aria-expanded={toolExpanded}
                            aria-label="Toggle SAST tools"
                            className={`shrink-0 flex items-center gap-2.5 px-3.5 self-stretch cursor-pointer group select-none border-l border-slate-700/40 transition-colors focus:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-slate-500/60 ${toolExpanded ? 'bg-slate-700/35' : 'hover:bg-slate-700/30'}`}
                            title={toolsConfigTitle ? `Config: ${toolsConfigTitle}` : 'Toggle SAST tools'}
                        >
                            <p className="text-xs text-slate-300 whitespace-nowrap">
                                <strong className="font-semibold text-slate-100">{effectiveToolAccounting?.toolsExecuted ?? effectiveToolAccounting?.toolBreakdown?.length ?? 0}</strong> Tools
                                {effectiveToolAccounting?.toolBreakdown?.some(t => t.status === 'pending' || t.status === 'running') ? (
                                    <span className="text-blue-400 ml-1 animate-pulse">· running</span>
                                ) : (effectiveToolAccounting?.totalCommentsGenerated ?? 0) > 0 ? (
                                    <span className="text-slate-500 ml-1">· {effectiveToolAccounting?.totalCommentsGenerated} findings</span>
                                ) : (
                                    <span className="text-slate-500 ml-1">· clean</span>
                                )}
                            </p>

                            <svg
                                className={`w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 transition-all duration-200 ${toolExpanded ? 'rotate-180' : 'rotate-0'}`}
                                fill="none" stroke="currentColor" viewBox="0 0 24 24"
                            >
                                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
                            </svg>
                        </div>
                    )}

                    {/* Share button */}
                    {!readOnly && onShare && (
                        <button
                            type="button"
                            onClick={onShare}
                            className="shrink-0 flex items-center gap-1.5 px-3.5 self-stretch text-xs font-medium text-slate-300 hover:text-white hover:bg-slate-700/35 transition-colors border-l border-slate-700/40 focus:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-slate-500/60"
                            title="Share review"
                        >
                            <Icons.Share />
                            <span>Share</span>
                        </button>
                    )}

                    {/* Status badge */}
                    <div className="shrink-0 flex items-center px-3.5 self-stretch border-l border-slate-700/40">
                        {(review.status as string) === 'partial' ? (
                            <span className="inline-flex items-center gap-1.5 px-3 py-1 rounded-full text-[11px] font-semibold leading-5 whitespace-nowrap bg-amber-950/40 text-amber-400 border border-amber-600/50">
                                Partial
                            </span>
                        ) : (
                            <span
                                className="inline-flex items-center gap-1.5 px-3 py-1 rounded-full text-[11px] font-semibold leading-5 whitespace-nowrap"
                                style={{ color: statusBadge.color, border: `1px solid ${statusBadge.borderColor}` }}
                            >
                                {review.status === 'in_progress' && (
                                    <svg className="animate-spin w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24"><circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4"/><path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"/></svg>
                                )}
                                {getStatusText(review.status)}
                            </span>
                        )}
                    </div>
                </div>
            </div>

            {/* Details drawer */}
            {detailsExpanded && (
                <div className={drawerContainerClass}>
                    {repositoryBlock && (
                        <div className="px-4 pt-4">
                            {repositoryBlock}
                        </div>
                    )}
                    <div className="p-4 flex-1 grid grid-cols-1 md:grid-cols-12 md:grid-rows-[auto_1fr] gap-4">
                        {/* Commits */}
                        <div className="md:col-span-4 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5 flex flex-col h-[135px]">
                            <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest mb-1.5 shrink-0">
                                Commits{commitsLoaded && ` (${commits.length})`}
                            </p>
                            {!commitsLoaded && (
                                <p className="text-xs text-slate-400">Checking for commit information...</p>
                            )}
                            {commitsLoaded && commits.length === 0 && (
                                <p className="text-xs text-slate-400 leading-snug">
                                    No commit information recorded for this review yet. Plain "lrc review" (staged/working) commits sync in the background after `git commit` and may take a moment to appear; PR/MR and --commit/--range reviews are recorded immediately once submitted.
                                </p>
                            )}
                            {commits.length > 0 && (
                                <>
                                    <ul className={`space-y-1.5 flex-1 min-h-0 ${allCommitsShown && commits.length > COMMITS_PREVIEW_LIMIT ? 'overflow-y-auto pr-1' : 'overflow-hidden'}`}>
                                        {(allCommitsShown ? commits : commits.slice(0, COMMITS_PREVIEW_LIMIT)).map((commit) => (
                                            <li key={commit.ref} className="flex items-center gap-2 text-xs">
                                                <div className="flex items-center gap-1.5 min-w-0">
                                                    {commit.refType === 'commit' && githubBaseUrl ? (
                                                        <a
                                                            href={`${githubBaseUrl}/commit/${encodeURIComponent(commit.ref)}`}
                                                            target="_blank"
                                                            rel="noopener noreferrer"
                                                            className="text-blue-400 hover:text-blue-300 hover:underline shrink-0 tabular-nums"
                                                        >
                                                            {commit.ref.substring(0, 8)}
                                                        </a>
                                                    ) : (
                                                        <span className="text-slate-300 shrink-0 tabular-nums">
                                                            {commit.refType === 'commit' ? commit.ref.substring(0, 8) : commit.ref}
                                                        </span>
                                                    )}
                                                    {commit.refType === 'range' && (
                                                        <span className="shrink-0 text-[10px] uppercase tracking-wide rounded-full px-2 py-0.5 border bg-purple-900/30 text-purple-300 border-purple-700">
                                                            range
                                                        </span>
                                                    )}
                                                </div>
                                                <RelativeTime timestamp={commit.createdAt} className="text-slate-600 text-[10px] shrink-0 ml-auto" />
                                            </li>
                                        ))}
                                    </ul>
                                    {commits.length > COMMITS_PREVIEW_LIMIT && (
                                        <button
                                            type="button"
                                            onClick={() => setAllCommitsShown((prev) => !prev)}
                                            className="mt-1 text-[11px] text-blue-400 hover:text-blue-300 hover:underline text-left shrink-0 font-medium"
                                        >
                                            {allCommitsShown ? 'Show less' : `+${commits.length - COMMITS_PREVIEW_LIMIT} more`}
                                        </button>
                                    )}
                                </>
                            )}
                        </div>

                        {/* Issues by Severity */}
                        <div className="md:col-span-4 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5 flex flex-col justify-between h-[135px]">
                            <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest mb-2 shrink-0">Issues by severity</p>
                            <div className="flex items-end gap-6 my-auto">
                                <div>
                                    <span className="text-2xl font-bold text-red-400 leading-none">{eventSeverityCounts.high}</span>
                                    <p className="text-[10px] text-slate-500 mt-1 uppercase tracking-wide font-medium">High</p>
                                </div>
                                <div>
                                    <span className="text-2xl font-bold text-amber-400 leading-none">{eventSeverityCounts.medium}</span>
                                    <p className="text-[10px] text-slate-500 mt-1 uppercase tracking-wide font-medium">Medium</p>
                                </div>
                                <div>
                                    <span className="text-2xl font-bold text-sky-400 leading-none">{eventSeverityCounts.low}</span>
                                    <p className="text-[10px] text-slate-500 mt-1 uppercase tracking-wide font-medium">Low</p>
                                </div>
                            </div>
                            <button
                                type="button"
                                onClick={onViewAllEvents}
                                className="text-[11px] text-blue-400 hover:text-blue-300 text-left shrink-0"
                            >
                                View all events →
                            </button>
                        </div>

                        {/* Details & Progress */}
                        <div className="md:col-span-4 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5 flex flex-col justify-between h-[135px]">
                            <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest mb-1 shrink-0">Details & Progress</p>
                            <div className="grid grid-cols-4 gap-2 text-xs my-auto">
                                <div>
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Duration</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 truncate">{formatDuration(review.startedAt, review.completedAt) || '—'}</p>
                                </div>
                                <div>
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Batches</p>
                                    <p className="font-semibold text-slate-200 mt-0.5">{summary?.batchCount ?? '—'}</p>
                                </div>
                                <div>
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Events</p>
                                    <p className="font-semibold text-blue-400 mt-0.5">{events.length}</p>
                                </div>
                                <div>
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Activity</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 truncate">{summary?.lastActivity ? <RelativeTime timestamp={summary.lastActivity} /> : '—'}</p>
                                </div>
                            </div>
                            <div className="grid grid-cols-2 gap-3 pt-2 border-t border-slate-700/40 text-xs shrink-0">
                                <div className="min-w-0">
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Created by</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 break-all text-[11px] leading-tight">{review.userEmail || '—'}</p>
                                </div>
                                <div className="min-w-0">
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Created at</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 text-[11px] leading-tight">
                                        {(() => {
                                            try {
                                                const d = new Date(review.createdAt);
                                                return isNaN(d.getTime()) ? review.createdAt || '—' : d.toLocaleString([], {
                                                    year: 'numeric', month: 'short', day: 'numeric',
                                                    hour: '2-digit', minute: '2-digit'
                                                });
                                            } catch {
                                                return review.createdAt || '—';
                                            }
                                        })()}
                                    </p>
                                </div>
                            </div>
                        </div>

                        {/* Risk assessment + policy status */}
                        <div className="md:col-span-12 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5">
                            <div className="flex items-center justify-between mb-2">
                                <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest">Risk assessment</p>
                                {review.metadata?.pr_link_policy && (
                                    <div className="flex items-center gap-1.5 text-xs">
                                        <span className="text-[10px] text-slate-500 uppercase tracking-wide">Auto-approve</span>
                                        <span className={`font-semibold ${policyApproved === null ? 'text-slate-400' : policyApproved ? 'text-green-400' : 'text-red-400'}`}>
                                            {policyApproved === null ? 'Pending' : policyApproved ? 'Approved' : 'Not approved'}
                                        </span>
                                    </div>
                                )}
                            </div>
                            <div className="text-xs">
                                <RiskAssessmentDetails risk={risk} connectorId={review.connectorId} />
                            </div>
                        </div>

                    </div>
                </div>
            )}

            {/* Production Signals drawer */}
            {signalsExpanded && hasProductionSignals && (
                <div className={signalsDrawerContainerClass}>
                    <div className="p-4 flex-1 flex flex-col">
                        <div className="bg-slate-900/60 border border-slate-700/50 rounded-lg p-4 text-xs">
                            <ProductionSignals
                                reviewId={reviewId ?? review.id}
                                initialSentryArtifact={initialProductionSignals?.sentry}
                                initialNewRelicArtifact={initialProductionSignals?.newrelic}
                                initialDatadogArtifact={initialProductionSignals?.datadog}
                            />
                        </div>

                        {securityDetailsPanel && (
                            <div className="md:col-span-12">
                                {securityDetailsPanel}
                            </div>
                        )}
                    </div>
                </div>
            )}

            {/* Static Analysis Tools drawer */}
            {showToolsDropdown && toolExpanded && hasToolsDrawerContent && (
                <div className={toolsDrawerContainerClass}>
                    <div className="px-4 py-3 flex-1 flex flex-col">
                        <ToolAnalysisCard
                            data={effectiveToolAccounting ?? { totalToolCredits: 0, toolsExecuted: 0, totalCommentsGenerated: 0, toolBreakdown: [] }}
                            configSource={toolsConfigSource}
                            repoContext={{
                                repository: review.repository,
                                branch: review.branch,
                                prMrUrl: review.prMrUrl,
                                provider: review.provider,
                            }}
                            embedded={true}
                            isExpanded={true}
                            hideSummary={true}
                        />
                    </div>
                </div>
            )}
        </div>
    );
};
