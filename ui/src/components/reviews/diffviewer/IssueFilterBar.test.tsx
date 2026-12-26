import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import '@testing-library/jest-dom';
import { MemoryRouter } from 'react-router-dom';
import IssueFilterBar from './IssueFilterBar';
import {
  buildFilterFacets,
  createDefaultIssueFilters,
  toggleConfidenceFilter,
  toggleSeverityFilter,
  toggleToolFilter,
} from './issueFilters';
import { DiffReviewFile } from '../../../types/reviews';

jest.mock('./VoteButtons', () => () => <div data-testid="vote-buttons" />);

describe('IssueFilterBar chip styling', () => {
  const mockFiles: DiffReviewFile[] = [
    {
      file_path: 'src/app.py',
      hunks: [],
      comments: [
        {
          line: 10,
          content: 'SQL injection risk',
          severity: 'critical',
          confidence: 'high',
          type: 'risk',
          category: 'Security',
          source: 'ai',
        },
        {
          line: 15,
          content: 'Missing error check',
          severity: 'warning',
          confidence: 'medium',
          type: 'bug',
          category: 'Reliability',
          source: 'ai',
        },
        {
          line: 20,
          content: 'Unused variable',
          severity: 'warning',
          confidence: 'high',
          type: 'code_smell',
          category: 'Code Quality',
          tool_name: 'ruff',
          source: 'tool',
        },
        {
          line: 30,
          content: 'Minor note',
          severity: 'info',
          confidence: 'high',
          type: 'best_practice',
          category: 'Secret Scanning',
          tool_name: 'gitleaks',
          source: 'tool',
        },
      ],
    },
  ];

  it('renders unselected filter chips as fully dull with focus:outline-none and active chips without bright glare', () => {
    let filters = createDefaultIssueFilters();
    filters = toggleSeverityFilter(filters, 'info');
    filters = toggleConfidenceFilter(filters, 'medium');
    filters = toggleToolFilter(filters, 'ruff');

    const facets = buildFilterFacets(mockFiles, filters);

    render(
      <IssueFilterBar
        reviewId={12557}
        filters={filters}
        facets={facets}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    // Unselected Info severity chip must be dull neutral slate (no sky highlight, no click ring)
    const infoButton = screen.getByRole('button', { name: /Info/i });
    expect(infoButton).toHaveAttribute('aria-pressed', 'false');
    expect(infoButton).toHaveClass('focus:outline-none', 'border-slate-700/70', 'bg-slate-900/50', 'text-slate-400');
    expect(infoButton.className).not.toContain('sky-');
    expect(infoButton.querySelector('span:last-child')).toHaveClass('bg-slate-800/80', 'text-slate-400');

    // Active Critical severity chip is clearly enabled without harsh glare
    const criticalButton = screen.getByRole('button', { name: /Critical/i });
    expect(criticalButton).toHaveAttribute('aria-pressed', 'true');
    expect(criticalButton).toHaveClass('focus:outline-none', 'border-red-400/50', 'bg-red-500/[0.15]', 'text-red-200');
    expect(criticalButton.querySelector('span:last-child')).toHaveClass('bg-white/10');

    // Unselected Medium confidence chip is dull neutral slate
    const mediumButton = screen.getByRole('button', { name: /^Medium/i });
    expect(mediumButton).toHaveAttribute('aria-pressed', 'false');
    expect(mediumButton).toHaveClass('focus:outline-none', 'bg-slate-900/50', 'text-slate-400');

    // Active High confidence chip uses calm dark slate without #eef6ff glare
    const highButton = screen.getByRole('button', { name: /^High/i });
    expect(highButton).toHaveAttribute('aria-pressed', 'true');
    expect(highButton).toHaveClass('focus:outline-none', 'border-slate-600/80', 'bg-slate-800/80', 'text-slate-100');
    expect(highButton.className).not.toContain('#eef6ff');
    expect(highButton).not.toHaveClass('bg-blue-500/20');

    // Unselected static tool chip is dull
    const ruffButton = screen.getByRole('button', { name: /ruff/i });
    expect(ruffButton).toHaveAttribute('aria-pressed', 'false');
    expect(ruffButton).toHaveClass('focus:outline-none', 'bg-slate-900/50', 'text-slate-400', 'opacity-60');

    // Active AI Review chip uses calm dark slate enabled styling
    const aiButton = screen.getByRole('button', { name: /AI Review/i });
    expect(aiButton).toHaveAttribute('aria-pressed', 'true');
    expect(aiButton).toHaveClass('focus:outline-none', 'bg-slate-800/80', 'text-slate-100');
  });

  it('toggles expanded state cleanly, suppresses hover lock on Hide Filters/Escape, and clears on mouseLeave', () => {
    const filters = createDefaultIssueFilters();
    const facets = buildFilterFacets(mockFiles, filters);

    const { container } = render(
      <IssueFilterBar
        reviewId={12557}
        filters={filters}
        facets={facets}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    const filterBar = container.querySelector('[data-issue-filter-bar]') as HTMLElement;
    const toggleBtn = screen.getByRole('button', { name: /Open Filters/i });

    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
    expect(filterBar).not.toHaveClass('expanded');
    expect(filterBar).not.toHaveClass('suppress-hover');
    expect(filterBar).toHaveClass('sticky');

    fireEvent.click(toggleBtn);
    expect(screen.getByRole('button', { name: /Hide Filters/i })).toHaveAttribute('aria-expanded', 'true');
    expect(filterBar).toHaveClass('expanded', 'sticky');
    expect(filterBar).not.toHaveClass('suppress-hover');

    fireEvent.click(screen.getByRole('button', { name: /Hide Filters/i }));
    expect(screen.getByRole('button', { name: /Open Filters/i })).toHaveAttribute('aria-expanded', 'false');
    expect(filterBar).not.toHaveClass('expanded');
    expect(filterBar).toHaveClass('suppress-hover', 'sticky');

    fireEvent.mouseLeave(filterBar);
    expect(filterBar).not.toHaveClass('suppress-hover');

    fireEvent.click(screen.getByRole('button', { name: /Open Filters/i }));
    expect(filterBar).toHaveClass('expanded');
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(filterBar).not.toHaveClass('expanded');
    expect(filterBar).toHaveClass('suppress-hover');
  });

  it('hides Source when no SAST tools triggered, and renders Source after Classification when SAST tools exist', () => {
    const aiOnlyFiles: DiffReviewFile[] = [
      {
        file_path: 'src/app.py',
        hunks: [],
        comments: [
          {
            line: 10,
            content: 'SQL injection risk',
            severity: 'critical',
            confidence: 'high',
            type: 'risk',
            category: 'Security',
            subcategory: 'Injection',
            source: 'ai',
          },
        ],
      },
    ];
    const aiFilters = createDefaultIssueFilters();
    const aiFacets = buildFilterFacets(aiOnlyFiles, aiFilters);

    const { rerender } = render(
      <IssueFilterBar
        reviewId={12557}
        filters={aiFilters}
        facets={aiFacets}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    expect(screen.queryByText(/^Source$/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Hover or open to browse all filter options/i)).not.toBeInTheDocument();

    const mixedFacets = buildFilterFacets(mockFiles, createDefaultIssueFilters());
    rerender(
      <IssueFilterBar
        reviewId={12557}
        filters={createDefaultIssueFilters()}
        facets={mixedFacets}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    const classificationHeading = screen.getByText(/^Classification$/i);
    const sourceHeading = screen.getByText(/^Source$/i);
    expect(Boolean(classificationHeading.compareDocumentPosition(sourceHeading) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
    expect(screen.getByRole('button', { name: /AI Review/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /SAST Tools/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /ruff/i })).toBeInTheDocument();

    const sortFiles: DiffReviewFile[] = [
      {
        file_path: 'src/app.py',
        hunks: [],
        comments: [
          { line: 1, content: 'A1', severity: 'info', category: 'Alpha', subcategory: 'LowSub', source: 'ai' },
          { line: 2, content: 'B1', severity: 'warning', category: 'Beta', subcategory: 'TopSub', tool_name: 'toptool', tool_category: 'HighCat', source: 'tool' },
          { line: 3, content: 'B2', severity: 'warning', category: 'Beta', subcategory: 'TopSub', tool_name: 'toptool', tool_category: 'HighCat', source: 'tool' },
          { line: 4, content: 'B3', severity: 'warning', category: 'Beta', subcategory: 'OtherSub', tool_name: 'lowtool', tool_category: 'LowCat', source: 'tool' },
        ],
      },
    ];
    rerender(
      <IssueFilterBar
        reviewId={12557}
        filters={createDefaultIssueFilters()}
        facets={buildFilterFacets(sortFiles, createDefaultIssueFilters())}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    const betaCat = screen.getByRole('button', { name: /Beta/i });
    const alphaCat = screen.getByRole('button', { name: /Alpha/i });
    expect(Boolean(betaCat.compareDocumentPosition(alphaCat) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);

    const topSub = screen.getByRole('button', { name: /TopSub/i });
    const otherSub = screen.getByRole('button', { name: /OtherSub/i });
    expect(Boolean(topSub.compareDocumentPosition(otherSub) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);

    const highSastCat = screen.getByRole('button', { name: /HighCat/i });
    const lowSastCat = screen.getByRole('button', { name: /LowCat/i });
    expect(Boolean(highSastCat.compareDocumentPosition(lowSastCat) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
  });

  it('transitions from Open Filters to Hide Filters after hover delay so scrolling flows naturally', () => {
    jest.useFakeTimers();
    try {
      const filters = createDefaultIssueFilters();
      const facets = buildFilterFacets(mockFiles, filters);

      const { container } = render(
        <IssueFilterBar
          reviewId={12557}
          filters={filters}
          facets={facets}
          onToggleSeverity={jest.fn()}
          onToggleConfidence={jest.fn()}
          onToggleType={jest.fn()}
          onToggleCategory={jest.fn()}
          onToggleSubcategory={jest.fn()}
          onToggleTool={jest.fn()}
          onReset={jest.fn()}
          onCopyVisibleIssues={jest.fn()}
          copyStatus="idle"
        />
      );

      const filterBar = container.querySelector('[data-issue-filter-bar]') as HTMLElement;

      // Brief fly-by hover must not expand immediately
      fireEvent.mouseEnter(filterBar);
      act(() => {
        jest.advanceTimersByTime(150);
      });
      expect(filterBar).not.toHaveClass('expanded');
      expect(filterBar).toHaveClass('sticky');
      fireEvent.mouseLeave(filterBar);
      act(() => {
        jest.advanceTimersByTime(300);
      });
      expect(filterBar).not.toHaveClass('expanded');

      // Sustained hover opens as a sticky overlay in front of code without flipping Open Filters -> Hide Filters
      const scrollSpy = jest.fn();
      filterBar.scrollIntoView = scrollSpy;
      fireEvent.mouseEnter(filterBar);
      act(() => {
        jest.advanceTimersByTime(300);
      });
      expect(screen.getByRole('button', { name: /Open Filters/i })).toHaveAttribute('aria-expanded', 'false');
      expect(filterBar).toHaveClass('hover-open', 'sticky');
      expect(filterBar).not.toHaveClass('expanded');
      expect(scrollSpy).not.toHaveBeenCalled();

      // Moving cursor outside closes a hover-opened bar after the close delay
      fireEvent.mouseLeave(filterBar);
      act(() => {
        jest.advanceTimersByTime(300);
      });
      expect(filterBar).not.toHaveClass('hover-open');
      expect(filterBar).toHaveClass('sticky');
      expect(screen.getByRole('button', { name: /Open Filters/i })).toBeInTheDocument();

      // Clicking Open Filters while hover-open pins it open (Hide Filters + sticky 70% overlay) without scrolling page up
      fireEvent.mouseEnter(filterBar);
      act(() => {
        jest.advanceTimersByTime(300);
      });
      expect(filterBar).toHaveClass('hover-open');
      fireEvent.click(screen.getByRole('button', { name: /Open Filters/i }));
      expect(filterBar).toHaveClass('expanded', 'sticky');
      expect(filterBar).not.toHaveClass('hover-open');
      expect(scrollSpy).not.toHaveBeenCalled();
      expect(screen.getByRole('button', { name: /Hide Filters/i })).toHaveAttribute('aria-expanded', 'true');

      // Stays open after cursor leaves while click-pinned, until Hide Filters is clicked
      fireEvent.mouseLeave(filterBar);
      act(() => {
        jest.advanceTimersByTime(400);
      });
      expect(filterBar).toHaveClass('expanded');
      fireEvent.click(screen.getByRole('button', { name: /Hide Filters/i }));
      expect(filterBar).not.toHaveClass('expanded');
      expect(filterBar).toHaveClass('suppress-hover');
      fireEvent.mouseEnter(filterBar);
      act(() => {
        jest.advanceTimersByTime(400);
      });
      expect(filterBar).not.toHaveClass('hover-open');
    } finally {
      jest.useRealTimers();
    }
  });

  it('never blocks page scrolling when filters fit or hit boundaries, and scrolls internally once stuck at top-16', () => {
    const filters = createDefaultIssueFilters();
    const facets = buildFilterFacets(mockFiles, filters);

    const { container } = render(
      <IssueFilterBar
        reviewId={12557}
        filters={filters}
        facets={facets}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    const filterBar = container.querySelector('[data-issue-filter-bar]') as HTMLElement;
    const scroller = container.querySelector('.issue-filter-details-inner') as HTMLElement;

    const origScrollHeight = Object.getOwnPropertyDescriptor(document.documentElement, 'scrollHeight');
    Object.defineProperty(document.documentElement, 'scrollHeight', { configurable: true, value: 3000 });
    Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 });
    Object.defineProperty(window, 'scrollY', { configurable: true, value: 0 });

    let barTop = 300;
    filterBar.getBoundingClientRect = () => ({ top: barTop, bottom: barTop + 80, left: 0, right: 800, width: 800, height: 80, x: 0, y: barTop, toJSON: () => {} });
    filterBar.style.top = '64px';

    let scrollerScrollHeight = 400;
    const scrollerClientHeight = 400;
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => scrollerScrollHeight });
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: scrollerClientHeight });
    scroller.scrollTop = 0;

    try {
      // Expand filters
      fireEvent.click(screen.getByRole('button', { name: /Open Filters/i }));

      // 1. Filters fit without overflow -> wheel must NOT preventDefault (up or down)
      barTop = 64;
      fireEvent(window, new Event('scroll'));
      const fitDown = new WheelEvent('wheel', { deltaY: 120, bubbles: true, cancelable: true });
      filterBar.dispatchEvent(fitDown);
      expect(fitDown.defaultPrevented).toBe(false);

      // 2. Filters overflow, bar still mid-page (top=300 > 64) -> downward wheel passes natively to window
      scrollerScrollHeight = 700;
      barTop = 300;
      fireEvent(window, new Event('scroll'));
      const midDown = new WheelEvent('wheel', { deltaY: 120, bubbles: true, cancelable: true });
      filterBar.dispatchEvent(midDown);
      expect(midDown.defaultPrevented).toBe(false);
      expect(scroller.scrollTop).toBe(0);

      // 3. Reached sticky top-16 (within fractional zoom tolerance, e.g. 64.8px) -> header wheel scrolls filters internally
      barTop = 64.8;
      fireEvent(window, new Event('scroll'));
      const headerDown = new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true });
      filterBar.dispatchEvent(headerDown);
      expect(headerDown.defaultPrevented).toBe(true);
      expect(scroller.scrollTop).toBe(100);

      // 4. Scrolling up from scrollTop=0 or down from bottom does NOT preventDefault (lets page scroll)
      scroller.scrollTop = 0;
      const topUp = new WheelEvent('wheel', { deltaY: -100, bubbles: true, cancelable: true });
      scroller.dispatchEvent(topUp);
      expect(topUp.defaultPrevented).toBe(false);

      scroller.scrollTop = 300; // maxScrollTop = 700 - 400 = 300
      const bottomDown = new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true });
      scroller.dispatchEvent(bottomDown);
      expect(bottomDown.defaultPrevented).toBe(false);
    } finally {
      if (origScrollHeight) {
        Object.defineProperty(document.documentElement, 'scrollHeight', origScrollHeight);
      }
    }
  });

  it('shows Reset Filters when Posted/Withheld is filtered or both deselected, even with 0 visible issues', () => {
    const filters = createDefaultIssueFilters();
    const emptyFacets = buildFilterFacets([], filters);
    const onReset = jest.fn();

    const { rerender } = render(
      <MemoryRouter>
        <IssueFilterBar
          reviewId={12557}
          filters={filters}
          facets={emptyFacets}
          deliveryControl={{
            active: 'none',
            counts: { posted: 10, withheld: 5 },
            skipCount: 0,
            onToggle: jest.fn(),
            onClearSkip: jest.fn(),
          }}
          onToggleSeverity={jest.fn()}
          onToggleConfidence={jest.fn()}
          onToggleType={jest.fn()}
          onToggleCategory={jest.fn()}
          onToggleSubcategory={jest.fn()}
          onToggleTool={jest.fn()}
          onReset={onReset}
          onCopyVisibleIssues={jest.fn()}
          copyStatus="idle"
        />
      </MemoryRouter>
    );

    const resetBtn = screen.getByRole('button', { name: /Reset Filters/i });
    expect(resetBtn).toBeInTheDocument();
    fireEvent.click(resetBtn);
    expect(onReset).toHaveBeenCalledTimes(1);

    // Posted-only active also shows Reset Filters
    rerender(
      <MemoryRouter>
        <IssueFilterBar
          reviewId={12557}
          filters={filters}
          facets={buildFilterFacets(mockFiles, filters)}
          deliveryControl={{
            active: 'posted',
            counts: { posted: 1, withheld: 1 },
            skipCount: 0,
            onToggle: jest.fn(),
            onClearSkip: jest.fn(),
          }}
          onToggleSeverity={jest.fn()}
          onToggleConfidence={jest.fn()}
          onToggleType={jest.fn()}
          onToggleCategory={jest.fn()}
          onToggleSubcategory={jest.fn()}
          onToggleTool={jest.fn()}
          onReset={onReset}
          onCopyVisibleIssues={jest.fn()}
          copyStatus="idle"
        />
      </MemoryRouter>
    );
    expect(screen.getByRole('button', { name: /Reset Filters/i })).toBeInTheDocument();
  });

  it('toggles all SAST tools in one batch call when clicking SAST Tools', () => {
    const filters = createDefaultIssueFilters();
    const multiSastFiles: DiffReviewFile[] = [
      {
        file_path: 'src/app.py',
        hunks: [],
        comments: [
          { line: 1, content: 'ai', severity: 'warning', source: 'ai' },
          { line: 2, content: 'b', severity: 'critical', tool_name: 'bandit', tool_category: 'Security Scanning', source: 'tool' },
          { line: 3, content: 'e', severity: 'warning', tool_name: 'eslint', tool_category: 'Code Quality', source: 'tool' },
          { line: 4, content: 's', severity: 'info', tool_name: 'spectral', tool_category: 'API & Schemas', source: 'tool' },
        ],
      },
    ];
    const onToggleTools = jest.fn();

    render(
      <IssueFilterBar
        reviewId={12557}
        filters={filters}
        facets={buildFilterFacets(multiSastFiles, filters)}
        onToggleSeverity={jest.fn()}
        onToggleConfidence={jest.fn()}
        onToggleType={jest.fn()}
        onToggleCategory={jest.fn()}
        onToggleSubcategory={jest.fn()}
        onToggleTool={jest.fn()}
        onToggleTools={onToggleTools}
        onReset={jest.fn()}
        onCopyVisibleIssues={jest.fn()}
        copyStatus="idle"
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /SAST Tools/i }));
    expect(onToggleTools).toHaveBeenCalledTimes(1);
    expect(onToggleTools.mock.calls[0][0].slice().sort()).toEqual(['bandit', 'eslint', 'spectral']);
    expect(onToggleTools.mock.calls[0][1]).toBe(false);
  });
});
