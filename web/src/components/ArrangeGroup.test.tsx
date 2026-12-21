// @vitest-environment jsdom
// Layouts made and edited on the grid: "+ New layout" in the View menu and
// Arrange on a layout (name, size, remove, the Other cameras tray, delete).
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { mergeOrder, Grid } from './Grid';

type G = { id: string; name: string; cameras: string[]; layout: 'all' | 1 | 4 | 9 | 16 };
let root: HTMLElement;
let groups: G[];
let canEdit: boolean;
let running: string[];
let writes: { method: string; url: string; body: unknown }[];
let pub: string;
let deleteStatus: number;
let groupsDown: boolean;
const settingsCam = (id: string, enabled: boolean) => ({
  id, type: 'tapo', address: '127.0.0.1', label: `Cam ${id}`, enabled, quality: 'sd', port: 554, probe: 2020, login: { set: true },
});

const cam = (id: string) => ({
  id, label: `Cam ${id}`, type: 'tapo', codec: 'h264', grid: id, full: id, reach: 'offline', state: 'ok', wait: 0,
});
const list = () => ({ groups, public: pub, publicMax: 10, canEdit });

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  writes = [];
  canEdit = true;
  pub = '';
  deleteStatus = 200;
  groupsDown = false;
  running = ['c1', 'c2', 'c3', 'c4'];
  groups = [{ id: 'store', name: 'Store', cameras: ['c2', 'off1', 'c1'], layout: 1 }];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    if (url === '/api/cameras') return new Response(JSON.stringify(running.map(cam)), { status: 200 });
    if (url === '/api/settings/cameras') {
      const cameras = [...running.map((id) => settingsCam(id, true)), settingsCam('off1', false)];
      const pending = { count: 0, cameras: {}, removed: [] };
      return new Response(JSON.stringify({ canEdit, comments: false, decoder: true, cameras, pending }), { status: 200 });
    }
    if (url === '/api/groups' && method === 'GET' && groupsDown) return new Response(null, { status: 503 });
    if (url === '/api/groups' && method === 'GET') return new Response(JSON.stringify(list()), { status: 200 });
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    writes.push({ method, url, body });
    if (url === '/api/groups' && method === 'POST') {
      groups = [...groups, { id: 'gate', ...body }];
      return new Response(JSON.stringify(list()), { status: 200 });
    }
    if (url === '/api/groups/store' && method === 'PUT') {
      groups = groups.map((g) => (g.id === 'store' ? { ...g, ...body } : g));
      return new Response(JSON.stringify(list()), { status: 200 });
    }
    if (url === '/api/groups/store' && method === 'DELETE') {
      if (deleteStatus !== 200) return new Response(JSON.stringify({ error: 'not_found' }), { status: deleteStatus });
      groups = groups.filter((g) => g.id !== 'store');
      return new Response(JSON.stringify(list()), { status: 200 });
    }
    return new Response(null, { status: 404 });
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
const mount = async () => {
  act(() => render(<Grid onSignedOut={() => {}} onLogout={() => {}} />, root));
  await flush();
  await flush();
};
const picker = () => root.querySelector<HTMLElement>('.view-menu');
const current = () => root.querySelector('.view-menu [aria-checked="true"]')?.getAttribute('data-value');
const values = () => [...root.querySelectorAll('.view-menu [data-value]')].map((o) => o.getAttribute('data-value'));
const choose = async (v: string) => {
  act(() => root.querySelector<HTMLButtonElement>(`.view-menu [data-value="${v}"]`)!.click());
  await flush();
};
const button = (name: string) =>
  [...root.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.getAttribute('aria-label') === name || b.textContent?.trim() === name,
  );
const click = async (el: HTMLElement) => {
  act(() => el.click());
  await flush();
};
const cards = () => [...root.querySelectorAll('.arrange-card[data-sort-id]')].map((c) => c.getAttribute('data-sort-id'));
const tray = () => [...root.querySelectorAll('.arrange-tray button')].map((b) => b.textContent?.trim());
const nameInput = () => root.querySelector<HTMLInputElement>('.arrange input[name="name"]')!;
const typeName = (v: string) =>
  act(() => {
    nameInput().value = v;
    nameInput().dispatchEvent(new Event('input', { bubbles: true }));
  });
const tiles = () => [...root.querySelectorAll('figure.tile')].map((t) => t.getAttribute('data-cam'));

describe('mergeOrder with removals and additions', () => {
  it('keeps the slots of cameras not shown, drops removed ones and adds new ones at the end', () => {
    expect(mergeOrder(['c2', 'off1', 'c1'], ['c1', 'c2'])).toEqual(['c1', 'off1', 'c2']);
    expect(mergeOrder(['c2', 'off1', 'c1'], ['c1', 'c3'], new Set(['c1', 'c2']))).toEqual(['c1', 'off1', 'c3']);
    expect(mergeOrder(['c2', 'off1', 'c1'], ['c1'], new Set(['c1', 'c2']))).toEqual(['c1', 'off1']);
    expect(mergeOrder(['off1'], ['c4', 'c3'], new Set())).toEqual(['off1', 'c4', 'c3']);
  });
});

describe('New layout', () => {
  it('is the last View option, only where settings can be changed', async () => {
    await mount();
    const last = [...root.querySelectorAll('.view-menu [data-value]')].at(-1)!;
    expect([last.getAttribute('data-value'), last.textContent]).toEqual(['__new__', 'New layout']);
  });

  it('is missing off the home network', async () => {
    canEdit = false;
    await mount();
    expect(values()).not.toContain('__new__');
  });

  it('hides the View menu with no layouts off the home network', async () => {
    groups = [];
    canEdit = false;
    await mount();
    expect(picker()).toBeNull();
  });

  it('shows the View menu with no layouts yet, so a first one can be made', async () => {
    groups = [];
    await mount();
    expect(values()).toEqual(['', '__new__']);
  });

  it('opens an empty Arrange; tapping tray cameras adds them in order; Save posts and shows the new view', async () => {
    await mount();
    await choose('__new__');
    expect(root.querySelector('#arrange-h')!.textContent).toBe('New layout');
    expect(cards()).toEqual([]);
    expect(tray()).toEqual(['Cam c1', 'Cam c2', 'Cam c3', 'Cam c4']);
    await click(button('Add Cam c3')!);
    await click(button('Add Cam c1')!);
    expect(cards()).toEqual(['c3', 'c1']);
    expect(tray()).toEqual(['Cam c2', 'Cam c4']);
    typeName('Gate');
    await click(root.querySelector<HTMLElement>('.arrange [role="radio"][aria-label="4 cameras (2 × 2)"]')!);
    await click(button('Save layout')!);
    expect(writes).toEqual([{ method: 'POST', url: '/api/groups', body: { name: 'Gate', cameras: ['c3', 'c1'], layout: 4 } }]);
    await flush();
    expect(root.querySelector('.arrange')).toBeNull();
    expect(current()).toBe('gate');
    expect(tiles()).toEqual(['c3', 'c1']);
  });

  it('Save without a name or cameras shows field errors and posts nothing', async () => {
    await mount();
    await choose('__new__');
    await click(button('Save layout')!);
    expect(writes).toEqual([]);
    expect(root.querySelector('#arrange-name-err')!.textContent).toBe('Give the layout a name.');
    expect(root.querySelector('#arrange-cams-err')!.textContent).toBe('Add at least one camera.');
    expect(nameInput().getAttribute('aria-invalid')).toBe('true');
  });

  it('Cancel goes back to the view shown before', async () => {
    await mount();
    await choose('__new__');
    await click(button('Cancel')!);
    expect(root.querySelector('.arrange')).toBeNull();
    expect(current()).toBe('');
  });
});

describe('Arrange on a layout', () => {
  it('removes a card into the tray, renames and saves with PUT, keeping switched-off members', async () => {
    await mount();
    await choose('store');
    await click(button('Arrange')!);
    expect(root.querySelector('#arrange-h')!.textContent).toBe('Edit layout');
    expect(nameInput().value).toBe('Store');
    expect(cards()).toEqual(['c2', 'off1', 'c1']);
    expect(tray()).toEqual(['Cam c3', 'Cam c4']);
    await click(button('Remove Cam c2 from the layout')!);
    expect(cards()).toEqual(['off1', 'c1']);
    expect(tray()).toEqual(['Cam c2', 'Cam c3', 'Cam c4']);
    await click(button('Add Cam c4')!);
    typeName('Shop');
    await click(button('Save layout')!);
    expect(writes).toEqual([
      { method: 'PUT', url: '/api/groups/store', body: { name: 'Shop', cameras: ['off1', 'c1', 'c4'], layout: 1 } },
    ]);
    expect(root.querySelector('.arrange')).toBeNull();
  });

  it('Delete layout asks first, then deletes and falls back to All cameras', async () => {
    await mount();
    await choose('store');
    await click(button('Arrange')!);
    await click(button('Delete layout')!);
    const d = root.querySelector('[role="alertdialog"]')!;
    expect(d.textContent).toContain('Delete the layout Store?');
    expect(writes).toEqual([]);
    await click([...d.querySelectorAll('button')].find((b) => b.textContent === 'Delete')!);
    expect(writes).toEqual([{ method: 'DELETE', url: '/api/groups/store', body: {} }]);
    await flush();
    expect(root.querySelector('.arrange')).toBeNull();
    expect(current()).toBe('');
    expect(tiles()).toEqual(['c1', 'c2', 'c3', 'c4']);
  });

  it('Arrange on All cameras is unchanged: no name, tray or delete', async () => {
    await mount();
    await click(button('Arrange')!);
    expect(root.querySelector('#arrange-h')!.textContent).toBe('Arrange cameras');
    expect(root.querySelector('.arrange input[name="name"]')).toBeNull();
    expect(root.querySelector('.arrange-tray')).toBeNull();
    expect(button('Delete layout')).toBeUndefined();
    expect(button('Save order')).toBeDefined();
  });
});

describe('Arrange on a layout: more', () => {
  const openStore = async () => {
    await mount();
    await choose('store');
    await click(button('Arrange')!);
  };
  const dialogEl = () => root.querySelector<HTMLElement>('[role="alertdialog"]');
  const esc = () =>
    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });

  it('shows a switched-off member as a grey Off card that can be removed', async () => {
    await openStore();
    const off = root.querySelector('.arrange-card[data-sort-id="off1"]')!;
    expect(off.classList.contains('off')).toBe(true);
    expect(off.textContent).toContain('Off');
    await click(button('Remove Cam off1 from the layout')!);
    expect(tray()).not.toContain('Cam off1'); // the tray offers running cameras only
    await click(button('Save layout')!);
    expect(writes).toEqual([{ method: 'PUT', url: '/api/groups/store', body: { name: 'Store', cameras: ['c2', 'c1'], layout: 1 } }]);
  });

  it('Escape with nothing changed closes at once', async () => {
    await openStore();
    esc();
    await flush();
    expect(root.querySelector('.arrange')).toBeNull();
  });

  it('Escape or Cancel with changes asks first; Keep editing stays, Discard closes', async () => {
    await mount();
    await choose('__new__');
    await click(button('Add Cam c1')!);
    esc();
    await flush();
    expect(dialogEl()!.textContent).toContain('Discard');
    await click([...dialogEl()!.querySelectorAll('button')].find((b) => b.textContent === 'Keep editing')!);
    expect(dialogEl()).toBeNull();
    expect(cards()).toEqual(['c1']);
    await click(button('Cancel')!);
    await click([...dialogEl()!.querySelectorAll('button')].find((b) => b.textContent === 'Discard')!);
    expect(root.querySelector('.arrange')).toBeNull();
    expect(writes).toEqual([]);
  });

  it('a delete that finds the layout gone keeps the other layouts in the menu', async () => {
    groups = [...groups, { id: 'home', name: 'Home', cameras: ['c1'], layout: 'all' }];
    deleteStatus = 404;
    await openStore();
    await click(button('Delete layout')!);
    groups = groups.filter((g) => g.id !== 'store'); // someone else deleted it
    groupsDown = true; // and the next read of the list fails
    await click([...dialogEl()!.querySelectorAll('button')].find((b) => b.textContent === 'Delete')!);
    expect(root.querySelector('.arrange')).toBeNull();
    expect(values()).toContain('home');
    expect(values()).not.toContain('store');
  });

  it('warns that /public goes blank when the layout is the public one', async () => {
    pub = 'store';
    await openStore();
    await click(button('Delete layout')!);
    expect(dialogEl()!.textContent).toContain('/public');
  });
});

describe('Edit from Settings', () => {
  it('opens Arrange on the layout named by the arrange prop, once', async () => {
    const opened = vi.fn();
    act(() => render(<Grid onSignedOut={() => {}} onLogout={() => {}} arrange="store" onArrangeOpened={opened} />, root));
    await flush();
    await flush();
    await flush();
    expect(root.querySelector('#arrange-h')!.textContent).toBe('Edit layout');
    expect(picker() === null || current() === 'store').toBe(true);
    expect(opened).toHaveBeenCalledTimes(1);
  });
});
