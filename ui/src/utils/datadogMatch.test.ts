import {
  AUTO_MAP_MIN_SCORE,
  bestRepoForService,
  canAutoMap,
  rankReposForService,
  suggestServicesForRepo,
} from './datadogMatch';

const prodwatch = { id: 1441, name: 'ProdWatch', full_name: 'shrijith/ProdWatch' };
const searchSync = { id: 1568, name: 'SearchSync', full_name: 'shrijith/SearchSync' };

const services = ['prodwatch-auth', 'prodwatch-billing', 'prodwatch-worker', 'prodwatch-cache'];

describe('suggestServicesForRepo', () => {
  it('matches every prefixed service to its repository', () => {
    const matches = suggestServicesForRepo(prodwatch, services);
    expect(matches.map((m) => m.service).sort()).toEqual([...services].sort());
    expect(matches.every((m) => m.confidence === 'high')).toBe(true);
    expect(matches[0].reason).toContain('prefix');
  });

  it('does not match an unrelated repository', () => {
    expect(suggestServicesForRepo(searchSync, services)).toHaveLength(0);
  });

  it('matches an exact service name', () => {
    const matches = suggestServicesForRepo(prodwatch, ['prodwatch']);
    expect(matches).toHaveLength(1);
    expect(matches[0].score).toBe(1);
    expect(matches[0].reason).toBe('exact service/repository name');
  });

  it('matches a distinctive name segment', () => {
    const matches = suggestServicesForRepo({ id: 9, name: 'Cache', full_name: 'acme/Cache' }, services);
    expect(matches.map((m) => m.service)).toEqual(['prodwatch-cache']);
    expect(matches[0].confidence).toBe('high');
  });

  it('ignores short repository names as segments to avoid over-linking', () => {
    const matches = suggestServicesForRepo({ id: 9, name: 'api', full_name: 'acme/api' }, ['billing-api']);
    expect(matches).toHaveLength(0);
  });
});

describe('bestRepoForService', () => {
  it('picks the owning repository', () => {
    const best = bestRepoForService('prodwatch-worker', [searchSync, prodwatch]);
    expect(best?.repo.id).toBe(1441);
    expect(best?.confidence).toBe('high');
  });

  it('returns null when nothing is plausible', () => {
    expect(bestRepoForService('prodwatch-worker', [searchSync])).toBeNull();
  });

  it('ranks repositories best-first', () => {
    const ranked = rankReposForService('prodwatch-auth', [searchSync, prodwatch]);
    expect(ranked).toHaveLength(1);
  });

  it('offers a typo-tolerant medium suggestion without auto-linking it', () => {
    const best = bestRepoForService('prodwatch-auth', [
      { id: 3, name: 'ProdWach', full_name: 'acme/ProdWach' },
    ]);
    expect(best).not.toBeNull();
    expect(best?.confidence).toBe('medium');
    expect(canAutoMap(best!)).toBe(false);
  });
});

describe('canAutoMap', () => {
  it('accepts high-confidence prefix matches', () => {
    const best = bestRepoForService('prodwatch-auth', [prodwatch]);
    expect(best).not.toBeNull();
    expect(canAutoMap(best!)).toBe(true);
  });

  it('rejects anything below the auto-map threshold', () => {
    expect(canAutoMap({ confidence: 'medium', score: AUTO_MAP_MIN_SCORE - 0.01 })).toBe(false);
    expect(canAutoMap({ confidence: 'low', score: 1 })).toBe(false);
  });
});
