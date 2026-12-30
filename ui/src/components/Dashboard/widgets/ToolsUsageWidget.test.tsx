import React from 'react';
import { render, screen, fireEvent, renderHook, act } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter } from 'react-router-dom';
import { ToolsUsageWidget } from './ToolsUsageWidget';
import { SastCreditsWidget } from './SastCreditsWidget';
import { LocQuotaWidget } from './LocQuotaWidget';
import { UsageShareDonut } from './UsageShareDonut';
import { useDashboardLayout } from './useDashboardLayout';
import { useDashboardQuery } from '../../../api/dashboard';
import { useBillingStatusQuery, useQuotaStatusQuery } from '../../../api/billing';
import { useDashboardPeriod } from './DashboardPeriod';
import { usePeople } from './PeopleData';
import { useOrgContext } from '../../../hooks/useOrgContext';
import { isCloudMode } from '../../../utils/deploymentMode';

let lastChartOption: any = null;
jest.mock('echarts-for-react/lib/core', () => {
  return function MockReactECharts(props: any) {
    lastChartOption = props.option;
    return <div data-testid="dashboard-echarts" />;
  };
});

jest.mock('./echartsTheme', () => ({
  LIVEREVIEW_ECHARTS_THEME: 'test-theme',
  ECHARTS_ANIMATION_DEFAULTS: {},
  LR_ECHARTS_CORE: {},
}));

jest.mock('./useChartResize', () => ({
  useChartResize: (): { containerRef: { current: null }; chartRef: { current: null } } => ({
    containerRef: { current: null },
    chartRef: { current: null },
  }),
}));

jest.mock('../../../api/dashboard', () => ({
  ...jest.requireActual('../../../api/dashboard'),
  useDashboardQuery: jest.fn(),
}));

jest.mock('../../../api/billing', () => ({
  ...jest.requireActual('../../../api/billing'),
  useBillingStatusQuery: jest.fn(),
  useQuotaStatusQuery: jest.fn(),
}));

jest.mock('./DashboardPeriod', () => ({
  useDashboardPeriod: jest.fn(() => ({ period: 'week', setPeriod: jest.fn() })),
}));

jest.mock('./PeopleData', () => ({
  ...jest.requireActual('./PeopleData'),
  usePeople: jest.fn(),
}));

jest.mock('../../../hooks/useOrgContext', () => ({
  useOrgContext: jest.fn(),
}));

jest.mock('../../../utils/deploymentMode', () => ({
  isCloudMode: jest.fn(() => true),
}));

const mockNavigate = jest.fn();
jest.mock('react-router-dom', () => ({
  ...jest.requireActual('react-router-dom'),
  useNavigate: () => mockNavigate,
}));

const mockUseDashboardQuery = useDashboardQuery as jest.Mock;
const mockUseBillingStatusQuery = useBillingStatusQuery as jest.Mock;
const mockUseQuotaStatusQuery = useQuotaStatusQuery as jest.Mock;
const mockUseDashboardPeriod = useDashboardPeriod as jest.Mock;
const mockUsePeople = usePeople as jest.Mock;
const mockUseOrgContext = useOrgContext as jest.Mock;
const mockIsCloudMode = isCloudMode as jest.Mock;

describe('Separated Dashboard Activity vs Quota/Credits widgets', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    lastChartOption = null;
    localStorage.clear();
    mockIsCloudMode.mockReturnValue(true);
    mockUseOrgContext.mockReturnValue({
      currentOrg: { id: 10, name: 'Paid Org' },
      isPaidPlan: true,
    });
    mockUseDashboardPeriod.mockReturnValue({ period: 'week', label: 'This Week', setPeriod: jest.fn() });
    mockUseBillingStatusQuery.mockReturnValue({
      isLoading: false,
      isError: false,
      refetch: jest.fn(),
      data: {
        billing: { current_plan_code: 'team_32usd', loc_used_month: 460000 },
        available_plans: [{ plan_code: 'team_32usd', monthly_loc_limit: 500000 }],
      },
    });
    mockUseQuotaStatusQuery.mockReturnValue({
      isLoading: false,
      data: { envelope: { usage_pct: 92, blocked: false } },
    });
  });

  it('ToolsUsageWidget shows actionable EmptyState when no runs exist', () => {
    mockUseDashboardQuery.mockReturnValue({
      isLoading: false,
      isError: false,
      refetch: jest.fn(),
      data: {
        sast_tools: {
          total_tools: 15,
          enabled_count: 0,
          total_multiplier: 0,
          credits_used_month: 0,
          credits_limit_month: 50000,
          tools: [{ id: 1, name: 'ruff', category: 'Code Quality', multiplier: 1.0, enabled: false }],
          periods: {
            day: { total_runs: 0, total_findings: 0, total_credits: 0, tools: [] },
            week: { total_runs: 0, total_findings: 0, total_credits: 0, tools: [] },
            month: { total_runs: 0, total_findings: 0, total_credits: 0, tools: [] },
            all: { total_runs: 0, total_findings: 0, total_credits: 0, tools: [] },
          },
        },
      },
    });

    render(
      <MemoryRouter>
        <ToolsUsageWidget />
      </MemoryRouter>
    );

    expect(screen.getByText('No SAST data available')).toBeInTheDocument();
    expect(screen.getByText(/15 SAST tools are available/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Configure SAST Tools' }));
    expect(mockNavigate).toHaveBeenCalledWith('/settings#sast-tools');
  });

  it('ToolsUsageWidget plots only Findings and summarizes clean tools without mixing Credits', () => {
    mockUseDashboardQuery.mockReturnValue({
      isLoading: false,
      isError: false,
      refetch: jest.fn(),
      data: {
        sast_tools: {
          total_tools: 15,
          enabled_count: 1,
          total_multiplier: 1.5,
          credits_used_month: 12,
          credits_limit_month: 50000,
          tools: [
            { id: 1, name: 'ruff', category: 'Code Quality', multiplier: 1.5, enabled: true },
            { id: 2, name: 'gitleaks', category: 'Secret Scanning', multiplier: 2.0, enabled: false },
            { id: 3, name: 'trivy', category: 'Dependency Vulnerabilities', multiplier: 1.0, enabled: false },
          ],
          periods: {
            day: { total_runs: 1, total_findings: 2, total_credits: 1.5, tools: [] },
            week: {
              total_runs: 6,
              total_findings: 9,
              total_credits: 19.0,
              tools: [
                { tool: 'ruff', category: 'Code Quality', runs: 3, findings: 7, credits: 5.0 },
                { tool: 'gitleaks', category: 'Secret Scanning', runs: 1, findings: 2, credits: 2.0 },
                { tool: 'trivy', category: 'Dependency Vulnerabilities', runs: 2, findings: 0, credits: 12.0 },
              ],
            },
            month: { total_runs: 6, total_findings: 9, total_credits: 19.0, tools: [] },
            all: { total_runs: 6, total_findings: 9, total_credits: 19.0, tools: [] },
          },
        },
      },
    });

    render(
      <MemoryRouter>
        <ToolsUsageWidget />
      </MemoryRouter>
    );

    expect(screen.getByTestId('dashboard-echarts')).toBeInTheDocument();
    expect(screen.getByText(/1 tool ran clean/)).toBeInTheDocument();
    expect(lastChartOption.series).toHaveLength(1);
    expect(lastChartOption.series[0].name).toBe('Findings');
    expect(lastChartOption.yAxis.data).toEqual(['ruff', 'gitleaks']);
    expect(lastChartOption.series[0].data).toEqual([7, 2]);
    const gitleaksTooltip = lastChartOption.tooltip.formatter([{ dataIndex: 1 }]);
    expect(gitleaksTooltip).not.toMatch(/\(Off\)|\(Enabled\)/);
  });

  it('ToolsUsageWidget handles missing data and renders nothing in self-hosted mode', () => {
    mockUseDashboardQuery.mockReturnValue({
      isLoading: false,
      isError: false,
      refetch: jest.fn(),
      data: { sast_tools: undefined },
    });

    const { rerender, container } = render(
      <MemoryRouter>
        <ToolsUsageWidget />
      </MemoryRouter>
    );

    expect(screen.getByText('No SAST data available')).toBeInTheDocument();
    mockIsCloudMode.mockReturnValue(false);
    rerender(
      <MemoryRouter>
        <ToolsUsageWidget />
      </MemoryRouter>
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('SastCreditsWidget plots only Credits and displays monthly balance separately', () => {
    mockUseDashboardQuery.mockReturnValue({
      isLoading: false,
      isError: false,
      refetch: jest.fn(),
      data: {
        sast_tools: {
          total_tools: 15,
          enabled_count: 1,
          total_multiplier: 1.5,
          credits_used_month: 250,
          credits_limit_month: 1000,
          tools: [
            { id: 1, name: 'trivy', category: 'Dependency Vulnerabilities', multiplier: 2.0, enabled: true },
            { id: 2, name: 'ruff', category: 'Code Quality', multiplier: 1.0, enabled: false },
          ],
          periods: {
            day: { total_runs: 1, total_findings: 0, total_credits: 5.0, tools: [] },
            week: {
              total_runs: 5,
              total_findings: 7,
              total_credits: 17.0,
              tools: [
                { tool: 'ruff', category: 'Code Quality', runs: 3, findings: 7, credits: 5.0 },
                { tool: 'trivy', category: 'Dependency Vulnerabilities', runs: 2, findings: 0, credits: 12.0 },
              ],
            },
            month: { total_runs: 5, total_findings: 7, total_credits: 17.0, tools: [] },
            all: { total_runs: 5, total_findings: 7, total_credits: 17.0, tools: [] },
          },
        },
      },
    });

    const { rerender, container } = render(
      <MemoryRouter>
        <SastCreditsWidget />
      </MemoryRouter>
    );

    expect(screen.getByText(/This Week/)).toBeInTheDocument();
    expect(screen.queryByText(/tier/)).not.toBeInTheDocument();
    expect(screen.getByText(/250.0 \/ 1,000 credits/)).toBeInTheDocument();
    expect(screen.getByText('25%')).toBeInTheDocument();
    const balanceFill = document.querySelector('[style*="width: 25%"]') as HTMLElement | null;
    expect(balanceFill).not.toBeNull();
    expect(balanceFill?.style.backgroundColor).toBe('rgb(124, 58, 237)');
    expect(lastChartOption.yAxis.axisLabel.interval).toBe(0);
    expect(lastChartOption.series).toHaveLength(1);
    expect(lastChartOption.series[0].name).toBe('Credits');
    expect(lastChartOption.yAxis.data).toEqual(['trivy', 'ruff']);
    expect(lastChartOption.series[0].data).toEqual([12, 5]);
    const ruffTooltip = lastChartOption.tooltip.formatter([{ dataIndex: 1 }]);
    expect(ruffTooltip).not.toMatch(/\(Off\)|\(Enabled\)/);

    mockIsCloudMode.mockReturnValue(false);
    rerender(
      <MemoryRouter>
        <SastCreditsWidget />
      </MemoryRouter>
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('LocQuotaWidget shows monthly LOC quota with remaining LOC and threshold text', () => {
    const { rerender, container } = render(
      <MemoryRouter>
        <LocQuotaWidget />
      </MemoryRouter>
    );

    expect(screen.getByText('460,000')).toBeInTheDocument();
    expect(screen.getByText(/500,000 LOC/)).toBeInTheDocument();
    expect(screen.getByText('Team (100k LOC)')).toBeInTheDocument();
    expect(screen.queryByText(/team_32usd|32 USD/)).not.toBeInTheDocument();
    expect(screen.getByText(/92% used/)).toBeInTheDocument();
    expect(screen.getByText(/Near limit/)).toBeInTheDocument();
    expect(screen.getByText('40,000 remaining')).toBeInTheDocument();

    mockIsCloudMode.mockReturnValue(false);
    rerender(
      <MemoryRouter>
        <LocQuotaWidget />
      </MemoryRouter>
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('UsageShareDonut labels contributor share explicitly as LOC', () => {
    mockUsePeople.mockReturnValue({
      loading: false,
      people: {
        contributors: {
          day: [],
          week: [
            { email: 'a@example.com', name: 'Alice Smith', reviews_given: 3, loc_reviewed: 1200 },
            { email: 'b@example.com', name: 'Bob Jones', reviews_given: 1, loc_reviewed: 400 },
          ],
          month: [],
          all: [],
        },
        contribution_calendar: [],
      },
    });

    render(
      <MemoryRouter>
        <UsageShareDonut />
      </MemoryRouter>
    );

    expect(lastChartOption.title.subtext).toBe('75% of LOC');
    expect(lastChartOption.tooltip.formatter({ name: 'Alice', value: 1200, percent: 75 })).toBe(
      'Alice: 1,200 LOC (75%)'
    );
  });

  it('useDashboardLayout gates SAST Findings + Credits on cloud+paid and LOC Quota on cloud', () => {
    localStorage.setItem(
      'lr_dashboard_layout_42',
      JSON.stringify({
        version: 2,
        widgetIds: ['coverage-gauge', 'tools-usage-widget'],
        layout: [
          { i: 'coverage-gauge', x: 0, y: 69, w: 4, h: 7, minW: 3, minH: 5 },
          { i: 'tools-usage-widget', x: 0, y: 68, w: 2, h: 1 },
        ],
      })
    );

    const { result, rerender } = renderHook(() => useDashboardLayout(42));

    const toolsLayout = result.current.layout.find((item) => item.i === 'tools-usage-widget');
    expect(toolsLayout?.w).toBe(12);
    expect(toolsLayout?.h).toBe(10);
    expect(result.current.activeWidgets.some((w) => w.id === 'sast-credits-widget')).toBe(true);
    expect(result.current.activeWidgets.some((w) => w.id === 'loc-quota-widget')).toBe(true);

    mockUseOrgContext.mockReturnValue({ currentOrg: { id: 11 }, isPaidPlan: false });
    rerender();
    expect(result.current.activeWidgets.some((w) => w.id === 'tools-usage-widget')).toBe(false);
    expect(result.current.activeWidgets.some((w) => w.id === 'sast-credits-widget')).toBe(false);
    expect(result.current.activeWidgets.some((w) => w.id === 'loc-quota-widget')).toBe(true);

    act(() => {
      result.current.handleLayoutChange([{ i: 'coverage-gauge', x: 0, y: 69, w: 4, h: 7 }]);
    });

    mockUseOrgContext.mockReturnValue({ currentOrg: { id: 10 }, isPaidPlan: true });
    rerender();
    expect(result.current.activeWidgets.some((w) => w.id === 'tools-usage-widget')).toBe(true);
    expect(result.current.activeWidgets.some((w) => w.id === 'sast-credits-widget')).toBe(true);
  });
});
