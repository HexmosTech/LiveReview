import React, { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { StatCard, Icons } from '../../UIPrimitives';
import { useDashboardQuery } from '../../../api/dashboard';
import { getRiskModel } from '../../../api/riskPolicy';
import { ChartSkeleton } from './ChartSkeleton';

// Simple stat-row widget, same shape as AverageReviewsStat/SystemKpiRow (plain KPI tiles, no
// echarts needed). Reads sentry_signals_summary off the shared dashboard query, and separately
// fetches the risk model once locally for the current `sentry_signals` category multiplier -
// that override isn't part of the batched dashboard payload, so it's a second, cheap request.
export const ProductionSignalsWidget: React.FC = () => {
    const navigate = useNavigate();
    const { data, isLoading } = useDashboardQuery();
    const [categoryMultiplier, setCategoryMultiplier] = useState<number | null>(null);

    useEffect(() => {
        getRiskModel()
            .then((res) => setCategoryMultiplier(res.overrides?.['sentry_signals'] ?? null))
            .catch(() => setCategoryMultiplier(null));
    }, []);

    if (isLoading) {
        return <ChartSkeleton />;
    }

    // Zero/undefined-safe: renders an all-zero state rather than crashing when the summary is
    // absent (pre-backend-deploy, or the org never connected Sentry).
    const summary = data?.sentry_signals_summary;
    const issuesSynced = summary?.issues_synced ?? 0;
    const prsWithOutcome = summary?.prs_with_outcome_30d ?? 0;
    const multiplier = categoryMultiplier ?? summary?.category_multiplier ?? null;

    return (
        <div className="grid grid-cols-3 gap-3 h-full">
            <button type="button" onClick={() => navigate('/settings?section=integrations#integrations')} className="text-left h-full">
                <StatCard
                    title="Issues Synced"
                    value={issuesSynced.toLocaleString()}
                    description="From connected Sentry projects"
                    icon={<Icons.Reviews />}
                    className="h-full cursor-pointer"
                />
            </button>
            <button type="button" onClick={() => navigate('/reports/sentry-signals')} className="text-left h-full">
                <StatCard
                    title="PRs w/ Sentry Outcome"
                    value={prsWithOutcome.toLocaleString()}
                    description="Last 30 days"
                    icon={<Icons.Layers />}
                    className="h-full cursor-pointer"
                />
            </button>
            <StatCard
                title="Sentry Signals Weight"
                value={multiplier != null ? multiplier.toFixed(2) : '-'}
                description="Current risk-model category multiplier"
                icon={<Icons.Settings />}
                className="h-full"
            />
        </div>
    );
};
