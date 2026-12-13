import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { useParams, Link, useNavigate, useSearchParams } from 'react-router-dom';
import { LuExternalLink, LuGitBranch } from 'react-icons/lu';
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
import apiClient from '../../api/apiClient';
import { reviewStatusBadge } from '../../utils/reviewDisplay';
import { Button, Icons, Tabs, Tooltip } from '../../components/UIPrimitives';
import { ReviewEventsPage, DiffViewerPanel, PushNotificationBanner } from '../../components/reviews';
import AutoApprovePanel from '../../components/reviews/AutoApprovePanel';
import { getReviewPolicyLog } from '../../api/riskPolicy';
import { findProviderOverload, ProviderIssue, reviewAIModelLabel } from '../../utils/aiProviderErrors';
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

const HeaderStat: React.FC<{ label: string; value: React.ReactNode; className?: string }> = ({ label, value, className }) => (
    <div className="shrink-0">
        <p className="text-[11px] text-slate-400 whitespace-nowrap">{label}</p>
        <p className={`text-sm text-white whitespace-nowrap ${className || ''}`}>{value}</p>
    </div>
);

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
    const [detailsExpanded, setDetailsExpanded] = useState(false);
    const hoverTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    useEffect(() => () => clearTimeout(hoverTimerRef.current), []);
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
    const [nowTick, setNowTick] = useState<number>(() => Date.now());
    type TabId = 'findings' | 'accounting' | 'events' | 'auto-approve';
    const TAB_IDS: TabId[] = ['findings', 'accounting', 'events', 'auto-approve'];
    const [searchParams, setSearchParams] = useSearchParams();
    // The active tab lives in the URL (?tab=...), not plain useState, so a
    // refresh or a deep link restores the tab instead of always landing on
    // Findings, and the browser Back/Forward buttons step through tab
    // switches like any other navigation - both were reported as broken.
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
    // of guessing from the structural-only blast radius score, which used to
    // flash a different (sometimes higher) risk tier the moment Findings
    // finished loading and handed over the real numbers.
    const [riskScores, setRiskScores] = useState<RiskScore[] | null>(null);
    const [commentCount, setCommentCount] = useState<number | undefined>(undefined);

    useEffect(() => {
        // Blast radius comes from `git lrc review` or the server-side job, which runs alongside the
        // review; until it lands (404), re-check every 30s for up to its 15 min timeout.
        let cancelled = false;
        let timer: ReturnType<typeof setTimeout> | undefined;
        let attempts = 0;
        setBlastReport(null);
        setBlastPoll('checking');
        setRiskScores(null);
        setCommentCount(undefined);
        const load = () => {
            getBlastRadiusReport(reviewId)
                .then((report) => {
                    if (!cancelled) setBlastReport(report);
                })
                .catch(() => {
                    if (cancelled) return;
                    if (++attempts < 30) {
                        setBlastPoll('waiting');
                        timer = setTimeout(load, 30000);
                    } else {
                        setBlastPoll('gave_up');
                    }
                });
        };
        load();
        return () => {
            cancelled = true;
            clearTimeout(timer);
        };
    }, [reviewId]);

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

    // Fetch review details
    const fetchReviewDetails = useCallback(async () => {
        if (!id) return;
        try {
            setLoading(true);
            setError(null);
            setAccountingError(null);
            setAccountingRouteUnavailable(false);
            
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

    // Findings now stream in incrementally (DiffViewerPanel polls batch
    // events while the review runs — see reviewStreamState.ts), so Findings
    // stays the default tab even while a review is still in progress instead
    // of bouncing the user to Events until completion.

    // When a review finishes while the page is open, jump to Findings and flag the Auto Approve tab.
    const lastStatusRef = useRef<string | undefined>(undefined);
    const [autoApproveAttention, setAutoApproveAttention] = useState(false);
    useEffect(() => {
        const prev = lastStatusRef.current;
        lastStatusRef.current = review?.status;
        if ((prev === 'created' || prev === 'in_progress') && review?.status === 'completed') {
            setActiveTab('findings', { replace: true });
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

    // Events by severity, derived from the already-loaded events list --
    // error=High, warn=Medium, info/debug=Low.
    const eventSeverityCounts = useMemo(() => {
        let high = 0, medium = 0, low = 0;
        events.forEach(e => {
            if (e.level === 'error') high++;
            else if (e.level === 'warn') medium++;
            else low++;
        });
        return { high, medium, low };
    }, [events]);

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

    // Drives the live "Elapsed" stat while the review is in progress.
    useEffect(() => {
        if (review?.status !== 'created' && review?.status !== 'in_progress') {
            return;
        }
        const tick = setInterval(() => setNowTick(Date.now()), 1000);
        return () => clearInterval(tick);
    }, [review?.status]);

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
                // Summary (batch count, event counts) is otherwise only fetched once on
                // mount - without this it stays frozen at whatever it was when the page
                // first loaded, e.g. "Batches: 0" forever if opened before any batch ran.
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

    // "Elapsed" ticks live while a review is running (unlike formatDuration, which
    // only has an answer once completedAt is set) - uses nowTick so it re-renders
    // every second instead of freezing at the value from the last fetch.
    const elapsed = review.startedAt
        ? formatDuration(review.startedAt, review.completedAt || new Date(nowTick).toISOString())
        : null;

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

    const statusBadge = reviewStatusBadge(review.status);
    const risk = riskAssessment(blastReport, blastPoll, !!review.prMrUrl, riskScores);

    const accountingBannerClass = accountingErrorTone === 'warning'
        ? 'mb-4 rounded-md border border-amber-700 bg-amber-900/30 p-3 text-xs text-amber-200'
        : 'mb-4 rounded-md border border-sky-700 bg-sky-900/30 p-3 text-xs text-sky-200';

    return (
        <SecurityTriageContext.Provider value={{ canTriage: !!canTriageFindings, falsePositives: secReport?.false_positives ?? [], onTriage: handleTriage }}>
        <div className="container mx-auto px-4 py-8">
            {!readOnly && <PushNotificationBanner />}
            {shareOpen && <ShareReviewDialog reviewId={reviewId} onClose={() => setShareOpen(false)} />}

            {/* Header */}
            {!readOnly && (
                <Button
                    as={Link}
                    to="/reviews"
                    variant="ghost"
                    icon={<Icons.Back />}
                    className="-ml-4 mb-2"
                >
                    Back to Reviews
                </Button>
            )}
            <div className="flex items-center justify-between mb-8">
                <div className="flex items-center">
                    <div>
                        <h1 className="text-3xl font-bold text-white">
                            {review.repository.split('/').pop() || review.repository}
                            <span className="ml-3 text-lg font-normal text-slate-400">#{review.id}</span>
                        </h1>
                        <p className="flex items-center gap-3 text-slate-300">
                            {review.branch && (
                                <span className="inline-flex items-center gap-1.5">
                                    <LuGitBranch className="w-4 h-4 text-slate-400" />
                                    {review.branch}
                                </span>
                            )}
                            {review.prMrUrl && (
                                <a
                                    href={review.prMrUrl}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="inline-flex items-center gap-1 text-blue-400 hover:text-blue-300"
                                >
                                    View PR/MR
                                    <LuExternalLink className="w-3.5 h-3.5" />
                                </a>
                            )}
                        </p>
                    </div>
                </div>
                <div className="flex items-center space-x-4">
                    {!readOnly && (
                        <Button size="sm" icon={<Icons.Share />} onClick={() => setShareOpen(true)}>
                            Share
                        </Button>
                    )}
                    <span
                        className="inline-flex items-center rounded-md px-2 py-0.5 text-sm font-medium"
                        style={{ color: statusBadge.color, border: `1px solid ${statusBadge.borderColor}` }}
                    >
                        {getStatusText(review.status)}
                    </span>
                    {/* Polling control moved to ReviewEventsPage for consistency */}
                </div>
            </div>

            {/* Review Info: compact one-row header, expands inline for
                commits + review details rather than spreading everything
                across the page by default. */}
            <div className="bg-slate-800 rounded-lg border border-slate-700 mb-6">
                <button
                    type="button"
                    onClick={() => setDetailsExpanded((v) => !v)}
                    onMouseEnter={() => { hoverTimerRef.current = setTimeout(() => setDetailsExpanded(true), 2000); }}
                    onMouseLeave={() => clearTimeout(hoverTimerRef.current)}
                    className="w-full flex items-center gap-6 px-4 py-3 text-left overflow-x-auto"
                    aria-expanded={detailsExpanded}
                >
                    <HeaderStat
                        label="Provider"
                        value={review.provider ? (
                            <span className="inline-flex items-center gap-1.5">
                                <span className="inline-flex [&>svg]:h-3.5 [&>svg]:w-3.5">
                                    <ProviderIcon provider={review.provider} />
                                </span>
                                {review.provider}
                            </span>
                        ) : '-'}
                        className="capitalize"
                    />
                    <HeaderStat label="Commits" value={commitsLoaded ? String(commits.length) : '...'} />
                    <HeaderStat label="Last activity" value={formatRelativeTime(review.completedAt || review.startedAt || review.createdAt)} />
                    {elapsed && <HeaderStat label="Elapsed" value={elapsed} />}
                    <HeaderStat label="Events" value={eventCount !== undefined && eventCount > 0 ? String(eventCount) : String(Object.values(summary?.eventCounts || {}).reduce((a: number, b: number) => a + b, 0))} />
                    <HeaderStat label="Risk assessment" value={risk.value} className={risk.tone} />
                    {secReport && secReport.result !== 'NOT_CHECKED' && (
                        <HeaderStat
                            label="Security standards"
                            value={secReport.result === 'VIOLATIONS_DETECTED' ? `${distinctFindings(secReport.violations)} finding${distinctFindings(secReport.violations) === 1 ? '' : 's'}` : 'No violations'}
                            className={secReport.result === 'VIOLATIONS_DETECTED' ? '!text-red-400' : '!text-green-400'}
                        />
                    )}
                    <ProductionSignalsHeaderStat
                        sentryFiles={sentrySignalsCount}
                        newrelicFiles={newrelicSignalsCount}
                        datadogFiles={datadogSignalsCount}
                        datadogServices={datadogServiceSignalsCount}
                    />
                    {commentCount !== undefined && <HeaderStat label="Comments" value={String(commentCount)} />}
                    {review.metadata?.pr_link_policy && (
                        <HeaderStat
                            label="Auto-approve"
                            value={policyApproved === null ? 'Pending' : policyApproved ? 'Approved' : 'Not approved'}
                            className={policyApproved === null ? '!text-slate-400' : policyApproved ? '!text-green-400' : '!text-red-400'}
                        />
                    )}
                    <div className="ml-auto flex items-center gap-3 shrink-0">
                        <span className="flex items-center gap-1 text-xs text-slate-300">
                            {detailsExpanded ? 'Less' : 'More'}
                            {detailsExpanded ? <Icons.ChevronDown /> : <Icons.ChevronRight />}
                        </span>
                    </div>
                </button>

                {detailsExpanded && (
                    <div className="border-t border-slate-700 px-4 py-4 grid grid-cols-1 md:grid-cols-3 gap-6 text-sm">
                        <div>
                            {!readOnly && <ReviewRepositoryBlock repository={review.repository} repositoryId={secReport?.repository_id} branch={review.branch || undefined} />}
                            <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">
                                Commits{commitsLoaded && ` (${commits.length})`}
                            </h3>
                            {!commitsLoaded && (
                                <p className="text-xs text-slate-400">Checking for commit information...</p>
                            )}
                            {commitsLoaded && commits.length === 0 && (
                                <p className="text-xs text-slate-400">
                                    No commit information recorded for this review yet. Plain "lrc review" (staged/working) commits sync in the background after `git commit` and may take a moment to appear; PR/MR and --commit/--range reviews are recorded immediately once submitted.
                                </p>
                            )}
                            {commits.length > 0 && (
                                <>
                                    <ul className={`space-y-2 ${allCommitsShown && commits.length > COMMITS_PREVIEW_LIMIT ? 'max-h-64 overflow-y-auto pr-1' : ''}`}>
                                        {(allCommitsShown ? commits : commits.slice(0, COMMITS_PREVIEW_LIMIT)).map((commit) => (
                                            <li key={commit.ref} className="text-xs">
                                                <div className="flex items-center gap-3">
                                                    <div className="flex items-center gap-2 min-w-0">
                                                        {commit.refType === 'commit' && githubBaseUrl ? (
                                                            <a
                                                                href={`${githubBaseUrl}/commit/${commit.ref}`}
                                                                target="_blank"
                                                                rel="noopener noreferrer"
                                                                className="font-mono text-slate-200 shrink-0 hover:text-blue-400 hover:underline"
                                                            >
                                                                {commit.ref.substring(0, 8)}
                                                            </a>
                                                        ) : (
                                                            <span className="font-mono text-slate-200 shrink-0" title={commit.ref}>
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
                                                    <span className="shrink-0 text-slate-400">{formatRelativeTime(commit.createdAt)}</span>
                                                </div>
                                                {commit.message && (
                                                    <div className="mt-0.5 w-full">
                                                        <Tooltip content={commit.message}>
                                                            <p className="w-full truncate text-slate-400">{commit.message}</p>
                                                        </Tooltip>
                                                    </div>
                                                )}
                                            </li>
                                        ))}
                                    </ul>
                                    {commits.length > COMMITS_PREVIEW_LIMIT && (
                                        <button
                                            type="button"
                                            onClick={() => setAllCommitsShown((prev) => !prev)}
                                            className="mt-2 text-xs text-slate-400 hover:text-white hover:underline"
                                        >
                                            {allCommitsShown ? 'Show less' : `+${commits.length - COMMITS_PREVIEW_LIMIT} more commits`}
                                        </button>
                                    )}
                                </>
                            )}
                        </div>

                        <div>
                            <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Review details</h3>
                            <dl className="grid grid-cols-[6.5rem_1fr] gap-x-3 gap-y-1 text-xs">
                                {/* Guests never receive email addresses. */}
                                {(!readOnly || review.userEmail) && (
                                    <div className="contents">
                                        <dt className="text-slate-400">Created by</dt>
                                        <dd className="text-white">{review.userEmail || '-'}</dd>
                                    </div>
                                )}
                                <div className="contents">
                                    <dt className="text-slate-400">Created</dt>
                                    <dd className="text-white">{new Date(review.createdAt).toLocaleString()}</dd>
                                </div>
                                <div className="contents">
                                    <dt className="text-slate-400">Batches</dt>
                                    <dd className="text-white">{summary?.batchCount ?? 0}</dd>
                                </div>
                                {formatDuration(review.startedAt, review.completedAt) && (
                                    <div className="contents">
                                        <dt className="text-slate-400">Duration</dt>
                                        <dd className="text-white">{formatDuration(review.startedAt, review.completedAt)}</dd>
                                    </div>
                                )}
                            </dl>
                            <div className="mt-4">
                                <p className="text-xs text-slate-400 mb-1">Events by severity</p>
                                <div className="flex gap-4 text-xs">
                                    <span className="text-red-400">High {eventSeverityCounts.high}</span>
                                    <span className="text-amber-400">Medium {eventSeverityCounts.medium}</span>
                                    <span className="text-sky-400">Low {eventSeverityCounts.low}</span>
                                </div>
                            </div>
                            <button
                                type="button"
                                onClick={() => setActiveTab('events')}
                                className="mt-4 text-xs text-blue-400 hover:text-blue-300"
                            >
                                View all events →
                            </button>
                        </div>

                        <div>
                            <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Risk assessment</h3>
                            <div className="text-xs">
                                <RiskAssessmentDetails risk={risk} connectorId={review.connectorId} />
                            </div>
                        </div>

                        <div className="text-xs">
                            <ProductionSignals reviewId={reviewId} />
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
                    {
                        id: 'events',
                        label: (
                            <span className="inline-flex items-center gap-1.5">
                                Events
                                {eventCount > 0 && (
                                    <span className="inline-flex items-center justify-center rounded-full bg-slate-700 px-1.5 py-0.5 text-[10px] font-medium text-slate-200 min-w-[1.25rem]">
                                        {eventCount}
                                    </span>
                                )}
                            </span>
                        ),
                    },
                    ...(review.metadata?.pr_link_policy ? [{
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

            {activeTab === 'auto-approve' && review.metadata?.pr_link_policy && (
                <div className="mb-6">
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
                        <span className="text-xs text-slate-400">
                            Last accounted {formatRelativeTime(accounting.lastAccountedAt)}
                        </span>
                    ) : (
                        <span className="text-xs text-slate-400">Auto-refresh every 15s</span>
                    )}
                </div>
                {accountingError && (
                    <div className={accountingBannerClass}>
                        {accountingError}
                    </div>
                )}
                <div className="grid grid-cols-1 md:grid-cols-3 gap-3 text-sm mb-4">
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Total LOC</p>
                        <p className="text-white font-semibold text-base">{(accounting?.totalBillableLoc || 0).toLocaleString()}</p>
                    </div>
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Input Tokens</p>
                        <p className="text-white font-semibold text-base">{formatInt(accounting?.totalInputTokens)}</p>
                    </div>
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Output Tokens</p>
                        <p className="text-white font-semibold text-base">{formatInt(accounting?.totalOutputTokens)}</p>
                    </div>
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Total Cost (USD)</p>
                        <p className="text-white font-semibold text-base">{formatCurrency(accounting?.totalCostUsd)}</p>
                    </div>
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Accounted Operations</p>
                        <p className="text-white font-semibold text-base">{(accounting?.accountedOperations || 0).toLocaleString()}</p>
                    </div>
                    <div className="bg-slate-900 rounded-md p-3 border border-slate-700">
                        <p className="text-slate-400">Token-tracked Operations</p>
                        <p className="text-white font-semibold text-base">{(accounting?.tokenTrackedOperations || 0).toLocaleString()}</p>
                    </div>
                </div>
                <div className="mb-4 flex flex-wrap gap-2 text-xs">
                    <span className="rounded-full border border-slate-600 bg-slate-900 px-3 py-1 text-slate-200">
                        Helper {helperEnabled ? 'enabled' : 'disabled'}
                    </span>
                    {helperEnabled && helperMode && (
                        <span className="rounded-full border border-sky-700 bg-sky-900/30 px-3 py-1 text-sky-200">
                            Mode: {helperMode}
                        </span>
                    )}
                    {!!stageBreakdown.length && (
                        <span className="rounded-full border border-emerald-700 bg-emerald-900/30 px-3 py-1 text-emerald-200">
                            Stages tracked: {stageBreakdown.length}
                        </span>
                    )}
                </div>
                {!!stageBreakdown.length && (
                    <div className="mb-4">
                        <div className="mb-2 flex items-center justify-between">
                            <h3 className="text-sm font-medium text-white">Model Breakdown</h3>
                            <span className="text-xs text-slate-400">
                                {helperEnabled ? 'Leader and Helper stages' : 'Single-stage review'}
                            </span>
                        </div>
                        <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                            {stageBreakdown.map((stage) => {
                                const routeText = getStageRouteText(stage);
                                const executionText = getStageExecutionText(stage);
                                return (
                                    <div
                                        key={`${stage.stage}-${stage.provider || 'unknown'}-${stage.model || 'unknown'}`}
                                        className="rounded-md border border-slate-700 bg-slate-900 p-3"
                                    >
                                        <div className="mb-2 flex items-start justify-between gap-3">
                                            <div>
                                                <p className="text-sm font-semibold text-white">{formatStageLabel(stage.stage)}</p>
                                                <p className="text-xs text-slate-400">
                                                    {(stage.provider || 'unknown provider')} / {(stage.model || 'unknown model')}
                                                </p>
                                            </div>
                                            {stage.pricingVersion && (
                                                <span className="rounded-full border border-slate-600 px-2 py-0.5 text-[11px] text-slate-300">
                                                    {stage.pricingVersion}
                                                </span>
                                            )}
                                        </div>
                                        <div className="grid grid-cols-3 gap-2 text-xs mb-3">
                                            <div className="rounded border border-slate-700 bg-slate-950 p-2">
                                                <p className="text-slate-500">Input</p>
                                                <p className="mt-1 text-sm font-medium text-white">{formatInt(stage.inputTokens)}</p>
                                            </div>
                                            <div className="rounded border border-slate-700 bg-slate-950 p-2">
                                                <p className="text-slate-500">Output</p>
                                                <p className="mt-1 text-sm font-medium text-white">{formatInt(stage.outputTokens)}</p>
                                            </div>
                                            <div className="rounded border border-slate-700 bg-slate-950 p-2">
                                                <p className="text-slate-500">Cost</p>
                                                <p className="mt-1 text-sm font-medium text-white">{formatCurrency(stage.costUsd)}</p>
                                            </div>
                                        </div>
                                        <div className="space-y-1 text-xs text-slate-300">
                                            {executionText && (
                                                <p><span className="text-slate-500">Execution:</span> {executionText}</p>
                                            )}
                                            {routeText && (
                                                <p><span className="text-slate-500">Route:</span> {routeText}</p>
                                            )}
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