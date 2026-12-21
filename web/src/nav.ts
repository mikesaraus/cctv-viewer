// Full-screen navigation: stepping between cameras and the #/cam/<id> route.

/**
 * The id next to current in ids (dir 1: next, -1: previous), wrapping
 * around at both ends. An unknown current gives the first id.
 */
export function step(ids: string[], current: string, dir: 1 | -1): string {
  const i = ids.indexOf(current);
  if (i < 0) return ids[0];
  return ids[(i + dir + ids.length) % ids.length];
}

const CAM_ROUTE = /^#\/cam\/([^/]+)$/;

/** The camera id of a `#/cam/<id>` hash; null means the grid. */
export function camFromHash(hash: string): string | null {
  const m = CAM_ROUTE.exec(hash);
  if (!m) return null;
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return null; // bad %-escape
  }
}

export function camHash(id: string): string {
  return `#/cam/${encodeURIComponent(id)}`;
}

export const SETTINGS_HASH = '#settings';

/** True for the `#settings` route. */
export function isSettingsHash(hash: string): boolean {
  return hash === SETTINGS_HASH;
}
