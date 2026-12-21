// @vitest-environment jsdom
// Settings: tabs, pending camera changes, the Apply bar and the leave prompt.
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { SettingsCamera, SettingsList } from '../api';
import { Settings } from './Settings';

type Reply = { status: number; body?: unknown };
let calls: { url: string; method: string }[];
let routes: Record<string, () => Reply>;
let root: HTMLElement;
let onBack: Mock<() => void>;

const tapo: SettingsCamera = {
  id: 'fake-tapo', type: 'tapo', address: '127.0.0.1', label: 'Fake Tapo', enabled: true,
  quality: 'sd', port: 18554, probe: 18554, login: { set: true },
};
const gate: SettingsCamera = { ...tapo, id: 'gate', label: 'Gate' };
const none = { count: 0, cameras: {}, removed: [] };
const listOf = (cameras: SettingsCamera[], pending: SettingsList['pending'] = none, more: Partial<SettingsList> = {}): SettingsList => ({
  canEdit: true, comments: false, decoder: true, cameras, pending, ...more,
});
const twoPending = listOf([tapo, gate], {
  count: 2,
  cameras: { gate: 'new', 'fake-tapo': 'changed', old: 'removed' } as Record<string, 'new' | 'changed' | 'removed'>,
  removed: [{ id: 'old', label: 'Old Cam', type: 'tapo' }],
});

const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const mount = async () => {
  act(() => render(<Settings onBack={onBack} onSignedOut={() => {}} onSetupNeeded={() => {}} />, root));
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
const tabs = () => [...root.querySelectorAll<HTMLElement>('[role="tab"]')];
const key = async (el: HTMLElement, k: string) => {
  act(() => {
    el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true }));
  });
  await flush();
};
const bar = () => root.querySelector<HTMLElement>('.apply-bar');
const status = () => root.querySelector('[role="status"]')!.textContent;

beforeEach(() => {
  vi.useFakeTimers();
  sessionStorage.clear();
  calls = [];
  routes = {
    'GET /api/settings/cameras': () => ({ status: 200, body: listOf([tapo]) }),
    'GET /api/cameras': () => ({ status: 200, body: [] }),
    'GET /api/groups': () => ({ status: 200, body: { groups: [], public: '', publicMax: 10, canEdit: true } }),
  };
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    calls.push({ url, method });
    const r = routes[`${method} ${url}`]?.() ?? { status: 404, body: { error: 'not_found' } };
    return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status });
  }));
  onBack = vi.fn<() => void>();
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('Settings tabs', () => {
  it('has Cameras, Layouts and General tabs; arrow keys move; the choice is kept', async () => {
    await mount();
    expect(root.querySelector('[role="tablist"]')).not.toBeNull();
    expect(tabs().map((t) => t.textContent)).toEqual(['Cameras', 'Layouts', 'General']);
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true');
    expect(root.querySelector('[name="current"]')).toBeNull();
    tabs()[0].focus();
    await key(tabs()[0], 'ArrowRight');
    expect(tabs()[1].getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(tabs()[1]);
    await key(tabs()[1], 'ArrowRight');
    expect(tabs()[2].getAttribute('aria-selected')).toBe('true');
    expect(root.querySelector('[name="current"]')).not.toBeNull();
    expect(root.querySelector('[role="tabpanel"]')!.getAttribute('aria-labelledby')).toBe(tabs()[2].id);
    expect(sessionStorage.getItem('cctv.settings.tab')).toBe('general');
    await key(tabs()[2], 'ArrowRight'); // wraps
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true');
    await click(tabs()[2]);
    render(null, root);
    await mount();
    expect(tabs()[2].getAttribute('aria-selected')).toBe('true');
  });

  it('has no Layouts tab off the home network, and a kept Layouts choice falls back to Cameras', async () => {
    sessionStorage.setItem('cctv.settings.tab', 'layouts');
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo], none, { canEdit: false }) });
    await mount();
    expect(tabs().map((t) => t.textContent)).toEqual(['Cameras', 'General']);
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true');
  });
});

describe('Pending changes', () => {
  it('after a save with 2 pending, shows the bar, badges and a struck-through removed row', async () => {
    routes['POST /api/settings/cameras/fake-tapo/enabled'] = () => ({ status: 200, body: twoPending });
    await mount();
    expect(bar()).toBeNull();
    await click(root.querySelector<HTMLButtonElement>('[role="switch"]')!);
    expect(bar()!.textContent).toContain('2 changes not applied');
    expect(button('Apply now')).toBeDefined();
    expect(button('Undo all')).toBeDefined();
    expect(status()).toContain('Saved');
    const row = (id: string) => root.querySelector<HTMLElement>(`ul.cams > li[data-id="${id}"]`)!;
    expect(row('gate').querySelector('.badge.pending')!.textContent).toBe('New');
    expect(row('fake-tapo').querySelector('.badge.pending')!.textContent).toBe('Changed');
    const gone = row('old');
    expect(gone.classList.contains('removed')).toBe(true);
    expect(gone.querySelector('s')!.textContent).toBe('Old Cam');
    expect(gone.querySelector('.badge.pending')!.textContent).toBe('Removed');
    expect(gone.querySelectorAll('button')).toHaveLength(0);
  });

  it('says 1 change for one', async () => {
    routes['GET /api/settings/cameras'] = () => ({
      status: 200, body: listOf([tapo, gate], { count: 1, cameras: { gate: 'new' }, removed: [] }),
    });
    await mount();
    expect(bar()!.textContent).toContain('1 change not applied');
  });

  it('Apply now posts /api/settings/apply, then the bar goes and the status says Applied', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: twoPending });
    routes['POST /api/settings/apply'] = () => ({ status: 200, body: listOf([tapo, gate]) });
    await mount();
    await click(button('Apply now')!);
    expect(calls.filter((c) => c.method === 'POST').map((c) => c.url)).toEqual(['/api/settings/apply']);
    expect(bar()).toBeNull();
    expect(status()).toMatch(/^Applied/);
    expect(root.querySelector('ul.cams > li[data-id="old"]')).toBeNull();
  });

  it('a failed Apply keeps the bar and says it failed', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: twoPending });
    routes['POST /api/settings/apply'] = () => ({ status: 500, body: { error: 'apply_failed' } });
    await mount();
    await click(button('Apply now')!);
    expect(bar()!.textContent).toContain("Couldn't apply");
    expect(bar()!.textContent).toContain('2 changes not applied');
  });

  it('Undo all posts /api/settings/undo and shows the list it returns', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: twoPending });
    routes['POST /api/settings/undo'] = () => ({ status: 200, body: listOf([tapo]) });
    await mount();
    await click(button('Undo all')!);
    expect(calls.filter((c) => c.method === 'POST').map((c) => c.url)).toEqual(['/api/settings/undo']);
    expect(bar()).toBeNull();
    expect(root.querySelectorAll('ul.cams > li')).toHaveLength(1);
  });

  it('has no bar where settings are read-only', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: { ...twoPending, canEdit: false } });
    await mount();
    expect(bar()).toBeNull();
  });
});

describe('Leaving with pending changes', () => {
  beforeEach(() => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: twoPending });
  });
  const dialog = () => root.querySelector<HTMLElement>('[role="alertdialog"]');

  it('Back asks Apply now / Later / Cancel; Cancel stays', async () => {
    await mount();
    await click(button('← Back')!);
    expect(onBack).not.toHaveBeenCalled();
    const d = dialog()!;
    expect([...d.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Cancel', 'Later', 'Apply now']);
    await click(button('Cancel')!);
    expect(dialog()).toBeNull();
    expect(onBack).not.toHaveBeenCalled();
  });

  it('Later leaves without applying', async () => {
    await mount();
    await click(button('← Back')!);
    await click(button('Later')!);
    expect(onBack).toHaveBeenCalled();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('Apply now in the prompt applies, then leaves', async () => {
    routes['POST /api/settings/apply'] = () => ({ status: 200, body: listOf([tapo, gate]) });
    await mount();
    await click(button('← Back')!);
    await click([...dialog()!.querySelectorAll('button')].find((b) => b.textContent === 'Apply now')!);
    expect(calls.filter((c) => c.method === 'POST').map((c) => c.url)).toEqual(['/api/settings/apply']);
    expect(onBack).toHaveBeenCalled();
  });

  it('Back with nothing pending leaves at once', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo]) });
    await mount();
    await click(button('← Back')!);
    expect(onBack).toHaveBeenCalled();
  });
});

describe('Pending rows', () => {
  it('keeps removed rows listed when every camera is waiting to be removed', async () => {
    routes['GET /api/settings/cameras'] = () => ({
      status: 200,
      body: listOf([], { count: 1, cameras: { 'fake-tapo': 'removed' }, removed: [{ id: 'fake-tapo', label: 'Fake Tapo', type: 'tapo' }] }),
    });
    await mount();
    expect(root.querySelector('ul.cams > li.removed s')!.textContent).toBe('Fake Tapo');
    expect(root.textContent).not.toContain('No cameras yet');
  });

  it('says a pending switch-off still runs, and a pending switch-on does not yet', async () => {
    const off = { ...tapo, enabled: false };
    const on = { ...gate, enabled: true };
    routes['GET /api/settings/cameras'] = () => ({
      status: 200,
      body: listOf([off, on], { count: 2, cameras: { 'fake-tapo': 'changed', gate: 'changed' }, removed: [] }),
    });
    routes['GET /api/cameras'] = () => ({
      status: 200,
      body: [{ id: 'fake-tapo', label: 'Fake Tapo', type: 'tapo', codec: 'h264', grid: 'g', full: 'f', reach: 'online', state: 'ok', wait: 0 }],
    });
    await mount();
    const state = (id: string) => root.querySelector(`ul.cams > li[data-id="${id}"] .cam-state`)!.textContent;
    expect(state('fake-tapo')).toBe('On until you apply');
    expect(state('gate')).toBe('Off until you apply');
  });
});

describe('Edit a layout from Settings', () => {
  const groupsBody = { groups: [{ id: 'store', name: 'Store', cameras: ['fake-tapo'], layout: 1 }], public: '', publicMax: 10, canEdit: true };

  it('goes to the grid at once with nothing pending', async () => {
    const onEditLayout = vi.fn();
    routes['GET /api/groups'] = () => ({ status: 200, body: groupsBody });
    act(() => render(<Settings onBack={onBack} onSignedOut={() => {}} onSetupNeeded={() => {}} onEditLayout={onEditLayout} />, root));
    await flush();
    await click(root.querySelector<HTMLElement>('#tab-layouts')!);
    await flush();
    await click(button('Edit Store')!);
    expect(onEditLayout).toHaveBeenCalledWith('store');
  });

  it('asks Apply now / Later / Cancel first when changes wait; Later goes on', async () => {
    const onEditLayout = vi.fn();
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: twoPending });
    routes['GET /api/groups'] = () => ({ status: 200, body: groupsBody });
    act(() => render(<Settings onBack={onBack} onSignedOut={() => {}} onSetupNeeded={() => {}} onEditLayout={onEditLayout} />, root));
    await flush();
    await click(root.querySelector<HTMLElement>('#tab-layouts')!);
    await flush();
    await click(button('Edit Store')!);
    expect(onEditLayout).not.toHaveBeenCalled();
    await click(button('Later')!);
    expect(onEditLayout).toHaveBeenCalledWith('store');
    expect(onBack).not.toHaveBeenCalled();
  });
});
