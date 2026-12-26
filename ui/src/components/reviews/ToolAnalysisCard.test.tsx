import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import '@testing-library/jest-dom';
import { ToolAnalysisCard, ToolAccountingData } from './ToolAnalysisCard';

const sampleData: ToolAccountingData = {
  totalToolCredits: 13,
  toolsExecuted: 2,
  totalCommentsGenerated: 1,
  toolBreakdown: [
    { toolName: 'ruff', creditsUsed: 1, commentsGenerated: 1, status: 'completed' },
    { toolName: 'gitleaks', creditsUsed: 12, commentsGenerated: 0, status: 'clean' },
  ],
};

describe('ToolAnalysisCard configuration provenance', () => {
  it('shows Repository Settings and links each config inside the hover popover', () => {
    render(
      <MemoryRouter>
        <ToolAnalysisCard
          data={sampleData}
          isExpanded={true}
          hideSummary={true}
          repoContext={{
            repository: 'https://gitlab.com/Amazing-Stardom/painlessMesh',
            branch: 'test/all-tools',
            provider: 'gitlab',
          }}
          configSource={{
            sources: ['org', 'repo_ui', 'lrc_policy'],
            conflict_winner: 'repo_ui',
            repo_updated_at: '2026-11-29T12:00:00Z',
            lrc_updated_at: '2026-11-28T10:00:00Z',
            repo_matched: true,
            repository_id: 3237,
          }}
        />
      </MemoryRouter>,
    );

    expect(screen.queryByText('Active config')).not.toBeInTheDocument();
    expect(screen.queryByText('Org Settings')).not.toBeInTheDocument();
    const summaryRepoLink = screen.getByRole('link', { name: /Repository Settings/i });
    expect(summaryRepoLink).toHaveAttribute('href', '/explore/repositories/3237/settings#sast-tools');
    expect(screen.getByText(/latest updated at/i)).toBeInTheDocument();

    fireEvent.mouseEnter(screen.getByRole('button', { name: /Inspect config source details/i }));
    expect(screen.getByRole('dialog', { name: /Configuration source details/i })).toBeInTheDocument();
    expect(screen.getByText('Applied')).toBeInTheDocument();
    expect(screen.getByText('Overridden')).toBeInTheDocument();
    expect(screen.getByText('Base default')).toBeInTheDocument();

    const repoLinks = screen.getAllByRole('link', { name: /Repository Settings/i });
    expect(repoLinks).toHaveLength(2);
    repoLinks.forEach((link) => {
      expect(link).toHaveAttribute('href', '/explore/repositories/3237/settings#sast-tools');
    });

    const orgLink = screen.getByRole('link', { name: /Org Settings/i });
    expect(orgLink).toHaveAttribute('href', '/settings#sast-tools');

    const lrcLink = screen.getByRole('link', { name: /\.lrc\/policy\/sast\.toml/i });
    expect(lrcLink).toHaveAttribute(
      'href',
      'https://gitlab.com/Amazing-Stardom/painlessMesh/-/blob/test/all-tools/.lrc/policy/sast.toml',
    );
  });

  it('shows .lrc/policy/sast.toml with timestamp when it applies without Repository Settings', () => {
    render(
      <MemoryRouter>
        <ToolAnalysisCard
          data={{ totalToolCredits: 0, toolsExecuted: 0, totalCommentsGenerated: 0, toolBreakdown: [] }}
          isExpanded={true}
          hideSummary={true}
          configSource={{
            sources: ['org', 'lrc_policy'],
            lrc_updated_at: '2026-11-28T10:00:00Z',
          }}
        />
      </MemoryRouter>,
    );

    expect(screen.getByText('.lrc/policy/sast.toml')).toBeInTheDocument();
    expect(screen.getByText(/latest updated at/i)).toBeInTheDocument();
    expect(screen.getByText(/No static analysis tools matched this diff/i)).toBeInTheDocument();
  });

  it('shows Org Settings when only org defaults apply', () => {
    render(
      <MemoryRouter>
        <ToolAnalysisCard
          data={sampleData}
          isExpanded={true}
          hideSummary={true}
          configSource={{
            sources: ['org'],
          }}
        />
      </MemoryRouter>,
    );

    expect(screen.getByText('Org Settings')).toBeInTheDocument();
    expect(screen.queryByText(/latest updated at/i)).not.toBeInTheDocument();
  });
});
