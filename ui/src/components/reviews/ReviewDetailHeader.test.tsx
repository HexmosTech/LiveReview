import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import '@testing-library/jest-dom';
import { ReviewDetailHeader } from './ReviewDetailHeader';
import { SentrySignalsArtifact, NewRelicSignalsArtifact, DatadogSignalsArtifact } from './ProductionSignals';
import { Review } from '../../types/reviews';

jest.mock('../../hooks/useOrgContext', () => ({
  useOrgContext: () => ({
    isSuperAdmin: false,
    currentOrg: { id: 1, role: 'member' },
  }),
}));

const sampleReview: Review = {
  id: 101,
  repository: 'HexmosTech/LiveReview',
  branch: 'feat/signals-tab',
  status: 'completed',
  triggerType: 'pr',
  provider: 'github',
  userEmail: 'dev@hexmos.com',
  createdAt: '2026-12-06T15:00:00Z',
  orgId: 1,
};

const sampleToolAccounting = {
  totalToolCredits: 5,
  toolsExecuted: 2,
  totalCommentsGenerated: 3,
  toolBreakdown: [
    { toolName: 'gitleaks', creditsUsed: 2, commentsGenerated: 2, status: 'completed' },
    { toolName: 'semgrep', creditsUsed: 3, commentsGenerated: 1, status: 'completed' },
  ],
};

const sampleProductionSignals: {
  sentry: SentrySignalsArtifact;
  newrelic: NewRelicSignalsArtifact;
  datadog: DatadogSignalsArtifact;
} = {
  sentry: {
    matches: [{ file_path: 'src/auth.ts', error_count: 12, blast_radius: 75 }],
  },
  newrelic: {
    matches: [{ file_path: 'src/orders.ts', signal_type: 'p95_latency_ms', value: 320, event_count: 5 }],
  },
  datadog: {
    matches: [
      {
        file_path: 'src/auth.ts',
        service_name: 'auth-service',
        signal_type: 'datadog_error_count',
        value: 8,
        event_count: 8,
        correlation_level: 'file',
      },
    ],
    service_signals: [],
  },
};

describe('ReviewDetailHeader drawer tabs', () => {
  it('gives Production signals its own mutually-exclusive toggle separate from Details and SAST Tools', () => {
    render(
      <MemoryRouter>
        <ReviewDetailHeader
          review={sampleReview}
          summary={null}
          events={[]}
          eventSeverityCounts={{ high: 1, medium: 2, low: 3 }}
          risk={{ kind: 'unavailable', value: 'Not available', tone: 'text-slate-400', text: 'None', scores: [], top: 0 }}
          policyApproved={null}
          sentrySignalsCount={1}
          newrelicSignalsCount={1}
          datadogSignalsCount={1}
          datadogServiceSignalsCount={0}
          commits={[]}
          commitsLoaded={true}
          githubBaseUrl={null}
          showToolsDropdown={true}
          effectiveToolAccounting={sampleToolAccounting}
          onViewAllEvents={jest.fn()}
          initialProductionSignals={sampleProductionSignals}
        />
      </MemoryRouter>
    );

    const detailsToggle = screen.getByRole('button', { name: 'Toggle review details' });
    const signalsToggle = screen.getByRole('button', { name: 'Toggle production signals' });
    const toolsToggle = screen.getByRole('button', { name: 'Toggle SAST tools' });

    expect(detailsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(signalsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(toolsToggle).toHaveAttribute('aria-expanded', 'false');

    // Open Production signals -> only signals drawer renders
    fireEvent.click(signalsToggle);
    expect(signalsToggle).toHaveAttribute('aria-expanded', 'true');
    expect(detailsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(toolsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('src/orders.ts')).toBeInTheDocument();
    expect(screen.queryByText('Issues by severity')).not.toBeInTheDocument();

    // Switching to Details closes Production signals
    fireEvent.click(detailsToggle);
    expect(detailsToggle).toHaveAttribute('aria-expanded', 'true');
    expect(signalsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('Issues by severity')).toBeInTheDocument();
    expect(screen.queryByText('src/orders.ts')).not.toBeInTheDocument();

    // Switching to SAST tools closes Details
    fireEvent.click(toolsToggle);
    expect(toolsToggle).toHaveAttribute('aria-expanded', 'true');
    expect(detailsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Issues by severity')).not.toBeInTheDocument();
  });

  it('hides the Production signals toggle when all signal counts are zero', () => {
    render(
      <MemoryRouter>
        <ReviewDetailHeader
          review={sampleReview}
          summary={null}
          events={[]}
          eventSeverityCounts={{ high: 0, medium: 0, low: 0 }}
          risk={{ kind: 'unavailable', value: 'Not available', tone: 'text-slate-400', text: 'None', scores: [], top: 0 }}
          policyApproved={null}
          sentrySignalsCount={0}
          newrelicSignalsCount={0}
          datadogSignalsCount={0}
          datadogServiceSignalsCount={0}
          commits={[]}
          commitsLoaded={true}
          githubBaseUrl={null}
          showToolsDropdown={false}
          effectiveToolAccounting={null}
          onViewAllEvents={jest.fn()}
        />
      </MemoryRouter>
    );

    expect(screen.queryByRole('button', { name: 'Toggle production signals' })).not.toBeInTheDocument();
  });
});
