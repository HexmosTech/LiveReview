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
    SAST_FINDINGS_COLOR,
    escapeTooltipHtml,
    mergeSastToolRows,
} from './sastToolsShared';

export const ToolsUsageWidget: React.FC = () => {
    const { containerRef, chartRef } = useChartResize();
    const navigate = useNavigate();
    const { isPaidPlan } = useOrgContext();
    const { period } = useDashboardPeriod();
    const { data, isLoading, isError, refetch } = useDashboardQuery();
    const canShow = isCloudMode() && Boolean(isPaidPlan);

    const sast = data?.sast_tools;
    const configuredTools = Array.isArray(sast?.tools) ? sast.tools : [];
    const totalTools = Number(sast?.total_tools) || configuredTools.length;
    const enabledCount = Number(sast?.enabled_count) || configuredTools.filter((t) => Boolean(t?.enabled)).length;
    const periodSummary = sast?.periods?.[period];
    const totalRuns = Number(periodSummary?.total_runs) || 0;
    const totalFindings = Number(periodSummary?.total_findings) || 0;

    const mergedRows = useMemo(
        () => mergeSastToolRows(sast?.tools ?? [], sast?.periods?.[period]?.tools ?? []),
        [sast, period]
    );

    const findingRows = useMemo(
        () =>
            mergedRows
                .filter((r) => r.findings > 0)
                .sort((a, b) => b.findings - a.findings || b.runs - a.runs || a.name.localeCompare(b.name)),
        [mergedRows]
    );

    const cleanRanCount = useMemo(
        () => mergedRows.filter((r) => r.runs > 0 && r.findings === 0).length,
        [mergedRows]
    );

    const option = useMemo(() => {
        const names = findingRows.map((r) => r.name);

        return {
            ...ECHARTS_ANIMATION_DEFAULTS,
            grid: {
                left: 8,
                right: 48,
                top: 12,
                bottom: 42,
                containLabel: true,
            },
            tooltip: {
                trigger: 'axis',
                axisPointer: { type: 'shadow', shadowStyle: { color: 'rgba(148, 163, 184, 0.08)' } },
                formatter: (params: Array<{ dataIndex?: number }>) => {
                    const idx = params?.[0]?.dataIndex ?? -1;
                    const row = findingRows[idx];
                    if (!row) return '';
                    const cat = row.category
                        ? `<div style="color:#94A3B8;font-size:11px;margin-bottom:4px">${escapeTooltipHtml(row.category)}</div>`
                        : '';
                    return [
                        `<div style="font-weight:600;color:#F8FAFC">${escapeTooltipHtml(row.name)}</div>`,
                        cat,
                        `<div>Findings: <b>${row.findings.toLocaleString()}</b></div>`,
                        `<div>Runs: <b>${row.runs.toLocaleString()}</b></div>`,
                    ].join('');
                },
            },
            xAxis: {
                type: 'value',
                name: 'Findings',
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
                    fontSize: 12,
                    color: '#CBD5E1',
                },
            },
            series: [
                {
                    name: 'Findings',
                    type: 'bar',
                    barMaxWidth: 18,
                    itemStyle: { color: SAST_FINDINGS_COLOR, borderRadius: [0, 3, 3, 0] },
                    label: {
                        show: true,
                        position: 'right',
                        color: '#CBD5E1',
                        fontSize: 11,
                        formatter: (p: { value: number }) => (p.value > 0 ? p.value.toLocaleString() : ''),
                    },
                    data: findingRows.map((r) => r.findings),
                },
            ],
        };
    }, [findingRows]);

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
                title="Could not load SAST findings"
                description="Unable to fetch SAST dashboard metrics."
                action={
                    <Button variant="outline" size="sm" onClick={() => void refetch()}>
                        Retry
                    </Button>
                }
            />
        );
    }

    if (findingRows.length === 0) {
        return (
            <EmptyState
                className="h-full py-4"
                icon={<Icons.EmptyState />}
                title={totalRuns > 0 ? 'No findings in this period' : 'No SAST data available'}
                description={
                    totalRuns > 0
                        ? `${totalRuns.toLocaleString()} ${totalRuns === 1 ? 'run' : 'runs'} completed with 0 findings across ${cleanRanCount} ${cleanRanCount === 1 ? 'tool' : 'tools'}.`
                        : totalTools === 0
                            ? 'No SAST tool data is available yet. Configure SAST tools in Settings to get started.'
                            : `${totalTools} SAST ${totalTools === 1 ? 'tool is' : 'tools are'} available. Configure SAST tools in Settings and run a review to see findings.`
                }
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
                    <span className="font-semibold text-white">{totalFindings.toLocaleString()}</span>{' '}
                    {totalFindings === 1 ? 'finding' : 'findings'} ·{' '}
                    <span className="text-slate-200">{totalRuns.toLocaleString()}</span> {totalRuns === 1 ? 'run' : 'runs'} ·{' '}
                    {enabledCount} of {totalTools} enabled
                    {cleanRanCount > 0 && (
                        <span className="text-slate-400">
                            {' '}· {cleanRanCount} {cleanRanCount === 1 ? 'tool' : 'tools'} ran clean
                        </span>
                    )}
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
        </div>
    );
};
