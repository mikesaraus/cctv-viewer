// @vitest-environment jsdom
// App and Grid wiring: sign-in state, polling, logout, the full-screen route.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { App } from './App';
import { Grid, POLL_MS } from './components/Grid';
import { SETTLE_MS } from './components/FullScreen';
import { noteBuild, testing as updateTesting } from './update';
import { setSiteName, testing as siteTesting } from './site';
import { fakeFullScreen } from './fullscreen.fake';

type Call = { url: string; method: string };
let calls: Call[];
let camerasStatus: number;
let camerasBody: string;
let camerasError = 'login_required';
let setupStatus = 204;
let setupBody = '';
let loginStatus = 204;
let root: HTMLElement;

function stubFetch() {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push({ url, method: init?.method ?? 'GET' });
    if (url === '/api/cameras') {
      return camerasStatus === 200
        ? new Response(camerasBody, { status: 200 })
        : new Response(JSON.stringify({ error: camerasError }), { status: camerasStatus });
    }
    if (url === '/api/setup' && init?.method === 'POST') {
      if (setupStatus === 204) camerasStatus = 200; // the new session works
      return new Response(setupStatus === 204 ? null : setupBody, { status: setupStatus });
    }
    if (url === '/api/login') {
      return loginStatus === 204
        ? new Response(null, { status: 204 })
        : new Response('{"error":"setup_needed"}', { status: loginStatus });
    }
    return new Response(null, { status: 204 });
  }));
}

const setHidden = (hidden: boolean) => {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true });
  document.dispatchEvent(new Event('visibilitychange'));
};
const cameraFetches = () => calls.filter((c) => c.url === '/api/cameras').length;
const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
/** The header menu's Settings item. */
const settingsItem = (el: HTMLElement) =>
  [...el.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitem"]')].find((b) => b.textContent === 'Settings')!;

beforeEach(() => {
  vi.useFakeTimers();
  camerasStatus = 200;
  camerasBody = '[]';
  camerasError = 'login_required';
  setupStatus = 204;
  setupBody = '';
  loginStatus = 204;
  history.replaceState(null, '', location.pathname);
  stubFetch();
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  Object.defineProperty(document, 'hidden', { value: false, configurable: true });
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('Site name headings', () => {
  beforeEach(() => {
    document.title = 'Shop';
    siteTesting.reset();
  });
  afterEach(() => {
    document.title = '';
    siteTesting.reset();
  });

  it('heads the grid with the site name and follows a change', async () => {
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelector('.page h1')!.textContent).toBe('Shop');
    act(() => setSiteName('Store'));
    expect(root.querySelector('.page h1')!.textContent).toBe('Store');
  });

  it('shows the date and time small at the bottom right, not in the header', async () => {
    vi.setSystemTime(new Date(2026, 11, 21, 13, 29, 47));
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelector('.page .bar .clock')).toBeNull();
    const corner = root.querySelector('.page > .corner-clock')!;
    expect(corner.getAttribute('aria-hidden')).toBeNull();
    expect(corner.querySelector('.clock .clock-date')!.textContent).toBe('2026-12-21');
    expect(corner.querySelector('.clock .clock-time')!.textContent).toBe('1:29:47 PM');
  });

  it('heads the login view with the site name', async () => {
    camerasStatus = 401;
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelector('.login h1')!.textContent).toBe('Shop');
  });
});

describe('App', () => {
  it('shows the login view when /api/cameras answers 401', async () => {
    camerasStatus = 401;
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelector('input[type="password"]')).not.toBeNull();
    expect(root.textContent).toContain('Keep me signed in');
  });

  it('logout posts /api/logout, then shows the login view', async () => {
    act(() => render(<App />, root));
    await flush();
    const button = [...root.querySelectorAll('button')].find((b) => b.textContent === 'Log out')!;
    expect(button).toBeDefined();
    act(() => button.click());
    await flush();
    expect(calls).toContainEqual({ url: '/api/logout', method: 'POST' });
    expect(root.querySelector('input[type="password"]')).not.toBeNull();
  });
});

describe('Setup and Settings routes', () => {
  const typeInto = (el: HTMLInputElement, v: string) =>
    act(() => {
      el.value = v;
      el.dispatchEvent(new Event('input', { bubbles: true }));
    });
  const submit = async () => {
    act(() => { root.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
    await flush();
  };
  const fill = (a: string, b: string) => {
    const [p, c] = [...root.querySelectorAll<HTMLInputElement>('input[type="password"]')];
    typeInto(p, a);
    typeInto(c, b);
  };
  const needSetup = async () => {
    camerasStatus = 401;
    camerasError = 'setup_needed';
    act(() => render(<App />, root));
    await flush();
  };

  it('shows Setup when /api/cameras answers 401 setup_needed', async () => {
    await needSetup();
    const pw = root.querySelectorAll<HTMLInputElement>('input[type="password"]');
    expect(pw).toHaveLength(2);
    expect([...pw].every((i) => i.autocomplete === 'new-password')).toBe(true);
    expect(root.textContent).toContain('Remember');
  });

  it('Login answering setup_needed switches to Setup', async () => {
    camerasStatus = 401;
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelectorAll('input[type="password"]')).toHaveLength(1);
    loginStatus = 401;
    typeInto(root.querySelector('input[type="password"]')!, 'whatever1');
    await submit();
    expect(root.querySelectorAll('input[type="password"]')).toHaveLength(2);
  });

  it('shows a mismatch and a too-short password under the field and posts nothing', async () => {
    await needSetup();
    fill('longenough', 'different');
    await submit();
    expect(root.querySelector('.error')!.textContent).toContain('do not match');
    fill('short', 'short');
    await submit();
    expect(root.querySelector('.error')!.textContent).toContain('at least 8');
    expect(calls.filter((c) => c.url === '/api/setup' && c.method === 'POST')).toHaveLength(0);
  });

  it('a successful Setup shows the grid', async () => {
    await needSetup();
    fill('longenough', 'longenough');
    await submit();
    expect(calls).toContainEqual({ url: '/api/setup', method: 'POST' });
    expect(root.querySelector('input[type="password"]')).toBeNull();
    expect(root.querySelector('.page')).not.toBeNull();
  });

  it('not_here shows the home-network message', async () => {
    await needSetup();
    setupStatus = 403;
    setupBody = '{"error":"settings_not_allowed_here"}';
    fill('longenough', 'longenough');
    await submit();
    expect(root.querySelector('.error')!.textContent).toBe('Set up from a device on the home network.');
  });

  it('already_set goes to the login screen; a server too_long shows its message', async () => {
    await needSetup();
    setupStatus = 400;
    setupBody = '{"error":"too_long","field":"password"}';
    fill('longenough', 'longenough');
    await submit();
    expect(root.querySelector('.error')!.textContent).toBe('Use at most 72 bytes.');
    setupStatus = 409;
    setupBody = '{"error":"already_set"}';
    camerasError = 'login_required';
    await submit();
    expect(root.querySelectorAll('input[type="password"]')).toHaveLength(1);
  });

  it('#settings shows the Settings view; Back leaves it', async () => {
    location.hash = '#settings';
    act(() => render(<App />, root));
    await flush();
    expect(root.querySelector('h1')!.textContent).toBe('Settings');
    const back = [...root.querySelectorAll('button')].find((b) => b.textContent?.includes('Back'))!;
    act(() => back.click());
    await flush();
    expect(location.hash).toBe('');
    expect(root.querySelector('.page')).not.toBeNull();
  });

  it('the Settings button opens #settings and the browser Back returns to the grid', async () => {
    act(() => render(<App />, root));
    await flush();
    const gear = settingsItem(root);
    expect(gear.querySelector('[aria-hidden="true"]')).not.toBeNull();
    act(() => gear.click());
    await flush();
    expect(location.hash).toBe('#settings');
    expect(root.querySelector('h1')!.textContent).toBe('Settings');
    act(() => { history.back(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(50); });
    expect(location.hash).toBe('');
    expect(root.querySelector('.page')).not.toBeNull();
  });

  it('the browser Back with changes waiting asks first; Later then leaves', async () => {
    const inner = fetch as unknown as (u: string, i?: RequestInit) => Promise<Response>;
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/settings/cameras') {
        const cam = { id: 'g', type: 'tapo', address: '1.2.3.4', label: 'Gate', enabled: true, port: 554, probe: 2020, login: { set: true } };
        return new Response(JSON.stringify({
          canEdit: true, comments: false, decoder: true, cameras: [cam],
          pending: { count: 1, cameras: { g: 'new' }, removed: [] },
        }), { status: 200 });
      }
      return inner(url, init);
    }));
    act(() => render(<App />, root));
    await flush();
    act(() => settingsItem(root).click());
    await flush();
    expect(root.querySelector('.apply-bar')).not.toBeNull();
    act(() => { history.back(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(50); });
    expect(location.hash).toBe('#settings'); // stayed
    expect(root.querySelector('h1')!.textContent).toBe('Settings');
    const later = [...root.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].find((b) => b.textContent === 'Later')!;
    act(() => later.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(50); });
    expect(location.hash).toBe('');
    expect(root.querySelector('.page h1')!.textContent).toBe('CCTV Viewer');
    // Settings opens normally again afterwards: the old request does not close it.
    act(() => settingsItem(root).click());
    await flush();
    await act(async () => { await vi.advanceTimersByTimeAsync(50); });
    expect(location.hash).toBe('#settings');
    expect(root.querySelector('h1')!.textContent).toBe('Settings');
  });

  it('an empty list says "No cameras yet." with an Open Settings button', async () => {
    act(() => render(<App />, root));
    await flush();
    expect(root.textContent).toContain('No cameras yet.');
    const open = [...root.querySelectorAll('button')].find((b) => b.textContent === 'Open Settings')!;
    act(() => open.click());
    await flush();
    expect(location.hash).toBe('#settings');
  });
});

describe('page update', () => {
  const newer = () => act(() => noteBuild(new Response('{}', { headers: { 'X-Cctv-Build': 'index-new.js' } })));
  let reload = vi.fn<() => void>();
  beforeEach(() => {
    sessionStorage.clear();
    reload = vi.fn<() => void>();
    updateTesting.reset('index-old.js', reload);
  });
  afterEach(() => updateTesting.reset('', () => {}));

  it('waits in Settings with a Reload bar, and reloads once Settings is left', async () => {
    act(() => render(<App />, root));
    await flush();
    act(() => settingsItem(root).click());
    await flush();
    newer();
    expect(reload).not.toHaveBeenCalled();
    const bar = root.querySelector('.update-bar')!;
    expect(bar.textContent).toContain('A new version of this page is ready.');
    act(() => [...root.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === '← Back')!.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(50); });
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("the bar's Reload button reloads now", async () => {
    act(() => render(<App />, root));
    await flush();
    act(() => settingsItem(root).click());
    await flush();
    newer();
    act(() => root.querySelector<HTMLButtonElement>('.update-bar button')!.click());
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('on the grid it reloads at once, with no bar', async () => {
    act(() => render(<App />, root));
    await flush();
    newer();
    expect(reload).toHaveBeenCalledTimes(1);
  });
});

describe('Grid polling', () => {
  const grid = () => act(() => render(<Grid onSignedOut={() => {}} onLogout={() => {}} />, root));

  it('polls every 5 s and stops on unmount', async () => {
    grid();
    await flush();
    expect(cameraFetches()).toBe(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(cameraFetches()).toBe(2);
    act(() => render(null, root));
    await act(async () => { await vi.advanceTimersByTimeAsync(10 * POLL_MS); });
    setHidden(false); // its visibilitychange listener is gone too
    await flush();
    expect(cameraFetches()).toBe(2);
  });

  it('does not poll while the tab is hidden, and refreshes when it is visible again', async () => {
    grid();
    await flush();
    expect(cameraFetches()).toBe(1);
    setHidden(true);
    await act(async () => { await vi.advanceTimersByTimeAsync(10 * POLL_MS); });
    expect(cameraFetches()).toBe(1);
    setHidden(false);
    await flush();
    expect(cameraFetches()).toBe(2);
  });
});

// ---------------------------------------------------------------- full screen

class FakeWS extends EventTarget {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static all: FakeWS[] = [];
  readyState = 0;
  binaryType = 'blob';
  constructor(public url: string) {
    super();
    FakeWS.all.push(this);
  }
  send() {}
  close() {
    this.readyState = 3;
  }
}

// IntersectionObserver that sees layout the way a browser does for our case:
// a target inside a display:none subtree is not intersecting.
class FakeIO {
  static all: FakeIO[] = [];
  targets: Element[] = [];
  constructor(public cb: IntersectionObserverCallback) {
    FakeIO.all.push(this);
  }
  observe(t: Element) {
    this.targets.push(t);
  }
  unobserve() {}
  disconnect() {
    this.targets = [];
  }
  takeRecords() {
    return [];
  }
}
const rendered = (el: Element) => {
  for (let e: HTMLElement | null = el as HTMLElement; e; e = e.parentElement) {
    if (e.style.display === 'none') return false;
  }
  return el.isConnected;
};
/** Delivers what a browser's observers would report after a layout. */
const layout = () =>
  act(() => {
    for (const io of FakeIO.all) {
      for (const target of io.targets) {
        const on = rendered(target);
        const entry = { target, isIntersecting: on, intersectionRatio: on ? 1 : 0 };
        io.cb([entry as unknown as IntersectionObserverEntry], io as unknown as IntersectionObserver);
      }
    }
  });

const tapo = {
  id: 'fake-tapo', label: 'Fake Tapo', type: 'tapo', codec: 'h264', grid: 'fake-tapo', full: 'fake-tapo',
  reach: 'online', state: 'ok', wait: 0,
};
const v380 = {
  id: 'fake-v380', label: 'Fake V380', type: 'v380', codec: 'h265', grid: 'fake-v380', full: 'fake-v380',
  reach: 'online', state: 'ok', wait: 0,
};
const third = { ...tapo, id: 'third', label: 'Third', grid: 'third', full: 'third' };

const page = () => root.querySelector('.page') as HTMLElement;
const gridShown = () => page().style.display !== 'none';
const fullLabel = () => root.querySelector('.fs .label')?.textContent ?? null;
const wsTo = (stream: string) => FakeWS.all.filter((w) => w.url.endsWith(`/api/ws?src=${stream}`));
const key = (k: string) =>
  act(() => {
    window.dispatchEvent(new KeyboardEvent('keydown', { key: k }));
  });
const tile = (label: string) =>
  [...root.querySelectorAll('.tile')].find((t) => t.querySelector('.label')!.textContent === label) as HTMLElement;
// jsdom queues history traversal (back) on a timer
const settle = () => act(async () => {
  await vi.advanceTimersByTimeAsync(10);
});
/** Stays on the open camera until its Player mounts, then lays out. */
const settleOn = async () => {
  await act(async () => { await vi.advanceTimersByTimeAsync(SETTLE_MS); });
  layout();
};
const app = async (hash = '') => {
  history.replaceState(null, '', `/${hash}`);
  act(() => render(<App />, root));
  await flush();
};

describe('full screen route', () => {
  beforeEach(() => {
    camerasBody = JSON.stringify([tapo, v380, third]);
    FakeWS.all = [];
    FakeIO.all = [];
    vi.stubGlobal('WebSocket', FakeWS);
    vi.stubGlobal('IntersectionObserver', FakeIO);
    vi.stubGlobal('MediaSource', { isTypeSupported: () => true });
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    HTMLMediaElement.prototype.pause = () => {};
  });
  afterEach(() => {
    history.replaceState(null, '', '/');
  });

  it('opens #/cam/<id> full screen with the grid hidden', async () => {
    await app('#/cam/fake-v380');
    expect(fullLabel()).toBe('Fake V380');
    expect(gridShown()).toBe(false);
  });

  it('falls back to the grid for an unknown id', async () => {
    await app('#/cam/nope');
    expect(fullLabel()).toBeNull();
    expect(gridShown()).toBe(true);
    expect(location.hash).toBe('');
  });

  it('tap opens full screen; the browser back button returns to the grid', async () => {
    await app();
    const before = history.length;
    act(() => tile('Fake Tapo').click());
    expect(location.hash).toBe('#/cam/fake-tapo');
    expect(history.length).toBe(before + 1);
    expect(fullLabel()).toBe('Fake Tapo');
    expect(gridShown()).toBe(false);
    history.back();
    await settle();
    expect(location.hash).toBe('');
    expect(fullLabel()).toBeNull();
    expect(gridShown()).toBe(true);
  });

  it('Esc and the back button pop the entry the tap pushed', async () => {
    await app();
    act(() => tile('Fake V380').click());
    const back = vi.spyOn(history, 'back');
    key('Escape');
    key('Escape'); // a second Esc before popstate must not leave the app
    await settle();
    expect(back).toHaveBeenCalledTimes(1);
    back.mockRestore();
    expect(location.hash).toBe('');
    expect(location.pathname).toBe('/');
    expect(gridShown()).toBe(true);
    act(() => tile('Fake V380').click());
    act(() => (root.querySelector('.fs .back') as HTMLButtonElement).click());
    await settle();
    expect(fullLabel()).toBeNull();
    expect(gridShown()).toBe(true);
  });

  it('Esc on a page opened at #/cam/<id> goes to the grid without leaving', async () => {
    await app('#/cam/fake-tapo');
    key('Escape');
    await flush();
    expect(location.hash).toBe('');
    expect(gridShown()).toBe(true);
  });

  it('arrow keys step through the polled list and wrap, replacing the history entry', async () => {
    await app();
    act(() => tile('Third').click());
    const len = history.length;
    key('ArrowRight');
    expect(fullLabel()).toBe('Fake Tapo'); // wrapped
    expect(location.hash).toBe('#/cam/fake-tapo');
    key('ArrowLeft');
    key('ArrowLeft');
    expect(fullLabel()).toBe('Fake V380');
    expect(history.length).toBe(len);
    history.back(); // still one step back to the grid
    await settle();
    expect(gridShown()).toBe(true);
  });

  // The browser's own full screen (the button in the top bar) is for watching a camera.
  it('going back to the grid leaves the browser full screen; the next camera keeps it', async () => {
    const fake = fakeFullScreen();
    try {
      await app();
      act(() => tile('Fake Tapo').click());
      act(() => (root.querySelector('.fs .fs-full') as HTMLButtonElement).click());
      expect(fake.enter).toHaveBeenCalledTimes(1);
      key('ArrowRight');
      expect(fullLabel()).toBe('Fake V380');
      expect(fake.exit).not.toHaveBeenCalled();
      expect(root.querySelector('.fs .fs-full')!.getAttribute('aria-label')).toBe('Exit full screen');
      history.back();
      await settle();
      expect(gridShown()).toBe(true);
      expect(fake.exit).toHaveBeenCalledTimes(1);
    } finally {
      fake.undo();
    }
  });

  it('going back to the grid asks nothing of a browser no longer full screen', async () => {
    const fake = fakeFullScreen();
    try {
      await app();
      act(() => tile('Fake Tapo').click());
      act(() => (root.querySelector('.fs .fs-full') as HTMLButtonElement).click());
      act(() => fake.leave()); // Esc: the browser left on its own
      history.back();
      await settle();
      expect(gridShown()).toBe(true);
      expect(fake.exit).not.toHaveBeenCalled(); // exiting twice would reject
    } finally {
      fake.undo();
    }
  });

  it('the ‹ › buttons step through the cameras and wrap, like the arrow keys', async () => {
    await app();
    act(() => tile('Fake Tapo').click());
    const count = () => root.querySelector('.fs .fs-count')!.textContent;
    const btn = (dir: string) => root.querySelector(`.fs .fs-step.${dir}`) as HTMLButtonElement;
    expect(count()).toBe('1 / 3');
    expect(btn('prev').getAttribute('aria-label')).toBe('Previous camera: Third'); // wraps
    expect(btn('next').getAttribute('aria-label')).toBe('Next camera: Fake V380');
    act(() => btn('next').click());
    expect(fullLabel()).toBe('Fake V380');
    expect(location.hash).toBe('#/cam/fake-v380');
    expect(count()).toBe('2 / 3');
    act(() => btn('prev').click());
    act(() => btn('prev').click());
    expect(fullLabel()).toBe('Third');
    expect(count()).toBe('3 / 3');
  });

  it('uses the grid poll for full screen: no second poller, status updates', async () => {
    await app('#/cam/fake-tapo');
    expect(cameraFetches()).toBe(1);
    camerasBody = JSON.stringify([{ ...tapo, reach: 'offline' }, v380]);
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(cameraFetches()).toBe(2);
    expect(root.querySelector('.fs .pill')!.textContent).toBe('Offline');
  });

  it('a camera that disappears from the poll closes full screen', async () => {
    await app('#/cam/third');
    expect(fullLabel()).toBe('Third');
    camerasBody = JSON.stringify([tapo, v380]);
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(fullLabel()).toBeNull();
    expect(gridShown()).toBe(true);
  });

  it('opens no socket for cameras passed over within 300 ms, one for the camera it stays on', async () => {
    // own stream names: attempt pacing is per stream and outlives the test
    camerasBody = JSON.stringify([
      { ...tapo, grid: 'p-tapo', full: 'p-tapo' },
      { ...v380, grid: 'p-v380', full: 'p-v380' },
      { ...third, grid: 'p-third', full: 'p-third' },
    ]);
    await app('#/cam/fake-tapo');
    layout();
    for (const _ of [1, 2, 3]) {
      act(() => {
        vi.advanceTimersByTime(SETTLE_MS / 4);
      });
      layout();
      key('ArrowRight'); // tapo -> v380 -> third -> tapo
      layout();
    }
    expect(fullLabel()).toBe('Fake Tapo');
    expect(FakeWS.all).toHaveLength(0); // the grid is hidden from the start too
    const full = () => [...wsTo('p-tapo'), ...wsTo('p-v380'), ...wsTo('p-third')];
    expect(full()).toHaveLength(0);
    act(() => {
      vi.advanceTimersByTime(SETTLE_MS - 1);
    });
    layout();
    expect(full()).toHaveLength(0);
    await settleOn();
    expect(full()).toHaveLength(1);
    expect(wsTo('p-tapo')).toHaveLength(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
    layout();
    expect(full()).toHaveLength(1);
  });

  it('moves focus off the hidden tile; a second Enter on it pushes no second entry', async () => {
    await app();
    const t = tile('Fake Tapo');
    t.focus();
    const push = vi.spyOn(history, 'pushState');
    const enter = () =>
      act(() => {
        t.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      });
    enter();
    expect(location.hash).toBe('#/cam/fake-tapo');
    expect(document.activeElement).toBe(root.querySelector('.fs .back'));
    enter(); // focus could still land there (e.g. a screen reader)
    act(() => t.click());
    expect(push).toHaveBeenCalledTimes(1);
    push.mockRestore();
    history.back(); // one Back is still enough
    await settle();
    expect(gridShown()).toBe(true);
  });

  // The grid's tiles stop the moment full screen opens (no 5 s overlap), so
  // full screen gets the browser's decoders: a TV has only a few.
  it('hidden grid tiles stop at once and never reconnect while full screen is open', async () => {
    await app();
    layout();
    expect(wsTo('fake-tapo')).toHaveLength(1);
    expect(wsTo('fake-v380')).toHaveLength(1);
    expect(wsTo('third')).toHaveLength(1);
    act(() => {
      for (const v of root.querySelectorAll('.grid video')) v.dispatchEvent(new Event('playing'));
    });

    act(() => tile('Fake Tapo').click());
    await settleOn();
    // same stream as the hidden tile, which played: full screen connects at
    // once (R21, no 20 s floor) to the same URL; the tiles' sockets are
    // already closed, with no wait for upstream's DISCONNECT_TIMEOUT
    const tapoWs = wsTo('fake-tapo');
    expect(tapoWs).toHaveLength(2);
    expect(tapoWs[1].url).toBe(tapoWs[0].url);
    expect(tapoWs[1].readyState).not.toBe(3);
    const gridPlayers = () => root.querySelectorAll('.grid cctv-video');
    expect(gridPlayers()).toHaveLength(0);
    for (const w of [tapoWs[0], ...wsTo('fake-v380'), ...wsTo('third')]) expect(w.readyState).toBe(3);

    // V380: grid and full are the same stream; it played, so full screen
    // connects at once (R21), the hidden grid player stays down
    key('ArrowRight');
    await settleOn();
    expect(fullLabel()).toBe('Fake V380');
    expect(wsTo('fake-v380')).toHaveLength(2);
    for (let i = 0; i < 12; i++) {
      await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); }); // polls re-render the grid
      layout();
    }
    expect(wsTo('fake-tapo')).toHaveLength(2); // grid tile + the full screen left behind
    expect(wsTo('third')).toHaveLength(1);
    expect(wsTo('fake-v380')).toHaveLength(2);
    expect(gridPlayers()).toHaveLength(0);

    // back to the grid: its players come back
    key('Escape');
    await settle();
    layout();
    expect(gridShown()).toBe(true);
    expect(gridPlayers()).toHaveLength(3);
    expect(wsTo('fake-tapo')).toHaveLength(3);
  });
});

// /minimal, for a TV browser that decodes one video at a time and can't play
// the Tapo's FLAC audio: the grid plays nothing, full screen plays one camera
// with video only.
describe('/minimal page', () => {
  // own streams: a player paces attempts per stream across tests
  const mTapo = { ...tapo, id: 'min-tapo', label: 'Min Tapo', grid: 'min-tapo', full: 'min-tapo' };
  const mV380 = { ...v380, id: 'min-v380', label: 'Min V380', grid: 'min-v380', full: 'min-v380' };
  beforeEach(() => {
    camerasBody = JSON.stringify([mTapo, mV380]);
    FakeWS.all = [];
    FakeIO.all = [];
    vi.stubGlobal('WebSocket', FakeWS);
    vi.stubGlobal('IntersectionObserver', FakeIO);
    vi.stubGlobal('MediaSource', { isTypeSupported: () => true });
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    HTMLMediaElement.prototype.pause = () => {};
  });
  afterEach(() => {
    history.replaceState(null, '', '/');
  });
  const minimal = async () => {
    history.replaceState(null, '', '/minimal');
    act(() => render(<App />, root));
    await flush();
    layout();
  };

  it('shows the cameras without playing any', async () => {
    await minimal();
    expect(root.querySelectorAll('.tile')).toHaveLength(2);
    expect(root.querySelectorAll('cctv-video')).toHaveLength(0);
    expect(FakeWS.all).toHaveLength(0);
    expect(tile('Min Tapo').querySelector('.pill')!.textContent).toBe('Select to view');
    expect(root.querySelector('.bar .count')!.textContent).toBe('2 cameras');
  });

  it('plays one camera full screen, video only, and nothing back on the grid', async () => {
    await minimal();
    act(() => tile('Min Tapo').click());
    await settleOn();
    expect(fullLabel()).toBe('Min Tapo');
    const players = root.querySelectorAll('cctv-video');
    expect(players).toHaveLength(1);
    expect((players[0] as unknown as { media: string }).media).toBe('video');
    expect(FakeWS.all).toHaveLength(1);
    expect(root.querySelector('.fs-sound')).toBeNull();

    key('Escape');
    await settle();
    layout();
    expect(gridShown()).toBe(true);
    expect(root.querySelectorAll('cctv-video')).toHaveLength(0);
    expect(FakeWS.all[0].readyState).toBe(3);
    expect(location.pathname).toBe('/minimal');
  });
});

// Task 12c: the V380 grid tile shows the lens chosen for the camera, in the
// grid or in full screen (same localStorage key), with CSS only.
describe('V380 lens on the grid tile', () => {
  beforeEach(() => {
    camerasBody = JSON.stringify([tapo, v380, third]);
    FakeWS.all = [];
    FakeIO.all = [];
    vi.stubGlobal('WebSocket', FakeWS);
    vi.stubGlobal('IntersectionObserver', FakeIO);
    vi.stubGlobal('MediaSource', { isTypeSupported: () => true });
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    HTMLMediaElement.prototype.pause = () => {};
    localStorage.clear();
  });
  afterEach(() => {
    history.replaceState(null, '', '/');
    localStorage.clear();
  });
  const lensButton = (scope: Element, text: string) =>
    [...scope.querySelectorAll('.lens button')].find((b) => b.textContent === text) as HTMLButtonElement;

  it('shows the lens picked in full screen after closing it', async () => {
    await app();
    expect(tile('Fake V380').classList.contains('lens-both')).toBe(true);
    act(() => tile('Fake V380').click());
    act(() => lensButton(root.querySelector('.fs')!, 'Bottom').click());
    key('Escape');
    await settle();
    expect(gridShown()).toBe(true);
    expect(tile('Fake V380').classList.contains('lens-bottom')).toBe(true);
    expect(lensButton(tile('Fake V380'), 'Bottom').getAttribute('aria-pressed')).toBe('true');
  });

  it('a lens tap on the tile opens no full screen and no WebSocket, and full screen follows it', async () => {
    await app();
    layout();
    // Attempts are paced per stream across players (Player.tsx), and earlier
    // tests ran their fake clocks ahead: wait out any floor they left.
    await act(async () => { await vi.advanceTimersByTimeAsync(5 * 60_000); });
    const t = tile('Fake V380');
    const player = t.querySelector('cctv-video');
    const sockets = wsTo('fake-v380').length;
    expect(sockets).toBeGreaterThan(0);
    act(() => lensButton(t, 'Top').click());
    expect(location.hash).toBe('');
    expect(fullLabel()).toBeNull();
    expect(t.classList.contains('lens-top')).toBe(true);
    expect(lensButton(t, 'Top').getAttribute('aria-pressed')).toBe('true');
    expect(t.querySelector('cctv-video')).toBe(player); // CSS only: same player
    // keyboard on a lens button must not open full screen either
    act(() => {
      lensButton(t, 'Bottom').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    });
    expect(location.hash).toBe('');
    await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
    expect(wsTo('fake-v380')).toHaveLength(sockets);
    expect(JSON.parse(localStorage.getItem('cctv.lens.fake-v380')!)).toEqual({ lens: 'top', base: 'both' });

    act(() => tile('Fake V380').click());
    expect(root.querySelector('.fs')!.classList.contains('lens-top')).toBe(true);
  });

  it('has no lens toggle on a Tapo tile', async () => {
    await app();
    expect(tile('Fake Tapo').querySelector('.lens')).toBeNull();
    expect([...tile('Fake Tapo').classList].some((c) => c.startsWith('lens-'))).toBe(false);
  });

  it('falls back to both on a bad stored value', async () => {
    localStorage.setItem('cctv.lens.fake-v380', 'sideways');
    await app();
    expect(tile('Fake V380').classList.contains('lens-both')).toBe(true);
  });

  it('falls back to both when storage throws, and the toggle still works', async () => {
    const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    try {
      await app();
      expect(tile('Fake V380').classList.contains('lens-both')).toBe(true);
      act(() => lensButton(tile('Fake V380'), 'Bottom').click());
      expect(tile('Fake V380').classList.contains('lens-bottom')).toBe(true);
    } finally {
      get.mockRestore();
      set.mockRestore();
    }
  });
});
