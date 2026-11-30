import React, { useEffect, useMemo, useState } from 'react';
import ReactECharts from 'echarts-for-react/lib/core';
import { Link } from 'react-router-dom';
import { Button, Icons } from '../../components/UIPrimitives';
import { LIVEREVIEW_ECHARTS_THEME, ECHARTS_ANIMATION_DEFAULTS, LR_ECHARTS_CORE } from '../../components/Dashboard/widgets/echartsTheme';
import { useChartResize } from '../../components/Dashboard/widgets/useChartResize';
import { useOrgContext } from '../../hooks/useOrgContext';
import { getSentrySignalsReport, SentrySignalsReportData } from '../../api/sentryIntegration';

// Page shell copied from OnboardingReport.tsx's header/loading-state conventions. The body is a
// dedicated echarts option rather than reusing TrendAreaChart.tsx - deliberate deviation, noted
// in the implementation report: TrendAreaChart is tightly coupled to FilledTrendRow's
// {bucket,count,review_count} shape (two trend lines sharing one axis), which doesn't fit this
// page's semantics (a daily outcome-count bar plus discrete model-retrain events annotated with
// sample count + holdout AUC delta, which wants markPoints, not a second line on the same axis).
// It's still built from the same useChartResize/LR_ECHARTS_CORE/LIVEREVIEW_ECHARTS_THEME/
// ECHARTS_ANIMATION_DEFAULTS building blocks as every other chart in this app.
const SentrySignalsReport: React.FC = () => {
  const { currentOrg } = useOrgContext();
  const { containerRef, chartRef } = useChartResize();
  const [data, setData] = useState<SentrySignalsReportData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!currentOrg) return;
    setLoading(true);
    setError('');
    getSentrySignalsReport(currentOrg.id)
      .then(setData)
      .catch((e: any) => setError(e?.message || 'Failed to load the Sentry signals report'))
      .finally(() => setLoading(false));
  }, [currentOrg?.id]);

  // Defensive against a null outcomes/model_events array - a Go nil slice with no rows
  // marshals to JSON `null`, not `[]`, so this must not assume the API always sends an array.
  const outcomesData = data?.outcomes || [];
  const modelEventsData = data?.model_events || [];
  const hasData = outcomesData.length > 0 || modelEventsData.length > 0;

  const option = useMemo(() => {
    if (!data) return null;
    const dates = Array.from(new Set([
      ...outcomesData.map((o) => o.date),
      ...modelEventsData.map((m) => m.date),
    ])).sort();
    const outcomeByDate = new Map(outcomesData.map((o) => [o.date, o.count]));
    const eventByDate = new Map(modelEventsData.map((m) => [m.date, m]));

    return {
      ...ECHARTS_ANIMATION_DEFAULTS,
      grid: { left: 48, right: 24, top: 24, bottom: 48, containLabel: true },
      tooltip: {
        trigger: 'axis',
        formatter: (params: any[]) => {
          const p = params[0];
          const date = p.axisValue as string;
          const event = eventByDate.get(date);
          let html = `${date}<br/>Sentry outcomes: <b>${p.value ?? 0}</b>`;
          if (event) {
            html += `<br/>Model retrain (${event.update_kind}): <b>${event.training_samples}</b> samples, holdout AUC <b>${event.holdout_auc.toFixed(3)}</b>`;
          }
          return html;
        },
      },
      xAxis: { type: 'category', data: dates, axisLabel: { color: '#94A3B8' } },
      yAxis: { type: 'value', axisLabel: { color: '#94A3B8' } },
      series: [
        {
          name: 'Sentry outcomes',
          type: 'bar',
          data: dates.map((d) => outcomeByDate.get(d) ?? 0),
          itemStyle: { color: '#3b82f6', borderRadius: [2, 2, 0, 0] },
          markPoint: {
            symbol: 'pin',
            symbolSize: 36,
            itemStyle: { color: '#22c55e' },
            label: { formatter: () => 'Retrain', color: '#0f172a', fontSize: 9, fontWeight: 'bold' },
            data: modelEventsData.map((m) => ({
              name: m.update_kind,
              coord: [m.date, outcomeByDate.get(m.date) ?? 0],
              value: `${m.training_samples} samples, AUC ${m.holdout_auc.toFixed(3)}`,
            })),
          },
        },
      ],
    };
  }, [data]);

  return (
    <div className="min-h-screen bg-slate-950 text-slate-200">
      <div className="border-b border-slate-800 bg-slate-900/80 backdrop-blur-sm sticky top-0 z-10">
        <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-4">
          <div className="flex items-center justify-between">
            <div>
              <h1 className="text-2xl font-bold text-slate-100">Sentry Signals Report</h1>
              <p className="text-sm text-slate-400 mt-1">
                {currentOrg?.name || 'Your organization'} &middot; production-outcome counts and risk-model retrain events
              </p>
            </div>
            <Button as={Link} to="/settings?section=integrations#integrations" variant="outline" size="sm" icon={<Icons.Settings />}>
              Manage Sentry connection
            </Button>
          </div>
        </div>
      </div>

      <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-6 space-y-6">
        {error && (
          <div className="px-4 py-3 rounded-lg bg-red-900/20 border border-red-700/30 text-red-300 text-sm">
            {error}
          </div>
        )}

        {loading ? (
          <div className="flex items-center justify-center py-24">
            <div className="animate-spin w-6 h-6 border-2 border-blue-500 border-t-transparent rounded-full" />
          </div>
        ) : !hasData ? (
          <div className="flex flex-col items-center justify-center py-24 text-center">
            <div className="w-16 h-16 rounded-full bg-slate-800 flex items-center justify-center mb-6">
              <Icons.EmptyState />
            </div>
            <h2 className="text-xl font-semibold text-slate-100 mb-2">No Sentry data yet</h2>
            <p className="text-slate-400 max-w-md">
              Connect Sentry and map a repository to a project under{' '}
              <Link to="/settings?section=integrations#integrations" className="text-blue-400 hover:text-blue-300 underline">
                Settings → Integrations
              </Link>{' '}
              to start seeing production outcomes here.
            </p>
          </div>
        ) : (
          <div className="rounded-lg border border-slate-800 bg-slate-900/50 p-4">
            <h2 className="text-sm font-medium text-slate-100 mb-1">Outcomes vs. model retraining</h2>
            <p className="text-xs text-slate-500 mb-3">
              Daily count of PRs with a Sentry-derived outcome (revert / incident / confirmed-safe), with each risk-model
              retrain event marked - hover a marker for sample count and holdout AUC.
            </p>
            <div className="w-full" style={{ height: 360 }}>
              <div ref={containerRef} className="w-full h-full">
                <ReactECharts
                  ref={chartRef}
                  echarts={LR_ECHARTS_CORE}
                  option={option}
                  theme={LIVEREVIEW_ECHARTS_THEME}
                  style={{ height: '100%', width: '100%' }}
                  notMerge
                />
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};

export default SentrySignalsReport;
