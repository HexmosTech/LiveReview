import { buildFilterTreeFromComments } from './filterTreeBuilder';
import {
  decodeHideToken,
  decodeTreeHideToFilters,
  encodeFiltersToTreeHide,
  encodeHideToken,
  resolveFilterViewFromParams,
} from './filterUrlState';
import { createDefaultIssueFilters, setToolsFilter } from './issueFilters';
import { DiffReviewComment } from '../../../types/reviews';

describe('unified ?hide= base36 encoding for filters, delivery view, and skip', () => {
  const sampleComments: DiffReviewComment[] = [
    { line: 1, content: 'posted 1', severity: 'critical', delivery_status: 'posted' },
    { line: 2, content: 'withheld 1', severity: 'warning', tool_name: 'bandit', delivery_status: 'withheld' },
  ];

  it('does not pollute the attribute filter tree with delivery nodes 45/46/47', () => {
    const tree = buildFilterTreeFromComments(sampleComments);
    expect(tree.find((n) => n.id === 45)).toBeUndefined();
  });

  it('encodes and decodes delivery view and skip in one ?hide= token without hardcoded bit IDs', () => {
    const withheldToken = encodeHideToken([], 'withheld', 0);
    expect(withheldToken).toBe('0.w');
    expect(decodeHideToken(withheldToken)).toEqual({ ids: [], deliveryView: 'withheld', skipCount: 0 });

    const withheldSkipToken = encodeHideToken([33], 'withheld', 10);
    expect(withheldSkipToken).toMatch(/^[0-9a-z]+\.w\.[0-9a-z]+$/);
    expect(decodeHideToken(withheldSkipToken)).toEqual({ ids: ['33'], deliveryView: 'withheld', skipCount: 10 });

    const postedToken = encodeHideToken([], 'posted', 5);
    expect(postedToken).toBe('0.p');
    expect(decodeHideToken(postedToken)).toEqual({ ids: [], deliveryView: 'posted', skipCount: 0 });

    expect(encodeHideToken([], 'all', 5)).toBe('');
  });

  it('resolves unified ?hide= token and still supports legacy ?view= params', () => {
    const tree = buildFilterTreeFromComments(sampleComments);

    const token = encodeHideToken([33], 'withheld', 3);
    const resolved = resolveFilterViewFromParams(1, new URLSearchParams(`hide=${token}`), tree);
    expect(resolved.deliveryView).toBe('withheld');
    expect(resolved.viewWithheld).toBe(true);
    expect(resolved.skipCount).toBe(3);
    expect(resolved.filters.disabledSeverities.has('info')).toBe(true);

    const legacyWithheld = resolveFilterViewFromParams(1, new URLSearchParams('view=withheld&skip=3'), tree);
    expect(legacyWithheld.deliveryView).toBe('withheld');
    expect(legacyWithheld.skipCount).toBe(3);

    const legacyPosted = resolveFilterViewFromParams(1, new URLSearchParams('view=posted&skip=3'), tree);
    expect(legacyPosted.deliveryView).toBe('posted');
    expect(legacyPosted.skipCount).toBe(0);
  });

  it('encodes, decodes, and resolves none (both Posted and Withheld deselected) cleanly', () => {
    const tree = buildFilterTreeFromComments(sampleComments);

    const noneToken = encodeHideToken([], 'none', 4);
    expect(noneToken).toBe('0.n');
    expect(decodeHideToken(noneToken)).toEqual({ ids: [], deliveryView: 'none', skipCount: 0 });

    const resolvedNone = resolveFilterViewFromParams(1, new URLSearchParams(`hide=${noneToken}`), tree);
    expect(resolvedNone.deliveryView).toBe('none');
    expect(resolvedNone.viewWithheld).toBe(false);
    expect(resolvedNone.skipCount).toBe(0);

    const legacyNone = resolveFilterViewFromParams(1, new URLSearchParams('view=none'), tree);
    expect(legacyNone.deliveryView).toBe('none');
  });

  it('round-trips multi-tool, severity, confidence, type, category, and subcategory filters via ?hide=', () => {
    const richComments: DiffReviewComment[] = [
      {
        line: 1,
        content: 'ai finding',
        severity: 'critical',
        confidence: 'high',
        type: 'Bug',
        category: 'Security',
        subcategory: 'Injection',
        source: 'ai',
      },
      {
        line: 2,
        content: 'bandit finding',
        severity: 'warning',
        confidence: 'medium',
        type: 'Risk',
        category: 'Maintainability',
        subcategory: 'Dead Code',
        tool_name: 'bandit',
        tool_category: 'Security Scanning',
        source: 'tool',
      },
      {
        line: 3,
        content: 'eslint finding',
        severity: 'info',
        confidence: 'low',
        type: 'Code Smell',
        category: 'Maintainability',
        subcategory: 'Code Duplication',
        tool_name: 'eslint',
        tool_category: 'Code Quality',
        source: 'tool',
      },
    ];
    const tree = buildFilterTreeFromComments(richComments);

    let filters = createDefaultIssueFilters();
    filters = setToolsFilter(filters, ['bandit', 'eslint'], false);
    filters.disabledSeverities.add('info');
    filters.disabledConfidences.add('low');
    filters.disabledTypes.add('risk');
    filters.disabledCategories.add('maintainability');
    filters.disabledSubcategories.add('dead code');
    filters.disabledSubcategories.add('code duplication');

    const hideIds = encodeFiltersToTreeHide(tree, filters);
    const numericIds = hideIds.map((id) => parseInt(id, 10)).filter((n) => Number.isFinite(n));
    const token = encodeHideToken(numericIds, 'withheld', 7);
    const resolved = resolveFilterViewFromParams(1, new URLSearchParams(`hide=${token}`), tree);

    expect(resolved.deliveryView).toBe('withheld');
    expect(resolved.skipCount).toBe(7);
    expect(Array.from(resolved.filters.disabledTools).sort()).toEqual(['bandit', 'eslint']);
    expect(resolved.filters.disabledSeverities.has('info')).toBe(true);
    expect(resolved.filters.disabledConfidences.has('low')).toBe(true);
    expect(resolved.filters.disabledTypes.has('risk')).toBe(true);
    expect(resolved.filters.disabledCategories.has('maintainability')).toBe(true);
    // Re-enabling tools atomically clears disabledTools
    const reenabled = setToolsFilter(resolved.filters, ['bandit', 'eslint'], true);
    expect(reenabled.disabledTools.size).toBe(0);
  });

  it('handles malformed or unknown ?hide= tokens gracefully without throwing', () => {
    const tree = buildFilterTreeFromComments(sampleComments);

    expect(decodeHideToken('!!!')).toEqual({ ids: [], deliveryView: 'all', skipCount: 0 });
    expect(decodeHideToken('0.z.invalid')).toEqual({ ids: [], deliveryView: 'all', skipCount: 0 });
    expect(decodeHideToken('0.w.5.extra')).toEqual({ ids: [], deliveryView: 'all', skipCount: 0 });

    const malformed = resolveFilterViewFromParams(1, new URLSearchParams('hide=!!!'), tree);
    expect(malformed.deliveryView).toBe('all');
    expect(malformed.skipCount).toBe(0);

    const unknownIds = decodeTreeHideToFilters(tree, ['99999', 'not-a-num']);
    expect(unknownIds.filters.disabledTools.size).toBe(0);
    expect(unknownIds.scopedPairs).toEqual([]);
  });
});
