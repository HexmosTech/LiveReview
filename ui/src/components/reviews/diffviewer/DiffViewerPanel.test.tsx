// Component-level regression test for the "findings disappear mid-review" bug
// (see reviewStreamState.ts's shouldClearStreamedComments doc comment for the
// full root-cause writeup). Exercises the real DiffViewerPanel end-to-end
// against mocked API responses, with fake timers driving the 1s event-poll
// loop exactly as it runs in production.
import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter } from 'react-router-dom';
import DiffViewerPanel from './DiffViewerPanel';
import { getDiffReview, getReviewEvents } from '../../../api/reviews';
import { BlastRadiusReport, DiffReviewStatusResponse, ReviewEvent, ReviewEventsResponse } from '../../../types/reviews';

jest.mock('../../../api/reviews');
jest.mock('../../../api/githubApp', () => ({
  getGitHubAppInstallCheck: jest.fn(),
  startGitHubAppConnect: jest.fn(),
}));
jest.mock('../../../utils/redirectOverlay', () => ({ showRedirectOverlay: jest.fn() }));
jest.mock('../../../utils/notify', () => ({ notify: { success: jest.fn(), error: jest.fn() } }));

const mockGetDiffReview = getDiffReview as jest.Mock;
const mockGetReviewEvents = getReviewEvents as jest.Mock;

function renderPanel(reviewId = 1, blastReport?: BlastRadiusReport) {
  return render(
    <MemoryRouter>
      <DiffViewerPanel reviewId={reviewId} blastReport={blastReport} />
    </MemoryRouter>
  );
}

function inProgressResponse(): DiffReviewStatusResponse {
  return {
    status: 'in_progress',
    review_id: '1',
    files: [
      { file_path: 'a.go', hunks: [], comments: [] },
      { file_path: 'b.go', hunks: [], comments: [] },
    ],
  };
}

function batchEvent(id: number, filePath: string, count: number, startLine = 1): ReviewEvent {
  const comments = Array.from({ length: count }, (_, i) => ({
    FilePath: filePath,
    Line: startLine + i,
    Content: `finding ${filePath}:${startLine + i}`,
    Severity: 'warning',
  }));
  return {
    id,
    reviewId: 1,
    orgId: 1,
    time: new Date(2026, 0, 1, 0, 0, id).toISOString(),
    type: 'batch',
    batchId: `batch-${id}`,
    data: { status: 'completed', comments } as any,
  };
}

function eventsResponse(events: ReviewEvent[]): ReviewEventsResponse {
  return { events, meta: { reviewId: 1, count: events.length, limit: 1000 } };
}

async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

describe('DiffViewerPanel - findings streaming / disappearing-comments regression', () => {
  beforeEach(() => {
    jest.useFakeTimers({ legacyFakeTimers: false });
    jest.clearAllMocks();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('keeps all 8 streamed comments visible when the review ends "failed" with an empty result (the exact reported bug)', async () => {
    mockGetDiffReview.mockResolvedValueOnce(inProgressResponse());
    // First poll: 5 comments from a.go's batch. Second poll: 3 more from
    // b.go's batch, plus the terminal "failed" status - mirroring one bad
    // Gemini batch wiping review_result after other batches already streamed.
    mockGetReviewEvents
      .mockResolvedValueOnce(eventsResponse([batchEvent(1, 'a.go', 5)]))
      .mockResolvedValueOnce(
        eventsResponse([
          batchEvent(2, 'b.go', 3),
          { id: 3, reviewId: 1, orgId: 1, time: new Date(2026, 0, 1, 0, 0, 3).toISOString(), type: 'completion', data: { errorSummary: 'one batch failed' } },
        ])
      )
      .mockResolvedValue(eventsResponse([]));
    mockGetDiffReview.mockResolvedValueOnce({
      status: 'failed',
      review_id: '1',
      message: 'one batch failed',
      files: [
        { file_path: 'a.go', hunks: [], comments: [] },
        { file_path: 'b.go', hunks: [], comments: [] },
      ],
    });

    renderPanel();
    await flush();

    for (let i = 0; i < 3; i++) {
      await act(async () => { jest.advanceTimersByTime(1000); });
      await flush();
    }

    // The bug: all 8 comments must still be visible, not wiped to 0.
    await waitFor(() => expect(screen.getByText('— / 8')).toBeInTheDocument());
    expect(screen.getByText(/This review failed before finishing/)).toBeInTheDocument();
  });

  it('trusts the smaller final set on "completed" (legitimate backend dedup/cap is not padded back out by the stream)', async () => {
    mockGetDiffReview.mockResolvedValueOnce(inProgressResponse());
    mockGetReviewEvents
      .mockResolvedValueOnce(eventsResponse([batchEvent(1, 'a.go', 4)]))
      .mockResolvedValueOnce(
        eventsResponse([
          { id: 2, reviewId: 1, orgId: 1, time: new Date(2026, 0, 1, 0, 0, 2).toISOString(), type: 'completion', data: {} },
        ])
      )
      .mockResolvedValue(eventsResponse([]));
    // Final, authoritative result: AggregateAndCombineOutputs deduped down to 2.
    mockGetDiffReview.mockResolvedValueOnce({
      status: 'completed',
      review_id: '1',
      files: [
        { file_path: 'a.go', hunks: [], comments: [
          { file_path: 'a.go', line: 1, content: 'deduped finding 1' },
          { file_path: 'a.go', line: 2, content: 'deduped finding 2' },
        ] },
        { file_path: 'b.go', hunks: [], comments: [] },
      ],
    });

    renderPanel();
    await flush();

    for (let i = 0; i < 3; i++) {
      await act(async () => { jest.advanceTimersByTime(1000); });
      await flush();
    }

    await waitFor(() => expect(screen.getByText('— / 2')).toBeInTheDocument());
  });

  it('keeps showing streamed comments through a network error on every poll, instead of clearing or crashing', async () => {
    mockGetDiffReview.mockResolvedValueOnce(inProgressResponse());
    mockGetReviewEvents
      .mockResolvedValueOnce(eventsResponse([batchEvent(1, 'a.go', 3)]))
      .mockRejectedValue(new Error('network down'));

    renderPanel();
    await flush();
    await act(async () => { jest.advanceTimersByTime(1000); });
    await flush();
    expect(screen.getByText('— / 3')).toBeInTheDocument();

    for (let i = 0; i < 3; i++) {
      await act(async () => { jest.advanceTimersByTime(1000); });
      await flush();
    }
    // still 3 - the repeated poll failures neither cleared the stream nor crashed the component
    expect(screen.getByText('— / 3')).toBeInTheDocument();
  });

  it('does not duplicate comments when the same event page is effectively re-delivered (overlap window)', async () => {
    mockGetDiffReview.mockResolvedValueOnce(inProgressResponse());
    const firstBatch = batchEvent(1, 'a.go', 2);
    mockGetReviewEvents
      .mockResolvedValueOnce(eventsResponse([firstBatch]))
      // Same event id reappears (overlap window), nothing genuinely new.
      .mockResolvedValueOnce(eventsResponse([firstBatch]))
      .mockResolvedValue(eventsResponse([]));

    renderPanel();
    await flush();
    await act(async () => { jest.advanceTimersByTime(1000); });
    await flush();
    expect(screen.getByText('— / 2')).toBeInTheDocument();

    await act(async () => { jest.advanceTimersByTime(1000); });
    await flush();
    // Still 2, not 4 - extractNewEvents' seen-id set deduped the replay.
    expect(screen.getByText('— / 2')).toBeInTheDocument();
  });

  it('keeps a comment visible after blast-radius data arrives late and flips the view to the default risk-flat sort', async () => {
    // Two hunks on the same file with a gap between their line ranges
    // ([5,8) and [20,23)), and a comment sitting in that gap (line 12) -
    // this is the exact flattenFilesByRisk shape that used to drop a
    // comment the instant canSortByRisk flipped true (see blastRadius.ts).
    const hunkA = { old_start_line: 0, old_line_count: 0, new_start_line: 5, new_line_count: 3, content: '' };
    const hunkB = { old_start_line: 0, old_line_count: 0, new_start_line: 20, new_line_count: 3, content: '' };
    mockGetDiffReview.mockResolvedValueOnce({
      status: 'completed',
      review_id: '1',
      files: [
        {
          file_path: 'a.go',
          hunks: [hunkA, hunkB],
          comments: [{ file_path: 'a.go', line: 12, content: 'gap finding' }],
        },
      ],
    });
    mockGetReviewEvents.mockResolvedValue(eventsResponse([]));

    const { rerender } = renderPanel(1, undefined);
    await flush();

    // Before blast data arrives: canSortByRisk is false, plain per-file view.
    expect(screen.getByText('— / 1')).toBeInTheDocument();

    // Blast radius data lands late (server-side River job finishing after
    // the AI review), matching a hunk somewhere in the diff - flips
    // canSortByRisk true and switches to flattenFilesByRisk.
    const blastReport: BlastRadiusReport = {
      Project: 'p',
      GeneratedAt: 'now',
      Files: [
        {
          Path: 'a.go',
          Hunks: [
            {
              FilePath: 'a.go', Header: '@@', NewStart: 5, NewLines: 3,
              BlastRadiusRaw: 10, BlastRadiusNorm: 10, MaxBlastRadiusRaw: 100,
              ReviewPriorityRaw: 5, ReviewPriorityNorm: 5, MaxReviewPriorityRaw: 100,
              Combined: 20, HygieneMultiplier: 1, Weights: { BlastRadius: 0.6, ReviewPriority: 0.4 },
            },
          ],
        },
      ],
    };
    rerender(
      <MemoryRouter>
        <DiffViewerPanel reviewId={1} blastReport={blastReport} />
      </MemoryRouter>
    );
    await flush();

    // The gap comment must still be visible after the flatten transition.
    expect(screen.getByText('— / 1')).toBeInTheDocument();
  });
});

describe('DiffViewerPanel - failed review notice', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockGetReviewEvents.mockResolvedValue(eventsResponse([]));
  });

  function renderFailed(props: Partial<React.ComponentProps<typeof DiffViewerPanel>>) {
    return render(
      <MemoryRouter>
        <DiffViewerPanel reviewId={1} {...props} />
      </MemoryRouter>
    );
  }

  it('says the AI provider returned an error for the model, and links to the detail', async () => {
    mockGetDiffReview.mockResolvedValue({
      status: 'failed',
      review_id: '1',
      files: [{ file_path: 'a.go', hunks: [], comments: [] }],
    });
    const onViewFailureDetail = jest.fn();
    renderFailed({ providerIssue: { overloaded: true, modelLabel: 'gemini-4-hydrogen' }, onViewFailureDetail });

    expect(await screen.findByText('This review failed before finishing')).toBeInTheDocument();
    expect(screen.getByText(/The AI provider returned an error for gemini-4-hydrogen/)).toBeInTheDocument();
    expect(screen.queryByText(/traffic/)).not.toBeInTheDocument();
    expect(screen.queryByText('Configure AI providers')).not.toBeInTheDocument();
    expect(screen.queryByText(/finding\(s\)/)).not.toBeInTheDocument(); // nothing found, so nothing to count

    screen.getByText('Click here to view detail.').click();
    expect(onViewFailureDetail).toHaveBeenCalledTimes(1);
  });

  it('spots a provider error in the failure reason even without events', async () => {
    mockGetDiffReview.mockResolvedValue({
      status: 'failed',
      review_id: '1',
      message: 'googleapi: Error 503: This model is currently experiencing high demand',
      files: [],
    });
    renderFailed({});

    expect(await screen.findByText('This review failed')).toBeInTheDocument();
    expect(screen.getByText(/The AI provider returned an error for your AI model/)).toBeInTheDocument();
  });

  it('shows the failure reason for other failures', async () => {
    mockGetDiffReview.mockResolvedValue({
      status: 'failed',
      review_id: '1',
      message: 'failed to parse model output',
      files: [{ file_path: 'a.go', hunks: [], comments: [] }],
    });
    const onViewFailureDetail = jest.fn();
    renderFailed({ providerIssue: { overloaded: false, modelLabel: 'gemini-4-hydrogen' }, onViewFailureDetail });

    expect(await screen.findByText('This review failed before finishing')).toBeInTheDocument();
    expect(screen.getByText(/failed to parse model output/)).toBeInTheDocument();
    expect(screen.queryByText(/AI provider returned an error/)).not.toBeInTheDocument();
    screen.getByText('Click here to view detail.').click();
    expect(onViewFailureDetail).toHaveBeenCalledTimes(1);
  });
});

describe('DiffViewerPanel - delivery toggles, SAST batch toggle, and diff visibility', () => {
  beforeEach(() => {
    mockGetDiffReview.mockReset();
    mockGetReviewEvents.mockReset();
    mockGetReviewEvents.mockResolvedValue({ events: [] });
  });

  const sampleReview: DiffReviewStatusResponse = {
    status: 'completed',
    review_id: '20756',
    files: [
      {
        file_path: 'src/auth.py',
        hunks: [],
        comments: [
          { line: 1, content: 'AI posted issue', severity: 'warning', source: 'ai', delivery_status: 'posted' },
          { line: 2, content: 'Bandit withheld issue', severity: 'critical', tool_name: 'bandit', tool_category: 'Security Scanning', source: 'tool', delivery_status: 'withheld' },
          { line: 3, content: 'Eslint withheld issue', severity: 'warning', tool_name: 'eslint', tool_category: 'Code Quality', source: 'tool', delivery_status: 'withheld' },
        ],
      },
    ],
  };

  it('allows deselecting both Posted and Withheld while keeping diff files and Reset Filters visible', async () => {
    mockGetDiffReview.mockResolvedValue(sampleReview);
    renderPanel(20756);

    expect(await screen.findByText('3 issues visible')).toBeInTheDocument();
    expect(screen.getAllByText('src/auth.py').length).toBeGreaterThan(0);

    // Deselect Posted -> only Withheld (2 issues)
    act(() => {
      screen.getByRole('button', { name: /Posted/i }).click();
    });
    expect(await screen.findByText('2 issues visible')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Reset Filters/i })).toBeInTheDocument();

    // Deselect Withheld -> both deselected (0 issues), diff file still visible!
    act(() => {
      screen.getByRole('button', { name: /Withheld/i }).click();
    });
    expect(await screen.findByText('0 issues visible')).toBeInTheDocument();
    expect(screen.getAllByText('src/auth.py').length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: /Reset Filters/i })).toBeInTheDocument();

    // Reset Filters restores all 3 issues
    act(() => {
      screen.getByRole('button', { name: /Reset Filters/i }).click();
    });
    expect(await screen.findByText('3 issues visible')).toBeInTheDocument();
  });

  it('disables all SAST tools together when clicking SAST Tools', async () => {
    mockGetDiffReview.mockResolvedValue(sampleReview);
    renderPanel(20756);

    expect(await screen.findByText('3 issues visible')).toBeInTheDocument();
    act(() => {
      screen.getByRole('button', { name: /SAST Tools/i }).click();
    });

    expect(await screen.findByText('1 of 3 visible')).toBeInTheDocument();
  });

  it('preserves active ?hide= filters when clicking Next in CommentNav', async () => {
    mockGetDiffReview.mockResolvedValue(sampleReview);
    renderPanel(20756);

    expect(await screen.findByText('3 issues visible')).toBeInTheDocument();

    // Disable Critical -> 2 of 3 visible; Withheld count updates from 2 to 1
    act(() => {
      screen.getByRole('button', { name: /Critical/i }).click();
    });
    expect(await screen.findByText('2 of 3 visible')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Withheld/i })).toHaveTextContent('1');

    // Click Next in CommentNav -> filter must stay 2 of 3 visible (not reset to 3)
    act(() => {
      screen.getByTitle(/Next comment/i).click();
    });
    expect(await screen.findByText('2 of 3 visible')).toBeInTheDocument();
  });

  it('excludes hidden comments from Copy Visible Issues', async () => {
    const writeText = jest.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    mockGetDiffReview.mockResolvedValue({
      ...sampleReview,
      files: [
        {
          ...sampleReview.files![0],
          hunks: [
            {
              old_start_line: 1,
              old_line_count: 1,
              new_start_line: 1,
              new_line_count: 3,
              content: '+x = 1\n+y = 2\n+z = 3',
            },
          ],
        },
      ],
    });
    renderPanel(20756);

    expect(await screen.findByText('AI posted issue')).toBeInTheDocument();

    // Hide the first comment ("AI posted issue") -> filter & comment counts drop from 3 to 2
    const hideButtons = screen.getAllByTitle('Hide this comment');
    act(() => {
      hideButtons[0].click();
    });
    expect(await screen.findByText('Comment hidden')).toBeInTheDocument();
    expect(screen.getByText('2 issues visible')).toBeInTheDocument();

    // Copy Visible Issues must exclude the hidden comment
    act(() => {
      screen.getByTitle('Copy all visible issues to clipboard').click();
    });
    expect(writeText).toHaveBeenCalledTimes(1);
    const copied = writeText.mock.calls[0][0] as string;
    expect(copied).not.toContain('AI posted issue');
    expect(copied).toContain('Bandit withheld issue');
    expect(copied).toContain('Eslint withheld issue');

    // Hide remaining 2 comments -> 0 issues visible, Copy shows "No Visible Issues"
    screen.getAllByTitle('Hide this comment').forEach((btn) => {
      act(() => {
        btn.click();
      });
    });
    expect(await screen.findByText('0 issues visible')).toBeInTheDocument();
    act(() => {
      screen.getByTitle('Copy all visible issues to clipboard').click();
    });
    expect(await screen.findByRole('button', { name: /No Visible Issues/i })).toBeInTheDocument();
    expect(writeText).toHaveBeenCalledTimes(1);
  });
});
