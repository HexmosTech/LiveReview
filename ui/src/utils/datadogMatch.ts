// Service↔repository matching for the Datadog integration. Datadog has no
// entity GUID and no one-project-per-repo constraint, so the mapping is
// many-to-many: a repository commonly owns several services ("prodwatch-auth",
// "prodwatch-worker", ...), and a service can be backed by several
// repositories (a shared service, or one split across repos).
//
// Matching is therefore direction-agnostic: given a service, find the
// repository it most likely belongs to; given a repository, find every
// service that looks like it belongs to it.
//
// This mirrors the name-based heuristics the server-side discovery sweep
// uses (internal/datadogintegration/sync.go's matchByServiceName) but adds
// explainable confidence tiers so the UI can suggest mappings instead of
// silently guessing. It is a UI convenience only: the durable mapping is
// always the datadog_service_links row the user confirms.
//
// Similarity is a length-normalized Levenshtein ratio rather than Fuse.js
// (used for Sentry/New Relic suggestions): with Fuse's substring scoring a
// 3-character repo name like "api" scored ~1.0 against "billing-api",
// which would auto-link unrelated services. Edit distance penalizes length
// mismatch, so short names only match when they are genuinely close.
export type MatchConfidence = 'high' | 'medium' | 'low';

export interface RepoLike {
  id: number;
  name: string;
  full_name?: string;
}

export interface ServiceSuggestion {
  service: string;
  confidence: MatchConfidence;
  /** Human-readable reason shown next to the suggestion, e.g. `service prefix “prodwatch” matches repository`. */
  reason: string;
  /** 0..1, higher is a better match. */
  score: number;
}

export interface RepoSuggestion<T extends RepoLike> {
  repo: T;
  confidence: MatchConfidence;
  reason: string;
  score: number;
}

// Minimum score the "Auto-map confident" action will act on. High-confidence
// prefix/exact matches sit at 0.86-1.0; a fuzzy match has to clear 0.78
// (roughly a Fuse score of 0.22, tighter than the 0.3 cutoff fuzzyMatch.ts
// uses for suggestions) before it is linked without a human click.
export const AUTO_MAP_MIN_SCORE = 0.78;

const normalize = (value: string): string => value.toLowerCase().replace(/[^a-z0-9]+/g, '');

const tokenize = (value: string): string[] =>
  value.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean);

// repoAliases returns the names a Datadog service might encode: the repo's
// own name, and the last path segment of its full name ("shrijith/ProdWatch"
// -> "prodwatch"). The whole full name is deliberately not used - stripping
// the slash would turn it into "shrijithprodwatch" and produce noise.
const repoAliases = (repo: RepoLike): string[] => {
  const aliases = new Set<string>();
  if (repo.name) aliases.add(normalize(repo.name));
  if (repo.full_name) {
    const last = repo.full_name.split('/').pop();
    if (last) aliases.add(normalize(last));
  }
  return [...aliases].filter((alias) => alias.length > 0);
};

// similarity returns 0..1 (1 = identical) as a length-normalized edit
// distance, so a short name can't score highly just because it appears
// inside a longer one.
const levenshtein = (a: string, b: string): number => {
  if (a === b) return 0;
  const prev = new Array<number>(b.length + 1);
  for (let j = 0; j <= b.length; j += 1) prev[j] = j;
  for (let i = 1; i <= a.length; i += 1) {
    let diagonal = prev[0];
    prev[0] = i;
    for (let j = 1; j <= b.length; j += 1) {
      const above = prev[j];
      prev[j] = Math.min(
        prev[j] + 1,
        prev[j - 1] + 1,
        diagonal + (a[i - 1] === b[j - 1] ? 0 : 1),
      );
      diagonal = above;
    }
  }
  return prev[b.length];
};

const similarity = (a: string, b: string): number => {
  const n = normalize(a);
  const h = normalize(b);
  if (!n || !h) return 0;
  if (n === h) return 1;
  const distance = levenshtein(n, h);
  return 1 - distance / Math.max(n.length, h.length);
};

const confidenceForScore = (score: number): MatchConfidence => {
  if (score >= 0.85) return 'high';
  if (score >= 0.6) return 'medium';
  return 'low';
};

const scoreServiceForRepo = (
  service: string,
  repo: RepoLike,
): { score: number; confidence: MatchConfidence; reason: string } | null => {
  const aliases = repoAliases(repo);
  if (aliases.length === 0) return null;

  const normalizedService = normalize(service);
  const parts = tokenize(service);
  // "prodwatch-auth" -> "prodwatch": the shared product prefix is the
  // strongest and most common Datadog convention.
  const root = parts.length > 1 ? normalize(parts[0]) : '';

  for (const alias of aliases) {
    if (normalizedService === alias) {
      return { score: 1, confidence: 'high', reason: 'exact service/repository name' };
    }
  }

  for (const alias of aliases) {
    if (root && alias === root) {
      return {
        score: 0.93,
        confidence: 'high',
        reason: `service prefix “${parts[0]}” matches repository`,
      };
    }
  }

  for (const alias of aliases) {
    if (alias.length >= 4 && normalizedService.startsWith(alias)) {
      return { score: 0.9, confidence: 'high', reason: 'service name starts with repository name' };
    }
    if (normalizedService.length >= 4 && alias.startsWith(normalizedService)) {
      return { score: 0.88, confidence: 'high', reason: 'repository name starts with service name' };
    }
  }

  // A qualifying segment match ("prodwatch-cache" -> repo "cache") is strong
  // evidence, but only for reasonably long names so a repo called "api"
  // doesn't swallow every "*-api" service.
  for (const alias of aliases) {
    if (alias.length >= 4 && parts.includes(alias)) {
      return { score: 0.86, confidence: 'high', reason: `service segment “${alias}” matches repository` };
    }
  }

  const score = Math.max(...aliases.map((alias) => similarity(alias, normalizedService)));
  if (score < 0.55) return null;
  const confidence = confidenceForScore(score);
  if (confidence === 'low') return null;
  return {
    score,
    confidence,
    reason: confidence === 'medium' ? 'similar name' : 'weak name similarity',
  };
};

/** True when a suggestion is strong enough to link without a manual click. */
export const canAutoMap = (suggestion: { confidence: MatchConfidence; score: number }): boolean =>
  suggestion.confidence !== 'low' && suggestion.score >= AUTO_MAP_MIN_SCORE;

/**
 * suggestServicesForRepo ranks every service that plausibly belongs to one
 * repository. Only medium/high matches are returned, strongest first.
 */
export function suggestServicesForRepo(repo: RepoLike, services: string[]): ServiceSuggestion[] {
  const matches: ServiceSuggestion[] = [];
  for (const service of services) {
    const scored = scoreServiceForRepo(service, repo);
    if (!scored) continue;
    matches.push({ service, ...scored });
  }
  return matches.sort((a, b) => b.score - a.score || a.service.localeCompare(b.service));
}

/** rankReposForService returns every repo that plausibly owns a service, best first. */
export function rankReposForService<T extends RepoLike>(service: string, repos: T[]): RepoSuggestion<T>[] {
  const matches: RepoSuggestion<T>[] = [];
  for (const repo of repos) {
    const scored = scoreServiceForRepo(service, repo);
    if (!scored) continue;
    matches.push({ repo, ...scored });
  }
  return matches.sort((a, b) => b.score - a.score || a.repo.name.localeCompare(b.repo.name));
}

/** bestRepoForService returns the single most likely repository for a service, or null. */
export function bestRepoForService<T extends RepoLike>(service: string, repos: T[]): RepoSuggestion<T> | null {
  return rankReposForService(service, repos)[0] ?? null;
}
