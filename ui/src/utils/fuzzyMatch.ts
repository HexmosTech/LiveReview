// Fuzzy-matching helper used to auto-suggest a Sentry project for a repository (comparing a
// repo name against Sentry project slugs/names). Backed by Fuse.js - the same approximate
// string-matching library already used for the mega-menu search - rather than a hand-rolled
// scorer, so match quality and edge cases (typos, reordering, partial words) are handled by a
// maintained library instead of ad-hoc string-distance code.
import Fuse from 'fuse.js';

function normalize(s: string): string {
  return s.toLowerCase().replace(/[-_\s]+/g, '');
}

// Finds the candidate in `candidates` whose `key(candidate)` best matches `target`, provided its
// Fuse match score clears `threshold` (Fuse scores run 0 = perfect match to 1 = no match at all,
// so lower is better here). The default of 0.3 is tighter than the mega-menu search's own 0.4
// cutoff - this function's callers (auto-map/suggestion buttons) act on a match by creating a
// real data link, not just surfacing a search result, so a weak coincidental match is more costly
// here and the bar is set a notch higher; not tight enough to rule out legitimate fuzzy matches
// (different casing, separators, a short qualifier word) by itself.
export function bestMatch<T>(
  target: string,
  candidates: T[],
  key: (candidate: T) => string,
  threshold = 0.3,
): T | null {
  const normalizedTarget = normalize(target);
  if (!normalizedTarget || candidates.length === 0) return null;

  const indexed = candidates.map((candidate) => ({ candidate, normalized: normalize(key(candidate)) }));
  const fuse = new Fuse(indexed, {
    keys: ['normalized'],
    includeScore: true,
    threshold: 1, // let Fuse return every candidate ranked; we apply our own cutoff below
    ignoreLocation: true,
    isCaseSensitive: false,
    minMatchCharLength: 1,
  });

  const results = fuse.search(normalizedTarget);
  const best = results[0];
  if (!best || best.score === undefined || best.score > threshold) return null;
  return best.item.candidate;
}
