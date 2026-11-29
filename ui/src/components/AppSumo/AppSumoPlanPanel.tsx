import React from 'react';
import { useNavigate } from 'react-router-dom';
import { Button, Icons } from '../UIPrimitives';
import { useOrgContext } from '../../hooks/useOrgContext';
import { appSumoTierLabel, formatLOC, useAppSumoOrgLicenseQuery } from '../../api/appsumo';

// The Subscription page for an org on an AppSumo lifetime tier. AppSumo owns this plan: no Razorpay
// actions (cancel, renew, seats, currency, upgrade/downgrade checkout) and no expiry date are shown.
// Upgrades happen on AppSumo, through the license's change-plan link.
//
// Two separate limits apply, and every review counts against both:
//   - the tier's monthly reviewed-LOC cap (resets on the 1st), from /billing/status;
//   - the one-time free allowance on our model (never resets; afterwards reviews use the org's own
//     AI key), from /appsumo/license.
// Numbers are only shown once loaded: a missing response renders a loading or error state, never 0.

const chip = 'inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium';

export type AppSumoMonthlyUsage = { used: number; limit: number; resetAt?: string | null };

const pctOf = (used: number, total: number) => (total > 0 ? Math.min(100, Math.round((used * 100) / total)) : 0);

const formatResetDate = (iso?: string | null): string => {
    if (!iso) return '';
    const d = new Date(iso);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
};

const Meter: React.FC<{ label: string; right: string; pct: number; tone: 'blue' | 'amber' | 'green'; testId: string }> = ({ label, right, pct, tone, testId }) => (
    <div data-testid={testId}>
        <div className="flex justify-between text-xs text-slate-400">
            <span>{label}</span>
            <span className="text-slate-300">{right}</span>
        </div>
        <div className="mt-1 h-2 w-full rounded-full bg-slate-700 overflow-hidden">
            <div
                className={`h-full ${tone === 'amber' ? 'bg-amber-500' : tone === 'green' ? 'bg-green-500' : 'bg-blue-500'}`}
                style={{ width: `${pct}%` }}
            />
        </div>
    </div>
);

const MeterSkeleton: React.FC = () => (
    <div className="animate-pulse" data-testid="appsumo-meter-loading">
        <div className="flex justify-between">
            <div className="h-3 w-24 rounded bg-slate-700" />
            <div className="h-3 w-32 rounded bg-slate-700" />
        </div>
        <div className="mt-2 h-2 w-full rounded-full bg-slate-700" />
    </div>
);

const LoadError: React.FC<{ what: string; onRetry: () => void }> = ({ what, onRetry }) => (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-red-500/40 bg-red-900/20 px-3 py-2" data-testid="appsumo-load-error">
        <p className="text-sm text-red-300">Couldn't load {what}.</p>
        <Button size="sm" variant="ghost" onClick={onRetry}>
            Retry
        </Button>
    </div>
);

const AppSumoPlanPanel: React.FC<{
    planCode: string;
    usage: AppSumoMonthlyUsage | null;
    usageError?: string | null;
    onRetryUsage: () => void;
}> = ({ planCode, usage, usageError, onRetryUsage }) => {
    const navigate = useNavigate();
    const { currentOrgId } = useOrgContext();
    const { data: lic, isError: licError, refetch: refetchLic } = useAppSumoOrgLicenseQuery(true, currentOrgId);

    const monthPct = usage ? pctOf(usage.used, usage.limit) : 0;
    const resetDate = formatResetDate(usage?.resetAt);

    const allowance = lic?.appsumo_managed_loc_allowance ?? 0;
    const remaining = lic?.appsumo_managed_loc_remaining ?? 0;
    const allowanceUsed = Math.max(0, allowance - remaining);
    const allowanceUsedUp = Boolean(lic?.managed_allowance_granted) && remaining <= 0;

    return (
        <div className="space-y-6" data-testid="appsumo-plan-panel">
            <div className="bg-slate-800 border border-slate-700 rounded-lg p-6">
                <div className="flex flex-wrap items-center gap-3">
                    <h2 className="text-lg font-semibold text-white">{appSumoTierLabel(planCode) || 'AppSumo plan'}</h2>
                    <span className={`${chip} bg-green-900/20 text-green-300`}>Lifetime</span>
                    <span className={`${chip} bg-blue-900/20 text-blue-300`}>Unlimited users</span>
                </div>
                {usage ? (
                    <p className="mt-2 text-sm text-slate-300">
                        {formatLOC(usage.limit)} reviewed LOC per month, reset at the start of each calendar month.
                    </p>
                ) : null}

                <div className="mt-5">
                    {usage ? (
                        <Meter
                            testId="appsumo-monthly-meter"
                            label={resetDate ? `This month · resets ${resetDate}` : 'This month'}
                            right={`${usage.used.toLocaleString()} / ${usage.limit.toLocaleString()} LOC (${monthPct}%)`}
                            pct={monthPct}
                            tone={monthPct >= 90 ? 'amber' : 'blue'}
                        />
                    ) : usageError ? (
                        <LoadError what="this month's usage" onRetry={onRetryUsage} />
                    ) : (
                        <MeterSkeleton />
                    )}
                </div>

                <div className="mt-6 flex flex-wrap gap-3">
                    {lic?.change_plan_url ? (
                        <Button variant="primary" onClick={() => window.open(lic.change_plan_url, '_blank', 'noopener,noreferrer')}>
                            Change tier on AppSumo
                        </Button>
                    ) : (
                        <p className="text-sm text-slate-400">To change your tier, open your purchase on AppSumo.</p>
                    )}
                </div>
            </div>

            <div className="bg-slate-800 border border-slate-700 rounded-lg p-6">
                <div className="flex flex-wrap items-center gap-3">
                    <h3 className="text-sm font-semibold text-white">Free AI allowance</h3>
                    {lic?.managed_allowance_granted ? (
                        <span className={`${chip} ${allowanceUsedUp ? 'bg-amber-900/20 text-amber-300' : 'bg-blue-900/20 text-blue-300'}`}>
                            {allowanceUsedUp ? 'Used up' : 'One-time'}
                        </span>
                    ) : null}
                </div>

                <div className="mt-4">
                    {lic ? (
                        lic.managed_allowance_granted ? (
                            <>
                                <Meter
                                    testId="appsumo-allowance-meter"
                                    label="Used on our model"
                                    right={`${remaining.toLocaleString()} of ${allowance.toLocaleString()} LOC left`}
                                    pct={pctOf(allowanceUsed, allowance)}
                                    tone={allowanceUsedUp ? 'amber' : 'green'}
                                />
                                <p className="mt-3 text-sm text-slate-300">
                                    {allowanceUsedUp
                                        ? 'Your free allowance is used up. Reviews now run on your own AI key.'
                                        : "Reviews run on our model until this is used. It doesn't reset. After that, reviews use your own AI key. If you add a key now, it is used first."}
                                </p>
                            </>
                        ) : (
                            <p className="text-sm text-slate-300">Reviews use your own AI key.</p>
                        )
                    ) : licError ? (
                        <LoadError what="your AI allowance" onRetry={() => void refetchLic()} />
                    ) : (
                        <MeterSkeleton />
                    )}
                </div>

                <Button className="mt-3" size="sm" variant="ghost" icon={<Icons.AI />} onClick={() => navigate('/ai')}>
                    Manage AI keys
                </Button>
            </div>
        </div>
    );
};

export default AppSumoPlanPanel;
