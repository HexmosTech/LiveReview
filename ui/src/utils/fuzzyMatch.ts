// Tiny local fuzzy-matching helper used to auto-suggest a Sentry project for a repository
// (comparing a repo name against Sentry project slugs/names). No new dependency - this is a
// small, self-contained normalized-Levenshtein similarity score.

function normalize(s: string): string {
  return s.toLowerCase().replace(/[-_\s]+/g, '');
}

function levenshtein(a: string, b: string): number {
  const m = a.length;
  const n = b.length;
  if (m === 0) return n;
  if (n === 0) return m;

  let prev = new Array(n + 1);
  let curr = new Array(n + 1);
  for (let j = 0; j <= n; j++) prev[j] = j;

  for (let i = 1; i <= m; i++) {
    curr[0] = i;
    for (let j = 1; j <= n; j++) {
      const cost = a[i - 1] === b[j - 1] ? 0 : 1;
      curr[j] = Math.min(
        prev[j] + 1, // deletion
        curr[j - 1] + 1, // insertion
        prev[j - 1] + cost, // substitution
      );
    }
    [prev, curr] = [curr, prev];
  }
  return prev[n];
}

// Returns a similarity score in [0, 1]: 1 for an exact (normalized) match, 0.85 for a
// substring containment match, otherwise 1 minus the normalized edit distance.
export function similarity(a: string, b: string): number {
  const na = normalize(a);
  const nb = normalize(b);
  if (!na || !nb) return 0;
  if (na === nb) return 1;
  if (na.includes(nb) || nb.includes(na)) return 0.85;
  const dist = levenshtein(na, nb);
  return 1 - dist / Math.max(na.length, nb.length);
}

// Finds the candidate in `candidates` whose `key(candidate)` best matches `target`, provided
// its similarity score clears `threshold`. Returns null if nothing clears the bar.
export function bestMatch<T>(
  target: string,
  candidates: T[],
  key: (candidate: T) => string,
  threshold = 0.6,
): T | null {
  let best: T | null = null;
  let bestScore = threshold;
  for (const candidate of candidates) {
    const score = similarity(target, key(candidate));
    if (score >= bestScore) {
      bestScore = score;
      best = candidate;
    }
  }
  return best;
}
