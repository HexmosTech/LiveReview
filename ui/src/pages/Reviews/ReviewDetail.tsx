import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { useParams, Link, useNavigate, useSearchParams } from 'react-router-dom';
import ProviderIcon from '../../components/ProviderIcon';
import { riskAssessment, RiskAssessmentDetails, RiskScore } from '../../components/reviews/RiskAssessment';
import { ProductionSignals } from '../../components/reviews/ProductionSignals';
import { ReviewRepositoryBlock } from '../../components/reviews/ReviewRepositoryBlock';
import { SecurityStandardsPanel, distinctFindings } from '../../components/reviews/SecurityStandardsPanel';
import { SecurityTriageContext } from '../../components/reviews/SecurityTriageContext';
import { useOrgContext } from '../../hooks/useOrgContext';
import { useReadOnly } from '../../contexts/ReadOnlyContext';
import ShareReviewDialog from '../../components/reviews/ShareReviewDialog';
import { CertificateListItem, ReviewSecurityReport, TriageEntry, getReviewSecurityReport, issueReviewCertificate, triageFinding } from '../../api/securityStandards';
import { findProviderOverload, ProviderIssue, reviewAIModelLabel } from '../../utils/aiProviderErrors';
import { reviewStatusBadge, SourceIcon } from '../../utils/reviewDisplay';
import { Button, Icons, Tabs, Tooltip, RelativeTime } from '../../components/UIPrimitives';
import { ReviewEventsPage, DiffViewerPanel, PushNotificationBanner } from '../../components/reviews';
import AutoApprovePanel from '../../components/reviews/AutoApprovePanel';
import { getReviewPolicyLog } from '../../api/riskPolicy';
import { ToolAnalysisCard, ToolAccountingData, ToolBreakdownItem } from '../../components/reviews/ToolAnalysisCard';
import { useOrgContext } from '../../hooks/useOrgContext';
import apiClient from '../../api/apiClient';
import { isCloudMode } from '../../utils/deploymentMode';
import {
  getReview,
  getReviewEvents,
  getReviewSummary,
    getReviewAccounting,
    getReviewCommits,
  getBlastRadiusReport,
  formatRelativeTime,
  getStatusText
} from '../../api/reviews';
import {
  Review,
  ReviewEvent,
  ReviewSummary,
    ReviewAccounting,
    ReviewAccountingStage,
    ReviewCommit,
  ReviewEventLevel,
  ReviewEventType,
    BlastRadiusReport,
    BlastRadiusSkipped,
    isBlastRadiusSkipped
} from '../../types/reviews';

const ACCOUNTING_REFRESH_INTERVAL_MS = 15000;
const COMMITS_PREVIEW_LIMIT = 5;

const isSafeExternalUrl = (url: string | null | undefined): boolean => {
    if (!url) return false;
    try {
        const parsed = new URL(url);
        return parsed.protocol === 'http:' || parsed.protocol === 'https:';
    } catch {
        return false;
    }
};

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
        <div className="shrink-0">
            <p className="text-[11px] text-slate-400 whitespace-nowrap">Production signals</p>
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
                    className="flex items-center gap-2.5 text-sm text-white whitespace-nowrap"
                    aria-label={detail.join('; ')}
                >
                    {sentry > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.Sentry className="w-4 h-4 text-white" />
                            <span>{sentry}</span>
                        </span>
                    )}
                    {newrelic > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.NewRelic className="w-4 h-4" />
                            <span>{newrelic}</span>
                        </span>
                    )}
                    {datadog > 0 && (
                        <span className="inline-flex items-center gap-1">
                            <Icons.Datadog className="w-4 h-4 text-[#A98BDE]" />
                            <span>{datadog}</span>
                        </span>
                    )}
                </span>
            </Tooltip>
        </div>
    );
};

const hasAccountingDetails = (value: ReviewAccounting | null): boolean => {
        if (!value) {
                return false;
        }

        return value.accountedOperations > 0 ||
                value.totalBillableLoc > 0 ||
                value.tokenTrackedOperations > 0 ||
            !!value.stageBreakdown?.length ||
                !!value.latestOperation;
};

const ReviewDetail: React.FC<{ sharedReviewId?: string }> = ({ sharedReviewId }) => {
    const params = useParams<{ id: string }>();
    const id = sharedReviewId ?? params.id;
    const readOnly = useReadOnly();
    const [shareOpen, setShareOpen] = useState(false);
    const navigate = useNavigate();
    const reviewId = parseInt(id || '0', 10);

    // Helper functions to map event data to new format
    const mapEventType = (type: ReviewEventType) => type;

    const mapEventLevel = (level: ReviewEventLevel) => level;
    const [review, setReview] = useState<Review | null>(null);
    const [events, setEvents] = useState<ReviewEvent[]>([]);
    const [eventCount, setEventCount] = useState<number>(0);
    const [summary, setSummary] = useState<ReviewSummary | null>(null);
    const [accounting, setAccounting] = useState<ReviewAccounting | null>(null);
    const [accountingError, setAccountingError] = useState<string | null>(null);
    const [accountingErrorTone, setAccountingErrorTone] = useState<'info' | 'warning'>('info');
    const [accountingRouteUnavailable, setAccountingRouteUnavailable] = useState(false);
    const [commits, setCommits] = useState<ReviewCommit[]>([]);
    const [allCommitsShown, setAllCommitsShown] = useState(false);
    // Default collapsed so opening a review directly displays the diff hunks
    // without pushing the viewer off-screen; users can expand anytime via the header toggle.
    const [detailsExpanded, setDetailsExpanded] = useState(false);
    const [commitsLoaded, setCommitsLoaded] = useState(false);
    const [sentrySignalsCount, setSentrySignalsCount] = useState<number | null>(null);
    const [newrelicSignalsCount, setNewrelicSignalsCount] = useState<number | null>(null);
    const [datadogSignalsCount, setDatadogSignalsCount] = useState<number | null>(null);
    const [datadogServiceSignalsCount, setDatadogServiceSignalsCount] = useState<number | null>(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<string | null>(null);
    const [pollingEnabled, setPollingEnabled] = useState(true);
    const [levelFilter, setLevelFilter] = useState<ReviewEventLevel | ''>('');
    const [typeFilter, setTypeFilter] = useState<ReviewEventType | ''>('');
    const [lastEventTime, setLastEventTime] = useState<string | null>(null);
    type TabId = 'findings' | 'accounting' | 'events' | 'auto-approve';
    const TAB_IDS: TabId[] = ['findings', 'accounting', 'events', 'auto-approve'];
    const [searchParams, setSearchParams] = useSearchParams();
    const tabParam = searchParams.get('tab');
    const activeTab: TabId = (TAB_IDS as string[]).includes(tabParam || '') ? (tabParam as TabId) : 'findings';
    const setActiveTab = useCallback((tab: TabId, opts?: { replace?: boolean }) => {
        setSearchParams((prev) => {
            const next = new URLSearchParams(prev);
            if (tab === 'findings') {
                next.delete('tab');
            } else {
                next.set('tab', tab);
            }
            return next;
        }, { replace: opts?.replace });
    }, [setSearchParams]);
    const [blastReport, setBlastReport] = useState<BlastRadiusReport | BlastRadiusSkipped | null>(null);
    const [blastPoll, setBlastPoll] = useState<'checking' | 'waiting' | 'gave_up'>('checking');
    // null means "not loaded yet" (Findings hasn't computed its real, finding-
    // aware scores) -- distinct from [] (loaded, confirmed zero scored hunks).
    // riskAssessment() shows a neutral "Calculating..." state for null instead
    // of flashing a false "No Risk" on initial load or tab switch.
    const [riskScores, setRiskScores] = useState<RiskScore[] | null>(null);
    const [commentCount, setCommentCount] = useState<number | undefined>(undefined);

    useEffect(() => {
        // Blast radius comes from `git lrc review` or the server-side job, which runs alongside the
        // review; until it lands (404), re-check. A completed review has already had its chance, so
        // it gets a short budget and then settles; only an in-flight review waits the full 15 min.
        // Each request is bounded, otherwise a hung backend leaves the header at "checking" ("...")
        // forever, since fetch() has no timeout of its own.
        if (!review) return;
        let cancelled = false;
        let timer: ReturnType<typeof setTimeout> | undefined;
        let attempts = 0;
        const finished = review.status === 'completed' || review.status === 'failed' || (review.status as string) === 'partial';
        const maxAttempts = finished ? 3 : 30;
        const retryDelayMs = finished ? 2500 : 30000;
        const requestBudgetMs = 5000;
        // Seed from the last response for this review so a page refresh shows the value it already
        // had instead of flashing "..." while the same artifact is fetched again.
        const cacheKey = `lr:blast-report:${reviewId}`;
        let seeded = false;
        try {
            const cached = sessionStorage.getItem(cacheKey);
            if (cached) {
                setBlastReport(JSON.parse(cached) as BlastRadiusReport | BlastRadiusSkipped);
                seeded = true;
            }
        } catch {
            // A stale or corrupt entry just means one extra fetch.
        }
        if (!seeded) setBlastReport(null);
        setBlastPoll('checking');
        setRiskScores(null);
        let inflight: AbortController | null = null;
        const load = () => {
            const controller = new AbortController();
            inflight = controller;
            const abortTimer = setTimeout(() => controller.abort(), requestBudgetMs);
            getBlastRadiusReport(reviewId, controller.signal)
                .then((report) => {
                    if (cancelled) return;
                    setBlastReport(report);
                    try {
                        sessionStorage.setItem(cacheKey, JSON.stringify(report));
                    } catch {
                        // Storage full or blocked; the in-memory state is still correct.
                    }
                })
                .catch(() => {
                    if (cancelled) return;
                    if (++attempts < maxAttempts) {
                        setBlastPoll('waiting');
                        timer = setTimeout(load, retryDelayMs);
                    } else {
                        setBlastPoll('gave_up');
                    }
                })
                .finally(() => clearTimeout(abortTimer));
        };
        load();
        return () => {
            cancelled = true;
            clearTimeout(timer);
            inflight?.abort();
            inflight = null;
        };
    }, [reviewId, review?.status]);

    // Security-standards report + certificates for this review (re-fetched when the review's status changes,
    // since findings are persisted just before the review flips to completed).
    const [secReport, setSecReport] = useState<ReviewSecurityReport | null>(null);
    const [secCerts, setSecCerts] = useState<CertificateListItem[]>([]);
    const [secIssuing, setSecIssuing] = useState(false);
    const [secError, setSecError] = useState<string | null>(null);
    const { currentOrg: secOrg, canManageCurrentOrg: secCanManage, isSuperAdmin: secSuper } = useOrgContext();
    const canTriageFindings = !readOnly && (secCanManage || secOrg?.role === 'owner' || secSuper);
    const [secTriage, setSecTriage] = useState<TriageEntry[]>([]);
    const reviewStatusForSec = review?.status;
    const loadSecurityReport = useCallback(() => {
        if (!reviewId) return Promise.resolve();
        return getReviewSecurityReport(reviewId)
            .then((r) => {
                setSecReport(r.report);
                setSecCerts(r.certificates || []);
                setSecTriage(r.triage_history || []);
            })
            .catch(() => setSecReport(null));
    }, [reviewId]);
    useEffect(() => {
        loadSecurityReport();
    }, [loadSecurityReport, reviewStatusForSec]);
    const handleTriage = useCallback(
        async (finding: { file_path: string; line: number; cwe: number }, status: 'false_positive' | 'open', reason: string) => {
            await triageFinding(reviewId, finding, status, reason);
            await loadSecurityReport();
        },
        [reviewId, loadSecurityReport]
    );
    const handleIssueCertificate = useCallback(async () => {
        setSecIssuing(true);
        setSecError(null);
        try {
            await issueReviewCertificate(reviewId);
            await loadSecurityReport();
        } catch (e) {
            setSecError(e instanceof Error ? e.message : 'Could not issue the certificate');
        } finally {
            setSecIssuing(false);
        }
    }, [reviewId, loadSecurityReport]);
    const pollingIntervalRef = useRef<NodeJS.Timeout | null>(null);
    const defaultedTabForReviewRef = useRef<number | null>(null);


    const getEventIcon = (type: string, level?: string) => {
        switch (type) {
            case 'status': 
                return <div className="text-blue-400"><Icons.Info /></div>;
            case 'log': 
                if (level === 'error') return <div className="text-red-400"><Icons.Error /></div>;
                if (level === 'warn') return <div className="text-yellow-400"><Icons.Warning /></div>;
                return <div className="text-slate-400"><Icons.Info /></div>;
            case 'batch': 
                return <div className="text-purple-400"><Icons.Settings /></div>;
            case 'artifact': 
                return <div className="text-green-400"><Icons.Success /></div>;
            case 'completion': 
                return <div className="text-green-400"><Icons.Success /></div>;
            default: 
                return <div className="text-slate-400"><Icons.Info /></div>;
        }
    };

    // Format event data for display
    const formatEventData = (event: ReviewEvent) => {
        const data = event.data;
        
        switch (event.type) {
            case 'status':
                return data.status ? `Status: ${data.status}` : 'Status changed';
            case 'log':
                return data.message || 'Log entry';
            case 'batch':
                return event.batchId ? `Batch: ${event.batchId}` : `Batch processing`;
            case 'artifact':
                return data.url ? `Generated: ${data.kind || 'Artifact'}` : `Artifact: ${data.kind || 'Unknown'}`;
            case 'completion':
                return data.resultSummary ? `Completed: ${data.resultSummary}` : 'Process completed';
            default:
                return JSON.stringify(data, null, 2);
        }
    };

    const fetchAccountingDetails = useCallback(async (currentReviewId: number, reviewStatus?: Review['status']) => {
        try {
            const accountingData = await getReviewAccounting(currentReviewId);
            setAccounting(accountingData);
            setAccountingRouteUnavailable(false);

            if (hasAccountingDetails(accountingData)) {
                setAccountingError(null);
            } else {
                setAccountingErrorTone('info');
                setAccountingError('Accounting details are being prepared. This panel auto-refreshes every 15 seconds and updates when data becomes available.');
            }
        } catch (accountingErr) {
            console.warn('Accounting endpoint unavailable:', accountingErr);
            setAccounting(null);

            const status = (accountingErr as any)?.status;
            if (status === 404) {
                setAccountingRouteUnavailable(true);
                setAccountingErrorTone('warning');
                setAccountingError('Accounting details are unavailable on this server route.');
                return;
            }

            setAccountingRouteUnavailable(false);
            setAccountingErrorTone('info');
            if (reviewStatus === 'created' || reviewStatus === 'in_progress') {
                setAccountingError('Accounting details are not ready yet. This panel retries every 15 seconds and will update automatically.');
            } else {
                setAccountingError('Accounting details are temporarily unavailable. This panel retries every 15 seconds.');
            }
        }
    }, []);

    const { currentOrg, isFreePlan, isPaidPlan } = useOrgContext();
    const showToolsUI = isCloudMode() && Boolean(isPaidPlan) && !isFreePlan;
    const [dbToolMultipliers, setDbToolMultipliers] = useState<Record<string, number>>({});

    useEffect(() => {
        if (!showToolsUI || !currentOrg?.id) return;
        apiClient.get<{ tools?: Array<{ name: string; multiplier: number }> }>(`/orgs/${currentOrg.id}/tools`)
            .then(res => {
                const catalog = res.tools || [];
                const multMap: Record<string, number> = {};
                catalog.forEach(t => {
                    if (t.name && typeof t.multiplier === 'number') {
                        multMap[t.name.toLowerCase()] = t.multiplier;
                    }
                });
                setDbToolMultipliers(multMap);
            })
            .catch(() => {
                // Silently fallback if offline or endpoint unavailable
            });
    }, [currentOrg?.id]);

    const [toolAccounting, setToolAccounting] = useState<ToolAccountingData | null>(null);
    const [toolExpanded, setToolExpanded] = useState(false);

    const DEFAULT_TOOL_MULTIPLIERS: Record<string, number> = useMemo(() => ({
        ruff: 1.0,
        bandit: 1.0,
        gitleaks: 1.0,
        eslint: 2.0,
        semgrep: 3.0,
        hadolint: 0.5,
        actionlint: 0.5,
        shellcheck: 0.5,
        trufflehog: 2.0,
        trivy: 2.5,
        spectral: 1.0,
        brakeman: 1.5,
        kubescape: 2.0,
        zizmor: 1.0,
        openapi: 0.5,
    }), []);

    const effectiveToolAccounting = useMemo<ToolAccountingData | null>(() => {
        if (toolAccounting) return toolAccounting;
        const toolEvents = events ? events.filter(e => (e.type as string) === 'tool_dispatch' || (e.type as string) === 'tool_result') : [];
        if (toolEvents.length === 0) {
            return null;
        }

        const dispatchedMap = new Map<string, string>();
        const resultsMap = new Map<string, { exitCode: number; findingsCount: number; creditsUsed?: number; data?: any }>();
        const order: string[] = [];

        toolEvents.forEach(e => {
            try {
                const data = typeof e.data === 'string' ? JSON.parse(e.data) : e.data;
                if (!data) return;
                const toolName = data.tool_name || data.toolName;
                if (!toolName) return;

                if ((e.type as string) === 'tool_dispatch') {
                    if (!dispatchedMap.has(toolName)) {
                        dispatchedMap.set(toolName, data.status || 'pending');
                        order.push(toolName);
                    }
                } else if ((e.type as string) === 'tool_result') {
                    if (!dispatchedMap.has(toolName)) {
                        dispatchedMap.set(toolName, 'completed');
                        order.push(toolName);
                    }
                    const findings = Array.isArray(data.findings) ? data.findings : [];
                    const creditsUsed = typeof data.credits_used === 'number' ? data.credits_used
                        : typeof data.credits === 'number' ? data.credits
                        : typeof data.cost === 'number' ? data.cost
                        : typeof data.multiplier === 'number' ? data.multiplier
                        : (dbToolMultipliers[toolName.toLowerCase()] ?? DEFAULT_TOOL_MULTIPLIERS[toolName.toLowerCase()] ?? 1.0);
                    resultsMap.set(toolName, {
                        exitCode: typeof data.exit_code === 'number' ? data.exit_code : 0,
                        findingsCount: findings.length,
                        creditsUsed,
                        data,
                    });
                }
            } catch (err) {
                console.warn('Error parsing tool event data:', err);
            }
        });

        if (order.length === 0) return null;

        let totalComments = 0;
        let toolsExecuted = 0;
        let totalCredits = 0;
        const toolBreakdown: ToolBreakdownItem[] = order.map(toolName => {
            const res = resultsMap.get(toolName);
            if (res) {
                const data = res.data;
                toolsExecuted++;
                totalComments += res.findingsCount;
                const credits = res.creditsUsed ?? dbToolMultipliers[toolName.toLowerCase()] ?? DEFAULT_TOOL_MULTIPLIERS[toolName.toLowerCase()] ?? 1.0;
                totalCredits += credits;
                let status = 'clean';
                if (res.findingsCount > 0) {
                    status = (data as any)?.truncated ? 'partial' : 'completed';
                } else if ((data as any)?.truncated) {
                    status = 'partial';
                } else if (res.exitCode !== 0) {
                    status = 'failed';
                }
                return {
                    toolName,
                    creditsUsed: credits,
                    commentsGenerated: res.findingsCount,
                    status,
                };
            }
            return {
                toolName,
                creditsUsed: 0,
                commentsGenerated: 0,
                status: dispatchedMap.get(toolName) || 'pending',
            };
        });

        return {
            totalToolCredits: totalCredits,
            toolsExecuted: toolsExecuted || toolBreakdown.length,
            totalCommentsGenerated: totalComments,
            toolBreakdown,
        };
    }, [toolAccounting, events, dbToolMultipliers, DEFAULT_TOOL_MULTIPLIERS]);

    const hasToolData = Boolean(
        effectiveToolAccounting &&
        effectiveToolAccounting.toolBreakdown &&
        effectiveToolAccounting.toolBreakdown.length > 0
    );
    const showToolsDropdown = showToolsUI && hasToolData;

    // Fetch review details
    const fetchReviewDetails = useCallback(async () => {
        if (!id) return;
        try {
            setLoading(true);
            setError(null);
            setAccountingError(null);
            setAccountingRouteUnavailable(false);

            if (id === 'test' || id === 'test1' || id === 'test2' || id === 'test3') {
                const stage = id === 'test1' ? 1 : id === 'test2' ? 2 : 3;

                const testPrMrUrl = id === 'test1' 
                    ? 'https://github.com/HexmosTech/git-lrc/pull/131'
                    : id === 'test3'
                    ? 'https://git.apps.hexmos.com/hexmos/livereview/-/merge_requests/2'
                    : undefined;

                const testProvider = id === 'test1' ? 'github'
                    : id === 'test3' ? 'gitlab'
                    : 'cli';

                const testRepo = id === 'test3' ? 'livereview' : id === 'test2' ? 'repo-b' : 'git-lrc';
                const testBranch = id === 'test3' ? 'feat/rag-query' : id === 'test2' ? 'main' : 'feat/tools-integration-beta';

                setReview({
                    id: 999,
                    orgId: 1,
                    repository: testRepo,
                    branch: testBranch,
                    prMrUrl: testPrMrUrl,
                    triggerType: testProvider,
                    userEmail: 'ganeshkumar6120@gmail.com',
                    provider: testProvider,
                    status: stage === 3 ? 'completed' : 'in_progress',
                    createdAt: new Date().toISOString(),
                    completedAt: stage === 3 ? new Date().toISOString() : undefined,
                });

                setSummary({
                    reviewId: 999,
                    currentStatus: stage === 3 ? 'completed' : 'in_progress',
                    lastActivity: new Date().toISOString(),
                    batchCount: 0,
                    eventCounts: { tool_result: stage === 1 ? 0 : stage === 2 ? 5 : 15 },
                });

                if (stage === 1) {
                    // Test Stage 1: All tools Queued/Pending
                    setToolAccounting({
                        totalToolCredits: 0,
                        toolsExecuted: 0,
                        totalCommentsGenerated: 0,
                        toolBreakdown: [
                            { toolName: 'ruff', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'bandit', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'gitleaks', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'eslint', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'hadolint', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'actionlint', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'shellcheck', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'semgrep', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'trufflehog', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'trivy', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'spectral', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'brakeman', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'kubescape', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'zizmor', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'openapi', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                        ],
                    });
                } else if (stage === 2) {
                    // Test Stage 2: 5 Completed, 5 Running with Animated Spinners, 5 Queued
                    setToolAccounting({
                        totalToolCredits: 4.0,
                        toolsExecuted: 5,
                        totalCommentsGenerated: 14,
                        toolBreakdown: [
                            { toolName: 'ruff', creditsUsed: 1.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'bandit', creditsUsed: 1.0, commentsGenerated: 14, status: 'completed' },
                            { toolName: 'gitleaks', creditsUsed: 1.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'hadolint', creditsUsed: 0.5, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'shellcheck', creditsUsed: 0.5, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'eslint', creditsUsed: 2.0, commentsGenerated: 0, status: 'running' },
                            { toolName: 'semgrep', creditsUsed: 3.0, commentsGenerated: 0, status: 'running' },
                            { toolName: 'trufflehog', creditsUsed: 2.0, commentsGenerated: 0, status: 'running' },
                            { toolName: 'trivy', creditsUsed: 2.5, commentsGenerated: 0, status: 'running' },
                            { toolName: 'actionlint', creditsUsed: 0.5, commentsGenerated: 0, status: 'running' },
                            { toolName: 'spectral', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'brakeman', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'kubescape', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'zizmor', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                            { toolName: 'openapi', creditsUsed: 0, commentsGenerated: 0, status: 'pending' },
                        ],
                    });
                } else {
                    // Test Stage 3: All 15 Tools Completed with Findings & Failures
                    setToolAccounting({
                        totalToolCredits: 21.0,
                        toolsExecuted: 15,
                        totalCommentsGenerated: 35,
                        toolBreakdown: [
                            { toolName: 'ruff', creditsUsed: 1.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'bandit', creditsUsed: 1.0, commentsGenerated: 14, status: 'completed' },
                            { toolName: 'gitleaks', creditsUsed: 1.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'eslint', creditsUsed: 2.0, commentsGenerated: 5, status: 'completed' },
                            { toolName: 'hadolint', creditsUsed: 0.5, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'actionlint', creditsUsed: 0.5, commentsGenerated: 2, status: 'completed' },
                            { toolName: 'shellcheck', creditsUsed: 0.5, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'semgrep', creditsUsed: 3.0, commentsGenerated: 8, status: 'completed' },
                            { toolName: 'trufflehog', creditsUsed: 2.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'trivy', creditsUsed: 2.5, commentsGenerated: 3, status: 'completed' },
                            { toolName: 'spectral', creditsUsed: 1.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'brakeman', creditsUsed: 1.5, commentsGenerated: 1, status: 'completed' },
                            { toolName: 'kubescape', creditsUsed: 2.0, commentsGenerated: 0, status: 'clean' },
                            { toolName: 'zizmor', creditsUsed: 1.0, commentsGenerated: 2, status: 'completed' },
                            { toolName: 'openapi', creditsUsed: 0.5, commentsGenerated: 0, status: 'failed' },
                        ],
                    });
                }
                setEvents([
                    {
                        id: 1,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage started: preparation' }
                    },
                    {
                        id: 2,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage completed: preparation' }
                    },
                    {
                        id: 3,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage started: analysis' }
                    },
                    {
                        id: 4,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage completed: analysis' }
                    },
                    {
                        id: 5,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage started: review' }
                    },
                    {
                        id: 6,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'log',
                        level: 'info',
                        data: { message: 'ruff: Clean (0 findings)' }
                    },
                    {
                        id: 7,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'log',
                        level: 'warn',
                        data: { message: 'bandit: 14 comments generated' }
                    },
                    {
                        id: 8,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage completed: review' }
                    },
                    {
                        id: 9,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage started: artifact generation' }
                    },
                    {
                        id: 10,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'artifact',
                        level: 'info',
                        data: { message: 'Posted 14 comments to merge request' }
                    },
                    {
                        id: 11,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'status',
                        level: 'info',
                        data: { message: 'Stage completed: artifact generation' }
                    },
                    {
                        id: 12,
                        reviewId: 999,
                        orgId: 1,
                        time: new Date().toISOString(),
                        type: 'completion',
                        level: 'info',
                        data: { resultSummary: 'Review process completed', message: 'finalization complete' }
                    }
                ]);
                setLoading(false);
                return;
            }
            
            const reviewId = parseInt(id, 10);
            if (isNaN(reviewId)) {
                throw new Error('Invalid review ID');
            }
            
            // Keep core review progress load independent from accounting availability.
            const [reviewData, eventsData, summaryData] = await Promise.all([
                getReview(reviewId),
                getReviewEvents(reviewId, undefined, 1000), // Get all events
                getReviewSummary(reviewId),
            ]);

            setReview(reviewData);
            setSummary(summaryData);
            if (summaryData?.toolSummary) {
                const breakdown = summaryData.toolSummary.toolBreakdown.map((item: ToolBreakdownItem) => ({
                    ...item,
                    creditsUsed: item.creditsUsed && item.creditsUsed > 0 
                        ? item.creditsUsed 
                        : (dbToolMultipliers[item.toolName.toLowerCase()] ?? 1.0),
                }));
                const totalCredits = summaryData.toolSummary.totalCostUsd && summaryData.toolSummary.totalCostUsd > 0
                    ? summaryData.toolSummary.totalCostUsd
                    : breakdown.reduce((sum: number, i: ToolBreakdownItem) => sum + i.creditsUsed, 0);
                setToolAccounting({
                    totalToolCredits: totalCredits,
                    toolsExecuted: summaryData.toolSummary.toolsExecuted,
                    totalCommentsGenerated: summaryData.toolSummary.totalCommentsGenerated,
                    toolBreakdown: breakdown,
                });
            }
            await fetchAccountingDetails(reviewId, reviewData.status);

            // Relevant commits are best-effort/informational -- never block
            // or fail the rest of the page on this.
            try {
                const commitsData = await getReviewCommits(reviewId);
                setCommits(commitsData.commits || []);
            } catch (commitsErr) {
                console.warn('Review commits endpoint unavailable:', commitsErr);
                setCommits([]);
            } finally {
                setCommitsLoaded(true);
            }
            
            const newEvents = (eventsData?.events as ReviewEvent[] | undefined) || [];
            setEvents(newEvents);
            
            // meta.count carries the historical total (restored from compaction marker)
            if (eventsData?.meta?.count !== undefined) {
                setEventCount(eventsData.meta.count);
            } else {
                setEventCount(newEvents.length);
            }
            
            // Update last event time for next polling
            if (newEvents.length > 0) {
                const latestTime = newEvents[newEvents.length - 1].time;
                setLastEventTime(latestTime);
            }

        } catch (err) {
            console.error('Error fetching review details:', err);
            setError(err instanceof Error ? err.message : 'Failed to fetch review details');
        } finally {
            setLoading(false);
        }
    }, [id, fetchAccountingDetails]);



    // Reset event cursor and list when navigating to a different review
    useEffect(() => {
        setEvents([]);
        setLastEventTime(null);
        setCommits([]);
        setDetailsExpanded(false);
        setCommitsLoaded(false);
        setAllCommitsShown(false);
    }, [id]);

    // Findings only exist once the review has finished. While it is still
    // running -- or has failed, e.g. an expired git connector -- the Events
    // tab is what tells the user what is actually happening, so open there
    // instead of on an empty Findings panel. Applied once per review so a
    // user who deliberately clicks Findings is not bounced back.
    useEffect(() => {
        if (!review || defaultedTabForReviewRef.current === review.id) return;
        defaultedTabForReviewRef.current = review.id;
        if (review.status !== 'completed' && (review.status as string) !== 'partial') {
            setActiveTab('events');
        }
    }, [review]);

    // When a review finishes while the page is open, jump to Findings and flag the Auto Approve tab.
    const lastStatusRef = useRef<string | undefined>(undefined);
    const [autoApproveAttention, setAutoApproveAttention] = useState(false);
    useEffect(() => {
        const prev = lastStatusRef.current;
        lastStatusRef.current = review?.status;
        if ((prev === 'created' || prev === 'in_progress') && (review?.status === 'completed' || (review?.status as string) === 'partial')) {
            setActiveTab('findings');
            if (review.metadata?.pr_link_policy) setAutoApproveAttention(true);
        }
    }, [review?.status, review?.metadata?.pr_link_policy]);
    useEffect(() => {
        if (activeTab === 'auto-approve') setAutoApproveAttention(false);
    }, [activeTab]);

    // Auto-approve outcome for PR-link reviews; retried briefly since the policy runs just after the review.
    const [policyApproved, setPolicyApproved] = useState<boolean | null>(null);
    useEffect(() => {
        if (!review?.metadata?.pr_link_policy || review.status !== 'completed') return;
        let cancelled = false;
        let tries = 0;
        const load = () => {
            getReviewPolicyLog(reviewId)
                .then((log) => {
                    if (cancelled) return;
                    if (log.stages.length) setPolicyApproved(!log.blocked);
                    else if (++tries < 12) setTimeout(load, 5000);
                })
                .catch(() => {});
        };
        load();
        return () => { cancelled = true; };
    }, [reviewId, review?.status, review?.metadata?.pr_link_policy]);

    const githubBaseUrl = useMemo(() => {
        if (!review || !review.provider?.toLowerCase().startsWith('github')) return null;
        return `https://github.com/${review.repository}`;
    }, [review]);

    // Derive available filter values from current events
    const presentTypes = useMemo(() => {
        const s = new Set<string>();
        events.forEach(e => s.add(e.type));
        return s;
    }, [events]);

    const presentLevels = useMemo(() => {
        const s = new Set<string>();
        events.forEach(e => { if (e.level) s.add(e.level); });
        return s;
    }, [events]);

    // Events by severity, preferring server-provided summary.severityCounts
    // or falling back to calculating from the loaded events list.
    const eventSeverityCounts = useMemo(() => {
        if (summary?.severityCounts) {
            return summary.severityCounts;
        }
        let high = 0, medium = 0, low = 0;
        events.forEach(e => {
            const dataAny = e.data as any;
            const sev = (dataAny?.severity || '').toLowerCase();
            const eventType = String(e.type);
            if (e.level === 'error' || sev === 'critical' || sev === 'high') high++;
            else if (e.level === 'warn' || sev === 'warning' || sev === 'medium') medium++;
            else if (sev === 'info' || sev === 'low' || (e.level === 'info' && eventType === 'tool_result')) low++;
            else if (e.level === 'info' && eventType === 'tool_dispatch') {
                // Ignore dispatch log events
            } else if (sev === 'info' || e.level === 'info') low++;
        });
        return { high, medium, low };
    }, [summary?.severityCounts, events]);

    // Did the review fail because its AI provider was overloaded (e.g. Google's 503 "high demand")? Read from its
    // error and completion events, which carry the provider's error even when no failure_reason was stored. The
    // Findings banner and the Events tab then say so, so the user doesn't take a provider outage for a LiveReview bug.
    const providerIssue = useMemo<ProviderIssue>(() => {
        const failureReason = typeof review?.metadata?.failure_reason === 'string' ? review.metadata.failure_reason : null;
        const texts = review?.status === 'failed'
            ? [
                failureReason,
                ...events
                    .filter(e => e.level === 'error' || e.type === 'completion')
                    .map(e => JSON.stringify(e.data ?? {})),
            ]
            : [];
        return {
            overloaded: findProviderOverload(texts) !== null,
            modelLabel: reviewAIModelLabel(review?.metadata),
        };
    }, [events, review?.status, review?.metadata]);

    // "Click here to view detail." on a failed review: open the Events tab and highlight the failure there. A counter,
    // so clicking it again highlights it again.
    const [focusFailureToken, setFocusFailureToken] = useState(0);
    const viewFailureDetail = useCallback(() => {
        setActiveTab('events');
        setFocusFailureToken(t => t + 1);
    }, [setActiveTab]);
    const openAIProviders = useCallback(() => navigate('/ai'), [navigate]);

    // Initial load
    useEffect(() => {
        fetchReviewDetails();
    }, [fetchReviewDetails]);

    // Poll accounting so the panel auto-updates once usage records land.
    useEffect(() => {
        if (!id || !pollingEnabled || accountingRouteUnavailable) {
            if (pollingIntervalRef.current) {
                clearInterval(pollingIntervalRef.current);
                pollingIntervalRef.current = null;
            }
            return;
        }

        const currentReviewId = parseInt(id, 10);
        if (isNaN(currentReviewId)) {
            return;
        }

        const shouldPollAccounting =
            review?.status === 'created' ||
            review?.status === 'in_progress' ||
            !hasAccountingDetails(accounting);

        if (!shouldPollAccounting) {
            if (pollingIntervalRef.current) {
                clearInterval(pollingIntervalRef.current);
                pollingIntervalRef.current = null;
            }
            return;
        }

        if (pollingIntervalRef.current) {
            clearInterval(pollingIntervalRef.current);
        }

        pollingIntervalRef.current = setInterval(() => {
            void fetchAccountingDetails(currentReviewId, review?.status);
            // Refresh the review itself too, so the status badge flips once the review finishes.
            if (review?.status === 'created' || review?.status === 'in_progress') {
                getReview(currentReviewId).then(setReview).catch(() => {});
                getReviewSummary(currentReviewId).then(setSummary).catch(() => {});
            }
        }, ACCOUNTING_REFRESH_INTERVAL_MS);

        return () => {
            if (pollingIntervalRef.current) {
                clearInterval(pollingIntervalRef.current);
                pollingIntervalRef.current = null;
            }
        };
    }, [id, pollingEnabled, accountingRouteUnavailable, review?.status, accounting, fetchAccountingDetails]);

    // Drives the always-visible "Production signals" header badge - a
    // separate, tiny fetch from the detail panel inside the collapsible
    // "More" section, so a Sentry match is visible without expanding
    // anything (see PRODUCT-FEEDBACK: the detail panel alone was too easy
    // to miss on this exact page).
    useEffect(() => {
        let cancelled = false;
        let retryTimer: ReturnType<typeof setTimeout> | undefined;
        if (!reviewId) {
            setSentrySignalsCount(null);
            setDatadogSignalsCount(null);
            setDatadogServiceSignalsCount(null);
            return;
        }
        const loadSignals = () => {
            apiClient
                .get<{ matches?: unknown[] }>(`/api/v1/diff-review/${reviewId}/artifacts/sentry-signals`)
                .then((artifact) => {
                    if (!cancelled) setSentrySignalsCount(artifact?.matches?.length || 0);
                })
                .catch(() => {
                    if (!cancelled) setSentrySignalsCount(0);
                });
            apiClient
                .get<{ matches?: unknown[] }>(`/api/v1/diff-review/${reviewId}/artifacts/newrelic-signals`)
                .then((artifact) => {
                    if (!cancelled) setNewrelicSignalsCount(artifact?.matches?.length || 0);
                })
                .catch(() => {
                    if (!cancelled) setNewrelicSignalsCount(0);
                });
            apiClient
                .get<{ matches?: unknown[]; service_signals?: unknown[] }>(`/api/v1/diff-review/${reviewId}/artifacts/datadog-signals`)
                .then((artifact) => {
                    if (!cancelled) {
                        setDatadogSignalsCount(artifact?.matches?.length || 0);
                        setDatadogServiceSignalsCount(artifact?.service_signals?.length || 0);
                    }
                })
                .catch(() => {
                    if (!cancelled) {
                        setDatadogSignalsCount(0);
                        setDatadogServiceSignalsCount(0);
                    }
                });
        };
        loadSignals();
        // The status flips to completed a moment before the worker has
        // written its artifacts, so a fetch on that transition can 404 across
        // the board. One delayed retry closes that window without polling.
        if (review?.status === 'completed') {
            retryTimer = setTimeout(loadSignals, 2500);
        }
        return () => {
            cancelled = true;
            if (retryTimer) clearTimeout(retryTimer);
        };
        // Re-fetch when the review finishes: the artifacts don't exist yet
        // while it is running, so landing on the page mid-review would
        // otherwise leave these header badges permanently at zero.
    }, [reviewId, review?.status]);

    if (loading) {
        return (
            <div className="container mx-auto px-4 py-8">
                <div className="flex items-center justify-center min-h-64">
                    <div className="text-center">
                        <svg className="w-8 h-8 mx-auto mb-4 text-blue-500 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                            <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4"></circle>
                            <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                        </svg>
                        <p className="text-slate-300">Loading review details...</p>
                    </div>
                </div>
            </div>
        );
    }

    if (error || !review) {
        return (
            <div className="container mx-auto px-4 py-8">
                <div className="text-center">
                    <Icons.Error />
                    <h3 className="text-xl font-medium text-red-300 mt-4">{error || 'Review not found'}</h3>
                    <div className="mt-6 space-x-4">
                        <Button
                            as={Link}
                            to="/reviews"
                            variant="outline"
                            icon={<Icons.Back />}
                        >
                            Back to Reviews
                        </Button>
                        <Button
                            onClick={fetchReviewDetails}
                            variant="primary"
                        >
                            Retry
                        </Button>
                    </div>
                </div>
            </div>
        );
    }

    const formatInt = (value?: number): string => {
        if (value === undefined || value === null) {
            return 'Not tracked yet';
        }
        return value.toLocaleString();
    };

    const formatCurrency = (value?: number): string => {
        if (value === undefined || value === null) {
            return 'Not tracked yet';
        }
        return `$${value.toFixed(4)}`;
    };

    const formatDuration = (startedAt?: string, completedAt?: string): string | null => {
        if (!startedAt || !completedAt) {
            return null;
        }
        const ms = new Date(completedAt).getTime() - new Date(startedAt).getTime();
        if (!isFinite(ms) || ms < 0) {
            return null;
        }
        const totalSeconds = Math.round(ms / 1000);
        const minutes = Math.floor(totalSeconds / 60);
        const seconds = totalSeconds % 60;
        return minutes > 0 ? `${minutes}m ${seconds}s` : `${seconds}s`;
    };

    const leaderAIExecutionMode = typeof review.metadata?.leader_ai_execution_mode === 'string' ? review.metadata.leader_ai_execution_mode : '';
    const leaderAIExecutionSource = typeof review.metadata?.leader_ai_execution_source === 'string' ? review.metadata.leader_ai_execution_source : '';
    const leaderAIExecutionProvider = typeof review.metadata?.leader_ai_provider_name === 'string' ? review.metadata.leader_ai_provider_name : '';
    const leaderAIExecutionConnector = typeof review.metadata?.leader_ai_connector_name === 'string' ? review.metadata.leader_ai_connector_name : '';
    const helperAIExecutionMode = typeof review.metadata?.helper_ai_execution_mode === 'string' ? review.metadata.helper_ai_execution_mode : '';
    const helperAIExecutionSource = typeof review.metadata?.helper_ai_execution_source === 'string' ? review.metadata.helper_ai_execution_source : '';
    const helperAIExecutionProvider = typeof review.metadata?.helper_ai_provider_name === 'string' ? review.metadata.helper_ai_provider_name : '';
    const helperAIExecutionConnector = typeof review.metadata?.helper_ai_connector_name === 'string' ? review.metadata.helper_ai_connector_name : '';
    const helperEnabled = !!accounting?.helperEnabled;
    const helperMode = accounting?.helperMode || '';
    const stageBreakdown = accounting?.stageBreakdown || [];

    const formatStageLabel = (stage: string): string => {
        switch (stage) {
            case 'leader':
                return 'Leader model';
            case 'helper':
                return 'Helper model';
            default:
                return stage.charAt(0).toUpperCase() + stage.slice(1);
        }
    };

    const getStageRouteText = (stage: ReviewAccountingStage): string => {
        if (stage.stage === 'helper') {
            return [helperAIExecutionProvider || stage.provider, helperAIExecutionConnector]
                .filter(Boolean)
                .join(' / ');
        }
        return [leaderAIExecutionProvider || stage.provider, leaderAIExecutionConnector]
            .filter(Boolean)
            .join(' / ');
    };

    const getStageExecutionText = (stage: ReviewAccountingStage): string => {
        if (stage.stage === 'helper') {
            return [helperAIExecutionMode, helperAIExecutionSource].filter(Boolean).join(' via ');
        }
        return [leaderAIExecutionMode, leaderAIExecutionSource].filter(Boolean).join(' via ');
    };

    const statusBadge = (review.status as string) === 'partial'
        ? { color: '#f59e0b', borderColor: 'rgba(245, 158, 11, 0.4)' }
        : reviewStatusBadge(review.status);
    const risk = riskAssessment(blastReport, blastPoll, !!review.prMrUrl, riskScores);

    const accountingBannerClass = accountingErrorTone === 'warning'
        ? 'mb-4 rounded-md border border-amber-700 bg-amber-900/30 p-3 text-xs text-amber-200'
        : 'mb-4 rounded-md border border-sky-700 bg-sky-900/30 p-3 text-xs text-sky-200';

    return (
        <SecurityTriageContext.Provider value={{ canTriage: !!canTriageFindings, falsePositives: secReport?.false_positives ?? [], onTriage: handleTriage }}>
        <div className="container mx-auto px-4 py-8">
            {!readOnly && <PushNotificationBanner />}
            {shareOpen && <ShareReviewDialog reviewId={reviewId} onClose={() => setShareOpen(false)} />}

            {/* ── Review header toolbar ── */}
            <div className="mb-4 bg-slate-800/80 rounded-xl border border-slate-700/70 overflow-hidden">
                <div className="flex items-stretch min-h-[52px]">
                    {/* Back button (Full-height hoverable zone) */}
                    {!readOnly && (
                        <Link
                            to="/reviews"
                            className="shrink-0 self-stretch flex items-center px-3.5 text-xs font-medium text-slate-300 hover:text-white hover:bg-slate-700/40 transition-colors no-underline"
                            title="Back to Reviews"
                        >
                            ← Back
                        </Link>
                    )}
                    {!readOnly && (
                        <button
                            type="button"
                            onClick={() => setShareOpen(true)}
                            className="shrink-0 self-stretch flex items-center gap-1.5 px-3 text-xs font-medium text-slate-300 hover:text-white hover:bg-slate-700/40 transition-colors border-l border-slate-700/50"
                            title="Share review"
                        >
                            <Icons.Share />
                            <span>Share</span>
                        </button>
                    )}

                    {/* Title, Branch & Provider Logo (Unified full-height PR link zone) */}
                    <div
                        className={`shrink-0 flex items-center gap-2.5 px-3.5 self-stretch transition-colors ${isSafeExternalUrl(review.prMrUrl) ? 'cursor-pointer hover:bg-slate-700/40' : ''}`}
                        onClick={() => {
                            if (isSafeExternalUrl(review.prMrUrl)) {
                                window.open(review.prMrUrl, '_blank', 'noopener,noreferrer');
                            }
                        }}
                        role={isSafeExternalUrl(review.prMrUrl) ? 'link' : undefined}
                        tabIndex={isSafeExternalUrl(review.prMrUrl) ? 0 : undefined}
                        onKeyDown={(e) => {
                            if (!isSafeExternalUrl(review.prMrUrl)) return;
                            if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                window.open(review.prMrUrl, '_blank', 'noopener,noreferrer');
                            }
                        }}
                        title={isSafeExternalUrl(review.prMrUrl) ? `Open PR/MR: ${review.prMrUrl}` : review.repository}
                    >
                        {/* Title & Branch */}
                        <div className="shrink-0 min-w-0 max-w-[240px]">
                            <h1 className="text-base font-bold text-white leading-5 truncate">
                                {review.repository.split('/').pop() || review.repository}
                            </h1>
                            {review.branch && (
                                <p className="text-[11px] text-slate-400 font-mono leading-4 truncate">
                                    {review.branch}
                                </p>
                            )}
                        </div>

                        {/* Provider / CLI Logo */}
                        <div className="shrink-0">
                            <div className="inline-flex items-center justify-center p-1.5 rounded-md border border-slate-700/80 bg-slate-900/60 text-slate-200 leading-none">
                                <SourceIcon provider={review.provider} triggerType={review.triggerType} />
                            </div>
                        </div>
                    </div>

                    {/* ── Details tab ── sentence | severity | risk | signals ▼ */}
                    <div
                        onClick={() => { setDetailsExpanded(v => !v); setToolExpanded(false); }}
                        onKeyDown={(e) => {
                            if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                setDetailsExpanded(v => !v);
                                setToolExpanded(false);
                            }
                        }}
                        role="button"
                        tabIndex={0}
                        aria-expanded={detailsExpanded}
                        aria-label="Toggle review details"
                        className="shrink-0 flex items-center gap-2.5 px-3.5 self-stretch cursor-pointer group select-none hover:bg-slate-700/30 transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500/60"
                        title="Toggle review details"
                    >
                        {/* Sentence — RelativeTime wrapped in fixed min-width to prevent layout shift */}
                        <p className="text-xs text-slate-300 whitespace-nowrap">
                            <span className="font-semibold text-white">{review.userEmail?.split('@')[0] || 'Someone'}</span>
                            {' '}created{' '}
                            <span className="text-slate-400 inline-block min-w-[6rem]">
                                <RelativeTime timestamp={review.createdAt} />
                            </span>
                        </p>

                        {/* Pipe separator */}
                        <span className="text-slate-600 select-none">|</span>

                        {/* Severity indicators */}
                        <div className="shrink-0 flex items-center gap-2 text-xs text-slate-400">
                            <span><strong className="font-medium text-slate-200">{eventSeverityCounts.high}</strong> High</span>
                            <span className="text-slate-700">·</span>
                            <span><strong className="font-medium text-slate-200">{eventSeverityCounts.medium}</strong> Med</span>
                            <span className="text-slate-700">·</span>
                            <span><strong className="font-medium text-slate-200">{eventSeverityCounts.low}</strong> Low</span>
                        </div>

                        {/* Pipe separator */}
                        <span className="text-slate-600 select-none">|</span>

                        {/* Risk assessment — stacked label/value, the way master's Review Info row shows it */}
                        <div className="shrink-0 flex flex-col justify-center leading-tight">
                            <span className="text-[11px] text-slate-400 whitespace-nowrap">Risk assessment</span>
                            <span className={`text-xs font-medium whitespace-nowrap ${risk.tone}`}>{risk.value}</span>
                        </div>

                        {secReport && secReport.result !== 'NOT_CHECKED' && (
                            <div className="shrink-0 flex flex-col justify-center leading-tight">
                                <span className="text-[11px] text-slate-400 whitespace-nowrap">Security standards</span>
                                <span className={`text-xs font-medium whitespace-nowrap ${secReport.result === 'VIOLATIONS_DETECTED' ? 'text-red-400' : 'text-green-400'}`}>
                                    {secReport.result === 'VIOLATIONS_DETECTED' ? `${distinctFindings(secReport.violations)} finding${distinctFindings(secReport.violations) === 1 ? '' : 's'}` : 'No violations'}
                                </span>
                            </div>
                        )}

                        <ProductionSignalsHeaderStat
                            sentryFiles={sentrySignalsCount}
                            newrelicFiles={newrelicSignalsCount}
                            datadogFiles={datadogSignalsCount}
                            datadogServices={datadogServiceSignalsCount}
                        />

                        {/* Auto-approve — the policy outcome, next to Risk, for any review with a PR link */}
                        {(review.metadata?.pr_link_policy || review.prMrUrl) && (
                            <div className="shrink-0 flex flex-col justify-center leading-tight">
                                <span className="text-[11px] text-slate-400 whitespace-nowrap">Auto-approve</span>
                                <span className={`text-xs font-medium whitespace-nowrap ${!review.metadata?.pr_link_policy ? 'text-red-400' : policyApproved === null ? 'text-slate-400' : policyApproved ? 'text-green-400' : 'text-red-400'}`}>
                                    {!review.metadata?.pr_link_policy ? 'Not evaluated' : policyApproved === null ? 'Pending' : policyApproved ? 'Approved' : 'Not approved'}
                                </span>
                            </div>
                        )}

                        {/* Chevron indicator */}
                        <svg
                            className={`w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 transition-all duration-200 ${detailsExpanded ? 'rotate-180' : 'rotate-0'}`}
                            fill="none" stroke="currentColor" viewBox="0 0 24 24"
                        >
                            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
                        </svg>
                    </div>

                    {/* ── Static Analysis tab ── tools summary ▼ */}
                    {showToolsDropdown && (
                        <div
                            onClick={() => { setToolExpanded(v => !v); setDetailsExpanded(false); }}
                            onKeyDown={(e) => {
                                if (e.key === 'Enter' || e.key === ' ') {
                                    e.preventDefault();
                                    setToolExpanded(v => !v);
                                    setDetailsExpanded(false);
                                }
                            }}
                            role="button"
                            tabIndex={0}
                            aria-expanded={toolExpanded}
                            aria-label="Toggle static analysis tools"
                            className="ml-auto shrink-0 flex items-center gap-2.5 px-3.5 self-stretch cursor-pointer group select-none hover:bg-slate-700/30 transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500/60"
                            title="Toggle static analysis tools"
                        >
                            <p className="text-xs text-slate-300 whitespace-nowrap">
                                <strong className="font-semibold text-slate-100">{effectiveToolAccounting?.toolsExecuted || effectiveToolAccounting?.toolBreakdown.length}</strong> Tools
                                {(effectiveToolAccounting?.totalCommentsGenerated ?? 0) > 0 ? (
                                    <span className="text-slate-500 ml-1">· {effectiveToolAccounting?.totalCommentsGenerated} findings</span>
                                ) : (
                                    <span className="text-slate-500 ml-1">· clean</span>
                                )}
                            </p>

                            {/* Chevron indicator */}
                            <svg
                                className={`w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 transition-all duration-200 ${toolExpanded ? 'rotate-180' : 'rotate-0'}`}
                                fill="none" stroke="currentColor" viewBox="0 0 24 24"
                            >
                                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
                            </svg>
                        </div>
                    )}

                    {/* ── Status badge (far right) ── */}
                    <div className={`shrink-0 flex items-center px-3.5 self-stretch ${!showToolsDropdown ? 'ml-auto' : ''}`}>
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

                {/* ── Details panel ── */}
                {detailsExpanded && (
                    <div className="border-t border-slate-700/50 bg-slate-900/30">
                        <div className="p-4 grid grid-cols-1 md:grid-cols-12 gap-4">
                        {/* GROUP 1: Commits (real data) */}
                        <div className="md:col-span-4 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5 flex flex-col h-[135px]">
                            {!readOnly && <ReviewRepositoryBlock repository={review.repository} repositoryId={secReport?.repository_id} branch={review.branch || undefined} />}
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
                                                            href={`${githubBaseUrl}/commit/${commit.ref}`}
                                                            target="_blank"
                                                            rel="noopener noreferrer"
                                                            className="font-mono text-blue-400 hover:text-blue-300 hover:underline shrink-0"
                                                        >
                                                            {commit.ref.substring(0, 8)}
                                                        </a>
                                                    ) : (
                                                        <span className="font-mono text-slate-300 shrink-0" title={commit.ref}>
                                                            {commit.refType === 'commit'
                                                                ? commit.ref.substring(0, 8)
                                                                : commit.ref.split('..').map((side) => (/^[0-9a-f]{12,}$/i.test(side) ? side.substring(0, 8) : side)).join('..')}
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

                        {/* GROUP 2: Issues by Severity */}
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
                                onClick={() => setActiveTab('events')}
                                className="text-[11px] text-blue-400 hover:text-blue-300 text-left shrink-0"
                            >
                                View all events →
                            </button>
                        </div>

                        {/* GROUP 3: Details & Progress (col-span-4 - equal width & height) */}
                        <div className="md:col-span-4 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5 flex flex-col justify-between h-[135px]">
                            <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest mb-1 shrink-0">Details & Progress</p>
                            {/* Row 1: Progress stats including Events */}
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
                            {/* Row 2: Created by & Created at split 50/50 equally */}
                            <div className="grid grid-cols-2 gap-3 pt-2 border-t border-slate-700/40 text-xs shrink-0">
                                <div className="min-w-0">
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Created by</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 break-all text-[11px] leading-tight">{review.userEmail || '—'}</p>
                                </div>
                                <div className="min-w-0">
                                    <p className="text-[10px] text-slate-500 uppercase tracking-wide">Created at</p>
                                    <p className="font-semibold text-slate-200 mt-0.5 text-[11px] leading-tight">
                                        {new Date(review.createdAt).toLocaleString([], {
                                            year: 'numeric', month: 'short', day: 'numeric',
                                            hour: '2-digit', minute: '2-digit'
                                        })}
                                    </p>
                                </div>
                            </div>
                        </div>

                        {/* GROUP 4: Risk assessment + policy status */}
                        <div className="md:col-span-12 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5">
                            <div className="flex items-center justify-between mb-1.5">
                                <p className="text-[10px] font-semibold text-slate-500 uppercase tracking-widest">Risk assessment</p>
                                <div className="flex items-center gap-3 text-xs">
                                    <span className={`font-semibold ${risk.tone}`}>{risk.value}</span>
                                    {review.metadata?.pr_link_policy && (
                                        <span className="flex items-center gap-1.5">
                                            <span className="text-[10px] text-slate-500 uppercase tracking-wide">Auto-approve</span>
                                            <span className={`font-semibold ${policyApproved === null ? 'text-slate-400' : policyApproved ? 'text-green-400' : 'text-red-400'}`}>
                                                {policyApproved === null ? 'Pending' : policyApproved ? 'Approved' : 'Not approved'}
                                            </span>
                                        </span>
                                    )}
                                </div>
                            </div>
                            <div className="text-xs">
                                <RiskAssessmentDetails risk={risk} connectorId={review.connectorId} />
                            </div>
                        </div>
                        <div className="md:col-span-12 bg-slate-900/60 border border-slate-700/50 rounded-lg p-3.5">
                            <div className="text-xs">
                                <ProductionSignals reviewId={reviewId} />
                            </div>
                        </div>
                    </div>
                </div>
                )}

                {/* Static Analysis Tools panel — expanded INSIDE the same outer card box */}
                {showToolsDropdown && toolExpanded && effectiveToolAccounting && effectiveToolAccounting.toolBreakdown.length > 0 && (
                    <div className="border-t border-slate-700/50 bg-slate-900/40">
                        <div className="p-4">
                            <ToolAnalysisCard data={effectiveToolAccounting} embedded={true} isExpanded={true} hideSummary={true} />
                        </div>

                        {secReport && (
                            <SecurityStandardsPanel
                                report={secReport}
                                certificates={secCerts}
                                canIssue={!readOnly}
                                issuing={secIssuing}
                                actionError={secError}
                                onIssue={handleIssueCertificate}
                                canTriage={canTriageFindings}
                                triageHistory={secTriage}
                                onTriage={readOnly ? undefined : handleTriage}
                            />
                        )}
                    </div>
                )}
            </div>

            {/* Findings / Accounting / Events */}
            <Tabs
                className="mb-6"
                activeTab={activeTab}
                onChange={(id) => setActiveTab(id as typeof activeTab)}
                tabs={[
                    { id: 'findings', label: 'Findings' },
                    { id: 'accounting', label: 'Accounting' },
                    { id: 'events', label: 'Events' },
                    ...(review.metadata?.pr_link_policy || review.prMrUrl ? [{
                        id: 'auto-approve',
                        label: (
                            <span className="inline-flex items-center gap-2">
                                Auto Approve
                                {autoApproveAttention && (
                                    <span className="relative inline-flex h-2.5 w-2.5">
                                        <span className={`absolute inline-flex h-full w-full rounded-full opacity-75 animate-ping ${policyApproved === false ? 'bg-red-400' : 'bg-green-400'}`} />
                                        <span className={`relative inline-flex h-2.5 w-2.5 rounded-full ${policyApproved === false ? 'bg-red-500' : 'bg-green-500'}`} />
                                    </span>
                                )}
                            </span>
                        ),
                    }] : []),
                ]}
            />

            {activeTab === 'auto-approve' && (review.metadata?.pr_link_policy || review.prMrUrl) && (
                <div className="mb-6 space-y-4">
                    <AutoApprovePanel reviewId={reviewId} />
                </div>
            )}

            {activeTab === 'findings' && (
                <div className="mb-6">
                    {/* No key={review?.status} here - DiffViewerPanel has its own
                        internal polling that refetches on completion (see its
                        header comment). Remounting it on every status transition
                        used to wipe already-streamed comments and the comment nav
                        back to a loading state, then rebuild them from scratch -
                        visible as a flash of findings disappearing mid-review. */}
                    <DiffViewerPanel
                        reviewId={reviewId}
                        blastReport={blastReport && !isBlastRadiusSkipped(blastReport) ? blastReport : undefined}
                        onRiskScores={setRiskScores}
                        onCommentCount={setCommentCount}
                        reviewStartedAt={review.startedAt}
                        providerIssue={providerIssue}
                        onViewFailureDetail={viewFailureDetail}
                    />
                </div>
            )}



            {/* Accounting Panel */}
            <div className={`bg-slate-800 rounded-lg p-4 border border-slate-700 mb-6 ${activeTab === 'accounting' ? '' : 'hidden'}`}>
                <div className="flex items-center justify-between mb-4">
                    <h2 className="text-lg font-semibold text-white">Accounting</h2>
                    {accounting?.lastAccountedAt ? (
                        <span className="text-slate-500">
                            Last accounted <RelativeTime timestamp={accounting.lastAccountedAt} />
                        </span>
                    ) : (
                        <span className="text-slate-500">Auto-refresh every 15s</span>
                    )}
                </div>
                {accountingError && (
                    <div className={accountingBannerClass}>
                        {accountingError}
                    </div>
                )}
                <div className={`grid grid-cols-2 ${showToolsDropdown ? 'md:grid-cols-7' : 'md:grid-cols-6'} gap-2 text-xs mb-3`}>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Total LOC</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{(accounting?.totalBillableLoc || 0).toLocaleString()}</p>
                    </div>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Input Tokens</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{formatInt(accounting?.totalInputTokens)}</p>
                    </div>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Output Tokens</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{formatInt(accounting?.totalOutputTokens)}</p>
                    </div>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Total Cost (USD)</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{formatCurrency(accounting?.totalCostUsd)}</p>
                    </div>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Accounted Ops</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{(accounting?.accountedOperations || 0).toLocaleString()}</p>
                    </div>
                    <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                        <p className="text-slate-500">Token-tracked Ops</p>
                        <p className="text-white font-semibold text-sm mt-0.5">{(accounting?.tokenTrackedOperations || 0).toLocaleString()}</p>
                    </div>
                    {showToolsDropdown && (
                        <div className="bg-slate-900/80 rounded p-2.5 border border-slate-800">
                            <p className="text-slate-500">Tool Credits</p>
                            <p className="text-white font-semibold text-sm mt-0.5">
                                {accounting?.toolCreditsDeducted != null
                                    ? accounting.toolCreditsDeducted.toFixed(1)
                                    : <span className="text-slate-600">—</span>}
                            </p>
                        </div>
                    )}
                </div>

                {!!stageBreakdown.length && (
                    <div className="mt-3 pt-3 border-t border-slate-700/60">
                        <div className="mb-2 flex items-center justify-between">
                            <h3 className="text-xs font-semibold text-slate-300 uppercase tracking-wider">Model Breakdown</h3>
                            <span className="text-[11px] text-slate-500">
                                {helperEnabled ? 'Leader & Helper stages' : 'Single-stage review'}
                            </span>
                        </div>
                        <div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
                            {stageBreakdown.map((stage) => {
                                const routeText = getStageRouteText(stage);
                                const executionText = getStageExecutionText(stage);
                                return (
                                    <div
                                        key={`${stage.stage}-${stage.provider || 'unknown'}-${stage.model || 'unknown'}`}
                                        className="rounded border border-slate-800 bg-slate-900/90 p-2.5"
                                    >
                                        <div className="mb-2 flex items-start justify-between gap-3">
                                            <div>
                                                <p className="text-xs font-semibold text-white">{formatStageLabel(stage.stage)}</p>
                                                <p className="text-[11px] text-slate-400">
                                                    {(stage.provider || 'unknown provider')} / {(stage.model || 'unknown model')}
                                                </p>
                                            </div>
                                            {stage.pricingVersion && (
                                                <span className="rounded border border-slate-700 px-2 py-0.5 text-[10px] text-slate-400">
                                                    {stage.pricingVersion}
                                                </span>
                                            )}
                                        </div>
                                        <div className="grid grid-cols-3 gap-2 text-xs">
                                            <div className="rounded border border-slate-800 bg-slate-950 p-1.5">
                                                <p className="text-[10px] text-slate-500">Input</p>
                                                <p className="text-xs font-medium text-white">{formatInt(stage.inputTokens)}</p>
                                            </div>
                                            <div className="rounded border border-slate-800 bg-slate-950 p-1.5">
                                                <p className="text-[10px] text-slate-500">Output</p>
                                                <p className="text-xs font-medium text-white">{formatInt(stage.outputTokens)}</p>
                                            </div>
                                            <div className="rounded border border-slate-800 bg-slate-950 p-1.5">
                                                <p className="text-[10px] text-slate-500">Cost</p>
                                                <p className="text-xs font-medium text-white">{formatCurrency(stage.costUsd)}</p>
                                            </div>
                                        </div>
                                    </div>
                                );
                            })}
                        </div>
                    </div>
                )}
                {accounting?.latestOperation && (
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700 text-xs">
                        <div className="grid grid-cols-1 md:grid-cols-2 gap-y-2 gap-x-4">
                            <p className="text-slate-300"><span className="text-slate-500">Latest operation:</span> {accounting.latestOperation.operationType}</p>
                            <p className="text-slate-300"><span className="text-slate-500">Trigger:</span> {accounting.latestOperation.triggerSource}</p>
                            <p className="text-slate-300"><span className="text-slate-500">Provider/Model:</span> {(accounting.latestOperation.provider || 'unknown')} / {(accounting.latestOperation.model || 'unknown')}</p>
                            <p className="text-slate-300"><span className="text-slate-500">Pricing version:</span> {accounting.latestOperation.pricingVersion || 'unknown'}</p>
                            {accounting.latestOperation.operationId && <p className="text-slate-300"><span className="text-slate-500">Operation ID:</span> {accounting.latestOperation.operationId}</p>}
                            {accounting.latestOperation.idempotencyKey && <p className="text-slate-300"><span className="text-slate-500">Idempotency key:</span> {accounting.latestOperation.idempotencyKey}</p>}
                            {(leaderAIExecutionMode || leaderAIExecutionSource) && (
                                <p className="text-slate-300"><span className="text-slate-500">Leader execution:</span> {(leaderAIExecutionMode || 'unknown')} via {(leaderAIExecutionSource || 'unknown')}</p>
                            )}
                            {(leaderAIExecutionProvider || leaderAIExecutionConnector) && (
                                <p className="text-slate-300"><span className="text-slate-500">Leader route:</span> {(leaderAIExecutionProvider || 'unknown')} / {(leaderAIExecutionConnector || 'unknown')}</p>
                            )}
                            {helperEnabled && (helperAIExecutionMode || helperAIExecutionSource) && (
                                <p className="text-slate-300"><span className="text-slate-500">Helper execution:</span> {(helperAIExecutionMode || 'unknown')} via {(helperAIExecutionSource || 'unknown')}</p>
                            )}
                            {helperEnabled && (helperAIExecutionProvider || helperAIExecutionConnector) && (
                                <p className="text-slate-300"><span className="text-slate-500">Helper route:</span> {(helperAIExecutionProvider || 'unknown')} / {(helperAIExecutionConnector || 'unknown')}</p>
                            )}
                        </div>
                    </div>
                )}
            </div>

            {/* Events Timeline - Full Width */}
            <div className={activeTab === 'events' ? '' : 'hidden'}>
                    <ReviewEventsPage
                        reviewId={reviewId}
                        initialEventCount={eventCount}
                        initialEvents={events.map(event => ({
                            id: event.id.toString(),
                            timestamp: event.time,
                            eventType: mapEventType(event.type) as 'log' | 'status' | 'batch' | 'artifact' | 'completion' | 'retry' | 'json_repair' | 'timeout' | 'started' | 'progress' | 'batch_complete' | 'error' | 'completed',
                            message: formatEventData(event),
                            details: {
                                batchId: event.batchId,
                                ...event.data
                            },
                            severity: mapEventLevel(event.level) as 'info' | 'success' | 'warning' | 'warn' | 'error' | 'debug'
                        }))}
                        isLive={review?.status === 'in_progress'}
                        reviewStatus={review?.status}
                        focusFailureToken={focusFailureToken}
                        modelLabel={providerIssue.modelLabel}
                        onConfigureAI={readOnly ? undefined : openAIProviders}
                    />
            </div>
        </div>
        </SecurityTriageContext.Provider>
    );
};

export default ReviewDetail;