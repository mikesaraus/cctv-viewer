// The grid layout picker: how many cameras a page shows. Each browser keeps
// its own choice (a phone may show 4, a wall monitor all of them).

export type Layout = 'all' | 1 | 4 | 9 | 16;

export const LAYOUTS: readonly Layout[] = ['all', 1, 4, 9, 16];

export const LAYOUT_KEY = 'cctv.layout';

/** The saved layout, 'all' when none (or something unknown) is saved. */
export function loadLayout(): Layout {
  try {
    const v = localStorage.getItem(LAYOUT_KEY);
    if (v === 'all') return 'all';
    const n = Number(v);
    return (LAYOUTS as readonly unknown[]).includes(n) ? (n as Layout) : 'all';
  } catch {
    return 'all';
  }
}

export function saveLayout(l: Layout): void {
  try {
    localStorage.setItem(LAYOUT_KEY, String(l));
  } catch {
    // private mode: the choice lasts until the page reloads
  }
}

/** Columns of a fixed layout (1, 2, 3, 4); 0 for 'all' (the screen decides). */
export function columns(l: Layout): number {
  return l === 'all' ? 0 : Math.sqrt(l);
}

/** Cameras per page; all of them for 'all'. */
export function perPage(l: Layout, total: number): number {
  return l === 'all' ? Math.max(total, 1) : l;
}

export function pageCount(l: Layout, total: number): number {
  return Math.max(1, Math.ceil(total / perPage(l, total)));
}

/** The page that shows the camera at index (0-based). */
export function pageOf(l: Layout, total: number, index: number): number {
  return Math.floor(Math.max(index, 0) / perPage(l, total));
}

/** The items on page (0-based, clamped to the last page). */
export function pageItems<T>(items: T[], l: Layout, page: number): T[] {
  const n = perPage(l, items.length);
  const p = Math.min(Math.max(page, 0), pageCount(l, items.length) - 1);
  return items.slice(p * n, p * n + n);
}

export function layoutName(l: Layout): string {
  return l === 'all' ? 'All cameras' : l === 1 ? 'One camera' : `${l} cameras (${columns(l)} × ${columns(l)})`;
}

/** The size button's short label: All, 1, 2×2, 3×3, 4×4. */
export function layoutShort(l: Layout): string {
  return l === 'all' ? 'All' : l === 1 ? '1' : `${columns(l)}×${columns(l)}`;
}

/** The public page's grid size in this browser (loadOverride), apart from the signed-in keys. */
export const PUBLIC_LAYOUT_KEY = 'cctv.public.layout';

/** The view (layout group) this browser shows; '' is All cameras. */
export const GROUP_KEY = 'cctv.group';

export function loadGroup(): string {
  try {
    return localStorage.getItem(GROUP_KEY) ?? '';
  } catch {
    return '';
  }
}

export function saveGroup(id: string): void {
  try {
    if (id) localStorage.setItem(GROUP_KEY, id);
    else localStorage.removeItem(GROUP_KEY);
  } catch {
    // private mode
  }
}

function parseLayout(v: unknown): Layout | null {
  return (LAYOUTS as readonly unknown[]).includes(v) ? (v as Layout) : null;
}

const groupLayoutKey = (id: string) => `${LAYOUT_KEY}.${id}`;

/**
 * The grid size this browser chose under key, as long as base (the size the
 * layout itself has) is still the one it was chosen against; otherwise base.
 */
export function loadOverride(key: string, base: Layout): Layout {
  try {
    const v = JSON.parse(localStorage.getItem(key) ?? 'null') as { l?: unknown; base?: unknown } | null;
    const l = parseLayout(v?.l);
    return l !== null && v?.base === base ? l : base;
  } catch {
    return base;
  }
}

export function saveOverride(key: string, l: Layout, base: Layout): void {
  try {
    localStorage.setItem(key, JSON.stringify({ l, base }));
  } catch {
    // private mode
  }
}

/** The grid size this browser uses for a group (loadOverride, per group). */
export const loadGroupLayout = (id: string, groupLayout: Layout) => loadOverride(groupLayoutKey(id), groupLayout);
export const saveGroupLayout = (id: string, l: Layout, groupLayout: Layout) => saveOverride(groupLayoutKey(id), l, groupLayout);
