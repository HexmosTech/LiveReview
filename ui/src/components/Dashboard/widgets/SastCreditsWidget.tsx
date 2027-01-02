import React, { useMemo } from 'react';
import ReactECharts from 'echarts-for-react/lib/core';
import { useNavigate } from 'react-router-dom';
import { useDashboardQuery } from '../../../api/dashboard';
import { LIVEREVIEW_ECHARTS_THEME, ECHARTS_ANIMATION_DEFAULTS, LR_ECHARTS_CORE } from './echartsTheme';
import { useChartResize } from './useChartResize';
import { useDashboardPeriod } from './DashboardPeriod';
import { Button, EmptyState, Icons } from '../../UIPrimitives';
import { ChartSkeleton } from './ChartSkeleton';
import { useOrgContext } from '../../../hooks/useOrgContext';
import { isCloudMode } from '../../../utils/deploymentMode';
import {
    SAST_CREDITS_COLOR,
    escapeTooltipHtml,
    mergeSastToolRows,
    quotaBarColor,
    quotaStatusLabel,
} from './sastToolsShared';

export const SastCreditsWidget: React.FC = () => {
    const { containerRef, chartRef } = useChartResize();
    const navigate = useNavigate();
    const { isPaidPlan } = useOrgContext();
    const { period, label: periodLabel } = useDashboardPeriod();
    const { data, isLoading, isError, refetch } = useDashboardQuery();
    const canShow = isCloudMode() && Boolean(isPaidPlan);

    const sast = data?.sast_tools;
    const configuredTools = Array.isArray(sast?.tools) ? sast.tools : [];
    const creditsUsedMonth = Number(sast?.credits_used_month) || 0;
    const creditsLimitMonth = Number(sast?.credits_limit_month) || 0;
    const monthPct = creditsLimitMonth > 0
        ? Math.min(100, Math.round((creditsUsedMonth * 100) / creditsLimitMonth))
        : 0;
    const monthStatus = quotaStatusLabel(monthPct);
    const periodSummary = sast?.periods?.[period];
    const totalCredits = Number(periodSummary?.total_credits) || 0;

    const creditRows = useMemo(
        () =>
            mergeSastToolRows(sast?.tools ?? [], sast?.periods?.[period]?.tools ?? [])
                .filter((r) => r.credits > 0)
                .sort((a, b) => b.credits - a.credits || b.runs - a.runs || a.name.localeCompare(b.name)),
        [sast, period]
    );

    const option = useMemo(() => {
        const names = creditRows.map((r) => r.name);

        return {
            ...ECHARTS_ANIMATION_DEFAULTS,
            grid: {
                left: 108,
                right: 96,
                top: 10,
                bottom: 42,
                containLabel: false,
            },
            tooltip: {
                trigger: 'axis',
                axisPointer: { type: 'shadow', shadowStyle: { color: 'rgba(148, 163, 184, 0.08)' } },
                formatter: (params: Array<{ dataIndex?: number }>) => {
                    const idx = params?.[0]?.dataIndex ?? -1;
                    const row = creditRows[idx];
                    if (!row) return '';
                    const cat = row.category
                        ? `<div style="color:#94A3B8;font-size:11px;margin-bottom:4px">${escapeTooltipHtml(row.category)}</div>`
                        : '';
                    return [
                        `<div style="font-weight:600;color:#F8FAFC">${escapeTooltipHtml(row.name)}</div>`,
                        cat,
                        `<div>Credits: <b>${row.credits.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} credits</b></div>`,
                        `<div>Runs: <b>${row.runs.toLocaleString()}</b></div>`,
                    ].join('');
                },
            },
            xAxis: {
                type: 'value',
                name: 'Credits',
                nameLocation: 'middle',
                nameGap: 24,
                nameTextStyle: { color: '#64748B', fontSize: 10 },
                axisLabel: { color: '#94A3B8', fontSize: 11 },
                splitLine: { lineStyle: { color: '#334155', opacity: 0.4 } },
            },
            yAxis: {
                type: 'category',
                data: names,
                inverse: true,
                axisLine: { show: false },
                axisTick: { show: false },
                axisLabel: {
                    interval: 0,
                    margin: 8,
                    fontSize: 11,
                    color: '#CBD5E1',
                },
            },
            series: [
                {
                    name: 'Credits',
                    type: 'bar',
                    barMaxWidth: 14,
                    itemStyle: { color: SAST_CREDITS_COLOR, borderRadius: [0, 3, 3, 0] },
                    label: {
                        show: true,
                        position: 'right',
                        color: '#C4B5FD',
                        fontSize: 11,
                        formatter: (p: { value: number }) => (p.value > 0 ? `${p.value.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} credits` : ''),
                    },
                    data: creditRows.map((r) => Number(r.credits.toFixed(1))),
                },
            ],
        };
    }, [creditRows]);

    const onEvents = useMemo(
        () => ({
            click: () => navigate('/settings#sast-tools'),
        }),
        [navigate]
    );

    if (!canShow) {
        return null;
    }

    if (isLoading) {
        return <ChartSkeleton />;
    }

    if (isError) {
        return (
            <EmptyState
                className="h-full py-4"
                icon={<Icons.Error />}
                title="Could not load SAST credits"
                description="Unable to fetch SAST credit consumption."
                action={
                    <Button variant="outline" size="sm" onClick={() => void refetch()}>
                        Retry
                    </Button>
                }
            />
        );
    }

    if (creditRows.length === 0 && creditsLimitMonth === 0) {
        return (
            <EmptyState
                className="h-full py-4"
                icon={<Icons.EmptyState />}
                title="No SAST credits used"
                description="Credit consumption by SAST tool will appear here once paid SAST checks run."
                action={
                    <Button variant="outline" size="sm" onClick={() => navigate('/settings#sast-tools')}>
                        Configure SAST Tools
                    </Button>
                }
            />
        );
    }

    return (
        <div className="h-full flex flex-col gap-2 text-xs font-sans">
            <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-700/60 shrink-0">
                <p className="text-xs text-slate-300 tabular-nums">
                    <span className="font-semibold text-white">
                        {totalCredits.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} credits
                    </span>{' '}
                    · {periodLabel}
                </p>
                <Button
                    variant="ghost"
                    size="sm"
                    className="text-xs text-blue-400 hover:text-blue-300"
                    onClick={() => navigate('/settings#sast-tools')}
                >
                    Configure →
                </Button>
            </div>

            {creditsLimitMonth > 0 && (
                <div className="shrink-0 flex items-center gap-2 pt-1 pb-2 border-b border-slate-700/60">
                    <span className="w-[100px] shrink-0 text-right text-[11px] text-slate-400">
                        Monthly balance
                    </span>
                    <div className="flex-1 min-w-0 space-y-1">
                        <div className="text-[11px] text-slate-200 font-medium tabular-nums">
                            {creditsUsedMonth.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} / {creditsLimitMonth.toLocaleString()} credits
                        </div>
                        <div className="h-2 rounded-full bg-slate-700/60 overflow-hidden">
                            <div
                                className={`h-full rounded-full transition-all ${quotaBarColor(monthPct, '')}`}
                                style={{
                                    width: `${monthPct}%`,
                                    backgroundColor: monthPct < 90 ? SAST_CREDITS_COLOR : undefined,
                                }}
                            />
                        </div>
                    </div>
                    <span
                        className={`w-[88px] shrink-0 text-[11px] tabular-nums self-end leading-none pb-0.5 ${
                            monthPct >= 100 ? 'text-red-300' : monthPct >= 90 ? 'text-amber-300' : 'text-slate-300'
                        }`}
                    >
                        {monthPct}%{monthStatus ? ` · ${monthStatus}` : ''}
                    </span>
                </div>
            )}

            {creditRows.length === 0 ? (
                <div className="flex-1 flex items-center justify-center text-slate-400 text-xs">
                    No tool credits consumed in this period.
                </div>
            ) : (
                <div ref={containerRef} className="flex-1 min-h-0 w-full cursor-pointer">
                    <ReactECharts
                        ref={chartRef}
                        echarts={LR_ECHARTS_CORE}
                        option={option}
                        theme={LIVEREVIEW_ECHARTS_THEME}
                        style={{ height: '100%', width: '100%' }}
                        onEvents={onEvents}
                        notMerge
                    />
                </div>
            )}
        </div>
    );
};
