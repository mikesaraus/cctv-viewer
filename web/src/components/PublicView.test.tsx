// @vitest-environment jsdom
// The public page at /public: no login, one layout group, video only.
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Camera } from '../api';
import { App } from '../App';
import { setPublicStreams, streamPath } from '../streams';
import { POLL_MS } from './Grid';
import { PUBLIC_LAYOUT_KEY, busyFrom } from './PublicView';
import { testing as siteTesting } from '../site';

let calls: string[];
let status: number;
let root: HTMLElement;

const cam = (id: string, more: Partial<Camera> = {}): Camera => ({
  id, label: `Cam ${id}`, type: 'tapo', codec: 'h264', grid: `${id}_grid`, full: id, reach: 'offline', state: 'ok', wait: 0, ...more,
});
const body = () => ({ name: 'Store', layout: 1, cameras: [cam('c2'), cam('c1')] });

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  sessionStorage.clear();
  status = 200;
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    calls.push(url);
    if (url.split('?')[0] === '/api/public') {
      return status === 200
        ? new Response(JSON.stringify(body()), { status: 200 })
        : new Response(JSON.stringify({ error: 'no_public_view' }), { status });
    }
    return new Response(JSON.stringify({ error: 'login_required' }), { status: 401 });
  }));
  history.replaceState(null, '', '/public');
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  setPublicStreams('');
  history.replaceState(null, '', '/');
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const mount = async () => {
  act(() => render(<App />, root));
  await flush();
  await flush();
};
const tiles = () => [...root.querySelectorAll('figure.tile')].map((t) => t.getAttribute('data-cam'));
const buttons = () => [...root.querySelectorAll('button')].map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim());

describe('/public', () => {
  it('shows the public layout without a login and without the signed-in API', async () => {
    await mount();
    expect(tiles()).toEqual(['c2']); // the group's order, one per page
    expect(calls).not.toContain('/api/cameras');
    expect(calls.filter((u) => u.split('?')[0] !== '/api/public')).toEqual([]);
    expect(root.querySelector('form')).toBeNull(); // no login screen
  });

  it('shows the date and time at the bottom right', async () => {
    vi.setSystemTime(new Date(2026, 11, 21, 13, 29, 47));
    await mount();
    expect(root.querySelector('.bar .clock')).toBeNull();
    expect(root.querySelector('.corner-clock .clock-date')!.textContent).toBe('2026-12-21');
    expect(root.querySelector('.corner-clock .clock-time')!.textContent).toBe('1:29:47 PM');
  });

  it('also answers at /public/', async () => {
    history.replaceState(null, '', '/public/');
    await mount();
    expect(tiles()).toEqual(['c2']);
  });

  // The server writes the public view name (else the site name) into
  // /public's <title>; the heading shows it, not the layout's name.
  it('heads the page with the public view name from the page title', async () => {
    document.title = 'Front Gate';
    siteTesting.reset();
    await mount();
    expect(root.querySelector('h1')!.textContent).toBe('Front Gate');
    document.title = '';
    siteTesting.reset();
  });

  it('has no Settings, Arrange, Log out, view picker or sound buttons', async () => {
    await mount();
    const b = buttons();
    for (const name of ['Settings', 'Arrange', 'Log out']) expect(b).not.toContain(name);
    expect(b.some((n) => /sound|mute/i.test(n ?? ''))).toBe(false);
    expect(root.querySelector('.view-btn')).toBeNull();
  });

  it('says so when there is no public view', async () => {
    status = 404;
    await mount();
    expect(root.textContent).toContain('No public view right now');
    expect(tiles()).toEqual([]);
  });

  it('reads /api/public again every 5 s', async () => {
    await mount();
    const n = calls.length;
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(calls.length).toBe(n + 1);
  });

  it('streams through /api/public/ws with a viewer id', async () => {
    await mount();
    expect(streamPath('c2_grid')).toMatch(/^\/api\/public\/ws\?src=c2_grid&v=[a-z0-9]{16,64}$/);
  });

  it('keeps the viewer id for the tab (a reload is the same viewer)', async () => {
    await mount();
    const first = streamPath('x');
    render(null, root);
    setPublicStreams('');
    await mount();
    expect(streamPath('x')).toBe(first);
  });

  it("keeps this browser's grid size under its own key", async () => {
    await mount();
    expect(root.querySelector('[role="radio"][aria-checked="true"]')!.getAttribute('aria-label')).toBe('One camera');
    act(() => root.querySelector<HTMLButtonElement>('[role="radio"][aria-label="All cameras"]')!.click());
    expect(tiles()).toEqual(['c2', 'c1']);
    expect(localStorage.getItem(PUBLIC_LAYOUT_KEY)).not.toBeNull();
    expect(localStorage.getItem('cctv.layout')).toBeNull();
  });
});

describe('busyFrom', () => {
  const list = (c: Camera, full = true) => ({ name: 'Store', layout: 1 as const, cameras: [c], full });
  it('reads a refused stream of a listed, ready camera as the viewer cap', () => {
    expect(busyFrom(list(cam('c1', { reach: 'online' })), 'c1')).toBe(true);
  });
  it('does not when the camera has a login wait, a rejected login, is gone or is asleep', () => {
    expect(busyFrom(list(cam('c1', { wait: 12 })), 'c1')).toBe(false);
    expect(busyFrom(list(cam('c1', { state: 'login_rejected' })), 'c1')).toBe(false);
    expect(busyFrom(list(cam('c1', { reach: 'online' })), 'c9')).toBe(false);
    expect(busyFrom(list(cam('c1', { reach: 'offline' })), 'c1')).toBe(false);
    expect(busyFrom(list(cam('c1', { reach: 'online' }), false), 'c1')).toBe(false); // limit not reached
  });
});
