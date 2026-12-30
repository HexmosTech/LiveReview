import React from 'react';
import { useNavigate } from 'react-router-dom';
import { getPlanLabel, useBillingStatusQuery, useQuotaStatusQuery } from '../../../api/billing';
import { Button, EmptyState, Icons } from '../../UIPrimitives';
import { ChartSkeleton } from './ChartSkeleton';
import { isCloudMode } from '../../../utils/deploymentMode';
import { quotaBarColor, quotaStatusLabel } from './sastToolsShared';

type BillingStatusShape = {
    billing?: {
        current_plan_code?: string;
        loc_used_month?: number;
    };
    available_plans?: Array<{
        plan_code?: string;
        monthly_loc_limit?: number;
    }>;
};

type QuotaStatusShape = {
    envelope?: {
        usage_pct?: number;
        blocked?: boolean;
    };
};

export const LocQuotaWidget: React.FC = () => {
    const navigate = useNavigate();
    const isCloud = isCloudMode();
    const { data: billing, isLoading: billingLoading, isError: billingError, refetch } = useBillingStatusQuery<BillingStatusShape>({
        enabled: isCloud,
        refetchInterval: 60_000,
    });
    const { data: quota, isLoading: quotaLoading } = useQuotaStatusQuery<QuotaStatusShape>({
        enabled: isCloud,
        refetchInterval: 60_000,
    });

    if (!isCloud) {
        return null;
    }

    if (billingLoading || quotaLoading) {
        return <ChartSkeleton />;
    }

    if (billingError) {
        return (
            <EmptyState
                className="h-full py-4"
                icon={<Icons.Error />}
                title="Could not load LOC quota"
                description="Unable to fetch monthly billing quota."
                action={
                    <Button variant="outline" size="sm" onClick={() => void refetch()}>
                        Retry
                    </Button>
                }
            />
        );
    }

    const planCode = String(billing?.billing?.current_plan_code || '').trim();
    const plan = (billing?.available_plans || []).find((item) => item.plan_code === planCode);
    const locUsed = Number(billing?.billing?.loc_used_month || 0);
    const locLimit = Number(plan?.monthly_loc_limit || 0);
    const fallbackPct = locLimit > 0 ? Math.min(100, Math.round((locUsed * 100) / locLimit)) : 0;
    const rawPct = Math.max(0, Math.round(quota?.envelope?.usage_pct ?? fallbackPct));
    const barPct = Math.min(100, rawPct);
    const statusLabel = quota?.envelope?.blocked ? 'Limit reached' : quotaStatusLabel(rawPct);
    const remaining = locLimit > 0 ? Math.max(0, locLimit - locUsed) : null;

    if (!billing?.billing || locLimit <= 0) {
        return (
            <EmptyState
                className="h-full py-4"
                icon={<Icons.EmptyState />}
                title="No LOC quota configured"
                description="Monthly LOC quota usage will appear here once a plan limit is active."
            />
        );
    }

    return (
        <div className="flex flex-col gap-4 font-sans">
            <div className="space-y-1">
                <p className="text-[11px] uppercase tracking-wide text-slate-400">
                    Current billing month
                </p>
                <p className="text-3xl font-semibold text-white tabular-nums tracking-tight">
                    {locUsed.toLocaleString()}
                    <span className="text-sm font-normal text-slate-400 ml-1.5">
                        / {locLimit.toLocaleString()} LOC
                    </span>
                </p>
            </div>

            <div className="space-y-2">
                <div className="h-2.5 rounded-full bg-slate-700/60 overflow-hidden">
                    <div
                        className={`h-full rounded-full transition-all ${quotaBarColor(rawPct, 'bg-blue-500')}`}
                        style={{ width: `${barPct}%` }}
                    />
                </div>
                <div className="flex items-center justify-between text-xs tabular-nums">
                    <span className="text-slate-300">
                        {rawPct}% used
                        {statusLabel && (
                            <span className={rawPct >= 100 || quota?.envelope?.blocked ? 'text-red-300 ml-1.5' : 'text-amber-300 ml-1.5'}>
                                · {statusLabel}
                            </span>
                        )}
                    </span>
                    {remaining !== null && (
                        <span className="text-slate-400">
                            {remaining.toLocaleString()} remaining
                        </span>
                    )}
                </div>
            </div>

            <div className="flex items-center justify-between pt-2 border-t border-slate-700/60 text-xs">
                <span className="text-slate-400 truncate">
                    Plan: <span className="text-slate-200">{planCode ? getPlanLabel(planCode) : '—'}</span>
                </span>
                <Button
                    variant="ghost"
                    size="sm"
                    className="text-xs text-blue-400 hover:text-blue-300 shrink-0"
                    onClick={() => navigate('/settings-subscriptions-overview')}
                >
                    Manage plan →
                </Button>
            </div>
        </div>
    );
};
