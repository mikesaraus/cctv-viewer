// @vitest-environment jsdom
// Settings → Layouts: the layout groups card (list, add/edit sheet, delete,
// the Public switch, the public link and the viewer cap).
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Group } from '../api';
import { Layouts } from './Layouts';

type Call = { url: string; method: string; body: unknown };
type Reply = { status: number; body?: unknown };
let calls: Call[];
let routes: Record<string, (body: any) => Reply>;
let groups: Group[];
let pub: string;
let max: number;
let root: HTMLElement;
let copied: string[];

const list = () => ({ groups, public: pub, publicMax: max, canEdit: true });
const ok = () => ({ status: 200, body: list() });

beforeEach(() => {
  vi.useFakeTimers();
  groups = [
    { id: 'store', name: 'Store', cameras: ['c3', 'c2'], layout: 1 },
    { id: 'home', name: 'Home', cameras: ['c1'], layout: 'all' },
  ];
  pub = 'home';
  max = 10;
  copied = [];
  routes = {
    'GET /api/groups': ok,
    'POST /api/groups': (b) => {
      groups = [...groups, { id: b.name.toLowerCase(), ...b }];
      return ok();
    },
    'PUT /api/groups/store': (b) => {
      groups = groups.map((g) => (g.id === 'store' ? { ...g, ...b } : g));
      return ok();
    },
    'DELETE /api/groups/store': () => {
      groups = groups.filter((g) => g.id !== 'store');
      if (pub === 'store') pub = '';
      return ok();
    },
    'POST /api/groups/public': (b) => {
      if (b.id !== undefined) pub = b.id;
      if (b.publicMax) max = b.publicMax;
      return ok();
    },
  };
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });
    const route = routes[`${method} ${url}`];
    const r = route ? route(body) : { status: 404, body: { error: 'not_found' } };
    return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status });
  }));
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText: async (t: string) => void copied.push(t) },
  });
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
const mount = async () => {
  act(() => render(<Layouts onError={() => false} />, root));
  await flush();
};
const button = (name: string) =>
  [...root.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.getAttribute('aria-label') === name || b.textContent?.trim() === name,
  )!;
const click = async (el: HTMLElement) => {
  act(() => el.click());
  await flush();
};
const typeInto = (el: HTMLInputElement, v: string) =>
  act(() => {
    el.value = v;
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
const input = (name: string) => root.querySelector<HTMLInputElement>(`[name="${name}"]`)!;
const writes = () => calls.filter((c) => c.method !== 'GET');
const rows = () => [...root.querySelectorAll('.group-row')].map((r) => r.querySelector('.group-name')!.textContent);
const sw = (name: string) => root.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="Public: ${name}"]`)!;
describe('the list', () => {
  it('shows each layout with its camera count and grid size', async () => {
    await mount();
    expect(rows()).toEqual(['Store', 'Home']);
    const store = root.querySelector('.group-row')!;
    expect(store.querySelector('.group-meta')!.textContent).toBe('2 cameras · one per page');
    expect(root.querySelectorAll('.group-row')[1].querySelector('.group-meta')!.textContent).toBe('1 camera · all on one page');
  });

  it('says where to make one when there are no layouts', async () => {
    groups = [];
    pub = '';
    await mount();
    expect(root.querySelector('.empty')!.textContent).toBe('No layouts yet. Make one on the camera grid: View → New layout.');
  });

  it('points to the grid for making layouts, and has no New or Delete here', async () => {
    await mount();
    expect(root.querySelector('.card .hint')!.textContent).toContain('View → New layout');
    expect(root.querySelector('.card .hint')!.textContent).toContain('Edit opens a layout on the grid');
    const names = [...root.querySelectorAll('button')].map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim());
    expect(names.filter((n) => /^(New layout|Delete)/.test(n ?? ''))).toEqual([]);
  });
});

describe('public view', () => {
  it('has one public layout: switching one on switches the other off', async () => {
    await mount();
    expect(sw('Home').getAttribute('aria-checked')).toBe('true');
    expect(sw('Store').getAttribute('aria-checked')).toBe('false');
    await click(sw('Store'));
    expect(writes()).toEqual([{ url: '/api/groups/public', method: 'POST', body: { id: 'store' } }]);
    expect(sw('Store').getAttribute('aria-checked')).toBe('true');
    expect(sw('Home').getAttribute('aria-checked')).toBe('false');
  });

  it('switches the public view off', async () => {
    await mount();
    await click(sw('Home'));
    expect(writes()).toEqual([{ url: '/api/groups/public', method: 'POST', body: { id: '' } }]);
    expect(sw('Home').getAttribute('aria-checked')).toBe('false');
  });

  it('shows the public link with a Copy button on the public row', async () => {
    await mount();
    const link = root.querySelector('.public-link a')!;
    expect(link.textContent).toBe(`${location.origin}/public`);
    expect(link.closest('.group-row')!.querySelector('.group-name')!.textContent).toBe('Home');
    await click(button('Copy link'));
    expect(copied).toEqual([`${location.origin}/public`]);
    expect(root.querySelector('[role="status"]')!.textContent).toBe('Link copied.');
  });

  it('copies the link on plain http too (no clipboard API there)', async () => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
    const exec = vi.fn((cmd: string) => {
      copied.push(`${cmd}:${(document.activeElement as HTMLTextAreaElement).value}`);
      return true;
    });
    Object.defineProperty(document, 'execCommand', { configurable: true, value: exec });
    await mount();
    await click(button('Copy link'));
    expect(copied).toEqual([`copy:${location.origin}/public`]);
    expect(root.querySelector('[role="status"]')!.textContent).toBe('Link copied.');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('saves the viewer cap on blur, kept to 1-50', async () => {
    await mount();
    expect(input('publicMax').value).toBe('10');
    typeInto(input('publicMax'), '80');
    act(() => void input('publicMax').dispatchEvent(new Event('blur')));
    await flush();
    expect(writes()).toEqual([{ url: '/api/groups/public', method: 'POST', body: { publicMax: 50 } }]);
    expect(input('publicMax').value).toBe('50');
    typeInto(input('publicMax'), 'abc');
    act(() => void input('publicMax').dispatchEvent(new Event('blur')));
    await flush();
    expect(writes()).toHaveLength(1);
    expect(input('publicMax').value).toBe('50');
  });

  it('steps the viewer cap with − and +, saving each step and stopping at 1 and 50', async () => {
    await mount();
    await click(button('More public viewers'));
    expect(input('publicMax').value).toBe('11');
    await click(button('Fewer public viewers'));
    expect(writes().map((w) => w.body)).toEqual([{ publicMax: 11 }, { publicMax: 10 }]);
    max = 50;
    typeInto(input('publicMax'), '50');
    act(() => void input('publicMax').dispatchEvent(new Event('blur')));
    await flush();
    expect(button('More public viewers').disabled).toBe(true);
    typeInto(input('publicMax'), '1');
    act(() => void input('publicMax').dispatchEvent(new Event('blur')));
    await flush();
    expect(button('Fewer public viewers').disabled).toBe(true);
    expect(button('More public viewers').disabled).toBe(false);
  });

  it('tells a viewer off the home network that layouts are edited from home', async () => {
    routes['POST /api/groups/public'] = () => ({ status: 403, body: { error: 'not_here' } });
    await mount();
    await click(sw('Store'));
    expect(root.querySelector('[role="alert"]')!.textContent).toBe('Layouts can only be changed from the home network.');
    expect(sw('Home').getAttribute('aria-checked')).toBe('true');
  });
});

describe('edit', () => {
  it('each layout has an Edit button that asks to open it on the grid', async () => {
    const onEdit = vi.fn();
    act(() => render(<Layouts onError={() => false} onEdit={onEdit} />, root));
    await flush();
    await click(button('Edit Store'));
    expect(onEdit).toHaveBeenCalledWith('store');
    expect(writes()).toEqual([]);
  });
});

describe('row summary', () => {
  it('says how many cameras and the grid size without a second camera count', async () => {
    groups = [...groups, { id: 'yard', name: 'Yard', cameras: ['c1', 'c2', 'c3'], layout: 4 }];
    await mount();
    const meta = [...root.querySelectorAll('.group-row')].map((r) => r.querySelector('.group-meta')?.textContent);
    expect(meta).toEqual(['2 cameras · one per page', '1 camera · all on one page', '3 cameras · 2 × 2 grid']);
  });
});

describe('Layouts order', () => {
  const order = () => [...root.querySelectorAll('ul.groups > li')].map((l) => l.getAttribute('data-id'));
  const grip = (name: string) => root.querySelector<HTMLButtonElement>(`button[aria-label="Move ${name}"]`)!;
  const press = (el: Element, key: string) =>
    act(() => {
      el.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    });
  beforeEach(() => {
    routes['POST /api/groups/order'] = (b) => {
      groups = (b.ids as string[]).map((id) => groups.find((g) => g.id === id)!);
      return ok();
    };
  });

  it('each layout has a drag handle, and the hint says the View menu follows', async () => {
    await mount();
    expect(grip('Store').getAttribute('data-sort-handle')).not.toBeNull();
    expect(grip('Home')).not.toBeNull();
    expect(document.getElementById(grip('Store').getAttribute('aria-describedby')!)!.textContent).toContain('View menu');
  });

  it('↓ on a handle moves the layout, saves the order and keeps focus on the handle', async () => {
    await mount();
    expect(order()).toEqual(['store', 'home']);
    grip('Store').focus();
    press(grip('Store'), 'ArrowDown');
    expect(order()).toEqual(['home', 'store']); // at once
    await flush();
    expect(calls.filter((c) => c.url === '/api/groups/order').map((c) => c.body)).toEqual([{ ids: ['home', 'store'] }]);
    expect(document.activeElement).toBe(grip('Store'));
    expect(root.textContent).toContain('Store moved to position 2 of 2.');
    press(grip('Store'), 'ArrowDown'); // already last
    await flush();
    expect(calls.filter((c) => c.url === '/api/groups/order')).toHaveLength(1);
  });

  it('a list changed elsewhere says so and shows the server order', async () => {
    routes['POST /api/groups/order'] = () => ({ status: 409, body: { error: 'conflict' } });
    await mount();
    press(grip('Store'), 'ArrowDown');
    await flush();
    await flush();
    expect(root.querySelector('[role="alert"]')!.textContent).toContain('The layouts changed elsewhere');
    expect(order()).toEqual(['store', 'home']);
  });

  it('has no handle with only one layout', async () => {
    groups = groups.slice(0, 1);
    await mount();
    expect(root.querySelector('.grip')).toBeNull();
  });
});
