import React, { useEffect, useMemo, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useDashboardQuery } from '../../api/dashboard';
import { useBillingStatusQuery, useQuotaStatusQuery, useBillingUpgradeStatusQuery } from '../../api/billing';
import {
    Button,
    Icons,
    Tooltip,
    Alert,
} from '../UIPrimitives';
import { HumanizedTimestamp } from '../HumanizedTimestamp/HumanizedTimestamp';
import RecentActivity from './RecentActivity';
import { FloatingOnboardingNudge } from './FloatingOnboardingNudge';
import { DashboardGrid } from './widgets/DashboardGrid';
import { PlanBadge } from './PlanBadge';
import { QuotaExhaustedBanner } from './QuotaExhaustedBanner';
import { QuotaWarningBanner } from './QuotaWarningBanner';
import { handleUserLoginNotification } from '../../utils/userNotifications';
import { getApiUrl } from '../../utils/apiUrl';
import { useAppDispatch, useAppSelector } from '../../store/configureStore';
import { isCloudMode } from '../../utils/deploymentMode';
import { useGitHubAppConnected } from '../../hooks/useGitHubAppConnected';
import {
    add as addNotification,
    dismiss as dismissNotification,
    dismissPermanently as dismissNotificationPermanently,
} from '../../store/Notifications/slice';

type DashboardBillingStatusResponse = {
    billing: {
        current_plan_code: string;
        loc_used_month: number;
        trial_readonly?: boolean;
        trial_active?: boolean;
        trial_ends_at?: string | null;
        trial_eligibility?: {
            status?: 'eligible' | 'already_used' | 'reserved' | 'unknown';
            eligible?: boolean;
            reason?: string;
            consumed_at?: string | null;
        };
    };
    available_plans: Array<{
        plan_code: string;
        monthly_loc_limit: number;
        trial_days?: number;
    }>;
};

type DashboardQuotaStatusResponse = {
    envelope?: {
        usage_pct?: number;
        blocked?: boolean;
        trial_readonly?: boolean;
    };
};

type DashboardUpgradeStatusResponse = {
    request: {
        customer_state?: string;
        support_reference?: string;
        action_required?: {
            type?: string;
        };
    } | null;
};

type DashboardBillingInsight = {
    planCode: string;
    locUsed: number;
    locLimit: number;
    usagePct: number;
    blocked: boolean;
    trialReadonly: boolean;
    trialActive: boolean;
    trialEndsAt: string;
    trialEligibleForFirstPaidPurchase: boolean;
    trialEligibilityStatus: string;
    trialPolicyDays: number;
    customerState: string;
    supportReference: string;
    actionRequiredType: string;
};

const ONBOARDING_STEPPER_ID = 'onboarding-stepper';

export const Dashboard: React.FC = () => {
    const navigate = useNavigate();
    const [searchParams] = useSearchParams();
    const forceShowCli = searchParams.get('showCli') === '1';
    const user = useAppSelector(state => state.Auth.user);

    // Dashboard data - shared across every consumer (this component and the
    // ReviewLayers/SystemOverview/People widget providers) via useDashboardQuery's cache, so a
    // page load triggers one refresh+get pair instead of each consumer firing its own.
    const { data: dashboardData = null, isFetching: isSyncing, error: dashboardQueryError } = useDashboardQuery();
    const error = dashboardQueryError ? 'Failed to load dashboard data' : null;

    // One-shot marker for the login-perf trace (see Cloud.tsx) - confirms the dashboard route
    // chunk resolved and this component actually mounted, closing out the click-to-dashboard timeline.
    useEffect(() => {
        console.info('[LiveReview][LoginPerf] Dashboard mounted', performance.now());
    }, []);
    const [notificationSent, setNotificationSent] = useState(false);
    const dispatch = useAppDispatch();
    const notificationItems = useAppSelector(state => state.Notifications.items);
    const hydratedUserId = useAppSelector(state => state.Notifications.hydratedUserId);
    // true once ToastBridge has loaded this user's localStorage dismissals
    const notificationsHydrated = !!user?.id && hydratedUserId === user.id;
    const hideStepper = !!notificationItems.find(n => n.id === ONBOARDING_STEPPER_ID)?.dismissed;

    // Handle user notification on first dashboard load
    useEffect(() => {
        if (!notificationSent && user?.email && user?.created_at) {
            handleUserLoginNotification(
                user.email,
                '',  // first_name not available in UserInfo
                '',  // last_name not available in UserInfo
                user.created_at
            ).catch(err => {
                console.warn('[Dashboard] User notification failed:', err);
            });
            setNotificationSent(true);
        }
    }, [user, notificationSent]);

    // Register the onboarding stepper notification once data + hydration are ready
    useEffect(() => {
        if (!dashboardData || !notificationsHydrated) return;
        dispatch(addNotification({
            dedupeKey: ONBOARDING_STEPPER_ID,
            severity: 'info',
            message: 'Complete your onboarding checklist to get the most out of LiveReview.',
            source: 'onboarding',
            toast: false,
            persistDismiss: true,
        }));
    }, [dashboardData, notificationsHydrated, dispatch]);

    // Billing/quota/upgrade-status queries: shared with Navbar (and NewReview, TeamCheckout,
    // SubscriptionTab) via react-query's cache, so these fire once per refetch window instead of
    // once per component that needs them.
    const { data: billing } = useBillingStatusQuery<DashboardBillingStatusResponse>({ refetchInterval: 60_000 });
    const { data: quota } = useQuotaStatusQuery<DashboardQuotaStatusResponse>({ refetchInterval: 60_000 });
    const { data: upgrade } = useBillingUpgradeStatusQuery<DashboardUpgradeStatusResponse>({ refetchInterval: 60_000 });

    const billingInsight = useMemo<DashboardBillingInsight | null>(() => {
        if (!billing?.billing) return null;

        const planCode = String(billing.billing.current_plan_code || 'free_30k').trim();

        // Hide billing insight for enterprise-selfhosted (licensed)
        if (!isCloudMode() && planCode === 'enterprise-selfhosted') {
            return null;
        }

        const plan = (billing.available_plans || []).find((item) => item.plan_code === planCode);
        const locUsed = Number(billing.billing.loc_used_month || 0);
        const locLimit = Number(plan?.monthly_loc_limit || 0);
        const fallbackPct = locLimit > 0 ? Math.min(100, Math.round((locUsed * 100) / locLimit)) : 0;
        const trialPolicyDays = (billing.available_plans || []).reduce((max, item) => {
            const days = Number(item.trial_days || 0);
            if (days <= 0) {
                return max;
            }
            return Math.max(max, days);
        }, 0);
        const trialEligibilityStatus = String(billing.billing.trial_eligibility?.status || 'unknown').trim().toLowerCase();

        return {
            planCode,
            locUsed,
            locLimit,
            usagePct: Math.max(0, Math.round(quota?.envelope?.usage_pct ?? fallbackPct)),
            blocked: Boolean(quota?.envelope?.blocked),
            trialReadonly: Boolean(quota?.envelope?.trial_readonly || billing.billing.trial_readonly),
            trialActive: Boolean(billing.billing.trial_active),
            trialEndsAt: String(billing.billing.trial_ends_at || '').trim(),
            trialEligibleForFirstPaidPurchase: Boolean(billing.billing.trial_eligibility?.eligible),
            trialEligibilityStatus,
            trialPolicyDays: trialPolicyDays > 0 ? trialPolicyDays : 7,
            customerState: String(upgrade?.request?.customer_state || 'none').trim().toLowerCase(),
            supportReference: String(upgrade?.request?.support_reference || '').trim(),
            actionRequiredType: String(upgrade?.request?.action_required?.type || '').trim().toLowerCase(),
        };
    }, [billing, quota, upgrade]);

    // Use dashboard API data exclusively - no fallbacks to Redux store
    const codeReviews = dashboardData?.total_reviews || 0;
    const aiConnectors = dashboardData?.active_ai_connectors || 0;

    // Derive onboarding state
    const hasCLI = dashboardData?.cli_installed || false;
    const hasAIProvider = aiConnectors > 0;
    const hasRunReview = codeReviews > 0;
    const hasGitHubApp = useGitHubAppConnected();

    // Build install commands with API key
    const apiKey = dashboardData?.onboarding_api_key || '';
    // Get API URL - use the shared utility that correctly handles the UI/API port difference
    const apiUrl = getApiUrl();
    const installCommand = apiKey
        ? `curl -fsSL https://hexmos.com/lrc-install.sh | LRC_API_KEY="${apiKey}" LRC_API_URL="${apiUrl}" bash`
        : '';
    const installCommandWindows = apiKey
        ? `$env:LRC_API_KEY="${apiKey}"; $env:LRC_API_URL="${apiUrl}"; iwr -useb https://hexmos.com/lrc-install.ps1 | iex`
        : '';

    // Auto-hide feature disabled - users can manually dismiss the onboarding stepper if they want
    // by clicking "Don't show again" button

    const handleNewReviewClick = () => {
        navigate('/reviews/new');
    };

    return (
        <div className="min-h-screen">
            <main className="container mx-auto px-4 py-8">
                {/* LOC Quota Warning/Blocked Banners */}
                {billingInsight && (billingInsight.trialReadonly || billingInsight.blocked) && (
                    <Alert variant="error" className="mb-4">
                        <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
                            <div>
                                <span className="font-semibold text-red-100">
                                    {billingInsight.trialReadonly ? '⛔ Trial Read-Only Active' : '⛔ Monthly LOC Quota Exceeded'}
                                </span>
                                <span className="text-sm text-red-200 ml-2">
                                    {billingInsight.trialReadonly
                                        ? 'This organization is in trial read-only mode. Upgrade from Subscription Management to continue triggering reviews.'
                                        : `(${billingInsight.locUsed.toLocaleString()} / ${billingInsight.locLimit > 0 ? billingInsight.locLimit.toLocaleString() : 'N/A'} LOC). Reviews are blocked until quota resets or you upgrade.`}
                                </span>
                            </div>
                            {isCloudMode() && (
                                <Button
                                    variant="primary"
                                    size="sm"
                                    onClick={() => navigate('/subscribe')}
                                    className="!bg-red-600 hover:!bg-red-500 flex-shrink-0"
                                >
                                    Upgrade Now
                                </Button>
                            )}
                        </div>
                    </Alert>
                )}
                {billingInsight && !billingInsight.blocked && billingInsight.usagePct >= 100 && (
                    <QuotaExhaustedBanner
                        locUsed={billingInsight.locUsed}
                        locLimit={billingInsight.locLimit}
                        usagePct={billingInsight.usagePct}
                        onUpgrade={isCloudMode() ? () => navigate('/settings-subscriptions-overview') : undefined}
                    />
                )}
                {billingInsight && !billingInsight.blocked && billingInsight.usagePct >= 90 && billingInsight.usagePct < 100 && (
                    <QuotaWarningBanner
                        locUsed={billingInsight.locUsed}
                        locLimit={billingInsight.locLimit}
                        usagePct={billingInsight.usagePct}
                        onUpgrade={isCloudMode() ? () => navigate('/settings-subscriptions-overview') : undefined}
                    />
                )}

                {/* Orgs connected through the GitHub App keep a nudge to the guided first review until one has run */}
                {hasGitHubApp && !hasRunReview && (
                    <Alert variant="info" title="Finish setup" className="mb-6">
                        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                            <span>Your GitHub repositories are connected. Review your first pull request to see LiveReview in action.</span>
                            <Button size="sm" onClick={() => navigate('/get-started/github')} className="flex-shrink-0">
                                Review your first PR
                            </Button>
                        </div>
                    </Alert>
                )}

                {/* Header with aligned content and prominent CTA */}
                <div className="flex flex-col gap-3 sm:flex-row sm:justify-between sm:items-center mb-6">
                    <p className="text-sm text-slate-400">
                        Monitor your code review activity and connected services
                        {dashboardData && (
                            <span className="text-xs text-slate-400 ml-2">
                                Last updated: <HumanizedTimestamp
                                    timestamp={dashboardData.last_updated}
                                    className="text-slate-400"
                                />
                            </span>
                        )}
                    </p>
                    <div className="hidden sm:flex gap-3">
                        <Button
                            variant="primary"
                            icon={<Icons.Add />}
                            onClick={handleNewReviewClick}
                            title="Safe review - no comments posted"
                        >
                            New Review
                        </Button>
                    </div>
                </div>

                {/* Error state */}
                {error && (
                    <div className="mb-6 bg-red-900/40 rounded-xl p-4 border border-red-800/30">
                        <div className="flex items-center">
                            <Icons.Info />
                            <div className="ml-3">
                                <h3 className="text-lg font-medium text-red-300">Error Loading Dashboard</h3>
                                <p className="mt-1 text-red-200">{error}</p>
                            </div>
                        </div>
                    </div>
                )}

                {/* Floating Action Button for mobile */}
                <Button
                    variant="primary"
                    icon={<Icons.Add />}
                    onClick={handleNewReviewClick}
                    className="fixed bottom-6 right-6 sm:hidden z-40 rounded-full w-14 h-14 shadow-lg"
                    aria-label="New Review (Safe - no comments posted)"
                    title="Safe review - no comments posted"
                />

                {/* Floating setup-guide nudge – stays available until the user manually dismisses it */}
                {(!hideStepper || forceShowCli) && (
                    <FloatingOnboardingNudge
                        hasCLI={hasCLI}
                        hasAIProvider={hasAIProvider}
                        hasRunReview={hasRunReview}
                        installCommand={installCommand}
                        installCommandWindows={installCommandWindows}
                        onConfigureAI={() => navigate('/ai')}
                        onNewReview={() => navigate('/reviews/new')}
                        forceOpen={forceShowCli}
                        onDismiss={() => dispatch(dismissNotificationPermanently(ONBOARDING_STEPPER_ID))}
                    />
                )}

                {/* Customizable engineering dashboard — drag/resize/add/remove widgets */}
                <DashboardGrid userId={user?.id} />

                {/* Real, API-backed activity feed — kept as a fixed section below the widget grid */}
                <RecentActivity className="mt-6" />
            </main>
        </div>
    );
};
