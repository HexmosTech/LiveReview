// A guest opens a shared review at #/share/<token>. While that route is shown,
// review reads go to the unauthenticated /api/v1/shared mirror with the token
// instead of the member API. Derived from the URL so there is no state to get
// out of step with what is on screen.

export const shareTokenFromLocation = (): string | null => {
  const match = window.location.hash.match(/^#\/share\/([^/?#]+)/);
  return match ? match[1] : null;
};

const MIRRORED = [
  /^\/api\/v1\/reviews\/\d+(\/|\?|$)/,
  /^\/api\/v1\/diff-review\/\d+(\/|\?|$)/,
  /^\/api\/v1\/security-standards\/reviews\/\d+(\?|$)/,
];

// Returns the /shared path for a request the guest API mirrors, or null.
export const sharedPathFor = (path: string): string | null => {
  const full = path.startsWith('/api/v1') ? path : `/api/v1${path}`;
  if (full === '/api/v1/shared/link') return full;
  return MIRRORED.some((re) => re.test(full)) ? full.replace('/api/v1/', '/api/v1/shared/') : null;
};
