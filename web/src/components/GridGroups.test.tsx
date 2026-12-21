// @vitest-environment jsdom
// The grid's view picker: layout groups from /api/groups.
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GROUP_KEY } from '../layout';
import { Grid, POLL_MS } from './Grid';

let root: HTMLElement;
let groups: { id: string; name: string; cameras: string[]; layout: 'all' | 1 | 4 | 9 | 16 }[];
let puts: { url: string; body: unknown }[];

const cam = (id: string) => ({
  id, label: `Cam ${id}`, type: 'tapo', codec: 'h264', grid: id, full: id, reach: 'offline', state: 'ok', wait: 0,
});
const order = ['c1', 'c2', 'c3', 'c4', 'c5', 'c6'];
let publicId: string;
let viewers: number;
let asked: string[];
const list = () => ({ groups, public: publicId, publicMax: 10, canEdit: true });

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  puts = [];
  publicId = '';
  viewers = 0;
  asked = [];
  groups = [
    { id: 'store', name: 'Store', cameras: ['c5', 'c2', 'c4'], layout: 1 },
    { id: 'home', name: 'Home', cameras: ['c1'], layout: 'all' },
  ];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    asked.push(url);
    if (url === '/api/public/viewers') return new Response(JSON.stringify({ viewers }), { status: 200 });
    if (url === '/api/cameras') return new Response(JSON.stringify(order.map(cam)), { status: 200 });
    if (url === '/api/settings/cameras') {
      return new Response(JSON.stringify({ canEdit: true, comments: false, decoder: true, cameras: [] }), { status: 200 });
    }
    if (url === '/api/groups') return new Response(JSON.stringify(list()), { status: 200 });
    if (url.startsWith('/api/groups/') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body));
      puts.push({ url, body });
      groups = groups.map((g) => (`/api/groups/${g.id}` === url ? { ...g, ...body } : g));
      return new Response(JSON.stringify(list()), { status: 200 });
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
/** The View menu: its items' names, the checked one's id, and picking one. */
const viewNames = () => [...root.querySelectorAll('.view-menu .view-item-name')].map((n) => n.textContent);
const viewValue = () => root.querySelector('.view-menu [aria-checked="true"]')!.getAttribute('data-value');
const button = (name: string) =>
  [...root.querySelectorAll('button')].find((b) => b.getAttribute('aria-label') === name || b.textContent?.trim() === name)!;
const choose = (id: string) =>
  act(() => {
    root.querySelector<HTMLButtonElement>(`.view-menu [data-value="${id}"]`)!.click();
  });
const key = (k: string, target: EventTarget) =>
  act(() => {
    target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true }));
  });

async function mount() {
  act(() => render(<Grid onSignedOut={() => {}} onLogout={() => {}} />, root));
  await flush();
  await flush();
}

describe('view picker', () => {
  it('lists All cameras and the groups', async () => {
    await mount();
    expect(viewNames()).toEqual(['All cameras', 'Store', 'Home', 'New layout']);
    expect(viewValue()).toBe('');
    expect(root.querySelector('.view-menu .pop-title')!.textContent!.trim()).toBe('Layout View');
    expect(tiles()).toEqual(order);
  });

  it('shows a group: its cameras, its order and its grid size', async () => {
    await mount();
    choose('store');
    expect(tiles()).toEqual(['c5']); // layout 1: one camera per page
    expect(root.querySelector('.pager-pos .pos-long')!.textContent).toBe('Page 1 of 3');
    act(() => button('Next page').click());
    expect(tiles()).toEqual(['c2']);
    expect(localStorage.getItem(GROUP_KEY)).toBe('store');
  });

  it('remembers the view after a reload', async () => {
    localStorage.setItem(GROUP_KEY, 'home');
    await mount();
    expect(viewValue()).toBe('home');
    expect(tiles()).toEqual(['c1']);
  });

  it('falls back to All cameras when the remembered group is gone', async () => {
    localStorage.setItem(GROUP_KEY, 'deleted');
    await mount();
    expect(viewValue()).toBe('');
    expect(tiles()).toEqual(order);
  });

  // A globe in the public badge's pill (Settings → Layouts), so the public layout is known at a glance.
  it('marks the layout chosen for the public view with a globe', async () => {
    publicId = 'home';
    await mount();
    const globes = [...root.querySelectorAll('.view-menu .view-public')];
    expect(globes).toHaveLength(1);
    expect(globes[0].getAttribute('role')).toBe('img');
    expect(globes[0].getAttribute('aria-label')).toBe('Public view');
    expect(globes[0].parentElement!.matches('.badge.public')).toBe(true); // the public badge's pill
    // the tooltip sits on the whole circle: an svg <title> shows only over the globe's thin lines
    expect(globes[0].parentElement!.getAttribute('title')).toBe('Public view');
    expect(globes[0].closest('.view-item')!.getAttribute('data-value')).toBe('home');
    expect(viewNames()).toEqual(['All cameras', 'Store', 'Home', 'New layout']);
  });

  it('marks nothing while there is no public view', async () => {
    await mount();
    expect(root.querySelector('.view-menu .view-public')).toBeNull();
  });

  it('with no groups, offers only All cameras and + New layout', async () => {
    groups = [];
    await mount();
    expect(viewNames()).toEqual(['All cameras', 'New layout']);
  });

  it('keeps a size chosen in this browser for that group, until the group size changes', async () => {
    await mount();
    choose('store');
    act(() => button('All cameras').click()); // layout picker radio
    expect(tiles()).toEqual(['c5', 'c2', 'c4']);
    choose('');
    choose('store');
    expect(tiles()).toEqual(['c5', 'c2', 'c4']); // this browser's choice for Store
    render(null, root);
    groups[0].layout = 4; // changed in Settings
    await mount();
    choose('store');
    expect(root.querySelector('[role="radio"][aria-checked="true"]')!.getAttribute('aria-label')).toBe('4 cameras (2 × 2)');
  });
});

describe('arrange a group', () => {
  it('saves the order into the group, not the shared camera order', async () => {
    await mount();
    choose('store');
    act(() => button('Arrange').click());
    const cards = () => [...root.querySelectorAll('.arrange-card')].map((c) => c.getAttribute('data-sort-id'));
    expect(cards()).toEqual(['c5', 'c2', 'c4']);
    key('ArrowRight', root.querySelector('.arrange-card')!);
    act(() => button('Save layout').click());
    await flush();
    await flush();
    expect(puts).toEqual([{ url: '/api/groups/store', body: { name: 'Store', cameras: ['c2', 'c5', 'c4'], layout: 1 } }]);
    expect(root.querySelector('.arrange')).toBeNull();
    expect(tiles()).toEqual(['c2']);
  });
});

describe('arrange a group with a camera switched off', () => {
  it('keeps the switched-off camera in the group, in its place', async () => {
    groups[0].cameras = ['c5', 'c9', 'c2']; // c9 is off: /api/cameras leaves it out
    await mount();
    choose('store');
    act(() => button('Arrange').click());
    const cards = () => [...root.querySelectorAll('.arrange-card')].map((c) => c.getAttribute('data-sort-id'));
    expect(cards()).toEqual(['c5', 'c2']);
    key('ArrowRight', root.querySelector('.arrange-card')!);
    act(() => button('Save layout').click());
    await flush();
    await flush();
    expect(puts).toEqual([{ url: '/api/groups/store', body: { name: 'Store', cameras: ['c2', 'c9', 'c5'], layout: 1 } }]);
  });
});

describe('public viewers', () => {
  const badge = () => root.querySelector<HTMLElement>('.bar .count .pub-viewers');

  it('shows how many people watch the public view beside the live count', async () => {
    publicId = 'store';
    viewers = 2;
    await mount();
    expect(badge()!.textContent).toBe('2');
    expect(badge()!.getAttribute('title')).toBe('2 people watching the public view');
    expect(badge()!.getAttribute('aria-label')).toBe('2 people watching the public view');
    viewers = 1;
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(badge()!.getAttribute('title')).toBe('1 person watching the public view');
  });

  it('shows nothing while nobody watches, and appears once someone does', async () => {
    publicId = 'store';
    await mount();
    expect(badge()).toBeNull();
    viewers = 3;
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(badge()!.textContent).toBe('3');
  });

  it('does not ask while there is no public view', async () => {
    viewers = 4;
    await mount();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(asked).not.toContain('/api/public/viewers');
    expect(badge()).toBeNull();
  });
});
