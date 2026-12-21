// V380 lens choice (Top / Bottom / Both), per camera, shared by the grid tile
// and the full-screen view. Stored in this browser's localStorage under
// cctv.lens.<id> as {lens, base}; the server's lens (cameras.conf) if none,
// unreadable or chosen against a different server lens. Choosing a lens
// updates every mounted view of that camera at once. It is CSS only: views
// switch object-fit/object-position on the one video element, never the
// Player or its WebSocket.
import { useCallback, useEffect, useState } from 'preact/hooks';

export type Lens = 'top' | 'bottom' | 'both';
export const LENSES: [Lens, string][] = [['top', 'Top'], ['bottom', 'Bottom'], ['both', 'Both']];

const LENS_KEY = 'cctv.lens.';

const isLens = (v: unknown): v is Lens => LENSES.some(([l]) => l === v);

/**
 * The lens to show for a camera: the one chosen in this browser, but only
 * while the server's lens is the one it was chosen against (stored as
 * {"lens","base"}). Once the server's lens changes the choice is dropped.
 * An old plain value counts as chosen against 'both'.
 */
export function loadLens(id: string, server: Lens = 'both'): Lens {
  try {
    const raw = localStorage.getItem(LENS_KEY + id);
    if (raw === null) return server;
    let lens: unknown = null;
    let base: unknown = null;
    if (raw.startsWith('{')) {
      const o = JSON.parse(raw) as { lens?: unknown; base?: unknown };
      lens = o.lens;
      base = o.base;
    } else {
      lens = raw;
      base = 'both';
    }
    if (isLens(lens) && isLens(base) && base === server) return lens;
    localStorage.removeItem(LENS_KEY + id);
  } catch {
    // unreadable or storage blocked: use the server's lens
  }
  return server;
}

function saveLens(id: string, lens: Lens, base: Lens) {
  try {
    localStorage.setItem(LENS_KEY + id, JSON.stringify({ lens, base }));
  } catch {
    // storage blocked or full: the choice just won't outlive the page
  }
}

const listeners = new Map<string, Set<(lens: Lens) => void>>();

/** The camera's lens and a setter that stores it and updates every view of it. */
export function useLens(id: string, serverLens: Lens = 'both'): [Lens, (lens: Lens) => void] {
  const [lens, setLens] = useState<Lens>(() => loadLens(id, serverLens));
  useEffect(() => {
    setLens(loadLens(id, serverLens));
    let set = listeners.get(id);
    if (!set) listeners.set(id, (set = new Set()));
    set.add(setLens);
    return () => {
      set.delete(setLens);
      if (set.size === 0) listeners.delete(id);
    };
  }, [id, serverLens]);
  const choose = useCallback(
    (l: Lens) => {
      saveLens(id, l, serverLens);
      for (const fn of listeners.get(id) ?? []) fn(l);
    },
    [id, serverLens],
  );
  return [lens, choose];
}
