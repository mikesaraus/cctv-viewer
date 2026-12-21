// @vitest-environment jsdom
// The grid's layout picker and pages, Arrange mode and the idle class.
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LAYOUT_KEY } from '../layout';
import { Grid, POLL_MS } from './Grid';
import { noteBuild, testing as updateTesting } from '../update';

let root: HTMLElement;
let canEdit: boolean;
let orderStatus: number;
let posted: unknown[];
let order: string[];

// Offline Tapo cameras: tiles without a player, so no stream is opened.
const cam = (id: string) => ({
  id, label: `Cam ${id}`, type: 'tapo', codec: 'h264', grid: id, full: id, reach: 'offline', state: 'ok', wait: 0,
});

beforeEach(() => {
  vi.useFakeTimers();
  canEdit = true;
  orderStatus = 200;
  posted = [];
  order = Array.from({ length: 10 }, (_, i) => `c${i + 1}`);
  localStorage.clear();
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/cameras') return new Response(JSON.stringify(order.map(cam)), { status: 200 });
    if (url === '/api/settings/cameras') {
      return new Response(JSON.stringify({ canEdit, comments: false, decoder: true, cameras: [] }), { status: 200 });
    }
    if (url === '/api/settings/order') {
      const body = JSON.parse(String(init?.body));
      posted.push(body);
      if (orderStatus !== 200) return new Response('{"error":"settings_not_allowed_here"}', { status: orderStatus });
      order = body.ids;
      return new Response(JSON.stringify({ canEdit, comments: false, decoder: true, cameras: [] }), { status: 200 });
    }
    return new Response(null, { status: 204 });
  }));
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const tiles = () => [...root.querySelectorAll('figure.tile')].map((t) => t.getAttribute('data-cam'));
const button = (name: string) =>
  [...root.querySelectorAll('button')].find((b) => b.getAttribute('aria-label') === name || b.textContent?.trim() === name)!;
const key = (k: string, target: EventTarget = window) =>
  act(() => {
    target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true }));
  });

async function mount() {
  act(() => render(<Grid onSignedOut={() => {}} onLogout={() => {}} />, root));
  await flush();
  await flush();
}

describe('layout and pages', () => {
  it('shows all cameras by default, one page, no pager', async () => {
    await mount();
    expect(tiles()).toHaveLength(10);
    expect(root.querySelector('.pager')).toBeNull();
    expect(root.querySelector('[role="radio"][aria-label="All cameras"]')!.getAttribute('aria-checked')).toBe('true');
  });

  it('4 per page: 3 pages, only the shown page has tiles; arrows and keys flip pages', async () => {
    await mount();
    act(() => button('4 cameras (2 × 2)').click());
    expect(localStorage.getItem(LAYOUT_KEY)).toBe('4');
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
    expect(root.querySelector('.pos-long')!.textContent).toBe('Page 1 of 3');
    act(() => button('Next page').click());
    expect(tiles()).toEqual(['c5', 'c6', 'c7', 'c8']);
    key('ArrowRight');
    expect(tiles()).toEqual(['c9', 'c10']);
    key('ArrowRight'); // wraps around
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
    act(() => button('Previous page').click());
    expect(tiles()).toEqual(['c9', 'c10']);
    expect(root.querySelector('main.grid')!.getAttribute('style')).toContain('--cols: 2');
  });

  it('the layout is remembered by this browser', async () => {
    localStorage.setItem(LAYOUT_KEY, '9');
    await mount();
    expect(tiles()).toHaveLength(9);
    expect(button('9 cameras (3 × 3)').getAttribute('aria-checked')).toBe('true');
  });
});

describe('header', () => {
  const sizeBtn = () => root.querySelector<HTMLButtonElement>('.bar button[aria-haspopup="dialog"]')!;
  const menuBtn = () => root.querySelector<HTMLButtonElement>('.bar button[aria-label="Menu"]')!;
  const items = () => [...root.querySelectorAll('.bar .more-menu [role="menuitem"]')].map((b) => b.textContent);

  it('one size button names the size and opens the picker, which closes after a pick', async () => {
    await mount();
    expect(sizeBtn().getAttribute('aria-label')).toBe('Cameras per page: All cameras');
    expect(root.querySelector<HTMLElement>('.bar [role="radiogroup"]')!.closest('[hidden]')).not.toBeNull();
    act(() => sizeBtn().click());
    expect(root.querySelector<HTMLElement>('.bar [role="radiogroup"]')!.closest('[hidden]')).toBeNull();
    expect(document.activeElement!.getAttribute('aria-label')).toBe('All cameras'); // the chosen size
    act(() => button('4 cameras (2 × 2)').click());
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
    expect(sizeBtn().getAttribute('aria-expanded')).toBe('false');
    expect(sizeBtn().getAttribute('aria-label')).toBe('Cameras per page: 4 cameras (2 × 2)');
    expect(sizeBtn().textContent).toBe('2×2');
    expect(document.activeElement).toBe(sizeBtn());
  });

  it('View and the size button sit together in one group; the size button says All', async () => {
    await mount();
    const group = root.querySelector('.bar .tool-group')!;
    expect(group.querySelector('.view-btn')).not.toBeNull();
    expect(group.contains(sizeBtn())).toBe(true);
    expect(sizeBtn().textContent).toBe('All');
  });

  it('the View menu ticks the current view, gives camera counts and starts on the current view', async () => {
    await mount();
    const view = root.querySelector<HTMLButtonElement>('.bar .view-btn')!;
    expect(view.getAttribute('aria-label')).toBe('View: All cameras');
    expect(view.getAttribute('aria-haspopup')).toBe('menu');
    const all = root.querySelector('.view-menu [data-value=""]')!;
    expect(all.getAttribute('role')).toBe('menuitemradio');
    expect(all.getAttribute('aria-checked')).toBe('true');
    expect(all.querySelector('.view-item-meta')!.textContent).toBe('10 cameras');
    act(() => view.click());
    expect(document.activeElement).toBe(all);
  });

  it('Arrange, Settings and Log out live in one Menu', async () => {
    await mount();
    expect(menuBtn().getAttribute('aria-haspopup')).toBe('menu');
    expect(items()).toEqual(['Arrange', 'Settings', 'Log out']);
    expect(root.querySelectorAll('.bar > .bar-tools > button, .bar > .bar-end > button')).toHaveLength(0);
  });

  it('the Menu has no Arrange where settings cannot be changed', async () => {
    canEdit = false;
    await mount();
    expect(items()).toEqual(['Settings', 'Log out']);
  });
});

describe('header on a narrow window (under 900 px)', () => {
  // A stand-in for window.matchMedia: `narrow` answers the header's query.
  let narrow: boolean;
  let listeners: Set<() => void>;
  const NARROW = '(max-width: 899px)';
  beforeEach(() => {
    narrow = true;
    listeners = new Set();
    vi.stubGlobal('matchMedia', (q: string) => ({
      get matches() {
        return q === NARROW && narrow;
      },
      media: q,
      addEventListener: (_: string, f: () => void) => listeners.add(f),
      removeEventListener: (_: string, f: () => void) => listeners.delete(f),
    }));
  });
  const strip = () => root.querySelector<HTMLElement>('.bar .bar-tools > [role="radiogroup"][aria-label="Cameras per page"]');

  it('View sits beside the Menu, the size buttons are a strip of their own, no size button', async () => {
    await mount();
    const end = root.querySelector('.bar .bar-end')!;
    const view = end.querySelector('.view-btn')!;
    const menu = end.querySelector('button[aria-label="Menu"]')!;
    expect(view.compareDocumentPosition(menu) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(root.querySelector('.bar .size-btn')).toBeNull();
    expect(strip()).not.toBeNull();
    expect(strip()!.closest('[hidden]')).toBeNull();
    expect([...strip()!.querySelectorAll('[role="radio"]')].map((b) => b.getAttribute('aria-label'))).toEqual([
      'All cameras', 'One camera', '4 cameras (2 × 2)', '9 cameras (3 × 3)', '16 cameras (4 × 4)',
    ]);
    act(() => button('4 cameras (2 × 2)').click());
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
    expect(button('4 cameras (2 × 2)').getAttribute('aria-checked')).toBe('true');
  });

  it('switches between the two headers when the window is resized', async () => {
    await mount();
    expect(strip()).not.toBeNull();
    narrow = false;
    act(() => listeners.forEach((f) => f()));
    expect(strip()).toBeNull();
    expect(root.querySelector('.bar .bar-tools .size-btn')).not.toBeNull();
    expect(root.querySelector('.bar .bar-tools .view-btn')).not.toBeNull();
  });

  it('hides View and the strip while arranging', async () => {
    await mount();
    act(() => button('Arrange').click());
    expect(root.querySelector('.bar .view-btn')).toBeNull();
    expect(strip()).toBeNull();
  });
});

describe('on a phone (under 640 px: one camera per row)', () => {
  let phone: boolean;
  let listeners: Set<() => void>;
  beforeEach(() => {
    phone = true;
    listeners = new Set();
    // a phone is narrow too; a tablet is narrow only
    vi.stubGlobal('matchMedia', (q: string) => ({
      get matches() {
        return q === '(max-width: 899px)' || (q === '(max-width: 639px)' && phone);
      },
      media: q,
      addEventListener: (_: string, f: () => void) => listeners.add(f),
      removeEventListener: (_: string, f: () => void) => listeners.delete(f),
    }));
  });

  it('shows every camera on one page whatever size is chosen, with no size buttons or pager', async () => {
    localStorage.setItem(LAYOUT_KEY, '4');
    await mount();
    expect(tiles()).toEqual(order);
    expect(root.querySelector('.bar [role="radiogroup"]')).toBeNull();
    expect(root.querySelector('.bar .size-btn')).toBeNull();
    expect(root.querySelector('.bar .pager')).toBeNull();
    expect(root.querySelector('.bar .bar-end .view-btn')).not.toBeNull(); // View stays
    expect(localStorage.getItem(LAYOUT_KEY)).toBe('4'); // the chosen size is kept for wider screens
  });

  it('pages again by the chosen size once the window is wider', async () => {
    localStorage.setItem(LAYOUT_KEY, '4');
    await mount();
    phone = false;
    act(() => listeners.forEach((f) => f()));
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
    expect(root.querySelector('.bar [role="radiogroup"]')).not.toBeNull();
    expect(root.querySelector('.bar .pager')).not.toBeNull();
  });

  it('page keys do nothing: there is one page', async () => {
    localStorage.setItem(LAYOUT_KEY, '4');
    await mount();
    key('ArrowRight');
    expect(tiles()).toEqual(order);
  });
});

describe('arrange', () => {
  it('is offered only where settings may be changed', async () => {
    canEdit = false;
    await mount();
    expect(button('Arrange')).toBeUndefined();
  });

  it('off the home network the settings list is read once, not polled', async () => {
    canEdit = false;
    await mount();
    await act(async () => { await vi.advanceTimersByTimeAsync(3 * POLL_MS); });
    const reads = (fetch as unknown as { mock: { calls: [string][] } }).mock.calls.filter(([u]) => u === '/api/settings/cameras');
    expect(reads).toHaveLength(1);
  });

  it('moves a camera with the keyboard and saves the order for every device', async () => {
    await mount();
    act(() => button('Arrange').click());
    expect(tiles()).toHaveLength(0); // no video while arranging
    const cards = () => [...root.querySelectorAll('.arrange-card')];
    expect(cards()).toHaveLength(10);
    expect(button('Save order').disabled).toBe(true);
    key('ArrowRight', cards()[0]);
    expect(cards().map((c) => c.getAttribute('data-sort-id')).slice(0, 3)).toEqual(['c2', 'c1', 'c3']);
    expect(root.querySelector('[role="status"]')!.textContent).toBe('Cam c1: position 2 of 10');
    act(() => button('Save order').click());
    await flush();
    await flush();
    expect(posted).toEqual([{ ids: ['c2', 'c1', ...order.slice(2)] }]);
    expect(root.querySelector('.arrange')).toBeNull();
    expect(tiles().slice(0, 2)).toEqual(['c2', 'c1']);
  });

  it('shows why a save failed and stays in arrange mode', async () => {
    orderStatus = 403;
    await mount();
    act(() => button('Arrange').click());
    key('End', root.querySelector('.arrange-card')!);
    act(() => button('Save order').click());
    await flush();
    expect(root.querySelector('[role="alert"]')!.textContent).toContain('home network');
    expect(root.querySelector('.arrange')).not.toBeNull();
  });

  it('Esc with a new order asks first; Discard cancels without saving', async () => {
    await mount();
    act(() => button('Arrange').click());
    key('ArrowRight', root.querySelector('.arrange-card')!);
    key('Escape');
    expect(root.querySelector('[role="alertdialog"]')!.textContent).toContain('Discard the new camera order?');
    act(() => [...root.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].find((b) => b.textContent === 'Discard')!.click());
    expect(root.querySelector('.arrange')).toBeNull();
    expect(posted).toEqual([]);
    expect(tiles()[0]).toBe('c1');
  });

  it('holds a page update while arranging; reloads once Arrange closes', async () => {
    const reload = vi.fn<() => void>();
    sessionStorage.clear();
    updateTesting.reset('index-old.js', reload);
    try {
      await mount();
      act(() => button('Arrange').click());
      act(() => noteBuild(new Response('{}', { headers: { 'X-Cctv-Build': 'index-new.js' } })));
      expect(reload).not.toHaveBeenCalled();
      key('Escape');
      expect(reload).toHaveBeenCalledTimes(1);
    } finally {
      updateTesting.reset('', () => {});
    }
  });

  it('Esc with nothing moved closes at once', async () => {
    await mount();
    act(() => button('Arrange').click());
    key('Escape');
    expect(root.querySelector('.arrange')).toBeNull();
  });
});

describe('idle', () => {
  it('marks the page idle after 10 s without the mouse, so the tile controls hide', async () => {
    await mount();
    const page = root.querySelector('.page')!;
    expect(page.classList.contains('idle')).toBe(false);
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(page.classList.contains('idle')).toBe(true);
    act(() => {
      window.dispatchEvent(new Event('pointermove'));
    });
    expect(page.classList.contains('idle')).toBe(false);
  });
});
