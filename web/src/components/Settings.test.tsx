// @vitest-environment jsdom
// Settings screen: camera list, add/edit form, switch, remove, page password.
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { SettingsCamera, SettingsList } from '../api';
import { Settings } from './Settings';
import { testing as siteTesting } from '../site';

type Call = { url: string; method: string; body: unknown; contentType: string | null };
type Reply = { status: number; body?: unknown };
let calls: Call[];
let routes: Record<string, (body: unknown) => Reply>;
let root: HTMLElement;
let onBack: Mock<() => void>;
let onSignedOut: Mock<() => void>;
let onSetupNeeded: Mock<() => void>;

const tapo: SettingsCamera = {
  id: 'fake-tapo', type: 'tapo', address: '127.0.0.1', label: 'Fake Tapo', enabled: true,
  quality: 'sd', port: 18554, probe: 18554, login: { set: true },
};
const v380: SettingsCamera = {
  id: 'fake-v380', type: 'v380', address: '127.0.0.1', label: 'Fake V380', enabled: true,
  device: '1', lens: 'both', port: 1, probe: 8091, login: { set: false },
};
const listOf = (cameras: SettingsCamera[], more: Partial<SettingsList> = {}): SettingsList => ({
  canEdit: true, comments: false, decoder: true, cameras, pending: { count: 0, cameras: {}, removed: [] }, ...more,
});

function stubFetch() {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body, contentType: new Headers(init?.headers).get('Content-Type') });
    const route = routes[`${method} ${url}`];
    const r = route ? route(body) : { status: 404, body: { error: 'not_found' } };
    return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status });
  }));
}

const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const mount = async () => {
  act(() => render(<Settings onBack={onBack} onSignedOut={onSignedOut} onSetupNeeded={onSetupNeeded} />, root));
  await flush();
};
const typeInto = (el: HTMLInputElement, v: string) =>
  act(() => {
    el.value = v;
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
const button = (name: string) =>
  [...root.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.getAttribute('aria-label') === name || b.textContent?.trim() === name,
  )!;
const click = async (el: HTMLElement) => {
  act(() => el.click());
  await flush();
};
const input = (name: string) => root.querySelector<HTMLInputElement>(`[name="${name}"]`)!;
const dialog = () => root.querySelector<HTMLElement>('[role="dialog"], [role="alertdialog"]');
const writes = () => calls.filter((c) => c.method !== 'GET');

beforeEach(() => {
  vi.useFakeTimers();
  routes = {
    'GET /api/settings/cameras': () => ({ status: 200, body: listOf([tapo, v380]) }),
    'GET /api/cameras': () => ({
      status: 200,
      body: [{ id: 'fake-tapo', label: 'Fake Tapo', type: 'tapo', codec: 'h264', grid: 'g', full: 'f', reach: 'online', state: 'ok', wait: 0 }],
    }),
  };
  stubFetch();
  onBack = vi.fn<() => void>();
  onSignedOut = vi.fn<() => void>();
  onSetupNeeded = vi.fn<() => void>();
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('Settings list', () => {
  it('shows one row per camera with label, details, status and the login badge', async () => {
    await mount();
    const rows = root.querySelectorAll('ul.cams > li');
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain('Fake Tapo');
    expect(rows[0].textContent).toContain('fake-tapo · tapo · 127.0.0.1');
    expect(rows[0].textContent).toContain('Online');
    expect(rows[0].textContent).not.toContain('login missing');
    expect(rows[1].textContent).toContain('login missing');
    expect(root.querySelector('h1')!.textContent).toBe('Settings');
    expect(button('Add camera')).toBeDefined();
  });

  it('shows the empty state', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([]) });
    await mount();
    expect(root.textContent).toContain('No cameras yet. Add one.');
    expect(root.querySelectorAll('ul.cams > li')).toHaveLength(0);
  });

  it('shows a switched-off camera as off, with a grey dot', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([{ ...tapo, enabled: false }]) });
    await mount();
    const row = root.querySelector('ul.cams > li')!;
    expect(row.querySelector('.dot.off')).not.toBeNull();
    expect(row.querySelector('[role="switch"]')!.getAttribute('aria-checked')).toBe('false');
  });

  it('maps /api/cameras to the dot; a camera on but not running says why', async () => {
    const cam = (id: string, reach: string, state = 'ok') =>
      ({ id, label: id, type: 'v380', codec: 'h264', grid: 'g', full: 'f', reach, state, wait: 0 });
    routes['GET /api/settings/cameras'] = () => ({
      status: 200,
      body: listOf([
        { ...v380, id: 'a', label: 'A', login: { set: true } },
        { ...v380, id: 'b', label: 'B', login: { set: true } },
        { ...tapo, id: 'c', label: 'C' },
        { ...tapo, id: 'd', label: 'D' },
        { ...v380, id: 'e', label: 'E' },
        { ...tapo, id: 'f', label: 'F' },
      ]),
    });
    routes['GET /api/cameras'] = () => ({ status: 200, body: [cam('a', 'refused'), cam('b', 'offline'), cam('c', 'online', 'login_rejected'), cam('f', 'offline')] });
    await mount();
    const text = [...root.querySelectorAll('.cam-state')].map((s) => s.textContent);
    expect(text).toEqual(['Busy', 'Asleep', 'Login rejected', 'Starting…', 'Not running', 'Offline']);
  });

  it('shows the comments notice', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo], { comments: true }) });
    await mount();
    expect(root.textContent).toContain(
      'Saving rewrites the camera list; its hand-written comments move out. See cameras.example.conf.',
    );
  });

  it('read-only mode disables every control and says why', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo, v380], { canEdit: false }) });
    await mount();
    expect(root.textContent).toContain('Settings can only be changed from the home network.');
    const controls = [
      ...root.querySelectorAll<HTMLButtonElement | HTMLInputElement>('main [role="tabpanel"] button, main input'),
    ];
    expect(controls.length).toBeGreaterThan(5);
    expect(controls.every((c) => c.disabled)).toBe(true);
    expect(button('← Back').disabled).toBe(false);
  });

  it('Remove and Edit buttons name their camera', async () => {
    await mount();
    expect(button('Remove Fake Tapo')).toBeDefined();
    expect(button('Remove Fake V380')).toBeDefined();
    expect(button('Edit Fake Tapo')).toBeDefined();
    expect(root.querySelector('[role="switch"]')!.getAttribute('aria-label')).toBe('Turn Fake Tapo on/off');
  });

  it("says Couldn't load settings and Retry loads them", async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 500 });
    await mount();
    expect(root.textContent).toContain("Couldn't load settings.");
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo]) });
    await click(button('Retry'));
    expect(root.querySelectorAll('ul.cams > li')).toHaveLength(1);
  });

  it('routes 401 to the login and setup screens', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 401, body: { error: 'login_required' } });
    await mount();
    expect(onSignedOut).toHaveBeenCalled();
    render(null, root);
    routes['GET /api/settings/cameras'] = () => ({ status: 401, body: { error: 'setup_needed' } });
    await mount();
    expect(onSetupNeeded).toHaveBeenCalled();
  });

  it('Back calls onBack', async () => {
    await mount();
    await click(button('← Back'));
    expect(onBack).toHaveBeenCalled();
  });
});

describe('On/Off switch', () => {
  it('posts enabled and shows the list the server returns', async () => {
    routes['POST /api/settings/cameras/fake-tapo/enabled'] = () => ({
      status: 200, body: listOf([{ ...tapo, enabled: false }, v380]),
    });
    await mount();
    const sw = root.querySelector<HTMLButtonElement>('[role="switch"]')!;
    expect(sw.getAttribute('aria-checked')).toBe('true');
    await click(sw);
    const w = writes();
    expect(w).toHaveLength(1);
    expect(w[0]).toMatchObject({ url: '/api/settings/cameras/fake-tapo/enabled', method: 'POST', body: { enabled: false } });
    expect(w[0].contentType).toBe('application/json');
    expect(root.querySelector('[role="switch"]')!.getAttribute('aria-checked')).toBe('false');
  });

  it('shows a refused switch as an alert and leaves the row as it was', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([{ ...v380, enabled: false }]) });
    routes['POST /api/settings/cameras/fake-v380/enabled'] = () => ({
      status: 400, body: { error: 'invalid', field: 'password', message: 'the camera needs a login before it can be switched on' },
    });
    await mount();
    await click(root.querySelector<HTMLButtonElement>('[role="switch"]')!);
    expect(root.querySelector('[role="alert"]')!.textContent).toContain('needs a login');
    expect(root.querySelector('[role="switch"]')!.getAttribute('aria-checked')).toBe('false');
  });

  it('while a write runs, the row controls keep focus but ignore presses', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((res) => { release = res; });
    routes['POST /api/settings/cameras/fake-tapo/enabled'] = () => ({ status: 200, body: listOf([{ ...tapo, enabled: false }, v380]) });
    const routed = fetch as unknown as (u: string, i?: RequestInit) => Promise<Response>;
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') await gate;
      return routed(url, init);
    }));
    await mount();
    const sw = root.querySelector<HTMLButtonElement>('[role="switch"]')!;
    await click(sw);
    expect(sw.disabled).toBe(false); // a disabled button would drop keyboard focus
    expect(sw.getAttribute('aria-disabled')).toBe('true');
    await click(sw);
    await click(button('Edit Fake Tapo'));
    expect(dialog()).toBeNull();
    release();
    await flush();
    expect(writes()).toHaveLength(1);
    expect(root.querySelector('[role="switch"]')!.getAttribute('aria-checked')).toBe('false');
    expect(root.querySelector('[role="switch"]')!.hasAttribute('aria-disabled')).toBe(false);
  });

  it('a 403 on a write switches to read-only mode', async () => {
    routes['POST /api/settings/cameras/fake-tapo/enabled'] = () => ({ status: 403, body: { error: 'settings_not_allowed_here' } });
    await mount();
    await click(root.querySelector<HTMLButtonElement>('[role="switch"]')!);
    expect(root.textContent).toContain('Settings can only be changed from the home network.');
    expect(root.querySelector<HTMLButtonElement>('[role="switch"]')!.disabled).toBe(true);
  });
});

describe('Camera form', () => {
  it('Add a Tapo sends the full form with the login, then says Saved', async () => {
    const added: SettingsCamera = { id: 'tapo-c200-01', type: 'tapo', address: '192.168.20.50', label: 'Gate', enabled: true, quality: 'hd', port: 554, probe: 2020, login: { set: true } };
    routes['PUT /api/settings/cameras/tapo-c200-01'] = () => ({ status: 200, body: listOf([tapo, v380, added]) });
    await mount();
    await click(button('Add camera'));
    expect(dialog()).not.toBeNull();
    expect(input('id').placeholder).toBe('tapo-<model>-loc<n>-<nn>');
    expect(input('label').maxLength).toBe(40);
    typeInto(input('id'), 'tapo-c200-01');
    typeInto(input('address'), '192.168.20.50');
    typeInto(input('label'), 'Gate');
    await click(root.querySelector<HTMLInputElement>('input[name="quality"][value="hd"]')!);
    for (const n of ['user', 'password']) {
      expect(input(n).type).toBe('password');
      expect(input(n).autocomplete).toBe('new-password');
    }
    typeInto(input('user'), 'u1');
    typeInto(input('password'), 'p1');
    await click(button('Save'));
    const w = writes();
    expect(w).toHaveLength(1);
    expect(w[0].method).toBe('PUT');
    expect(w[0].url).toBe('/api/settings/cameras/tapo-c200-01');
    expect(w[0].body).toEqual({
      create: true, type: 'tapo', address: '192.168.20.50', label: 'Gate', quality: 'hd', port: 0, probe: 0,
      login: { user: 'u1', password: 'p1' },
    });
    expect(dialog()).toBeNull();
    expect(root.querySelector('[role="status"]')!.textContent).toBe('Saved.');
    expect(root.querySelectorAll('ul.cams > li')).toHaveLength(3);
  });

  it('Save shows Saving… and is disabled while pending', async () => {
    let release: (r: Reply) => void = () => {};
    const pending = new Promise<Reply>((res) => { release = res; });
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        const r = await pending;
        return new Response(JSON.stringify(r.body), { status: r.status });
      }
      if (url === '/api/settings/cameras') return new Response(JSON.stringify(listOf([tapo])), { status: 200 });
      return new Response('[]', { status: 200 });
    }));
    await mount();
    await click(button('Edit Fake Tapo'));
    await click(button('Save'));
    const save = button('Saving…');
    expect(save.disabled).toBe(true);
    release({ status: 200, body: listOf([tapo]) });
    await flush();
    expect(dialog()).toBeNull();
  });

  it('Edit with a blank password sends no login and no newId', async () => {
    routes['PUT /api/settings/cameras/fake-tapo'] = () => ({ status: 200, body: listOf([{ ...tapo, label: 'Front' }, v380]) });
    await mount();
    await click(button('Edit Fake Tapo'));
    expect(input('id').value).toBe('fake-tapo');
    expect(input('password').placeholder).toBe('saved — leave blank to keep');
    expect(input('password').value).toBe('');
    expect(root.querySelector('input[name="type"]')).toBeNull(); // type is fixed on Edit
    typeInto(input('label'), 'Front');
    await click(button('Save'));
    const w = writes();
    expect(w).toHaveLength(1);
    expect(w[0].url).toBe('/api/settings/cameras/fake-tapo');
    expect(w[0].body).toEqual({ type: 'tapo', address: '127.0.0.1', label: 'Front', quality: 'sd', port: 18554, probe: 18554 });
    expect(root.querySelector('ul.cams > li')!.textContent).toContain('Front');
  });

  it('Edit with a changed id sends newId (a rename)', async () => {
    routes['PUT /api/settings/cameras/fake-tapo'] = () => ({ status: 200, body: listOf([{ ...tapo, id: 'tapo-front' }, v380]) });
    await mount();
    await click(button('Edit Fake Tapo'));
    typeInto(input('id'), 'tapo-front');
    await click(button('Save'));
    expect((writes()[0].body as { newId?: string }).newId).toBe('tapo-front');
  });

  it('a field error is shown under its field and focus moves there', async () => {
    routes['PUT /api/settings/cameras/fake-tapo'] = () => ({
      status: 400, body: { error: 'invalid', field: 'address', message: 'address is not IPv4' },
    });
    await mount();
    await click(button('Edit Fake Tapo'));
    typeInto(input('address'), '999.1.1.1');
    await click(button('Save'));
    const addr = input('address');
    const msg = document.getElementById(addr.getAttribute('aria-describedby')!.split(' ')[0])!;
    expect(msg.textContent).toContain('IPv4');
    expect(addr.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(addr);
    expect(dialog()).not.toBeNull();
  });

  it('Add refuses an id already in the list, client-side, under the id field', async () => {
    await mount();
    await click(button('Add camera'));
    typeInto(input('id'), 'fake-tapo');
    typeInto(input('address'), '192.168.20.50');
    typeInto(input('label'), 'Dup');
    typeInto(input('user'), 'u1');
    typeInto(input('password'), 'p1');
    await click(button('Save'));
    expect(writes()).toHaveLength(0);
    const el = input('id');
    expect(document.getElementById(el.getAttribute('aria-describedby')!.split(' ')[0])!.textContent).toBe('Another camera already has this id.');
    expect(document.activeElement).toBe(el);
  });

  it('a server 400 on the id of an added camera is shown under the id field', async () => {
    routes['PUT /api/settings/cameras/new-cam'] = () => ({
      status: 400, body: { error: 'invalid', field: 'id', message: 'Another camera already has this id.' },
    });
    await mount();
    await click(button('Add camera'));
    typeInto(input('id'), 'new-cam');
    typeInto(input('address'), '192.168.20.50');
    typeInto(input('label'), 'Dup');
    typeInto(input('user'), 'u1');
    typeInto(input('password'), 'p1');
    await click(button('Save'));
    expect(writes()).toHaveLength(1);
    const el = input('id');
    expect(document.getElementById(el.getAttribute('aria-describedby')!.split(' ')[0])!.textContent).toBe('Another camera already has this id.');
    expect(dialog()).not.toBeNull();
  });

  it('an edit does not send create', async () => {
    routes['PUT /api/settings/cameras/fake-tapo'] = () => ({ status: 200, body: listOf([tapo, v380]) });
    await mount();
    await click(button('Edit Fake Tapo'));
    await click(button('Save'));
    expect((writes()[0].body as { create?: boolean }).create).toBeUndefined();
  });

  it('shows the apply-failed alert and keeps the form', async () => {
    routes['PUT /api/settings/cameras/fake-tapo'] = () => ({ status: 500, body: { error: 'apply_failed' } });
    await mount();
    await click(button('Edit Fake Tapo'));
    await click(button('Save'));
    const alert = dialog()!.querySelector('[role="alert"]')!;
    expect(alert.textContent).toBe("Couldn't save. Nothing was changed.");
    expect(dialog()).not.toBeNull();
  });

  it('V380 is disabled with a hint when the gateway has no decoder', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([], { decoder: false }) });
    await mount();
    await click(button('Add camera'));
    const v = root.querySelector<HTMLInputElement>('input[name="type"][value="v380"]')!;
    expect(v.disabled).toBe(true);
    expect(dialog()!.textContent).toContain('needs the V380 decoder');
  });

  it('a V380 form has device number and default lens, and Escape closes it', async () => {
    await mount();
    await click(button('Add camera'));
    await click(root.querySelector<HTMLInputElement>('input[name="type"][value="v380"]')!);
    expect(input('device').getAttribute('inputmode')).toBe('numeric');
    expect(root.querySelectorAll('input[name="lens"]')).toHaveLength(3);
    expect(root.querySelector('input[name="user"]')).toBeNull();
    act(() => { document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); });
    await flush();
    expect(dialog()).toBeNull();
  });
});

describe('Remove', () => {
  it('asks first; Cancel (focused) keeps the camera', async () => {
    await mount();
    const remove = button('Remove Fake Tapo');
    act(() => remove.focus());
    await click(remove);
    expect(dialog()!.textContent).toContain('Remove Fake Tapo? Its saved login is deleted too.');
    expect(document.activeElement).toBe(button('Cancel'));
    await click(button('Cancel'));
    expect(dialog()).toBeNull();
    expect(writes()).toHaveLength(0);
    expect(document.activeElement).toBe(button('Remove Fake Tapo'));
  });

  it('Remove deletes it and focus goes to the next row', async () => {
    routes['DELETE /api/settings/cameras/fake-tapo'] = () => ({ status: 200, body: listOf([v380]) });
    await mount();
    await click(button('Remove Fake Tapo'));
    const confirm = [...dialog()!.querySelectorAll('button')].find((b) => b.textContent === 'Remove')!;
    await click(confirm);
    const w = writes();
    expect(w).toHaveLength(1);
    expect(w[0]).toMatchObject({ url: '/api/settings/cameras/fake-tapo', method: 'DELETE' });
    expect(w[0].contentType).toBe('application/json');
    expect(dialog()).toBeNull();
    const rows = root.querySelectorAll('ul.cams > li');
    expect(rows).toHaveLength(1);
    expect(rows[0].contains(document.activeElement)).toBe(true);
  });

  it('after removing the last camera focus goes to Add camera', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo]) });
    routes['DELETE /api/settings/cameras/fake-tapo'] = () => ({ status: 200, body: listOf([]) });
    await mount();
    await click(button('Remove Fake Tapo'));
    await click([...dialog()!.querySelectorAll('button')].find((b) => b.textContent === 'Remove')!);
    expect(document.activeElement).toBe(button('Add camera'));
    expect(root.textContent).toContain('No cameras yet. Add one.');
  });
});

describe('Site name', () => {
  beforeEach(() => {
    sessionStorage.setItem('cctv.settings.tab', 'general');
    document.title = 'CCTV Viewer';
    siteTesting.reset();
  });
  afterEach(() => sessionStorage.clear());

  it('shows the current names above the page password', async () => {
    document.title = 'Shop';
    siteTesting.reset();
    routes['GET /api/settings/site'] = () => ({ status: 200, body: { name: 'Shop', publicName: 'Front Gate' } });
    await mount();
    await flush(); // the form asks for the saved names once it shows
    expect(input('siteName').value).toBe('Shop');
    expect(input('publicName').value).toBe('Front Gate');
    const heads = [...root.querySelectorAll('[role="tabpanel"] h2')].map((h) => h.textContent);
    expect(heads).toEqual(['Site name', 'Page password']);
  });

  it('saves the name and shows it in the tab title', async () => {
    routes['PUT /api/settings/site'] = (b) => ({ status: 200, body: { name: (b as { name: string }).name.trim(), publicName: '' } });
    await mount();
    typeInto(input('siteName'), '  Store  ');
    await click(button('Save names'));
    const w = calls.filter((c) => c.url === '/api/settings/site' && c.method === 'PUT');
    expect(w).toHaveLength(1);
    expect(w[0].body).toEqual({ name: '  Store  ', publicName: '' });
    expect(document.title).toBe('Store');
    expect(input('siteName').value).toBe('Store');
    expect(root.textContent).toContain('Saved.');
  });

  it('shows a rejected name under its field', async () => {
    routes['PUT /api/settings/site'] = () => ({
      status: 400, body: { error: 'invalid', field: 'name', message: 'at most 40 characters' },
    });
    await mount();
    typeInto(input('siteName'), 'x'.repeat(41));
    await click(button('Save names'));
    const f = input('siteName');
    expect(f.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(f.getAttribute('aria-describedby')!)!.textContent).toBe('at most 40 characters');
    expect(document.title).toBe('CCTV Viewer');
  });

  it('saves a public view name without changing this page\'s title', async () => {
    routes['PUT /api/settings/site'] = (b) => {
      const { name, publicName } = b as { name: string; publicName: string };
      return { status: 200, body: { name: name.trim() || 'CCTV Viewer', publicName: publicName.trim() } };
    };
    await mount();
    expect(input('publicName').value).toBe('');
    expect(input('publicName').placeholder).toBe('CCTV Viewer');
    typeInto(input('publicName'), ' Front Gate ');
    await click(button('Save names'));
    const w = calls.filter((c) => c.url === '/api/settings/site' && c.method === 'PUT');
    expect(w[0].body).toEqual({ name: 'CCTV Viewer', publicName: ' Front Gate ' });
    expect(input('publicName').value).toBe('Front Gate');
    expect(document.title).toBe('CCTV Viewer');
  });

  it('shows a rejected public view name under its field', async () => {
    routes['PUT /api/settings/site'] = () => ({
      status: 400, body: { error: 'invalid', field: 'publicName', message: 'at most 40 characters' },
    });
    await mount();
    typeInto(input('publicName'), 'x'.repeat(41));
    await click(button('Save names'));
    const f = input('publicName');
    expect(f.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(f.getAttribute('aria-describedby')!)!.textContent).toBe('at most 40 characters');
    expect(input('siteName').getAttribute('aria-invalid')).toBeNull();
  });

  it('opens General for a tab kept under its old name, Password', async () => {
    sessionStorage.setItem('cctv.settings.tab', 'password');
    await mount();
    expect(root.querySelector('[role="tab"][aria-selected="true"]')!.textContent).toBe('General');
    expect(input('siteName')).not.toBeNull();
  });

  it('cannot be changed off the home network', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo], { canEdit: false }) });
    await mount();
    expect(input('siteName').disabled).toBe(true);
    expect(input('publicName').disabled).toBe(true);
  });
});

describe('Page password', () => {
  beforeEach(() => sessionStorage.setItem('cctv.settings.tab', 'general'));
  afterEach(() => sessionStorage.clear());
  const fill = (cur: string, next: string, confirm: string) => {
    typeInto(input('current'), cur);
    typeInto(input('new'), next);
    typeInto(input('confirm'), confirm);
  };

  it('blocks a mismatch without calling the server', async () => {
    await mount();
    fill('old-password', 'new-password-1', 'new-password-2');
    await click(button('Change password'));
    expect(calls.filter((c) => c.url === '/api/settings/password')).toHaveLength(0);
    const confirm = input('confirm');
    expect(confirm.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(confirm.getAttribute('aria-describedby')!)!.textContent).toContain('do not match');
  });

  it('changes the password and says other devices must log in again', async () => {
    routes['POST /api/settings/password'] = () => ({ status: 204 });
    await mount();
    fill('old-password', 'new-password-1', 'new-password-1');
    await click(button('Change password'));
    const w = calls.filter((c) => c.url === '/api/settings/password');
    expect(w).toHaveLength(1);
    expect(w[0].body).toEqual({ current: 'old-password', new: 'new-password-1' });
    expect(root.textContent).toContain('Password changed. Other devices must log in again.');
    expect(input('current').value).toBe('');
    expect(onSignedOut).not.toHaveBeenCalled();
  });

  it('shows a wrong current password under its field', async () => {
    routes['POST /api/settings/password'] = () => ({ status: 401, body: { error: 'wrong_password', field: 'current' } });
    await mount();
    fill('bad-password', 'new-password-1', 'new-password-1');
    await click(button('Change password'));
    const cur = input('current');
    expect(document.getElementById(cur.getAttribute('aria-describedby')!)!.textContent).toBe('Wrong password.');
    expect(document.activeElement).toBe(cur);
  });

  it('maps conflict and too many tries', async () => {
    routes['POST /api/settings/password'] = () => ({ status: 409, body: { error: 'conflict' } });
    await mount();
    fill('old-password', 'new-password-1', 'new-password-1');
    await click(button('Change password'));
    expect(root.textContent).toContain('The password was changed elsewhere. Reload and try again.');
    routes['POST /api/settings/password'] = () => ({ status: 429, body: { error: 'too_many_attempts' } });
    await click(button('Change password'));
    expect(root.textContent).toContain('Too many tries. Wait a few minutes.');
  });
});

describe('Settings order', () => {
  const order = () => [...root.querySelectorAll('ul.cams > li')].map((l) => l.getAttribute('data-id'));
  const grip = (label: string) => root.querySelector<HTMLButtonElement>(`button[aria-label="Move ${label}"]`)!;
  const press = (el: Element, key: string) =>
    act(() => {
      el.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    });

  it('↓ on a handle moves the camera, saves the order and keeps focus on the handle', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo, v380]) });
    routes['POST /api/settings/order'] = (b) => {
      const ids = (b as { ids: string[] }).ids;
      return { status: 200, body: listOf(ids.map((id) => (id === tapo.id ? tapo : v380))) };
    };
    await mount();
    expect(order()).toEqual(['fake-tapo', 'fake-v380']);
    grip('Fake Tapo').focus();
    press(grip('Fake Tapo'), 'ArrowDown');
    expect(order()).toEqual(['fake-v380', 'fake-tapo']); // at once, before the server answers
    await flush();
    expect(calls.filter((c) => c.url === '/api/settings/order').map((c) => c.body)).toEqual([{ ids: ['fake-v380', 'fake-tapo'] }]);
    expect(document.activeElement).toBe(grip('Fake Tapo'));
    expect(root.textContent).toContain('Fake Tapo moved to position 2 of 2.');
    press(grip('Fake Tapo'), 'ArrowDown'); // already last: nothing
    await flush();
    expect(calls.filter((c) => c.url === '/api/settings/order')).toHaveLength(1);
  });

  it('a failed save says so and shows the order the server has', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo, v380]) });
    routes['POST /api/settings/order'] = () => ({ status: 500, body: { error: 'apply_failed' } });
    await mount();
    press(grip('Fake Tapo'), 'ArrowDown');
    await flush();
    await flush();
    expect(root.querySelector('[role="alert"]')!.textContent).toContain("Couldn't save");
    expect(order()).toEqual(['fake-tapo', 'fake-v380']);
  });

  it('has no handles where settings are read-only', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo, v380], { canEdit: false }) });
    await mount();
    expect(root.querySelector('.grip')).toBeNull();
  });
});

describe('Layouts card', () => {
  const groupsBody = { groups: [{ id: 'store', name: 'Store', cameras: ['fake-tapo'], layout: 1 }], public: '', publicMax: 10, canEdit: true };

  it('is the Layouts tab where settings can be changed', async () => {
    routes['GET /api/groups'] = () => ({ status: 200, body: groupsBody });
    await mount();
    await click(root.querySelector<HTMLElement>('#tab-layouts')!);
    await flush();
    const h = [...root.querySelectorAll('.card h2')].map((e) => e.textContent);
    expect(h).toEqual(['Layouts']);
    expect(root.querySelector('.group-row .group-name')!.textContent).toBe('Store');
  });

  it('is not shown off the home network', async () => {
    routes['GET /api/settings/cameras'] = () => ({ status: 200, body: listOf([tapo, v380], { canEdit: false }) });
    routes['GET /api/groups'] = () => ({ status: 200, body: { ...groupsBody, canEdit: false } });
    await mount();
    await flush();
    expect([...root.querySelectorAll('.card h2')].map((e) => e.textContent)).not.toContain('Layouts');
  });
});
