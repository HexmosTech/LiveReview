import React, { useEffect, useMemo, useRef, useState } from 'react';
import { appSumoTierLabel, isAppSumoPlanCode, useAppSumoOrgLicenseQuery } from '../../api/appsumo';
import { Link, useNavigate } from 'react-router-dom';
import classNames from 'classnames';
import { Button, Icons } from '../UIPrimitives';
import { OrganizationSelector } from '../OrganizationSelector';
import { useChatSidebarReservedWidth, useChatSidebarResizing } from '../../store/chatSidebar';
import { useSystemInfo } from '../../hooks/useSystemInfo';
import { useOrgContext } from '../../hooks/useOrgContext';
import { isCloudMode } from '../../utils/deploymentMode';
import {
    useBillingStatusQuery,
    useQuotaStatusQuery,
    useBillingUpgradeStatusQuery,
    useBillingUsageMeQuery,
    useBillingUsageMembersQuery,
} from '../../api/billing';
import { useAppDispatch, useAppSelector } from '../../store/configureStore';
import { buildMegaMenuSections, filterMegaMenuSection, MegaMenuContext } from './megaMenuData';
import { NavMegaMenu } from './NavMegaMenu';
import { EnterpriseModal } from './EnterpriseModal';
import { shortcutKeyLabel } from '../../utils/platform';
import { NotificationBell } from '../Notifications/NotificationBell';
import { AccountMenu } from './AccountMenu';
import { add as addNotification, dismiss as dismissNotification } from '../../store/Notifications/slice';
import { prefetchRoute } from '../../utils/routePrefetch';
import { triggerNavigationProgress } from '../NavigationProgressBar';
import { useGitHubAppConnected } from '../../hooks/useGitHubAppConnected';

type NavbarBillingStatusResponse = {
    billing: {
        current_plan_code: string;
        billing_period_end?: string;
        loc_used_month: number;
        tool_credits_used_month?: number;
        tool_credits_limit_month?: number;
        trial_readonly?: boolean;
        trial_active?: boolean;
        trial_ends_at?: string | null;
        trial_can_cancel?: boolean;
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
        monthly_tool_credits_limit?: number;
        trial_days?: number;
    }>;
};

type NavbarQuotaStatusResponse = {
    plan_type?: string;
    envelope?: {
        usage_pct?: number;
        blocked?: boolean;
        trial_readonly?: boolean;
        loc_used_month?: number;
        loc_limit_month?: number;
        billing_period_end?: string;
        reset_at?: string;
        plan_code?: string;
    };
};

type NavbarUpgradeStatusResponse = {
    request: {
        customer_state?: string;
    } | null;
};

type NavbarMyUsageResponse = {
    member?: {
        total_billable_loc?: number;
        operation_count?: number;
        usage_share_percent?: number;
    };
};

type NavbarUsageMembersResponse = {
    members?: Array<{
        actor_email?: string | null;
        actor_kind?: string;
        total_billable_loc?: number;
        usage_share_percent?: number;
    }>;
};

const planLabel = (planCode: string): string => {
    const normalized = String(planCode || '').trim().toLowerCase();
    if (normalized === 'free_30k' || normalized === 'free') return 'Free 30k';
    if (normalized === 'team_32usd' || normalized === 'team') return 'Team 100k';
    if (normalized === 'loc_200k') return 'Team 200k';
    if (normalized === 'loc_400k') return 'Team 400k';
    if (normalized === 'loc_800k') return 'Team 800k';
    if (normalized === 'loc_1600k') return 'Team 1.6M';
    if (normalized === 'loc_3200k') return 'Team 3.2M';
    if (isAppSumoPlanCode(normalized)) return appSumoTierLabel(normalized);
    return planCode || 'Plan';
};

const normalizePlanCode = (planCode?: string | null): string => {
    return String(planCode || '').trim().toLowerCase();
};

const isFreeLOCPlan = (planCode?: string | null): boolean => {
    const normalized = normalizePlanCode(planCode);
    return normalized === 'free' || normalized === 'free_30k';
};

const isLicensedSelfHostedStatus = (status?: string): boolean => {
    return ['active', 'warning', 'grace'].includes(normalizePlanCode(status));
};

const formatResetAt = (value?: string): string => {
    const raw = String(value || '').trim();
    if (!raw) return 'Not available';
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) return 'Not available';
    return new Intl.DateTimeFormat(undefined, {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
        hour: 'numeric',
        minute: '2-digit',
    }).format(date);
};

const trialDaysRemaining = (value?: string | null): number | null => {
    const raw = String(value || '').trim();
    if (!raw) return null;
    const end = new Date(raw);
    if (Number.isNaN(end.getTime())) return null;
    const diffMs = end.getTime() - Date.now();
    if (diffMs <= 0) return 0;
    return Math.max(1, Math.ceil(diffMs / (24 * 60 * 60 * 1000)));
};

const formatTrialEndsAt = (value?: string | null): string => {
    const raw = String(value || '').trim();
    if (!raw) return 'Not available';
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) return 'Not available';
    return new Intl.DateTimeFormat(undefined, {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
        hour: 'numeric',
        minute: '2-digit',
    }).format(date);
};

type BillingChipState = {
    planCode: string;
    usagePct: number;
    customerState: string;
    blocked: boolean;
    trialReadonly: boolean;
    locUsed: number;
    locLimit: number;
    toolCreditsUsed: number;
    toolCreditsLimit: number;
    resetAt: string;
    myUsageLoc: number;
    myOperationCount: number;
    mySharePct: number;
    topMembers: Array<{ label: string; loc: number; share: number; kind: string }>;
    canViewTeamBreakdown: boolean;
    trialActive: boolean;
    trialEndsAt: string;
    trialDaysLeft: number | null;
    trialCanCancel: boolean;
    trialEligibleForFirstPaidPurchase: boolean;
    trialEligibilityStatus: string;
    trialPolicyDays: number;
    isFreePlan: boolean;
};

const BillingChip: React.FC = () => {
    const navigate = useNavigate();
    const dispatch = useAppDispatch();
    const { currentOrg, isSuperAdmin } = useOrgContext();
    const license = useAppSelector((state) => state.License);
    const [isOpen, setIsOpen] = useState(false);
    const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

    const cloudMode = isCloudMode();
    const selfHostedLicensed = !cloudMode && license.loadedOnce && isLicensedSelfHostedStatus(license.status);
    // Mirrors the original effect's early-exit: no org, or a licensed self-hosted install,
    // means there's nothing to show and no billing/quota data is needed at all.
    const queriesEnabled = Boolean(currentOrg?.id) && !selfHostedLicensed;
    const canViewTeamBreakdown = isSuperAdmin || ['owner', 'admin', 'super_admin'].includes(String(currentOrg?.role || '').toLowerCase());

    // These queries are shared (by queryKey) with Dashboard.tsx, NewReview.tsx, TeamCheckout.tsx
    // and SubscriptionTab.tsx via react-query's cache - whichever of those mounts first fires the
    // request, the rest just read the cached result instead of each firing their own.
    const { data: quota, isFetching: quotaFetching } = useQuotaStatusQuery<NavbarQuotaStatusResponse>({ enabled: queriesEnabled });
    const { data: myUsage, isFetching: usageFetching } = useBillingUsageMeQuery<NavbarMyUsageResponse>({ enabled: queriesEnabled });
    const { data: billing, isFetching: billingFetching } = useBillingStatusQuery<NavbarBillingStatusResponse>({ enabled: queriesEnabled && cloudMode });
    const { data: upgrade } = useBillingUpgradeStatusQuery<NavbarUpgradeStatusResponse>({ enabled: queriesEnabled && cloudMode });
    const { data: teamUsage } = useBillingUsageMembersQuery<NavbarUsageMembersResponse>(3, 0, {
        enabled: queriesEnabled && cloudMode && canViewTeamBreakdown,
    });

    const loading = queriesEnabled && (cloudMode ? billingFetching : quotaFetching || usageFetching);

    const chip = useMemo<BillingChipState | null>(() => {
        if (!queriesEnabled) return null;

        if (!cloudMode) {
            if (!quota?.envelope) return null;

            const planCode = license.loadedOnce && ['missing', 'invalid', 'expired'].includes(license.status)
                ? 'free_30k'
                : quota.envelope.plan_code || quota.plan_type || currentOrg?.plan_type || '';
            const locLimit = quota.envelope.loc_limit_month ?? 30000;

            if (!isFreeLOCPlan(planCode) && locLimit !== 30000) return null;

            const locUsed = quota.envelope.loc_used_month ?? 0;
            const usagePct = locLimit > 0 ? Math.min(100, Math.round((locUsed * 100) / locLimit)) : 0;
            return {
                planCode: 'free_30k',
                usagePct,
                customerState: 'none',
                blocked: Boolean(quota.envelope.blocked),
                trialReadonly: Boolean(quota.envelope.trial_readonly),
                locUsed,
                locLimit,
                toolCreditsUsed: 0,
                toolCreditsLimit: 0,
                resetAt: quota.envelope.billing_period_end ?? quota.envelope.reset_at ?? '',
                myUsageLoc: Number(myUsage?.member?.total_billable_loc || 0),
                myOperationCount: Number(myUsage?.member?.operation_count || 0),
                mySharePct: Number(myUsage?.member?.usage_share_percent || 0),
                topMembers: [],
                canViewTeamBreakdown: false,
                trialActive: false,
                trialEndsAt: '',
                trialDaysLeft: null,
                trialCanCancel: false,
                trialEligibleForFirstPaidPurchase: false,
                trialEligibilityStatus: 'unknown',
                trialPolicyDays: 7,
                isFreePlan: true,
            };
        }

        if (!billing?.billing) return null;

        const planCode = billing.billing.current_plan_code || 'free_30k';
        const availablePlans: NavbarBillingStatusResponse['available_plans'] = billing.available_plans || [];
        const plan = availablePlans.find((item) => item.plan_code === planCode);
        const locUsed = Number(billing.billing.loc_used_month || quota?.envelope?.loc_used_month || 0);
        const locLimit = Number(plan?.monthly_loc_limit || quota?.envelope?.loc_limit_month || 0);
        const toolCreditsUsed = Number(billing.billing.tool_credits_used_month ?? 0);
        const toolCreditsLimit = Number(billing.billing.tool_credits_limit_month ?? plan?.monthly_tool_credits_limit ?? 0);

        const fallbackPct = plan && plan.monthly_loc_limit > 0
            ? Math.min(100, Math.round((locUsed * 100) / Number(plan.monthly_loc_limit || 1)))
            : 0;

        const topMembers = (teamUsage?.members || [])
            .slice(0, 3)
            .map((member: NonNullable<NavbarUsageMembersResponse['members']>[number]) => ({
                label: String(member.actor_email || (member.actor_kind === 'system' ? 'System' : 'Unknown')).trim(),
                loc: Number(member.total_billable_loc || 0),
                share: Number(member.usage_share_percent || 0),
                kind: String(member.actor_kind || 'unknown').trim(),
            }));
        const trialPolicyDays = availablePlans.reduce((max: number, item) => {
            const trialDays = Number(item.trial_days || 0);
            if (trialDays <= 0) {
                return max;
            }
            return Math.max(max, trialDays);
        }, 0);
        const trialEligibilityStatus = String(billing.billing.trial_eligibility?.status || 'unknown').trim().toLowerCase();
        const trialEligibleForFirstPaidPurchase = Boolean(billing.billing.trial_eligibility?.eligible);
        const isFreePlan = String(planCode).trim().toLowerCase() === 'free_30k' || String(planCode).trim().toLowerCase() === 'free';

        return {
            planCode,
            usagePct: Math.max(0, Math.round(quota?.envelope?.usage_pct ?? fallbackPct)),
            customerState: String(upgrade?.request?.customer_state || 'none').trim().toLowerCase(),
            blocked: Boolean(quota?.envelope?.blocked),
            trialReadonly: Boolean(quota?.envelope?.trial_readonly || billing.billing.trial_readonly),
            locUsed,
            locLimit,
            toolCreditsUsed,
            toolCreditsLimit,
            resetAt: String(billing.billing.billing_period_end || '').trim(),
            myUsageLoc: Number(myUsage?.member?.total_billable_loc || 0),
            myOperationCount: Number(myUsage?.member?.operation_count || 0),
            mySharePct: Number(myUsage?.member?.usage_share_percent || 0),
            topMembers,
            canViewTeamBreakdown,
            trialActive: Boolean(billing.billing.trial_active),
            trialEndsAt: String(billing.billing.trial_ends_at || '').trim(),
            trialDaysLeft: trialDaysRemaining(billing.billing.trial_ends_at),
            trialCanCancel: Boolean(billing.billing.trial_can_cancel),
            trialEligibleForFirstPaidPurchase,
            trialEligibilityStatus,
            trialPolicyDays: trialPolicyDays > 0 ? trialPolicyDays : 7,
            isFreePlan,
        };
    }, [queriesEnabled, cloudMode, quota, myUsage, billing, upgrade, teamUsage, canViewTeamBreakdown, license.loadedOnce, license.status, currentOrg?.plan_type]);

    // AppSumo lifetime tiers: tier changes happen on AppSumo (not our checkout), and the org also has a
    // one-time free allowance on our model that is tracked separately from the monthly cap.
    const isAppSumo = cloudMode && isAppSumoPlanCode(chip?.planCode);
    const { data: appSumoLicense } = useAppSumoOrgLicenseQuery(queriesEnabled && isAppSumo, currentOrg?.id);
    const appSumoAllowanceKnown = isAppSumo && Boolean(appSumoLicense?.managed_allowance_granted);
    const appSumoAllowanceLeft = appSumoLicense?.appsumo_managed_loc_remaining ?? 0;
    const appSumoAllowanceUsedUp = appSumoAllowanceKnown && appSumoAllowanceLeft <= 0;
    const upgradeLabel = isAppSumo ? 'Change tier on AppSumo' : null;
    const goUpgrade = (e: React.MouseEvent) => {
        e.stopPropagation();
        if (isAppSumo && appSumoLicense?.change_plan_url) {
            window.open(appSumoLicense.change_plan_url, '_blank', 'noopener,noreferrer');
            return;
        }
        navigate('/settings-subscriptions-overview');
    };

    useEffect(() => {
        return () => {
            if (closeTimerRef.current) {
                clearTimeout(closeTimerRef.current);
                closeTimerRef.current = null;
            }
        };
    }, []);

    // Mirror the quota state into the global notification tray/toast — the
    // chip itself only surfaces this on hover, so this gives users a proactive
    // nudge the first time they cross into warning/exhausted/blocked territory.
    useEffect(() => {
        if (!chip) return;
        const level: 'trial-readonly' | 'blocked' | 'exhausted' | 'warning' | null = chip.trialReadonly
            ? 'trial-readonly'
            : chip.blocked
                ? 'blocked'
                : chip.usagePct >= 100
                    ? 'exhausted'
                    : chip.usagePct >= 90
                        ? 'warning'
                        : null;

        (['trial-readonly', 'blocked', 'exhausted', 'warning'] as const).forEach((l) => {
            if (l !== level) dispatch(dismissNotification(`quota-${l}`));
        });
        if (!level) return;

        const locLimitText = chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'N/A';
        const messages: Record<'trial-readonly' | 'blocked' | 'exhausted' | 'warning', string> = {
            'trial-readonly': 'This organization is in trial read-only mode. Upgrade from Subscription Management to continue triggering reviews.',
            blocked: `Monthly LOC quota exceeded (${chip.locUsed.toLocaleString()} / ${locLimitText} LOC). Reviews are blocked until quota resets or you upgrade.`,
            exhausted: `You've used all ${locLimitText} LOC this month. Upgrade to continue reviewing without interruption.`,
            warning: `You've used ${chip.locUsed.toLocaleString()} of ${locLimitText} LOC (${chip.usagePct}%) this month.`,
        };
        const titles: Record<'trial-readonly' | 'blocked' | 'exhausted' | 'warning', string> = {
            'trial-readonly': 'Trial Read-Only Active',
            blocked: 'Quota Exceeded',
            exhausted: 'Monthly Limit Reached',
            warning: 'LOC Usage Nearing Limit',
        };

        dispatch(addNotification({
            dedupeKey: `quota-${level}`,
            severity: level === 'warning' ? 'warning' : 'error',
            title: titles[level],
            message: messages[level],
            source: 'quota',
            toast: true,
            persistDismiss: true,
        }));
    }, [chip, dispatch]);

    const openPopup = () => {
        if (closeTimerRef.current) {
            clearTimeout(closeTimerRef.current);
            closeTimerRef.current = null;
        }
        setIsOpen(true);
    };

    const closePopupSoon = () => {
        if (closeTimerRef.current) {
            clearTimeout(closeTimerRef.current);
        }
        closeTimerRef.current = setTimeout(() => {
            setIsOpen(false);
            closeTimerRef.current = null;
        }, 220);
    };

    if (!currentOrg?.id || (!isCloudMode() && !chip)) return null;

    const toneClass = chip?.blocked || chip?.customerState === 'action_needed' || chip?.customerState === 'payment_failed'
        ? 'bg-red-900/35 border-red-500/50 text-red-100 hover:bg-red-900/50'
        : chip?.trialActive
            ? 'bg-sky-900/35 border-sky-500/50 text-sky-100 hover:bg-sky-900/50'
        : chip && chip.usagePct >= 80
            ? 'bg-amber-900/35 border-amber-500/50 text-amber-100 hover:bg-amber-900/50'
            : 'bg-emerald-900/25 border-emerald-500/40 text-emerald-100 hover:bg-emerald-900/40';
    const showFirstPaidTrialBadge = isCloudMode() && Boolean(chip && !chip.trialActive && chip.isFreePlan && chip.trialPolicyDays > 0);
    const firstPaidTrialBadgeText = chip?.trialEligibleForFirstPaidPurchase
        ? `Free ${chip.trialPolicyDays}-Day Trial Included`
        : chip?.trialEligibilityStatus === 'already_used'
            ? 'Trial already used'
            : chip?.trialEligibilityStatus === 'reserved'
                ? 'Trial reservation in progress'
                : `Up to ${chip?.trialPolicyDays || 7}-day trial`;
    const firstPaidTrialBadgeClass = chip?.trialEligibleForFirstPaidPurchase
        ? 'border-sky-400/50 bg-sky-900/35 text-sky-100'
        : chip?.trialEligibilityStatus === 'already_used'
            ? 'border-slate-600 bg-slate-800 text-slate-300'
            : 'border-amber-400/50 bg-amber-900/30 text-amber-100';

    return (
        <div
            className="relative ml-2"
            onMouseEnter={openPopup}
            onMouseLeave={closePopupSoon}
        >
            <button
                onClick={() => { if (isCloudMode()) navigate('/settings-subscriptions-overview') }}
                className={classNames(
                    'whitespace-nowrap px-2 py-1.5 2xl:px-3 2xl:py-2 rounded-lg border text-xs font-semibold transition-colors',
                    toneClass,
                    isCloudMode() ? 'cursor-pointer' : 'cursor-default'
                )}
                title={appSumoAllowanceUsedUp ? 'Free AI allowance used: reviews need your own AI key' : 'Open billing and usage details'}
                onFocus={openPopup}
                onBlur={closePopupSoon}
            >
                {loading ? 'Billing...' : chip ? (chip.trialActive ? `Trial ${chip.trialDaysLeft ?? '?'}d left` : `${planLabel(chip.planCode)} ${chip.usagePct}%${appSumoAllowanceUsedUp ? ' · own AI key' : ''}`) : 'Billing'}
            </button>
            {chip && isOpen && (
                <div className="pointer-events-auto absolute left-1/2 top-full z-[110] mt-1 w-80 -translate-x-1/2 rounded-lg border border-slate-600 bg-slate-900/95 p-3 opacity-100 transition-all duration-150">
                    <p className="text-xs text-slate-200 font-semibold">Billing Usage Detail</p>
                    <p className="text-[11px] text-slate-400 mt-1">
                        Scope: organization usage in current billing period. Attribution is charged to the triggering actor.
                    </p>
                    {chip.trialActive && (
                        <div className="mt-2 rounded bg-sky-950/50 border border-sky-500/50 p-2 text-[11px]">
                            <p className="text-sky-200 font-semibold">
                                Trial active {typeof chip.trialDaysLeft === 'number' ? `- ${chip.trialDaysLeft} day${chip.trialDaysLeft === 1 ? '' : 's'} left` : ''}
                            </p>
                            <p className="text-sky-300/90 mt-0.5">Ends on {formatTrialEndsAt(chip.trialEndsAt)}</p>
                            <button
                                onClick={(e) => {
                                    e.stopPropagation();
                                    navigate('/settings-subscriptions-assign');
                                }}
                                className="mt-1 w-full py-1 bg-sky-600 hover:bg-sky-500 rounded text-sky-50 font-semibold transition-colors"
                            >
                                {chip.trialCanCancel ? 'Cancel Trial Now' : 'Open Trial Details'}
                            </button>
                        </div>
                    )}
                    {/* LOC Warning / Blocked Banner */}
                    {(chip.trialReadonly || chip.blocked) && (
                        <div className="mt-2 rounded bg-red-950/60 border border-red-500/60 p-2 text-[11px]">
                            <p className="text-red-200 font-semibold">
                                {chip.trialReadonly ? '⛔ Trial Read-Only Active' : '⛔ Monthly LOC Quota Exceeded'}
                            </p>
                            <p className="text-red-300/90 mt-0.5">
                                {chip.trialReadonly
                                    ? 'This organization is in trial read-only mode. Upgrade from Subscription Management to continue triggering reviews.'
                                    : `You've used ${chip.locUsed.toLocaleString()} of ${chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'N/A'} LOC. Reviews are blocked until quota resets.`}
                            </p>
                            <div className="mt-2 flex items-center gap-2">
                                {isCloudMode() && (
                                    <button
                                        onClick={goUpgrade}
                                        className="flex-1 py-1 bg-red-600 hover:bg-red-500 rounded text-red-50 font-semibold transition-colors"
                                    >
                                        {upgradeLabel || 'Upgrade Now'}
                                    </button>
                                )}
                                {showFirstPaidTrialBadge && (
                                    <span className={`inline-flex items-center rounded border px-2 py-1 text-[10px] font-semibold uppercase tracking-wide ${firstPaidTrialBadgeClass}`}>
                                        {firstPaidTrialBadgeText}
                                    </span>
                                )}
                            </div>
                        </div>
                    )}
                    {!chip.blocked && chip.usagePct >= 100 && (
                        <div className="mt-2 rounded bg-amber-950/50 border border-amber-500/50 p-2 text-[11px]">
                            <p className="text-amber-200 font-semibold">LOC Usage Exhausted</p>
                            <p className="text-amber-300/90 mt-0.5">
                                You've used {chip.locUsed.toLocaleString()} of {chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'N/A'} LOC ({chip.usagePct}%). {isAppSumo ? 'Change your tier on AppSumo, or wait for the reset on the 1st.' : 'Please upgrade to continue.'}
                            </p>
                            <div className="mt-1 flex items-center gap-2">
                                {isCloudMode() && (
                                    <button
                                        onClick={goUpgrade}
                                        className="flex-1 py-1 bg-amber-600 hover:bg-amber-500 rounded text-amber-50 font-semibold transition-colors"
                                    >
                                        {upgradeLabel || 'Upgrade Plan'}
                                    </button>
                                )}
                                {showFirstPaidTrialBadge && (
                                    <span className={`inline-flex items-center rounded border px-2 py-1 text-[10px] font-semibold uppercase tracking-wide ${firstPaidTrialBadgeClass}`}>
                                        {firstPaidTrialBadgeText}
                                    </span>
                                )}
                            </div>
                        </div>
                    )}
                    {!chip.blocked && chip.usagePct >= 90 && chip.usagePct < 100 && (
                        <div className="mt-2 rounded bg-amber-950/50 border border-amber-500/50 p-2 text-[11px]">
                            <p className="text-amber-200 font-semibold">⚠️ LOC Usage Nearing Limit</p>
                            <p className="text-amber-300/90 mt-0.5">
                                You've used {chip.locUsed.toLocaleString()} of {chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'N/A'} LOC ({chip.usagePct}%). {isAppSumo ? 'Change your tier on AppSumo to avoid interruption.' : 'Upgrade to avoid interruption.'}
                            </p>
                            <div className="mt-1 flex items-center gap-2">
                                {isCloudMode() && (
                                    <button
                                        onClick={goUpgrade}
                                        className="flex-1 py-1 bg-amber-600 hover:bg-amber-500 rounded text-amber-50 font-semibold transition-colors"
                                    >
                                        {upgradeLabel || 'Upgrade Plan'}
                                    </button>
                                )}
                                {showFirstPaidTrialBadge && (
                                    <span className={`inline-flex items-center rounded border px-2 py-1 text-[10px] font-semibold uppercase tracking-wide ${firstPaidTrialBadgeClass}`}>
                                        {firstPaidTrialBadgeText}
                                    </span>
                                )}
                            </div>
                        </div>
                    )}
                    {chip.resetAt ? (
                        <div className="mt-2 rounded bg-blue-950/40 border border-blue-700/50 p-2 text-[11px]">
                            <p className="text-blue-200 font-medium">Usage resets on {formatResetAt(chip.resetAt)}</p>
                            <p className="text-blue-300/80 mt-0.5">Local timezone. New cycle usage starts immediately after this time.</p>
                        </div>
                    ) : (
                        <div className="mt-2 rounded bg-blue-950/40 border border-blue-700/50 p-2 text-[11px]">
                            <p className="text-blue-200 font-medium">LOC Limit: {chip.locUsed.toLocaleString()} / {chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'Unlimited'} used</p>
                            <p className="text-blue-300/80 mt-0.5">No billing period. One-time usage limit.</p>
                        </div>
                    )}
                    <div className="mt-2 grid grid-cols-2 gap-2 text-[11px]">
                        <div className="rounded bg-slate-800/70 border border-slate-700 p-2">
                            <p className="text-slate-400">Plan</p>
                            <p className="text-slate-100 font-medium">{planLabel(chip.planCode)}</p>
                        </div>
                        <div className="rounded bg-slate-800/70 border border-slate-700 p-2">
                            <p className="text-slate-400">Org Usage</p>
                            <p className="text-slate-100 font-medium">{chip.locUsed.toLocaleString()} / {chip.locLimit > 0 ? chip.locLimit.toLocaleString() : 'Unlimited'} LOC</p>
                        </div>
                        <div className="rounded bg-slate-800/70 border border-slate-700 p-2">
                            <p className="text-slate-400">My Usage</p>
                            <p className="text-slate-100 font-medium">{chip.myUsageLoc.toLocaleString()} LOC</p>
                        </div>
                        <div className="rounded bg-slate-800/70 border border-slate-700 p-2">
                            <p className="text-slate-400">My Activity Share</p>
                            {chip.myOperationCount === 0 && chip.myUsageLoc === 0 ? (
                                <p className="text-slate-300">No billable activity this cycle.</p>
                            ) : (
                                <>
                                    <p className="text-slate-100 font-medium">{chip.myOperationCount.toLocaleString()} operations</p>
                                    <p className="text-slate-300">{chip.mySharePct.toFixed(1)}% of org usage</p>
                                </>
                            )}
                        </div>
                        {cloudMode && !chip.isFreePlan && chip.toolCreditsLimit > 0 && (
                            <div className="col-span-2 rounded bg-slate-800/70 border border-slate-700 p-2 flex items-center justify-between gap-2">
                                <p className="text-slate-400">SAST Tools Credits</p>
                                <p className="text-slate-100 font-medium tabular-nums">
                                    {chip.toolCreditsUsed.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} / {chip.toolCreditsLimit.toLocaleString()} credits
                                </p>
                            </div>
                        )}
                    </div>
                    {appSumoAllowanceKnown && (
                        <div className={classNames(
                            'mt-2 rounded border p-2 text-[11px]',
                            appSumoAllowanceUsedUp ? 'bg-amber-950/50 border-amber-500/50' : 'bg-slate-800/70 border-slate-700'
                        )}>
                            <div className="flex items-center justify-between">
                                <p className={appSumoAllowanceUsedUp ? 'text-amber-200 font-semibold' : 'text-slate-400'}>Free AI allowance</p>
                                <p className="text-slate-100 font-medium">
                                    {appSumoAllowanceLeft.toLocaleString()} / {(appSumoLicense?.appsumo_managed_loc_allowance ?? 0).toLocaleString()} LOC left
                                </p>
                            </div>
                            <p className={appSumoAllowanceUsedUp ? 'text-amber-300/90 mt-0.5' : 'text-slate-500 mt-0.5'}>
                                {appSumoAllowanceUsedUp
                                    ? 'Used up. Reviews now run on your own AI key.'
                                    : 'One-time, on our model. Does not reset. After that, reviews use your own AI key.'}
                            </p>
                        </div>
                    )}
                    <p className="text-[10px] text-slate-500 mt-2">Operations are billable actions. Share is your LOC contribution percentage out of org usage.</p>
                    {chip.canViewTeamBreakdown && chip.topMembers.length > 0 && (
                        <div className="mt-2 rounded bg-slate-800/70 border border-slate-700 p-2">
                            <p className="text-[11px] text-slate-300 mb-1">Top Contributors</p>
                            <div className="space-y-1 text-[11px]">
                                {chip.topMembers.map((member) => (
                                    <div key={`${member.label}-${member.kind}`} className="flex items-center justify-between text-slate-200">
                                        <span>{member.label}</span>
                                        <span>{member.loc.toLocaleString()} LOC ({member.share.toFixed(1)}%)</span>
                                    </div>
                                ))}
                            </div>
                        </div>
                    )}
                    {!chip.blocked && chip.usagePct < 90 && (
                        <div className="mt-3 flex items-center gap-2">
                            {isCloudMode() && (
                                <button
                                    onClick={goUpgrade}
                                    className="flex-1 py-1.5 bg-blue-600 hover:bg-blue-500 rounded text-white text-xs font-semibold transition-colors shadow-sm"
                                >
                                    {upgradeLabel || 'Upgrade Plan'}
                                </button>
                            )}
                            {showFirstPaidTrialBadge && (
                                <span className={`inline-flex items-center rounded border px-2 py-1 text-[10px] font-semibold uppercase tracking-wide ${firstPaidTrialBadgeClass}`}>
                                    {firstPaidTrialBadgeText}
                                </span>
                            )}
                        </div>
                    )}
                </div>
            )}
        </div>
    );
};

export type NavbarProps = {
    title: string;
    activePage?: string;
    onNavigate?: (page: string) => void;
    onLogout?: () => void;
};

type NavLink = {
    name: string;
    key: string;
    icon: React.ReactNode;
    path?: string;
    requiresOwnerOrAdmin?: boolean;
    requiresSuperAdmin?: boolean;
};

const baseNavLinks: NavLink[] = [
    { name: 'Dashboard', key: 'dashboard', icon: <Icons.Dashboard />, path: '/dashboard' },
    { name: 'Reviews', key: 'reviews', icon: <Icons.Reviews />, path: '/reviews' },
    { name: 'Explore', key: 'explore', icon: <Icons.FolderOpen />, path: '/explore/merge-requests' },
    { name: 'Providers', key: 'providers', icon: <Icons.Layers />, path: '/git', requiresOwnerOrAdmin: true },
    { name: 'Reports', key: 'reports', icon: <Icons.Reports />, path: '/reports', requiresOwnerOrAdmin: true },
    { name: 'Settings', key: 'settings', icon: <Icons.Settings />, path: '/settings' },
];

const testNavLink: NavLink = {
    name: 'Test Middleware',
    key: 'test-middleware',
    icon: (
        <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
    ),
    path: '/test-middleware',
};

export const Navbar: React.FC<NavbarProps> = ({ title, activePage = 'dashboard', onNavigate, onLogout }) => {
    const [isOpen, setIsOpen] = useState(false);
    const [isMegaMenuOpen, setIsMegaMenuOpen] = useState(false);
    const [showEnterprise, setShowEnterprise] = useState(false);
    const [hoveredNavKey, setHoveredNavKey] = useState<string | null>(null);
    const [searchFocusToken, setSearchFocusToken] = useState(0);
    const megaMenuCloseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const megaMenuOpenTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    // The mega menu should only open/stay open while hovering the logo or the nav-links-through-
    // search cluster (or the open panel itself) — not the org selector, billing chip, or logout,
    // which now sit to the right of Search but shouldn't trigger it.
    const logoRef = useRef<HTMLDivElement>(null);
    const navTriggerZoneRef = useRef<HTMLDivElement>(null);
    const megaMenuPanelRef = useRef<HTMLDivElement>(null);
    const wasMegaMenuOpenRef = useRef(false);
    const { isDevMode } = useSystemInfo();
    const hasGitHubApp = useGitHubAppConnected();
    // On the chat page the sidebar is a fixed rail sitting in front of the
    // navbar's own left edge - inset the navbar's content by the sidebar's
    // current width so the logo is never physically covered by it, instead
    // of trying to out-stack it with z-index (which broke the instant the
    // sidebar was wider than the navbar's own centered-container gutter).
    const chatSidebarWidth = useChatSidebarReservedWidth();
    const chatSidebarResizing = useChatSidebarResizing();
    const { isSuperAdmin, currentOrg } = useOrgContext();

    // Check if user can manage current org (owner or super admin)
    const canManageCurrentOrg = isSuperAdmin || currentOrg?.role === 'owner';

    // Filter nav links based on permissions
    const filteredBaseLinks = baseNavLinks.filter(link => {
        if (link.requiresSuperAdmin) {
            return isSuperAdmin;
        }
        if (link.requiresOwnerOrAdmin) {
            return canManageCurrentOrg;
        }
        return true;
    });

    // Conditionally include test middleware link based on dev mode
    const navLinks = isDevMode ? [...filteredBaseLinks, testNavLink] : filteredBaseLinks;

    const isPaidPlan = Boolean(currentOrg?.plan_type && currentOrg.plan_type !== 'free' && currentOrg.plan_type !== 'free_30k');
    const megaMenuContext: MegaMenuContext = {
        isSuperAdmin,
        hasOrg: Boolean(currentOrg),
        orgRole: currentOrg?.role,
        isDevMode,
        hasGitHubApp,
        isPaidPlan,
    };

    const filteredMegaMenuSections = buildMegaMenuSections()
        .filter(section => {
            if (section.devOnly) return isDevMode;
            if (section.requiresSuperAdmin) return isSuperAdmin;
            if (section.requiresOwnerOrAdmin) return canManageCurrentOrg;
            return true;
        })
        .map(section => filterMegaMenuSection(section, megaMenuContext));

    const handleNavClick = (target: string) => {
        triggerNavigationProgress();
        if (onNavigate) onNavigate(target);
        setIsOpen(false);
        setIsMegaMenuOpen(false);
    };

    const openMegaMenu = () => {
        if (megaMenuOpenTimerRef.current) {
            clearTimeout(megaMenuOpenTimerRef.current);
            megaMenuOpenTimerRef.current = null;
        }
        if (megaMenuCloseTimerRef.current) {
            clearTimeout(megaMenuCloseTimerRef.current);
            megaMenuCloseTimerRef.current = null;
        }
        wasMegaMenuOpenRef.current = true;
        setIsMegaMenuOpen(true);
    };

    // Hover-opening should match the submenu's delay (see openGroup in
    // NavMegaMenu) so the menu doesn't pop open the instant the cursor passes
    // over the nav cluster. One-shot: doesn't reset on every mousemove tick.
    const scheduleMegaMenuOpen = () => {
        if (wasMegaMenuOpenRef.current) return;
        if (megaMenuOpenTimerRef.current) return;
        megaMenuOpenTimerRef.current = setTimeout(() => {
            megaMenuOpenTimerRef.current = null;
            openMegaMenu();
            setSearchFocusToken((token) => token + 1);
        }, 500);
    };

    const cancelScheduledMegaMenuOpen = () => {
        if (megaMenuOpenTimerRef.current) {
            clearTimeout(megaMenuOpenTimerRef.current);
            megaMenuOpenTimerRef.current = null;
        }
    };

    // Whether the cursor is "inside" the nav can't be tracked with plain onMouseEnter/onMouseLeave
    // on <nav>: the mega-menu panel resizes as you type in search (results list grows/shrinks),
    // and that alone can shift the panel's edge out from under a stationary cursor and fire a
    // spurious mouseleave — closing the menu while you're still actively using it. Tracking real
    // mouse movement globally and checking actual DOM containment (via elementFromPoint, which
    // correctly includes the absolutely-positioned panel since it's still a real DOM descendant
    // of <nav>) only reacts to the cursor actually moving, so it isn't fooled by layout shifts.
    useEffect(() => {
        const handleMouseMove = (event: MouseEvent) => {
            const elementUnderCursor = document.elementFromPoint(event.clientX, event.clientY);
            const isInsideTriggerZone = Boolean(
                elementUnderCursor && (
                    logoRef.current?.contains(elementUnderCursor) ||
                    navTriggerZoneRef.current?.contains(elementUnderCursor) ||
                    megaMenuPanelRef.current?.contains(elementUnderCursor)
                )
            );

            if (isInsideTriggerZone) {
                if (megaMenuCloseTimerRef.current) {
                    clearTimeout(megaMenuCloseTimerRef.current);
                    megaMenuCloseTimerRef.current = null;
                }
                // Keep an already-open menu open; otherwise schedule the open
                // with the same delay as the submenu, so a quick pass over the
                // nav cluster doesn't pop it up.
                if (wasMegaMenuOpenRef.current) {
                    setIsMegaMenuOpen(true);
                } else {
                    scheduleMegaMenuOpen();
                }
            } else {
                // Cursor left the trigger zone — cancel any pending open and
                // schedule the close if not already pending.
                cancelScheduledMegaMenuOpen();
                if (!megaMenuCloseTimerRef.current) {
                    megaMenuCloseTimerRef.current = setTimeout(() => {
                        setIsMegaMenuOpen(false);
                        setHoveredNavKey(null);
                        wasMegaMenuOpenRef.current = false;
                        megaMenuCloseTimerRef.current = null;
                    }, 200);
                }
            }
        };
        document.addEventListener('mousemove', handleMouseMove);
        return () => {
            document.removeEventListener('mousemove', handleMouseMove);
            cancelScheduledMegaMenuOpen();
            if (megaMenuCloseTimerRef.current) {
                clearTimeout(megaMenuCloseTimerRef.current);
                megaMenuCloseTimerRef.current = null;
            }
        };
    }, []);

    // Ctrl+K / Cmd+K opens the mega menu and focuses its search box from anywhere in the app.
    useEffect(() => {
        const handleKeyDown = (event: KeyboardEvent) => {
            if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
                event.preventDefault();
                cancelScheduledMegaMenuOpen();
                if (megaMenuCloseTimerRef.current) {
                    clearTimeout(megaMenuCloseTimerRef.current);
                    megaMenuCloseTimerRef.current = null;
                }
                wasMegaMenuOpenRef.current = true;
                setIsMegaMenuOpen(true);
                setSearchFocusToken((token) => token + 1);
            }
        };
        document.addEventListener('keydown', handleKeyDown);
        return () => document.removeEventListener('keydown', handleKeyDown);
    }, []);

    return (
        <nav
            className={classNames(
                'relative bg-slate-900/95 backdrop-blur-sm shadow-lg border-b border-slate-700/60 sticky top-0 z-50',
                !chatSidebarResizing && 'transition-[margin-left] duration-200 ease-in-out',
            )}
            // margin-left, not padding-left: padding would only push the nav's
            // *content* right while its own background box still spanned the
            // full width - since that box sits at z-50, above the sidebar's
            // z-30, it painted over (and hid) the sidebar's toggle button
            // even though nothing visually "collided". margin-left moves the
            // whole element, so there's no overlap for z-index to resolve.
            style={activePage === 'chat' ? { marginLeft: chatSidebarWidth } : undefined}
        >
            <div className="container mx-auto px-4 py-3 flex justify-between items-center">
                <div ref={logoRef} className="flex items-center shrink-0">
                    <Link
                        to="/"
                        onClick={() => handleNavClick('dashboard')}
                        className="cursor-pointer transition-transform hover:scale-105"
                        role="button"
                        aria-label="Go to home"
                    >
                        {/* Icon-only logo on smaller laptops, full wordmark from 2xl up. */}
                        <img src="assets/logo.svg" alt="LiveReview Logo" className="h-9 w-9 mr-3 2xl:hidden" />
                        <img src="assets/logo-horizontal.svg" alt="LiveReview Logo" className="hidden 2xl:block h-10 w-auto mr-3" />
                    </Link>
                </div>

                {/* Mobile menu button */}
                <div className="md:hidden">
                    <Button
                        variant="ghost"
                        onClick={() => setIsOpen(!isOpen)}
                        aria-label="Toggle menu"
                        className="text-slate-300"
                        icon={isOpen ? (
                            <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                            </svg>
                        ) : (
                            <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 6h16M4 12h16M4 18h16" />
                            </svg>
                        )}
                    />
                </div>

                {/* Desktop menu */}
                <div className="hidden md:flex items-center space-x-1 2xl:space-x-2">
                    <div ref={navTriggerZoneRef} className="flex items-center space-x-1 2xl:space-x-2">
                        <div
                            className={classNames(
                                'flex items-center gap-1 2xl:gap-2 transition-opacity duration-200',
                                isMegaMenuOpen && 'opacity-50'
                            )}
                            onMouseLeave={() => setHoveredNavKey(null)}
                        >
                        {navLinks.map(link => {
                            const linkProps = link.path ? { as: Link, to: link.path } : {};
                            return (
                                <Button
                                    key={link.key}
                                    variant="ghost"
                                    onClick={link.path ? () => handleNavClick(link.path as string) : undefined}
                                    onMouseEnter={() => {
                                        setHoveredNavKey(link.key);
                                        if (link.path) prefetchRoute(link.path);
                                    }}
                                    onFocus={() => { if (link.path) prefetchRoute(link.path); }}
                                    icon={activePage === link.key ? link.icon : <span className="text-slate-400">{link.icon}</span>}
                                    className={classNames(
                                        'relative !px-2.5 2xl:!px-3 text-sm font-medium transition-all duration-200 focus:!ring-0 focus:!ring-offset-0',
                                        activePage === link.key
                                            ? 'text-white font-semibold hover:bg-transparent'
                                            : 'text-slate-300 hover:text-white hover:bg-slate-700/60'
                                    )}
                                    {...linkProps}
                                >
                                    {link.name}
                                    {activePage === link.key && (
                                        <span
                                            aria-hidden="true"
                                            className="absolute -bottom-3 left-2 right-2 h-0.5 rounded-full bg-blue-500"
                                        />
                                    )}
                                </Button>
                            );
                        })}
                    </div>

                    {/* Divider */}
                    <div className="h-6 w-px bg-slate-700/60" />

                    <Button
                        variant="ghost"
                        onMouseEnter={() => scheduleMegaMenuOpen()}
                        onClick={() => {
                            openMegaMenu();
                            setSearchFocusToken((token) => token + 1);
                        }}
                        icon={<span className="text-slate-400"><Icons.Search /></span>}
                        aria-label="Search"
                        className="!px-2 text-sm font-medium transition-all duration-200 text-slate-300 hover:text-white hover:bg-slate-700/60 focus:!ring-0 focus:!ring-offset-0"
                    >
                        Search
                        <span className="ml-2 2xl:ml-2.5 whitespace-nowrap font-mono text-[11px] text-slate-500" style={{ letterSpacing: '0.02em' }}>
                            {shortcutKeyLabel()}
                        </span>
                    </Button>
                    </div>

                    {isCloudMode() && (
                        <button
                            type="button"
                            onClick={() => setShowEnterprise(true)}
                            className="whitespace-nowrap px-2 py-1.5 2xl:px-3 2xl:py-2 rounded-lg border text-xs font-semibold transition-colors bg-violet-900/25 border-violet-500/40 text-violet-100 hover:bg-violet-900/40"
                        >
                            Get Enterprise
                        </button>
                    )}

                    <NotificationBell />

                    <BillingChip />

                    {/* Organization Selector */}
                    <OrganizationSelector
                        position="navbar"
                        size="sm"
                        className="ml-1 2xl:ml-2"
                    />

                    {/* Account menu (profile, password, API keys, sign out) */}
                    <AccountMenu onLogout={onLogout} className="ml-2" />
                </div>
            </div>

            {/* Mobile menu dropdown */}
            {isOpen && (
                <div className="md:hidden px-4 py-3 space-y-2 bg-slate-800/95 border-t border-slate-700/60 backdrop-blur-sm">
                    {/* Mobile Organization Selector */}
                    <div className="mb-3">
                        <OrganizationSelector
                            position="sidebar"
                            size="sm"
                        />
                    </div>
                    <div className="mb-3">
                        <BillingChip />
                    </div>
                    <div className="mb-3">
                        <NotificationBell />
                    </div>
                    {isCloudMode() && (
                        <Button
                            variant="ghost"
                            onClick={() => { setShowEnterprise(true); setIsOpen(false); }}
                            className="w-full justify-start text-sm font-medium text-violet-200 hover:bg-violet-900/30"
                        >
                            Get Enterprise
                        </Button>
                    )}

                    {navLinks.map(link => (
                        <Button
                            key={link.key}
                            variant={activePage === link.key ? 'primary' : 'ghost'}
                            onClick={() => handleNavClick(link.path || '/git')}
                            icon={link.icon}
                            className={classNames(
                                'w-full justify-start text-sm font-medium',
                                activePage === link.key
                                    ? 'bg-blue-600 text-white'
                                    : 'text-slate-300 hover:text-white hover:bg-slate-700/60'
                            )}
                            iconPosition="left"
                            as={Link}
                            to={link.path || '/git'}
                        >
                            {link.name}
                        </Button>
                    ))}

                    {/* Mobile account menu (profile, password, API keys, sign out) */}
                    <div className="mb-3">
                        <AccountMenu onLogout={onLogout} />
                    </div>
                </div>
            )}

            <EnterpriseModal show={showEnterprise} onClose={() => setShowEnterprise(false)} />

            <div ref={megaMenuPanelRef}>
                <NavMegaMenu
                    isOpen={isMegaMenuOpen}
                    onClose={() => setIsMegaMenuOpen(false)}
                    sections={filteredMegaMenuSections}
                    highlightKey={hoveredNavKey}
                    searchFocusToken={searchFocusToken}
                />
            </div>
        </nav>
    );
};
