import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ApplyFailedError,
  AuthError,
  ConflictError,
  FieldError,
  NotFoundError,
  NotHereError,
  SetupNeededError,
  TooManyError,
  changePassword,
  deleteCamera,
  getCameras,
  getSettings,
  getSetup,
  login,
  logout,
  putCamera,
  setEnabled,
  setup,
} from './api';

const respond = (status: number, body?: unknown) =>
  vi.fn(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }));

afterEach(() => vi.unstubAllGlobals());

describe('login', () => {
  it('posts password and remember as JSON', async () => {
    const f = respond(204);
    vi.stubGlobal('fetch', f);
    expect(await login('secret', true)).toBe('ok');
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/api/login');
    expect(init.method).toBe('POST');
    expect(JSON.parse(init.body as string)).toEqual({ password: 'secret', remember: true });
  });

  it('maps 401 and 429', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'wrong_password' }));
    expect(await login('x', false)).toBe('wrong');
    vi.stubGlobal('fetch', respond(429, { error: 'too_many_attempts' }));
    expect(await login('x', false)).toBe('too_many');
  });

  it('throws on other statuses', async () => {
    vi.stubGlobal('fetch', respond(500));
    await expect(login('x', false)).rejects.toThrow('500');
  });
});

describe('getCameras', () => {
  it('returns the list', async () => {
    const cams = [{ id: 'a', label: 'A', type: 'tapo', codec: 'h264', grid: 'a', full: 'a', reach: 'online', state: 'ok', wait: 0 }];
    vi.stubGlobal('fetch', respond(200, cams));
    expect(await getCameras()).toEqual(cams);
  });

  it('throws AuthError on 401', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'unauthorized' }));
    await expect(getCameras()).rejects.toBeInstanceOf(AuthError);
  });
});

describe('logout', () => {
  it('posts to /api/logout', async () => {
    const f = respond(204);
    vi.stubGlobal('fetch', f);
    await logout();
    expect(f.mock.calls[0]).toEqual(['/api/logout', expect.objectContaining({ method: 'POST' })]);
  });
});

const list = { canEdit: true, comments: false, decoder: true, cameras: [], pending: { count: 0, cameras: {}, removed: [] } };
const lastCall = (f: ReturnType<typeof respond>) => f.mock.calls[0] as unknown as [string, RequestInit];

describe('getCameras setup', () => {
  it('throws SetupNeededError on 401 setup_needed, AuthError on login_required', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'setup_needed' }));
    await expect(getCameras()).rejects.toBeInstanceOf(SetupNeededError);
    vi.stubGlobal('fetch', respond(401, { error: 'login_required' }));
    await expect(getCameras()).rejects.toBeInstanceOf(AuthError);
  });
});

describe('login in setup mode', () => {
  it('throws SetupNeededError on 401 setup_needed', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'setup_needed' }));
    await expect(login('x', false)).rejects.toBeInstanceOf(SetupNeededError);
  });
});

describe('getSetup', () => {
  it('reads needed', async () => {
    const f = respond(200, { needed: true });
    vi.stubGlobal('fetch', f);
    expect(await getSetup()).toEqual({ needed: true });
    expect(lastCall(f)[0]).toBe('/api/setup');
  });
});

describe('setup', () => {
  it('posts JSON and maps 204', async () => {
    const f = respond(204);
    vi.stubGlobal('fetch', f);
    expect(await setup('longenough', true)).toBe('ok');
    const [url, init] = lastCall(f);
    expect(url).toBe('/api/setup');
    expect(init.method).toBe('POST');
    expect(init.credentials).toBe('same-origin');
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json');
    expect(JSON.parse(init.body as string)).toEqual({ password: 'longenough', remember: true });
  });

  it('maps 409, 403 and 400', async () => {
    vi.stubGlobal('fetch', respond(409, { error: 'already_set' }));
    expect(await setup('longenough', false)).toBe('already_set');
    vi.stubGlobal('fetch', respond(403, { error: 'settings_not_allowed_here' }));
    expect(await setup('longenough', false)).toBe('not_here');
    vi.stubGlobal('fetch', respond(400, { error: 'too_short', field: 'password' }));
    expect(await setup('short', false)).toEqual({ field: 'password', message: 'Use at least 8 characters.' });
    vi.stubGlobal('fetch', respond(400, { error: 'too_long', field: 'password' }));
    expect(await setup('x'.repeat(80), false)).toEqual({ field: 'password', message: 'Use at most 72 bytes.' });
  });

  it('throws on other statuses', async () => {
    vi.stubGlobal('fetch', respond(500));
    await expect(setup('longenough', false)).rejects.toThrow('500');
  });
});

describe('getSettings', () => {
  it('returns the list; 401 maps to AuthError or SetupNeededError', async () => {
    const f = respond(200, list);
    vi.stubGlobal('fetch', f);
    expect(await getSettings()).toEqual(list);
    expect(lastCall(f)[0]).toBe('/api/settings/cameras');
    vi.stubGlobal('fetch', respond(401, { error: 'login_required' }));
    await expect(getSettings()).rejects.toBeInstanceOf(AuthError);
    vi.stubGlobal('fetch', respond(401, { error: 'setup_needed' }));
    await expect(getSettings()).rejects.toBeInstanceOf(SetupNeededError);
  });
});

describe('putCamera', () => {
  const body = { type: 'v380' as const, address: '192.168.20.30', label: 'Hall', port: 8800, probe: 8800, device: '123', lens: 'top' as const };

  it('PUTs the full form as JSON to the encoded id', async () => {
    const f = respond(200, list);
    vi.stubGlobal('fetch', f);
    expect(await putCamera('a b', body)).toEqual(list);
    const [url, init] = lastCall(f);
    expect(url).toBe('/api/settings/cameras/a%20b');
    expect(init.method).toBe('PUT');
    expect(init.credentials).toBe('same-origin');
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json');
    expect(JSON.parse(init.body as string)).toEqual(body);
  });

  it('maps errors', async () => {
    vi.stubGlobal('fetch', respond(400, { error: 'invalid', field: 'address', message: 'address must be an IPv4 address' }));
    const e = await putCamera('a', body).catch((x) => x);
    expect(e).toBeInstanceOf(FieldError);
    expect(e.field).toBe('address');
    expect(e.message).toBe('address must be an IPv4 address');
    vi.stubGlobal('fetch', respond(403, { error: 'settings_not_allowed_here' }));
    await expect(putCamera('a', body)).rejects.toBeInstanceOf(NotHereError);
    vi.stubGlobal('fetch', respond(404, { error: 'not_found' }));
    await expect(putCamera('a', body)).rejects.toBeInstanceOf(NotFoundError);
    vi.stubGlobal('fetch', respond(500, { error: 'apply_failed' }));
    await expect(putCamera('a', body)).rejects.toBeInstanceOf(ApplyFailedError);
    vi.stubGlobal('fetch', respond(401, { error: 'login_required' }));
    await expect(putCamera('a', body)).rejects.toBeInstanceOf(AuthError);
    vi.stubGlobal('fetch', respond(415));
    await expect(putCamera('a', body)).rejects.toThrow('415');
  });
});

describe('deleteCamera and setEnabled', () => {
  it('DELETE sends a JSON content type and an empty object', async () => {
    const f = respond(200, list);
    vi.stubGlobal('fetch', f);
    expect(await deleteCamera('a')).toEqual(list);
    const [url, init] = lastCall(f);
    expect(url).toBe('/api/settings/cameras/a');
    expect(init.method).toBe('DELETE');
    expect(init.credentials).toBe('same-origin');
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json');
    expect(init.body).toBe('{}');
  });

  it('setEnabled posts the flag', async () => {
    const f = respond(200, list);
    vi.stubGlobal('fetch', f);
    expect(await setEnabled('a', false)).toEqual(list);
    const [url, init] = lastCall(f);
    expect(url).toBe('/api/settings/cameras/a/enabled');
    expect(init.method).toBe('POST');
    expect(JSON.parse(init.body as string)).toEqual({ enabled: false });
  });

  it('map 403 and 500', async () => {
    vi.stubGlobal('fetch', respond(403, { error: 'settings_not_allowed_here' }));
    await expect(deleteCamera('a')).rejects.toBeInstanceOf(NotHereError);
    vi.stubGlobal('fetch', respond(500, { error: 'apply_failed' }));
    await expect(setEnabled('a', true)).rejects.toBeInstanceOf(ApplyFailedError);
  });
});

describe('changePassword', () => {
  it('posts current and new, returns ok on 204', async () => {
    const f = respond(204);
    vi.stubGlobal('fetch', f);
    expect(await changePassword('old-pass-1', 'new-pass-1')).toBe('ok');
    const [url, init] = lastCall(f);
    expect(url).toBe('/api/settings/password');
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json');
    expect(JSON.parse(init.body as string)).toEqual({ current: 'old-pass-1', new: 'new-pass-1' });
  });

  it('maps the error statuses', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'wrong_password', field: 'current' }));
    const e = await changePassword('a', 'bbbbbbbb').catch((x) => x);
    expect(e).toBeInstanceOf(FieldError);
    expect(e.field).toBe('current');
    vi.stubGlobal('fetch', respond(429, { error: 'too_many_attempts' }));
    await expect(changePassword('a', 'bbbbbbbb')).rejects.toBeInstanceOf(TooManyError);
    vi.stubGlobal('fetch', respond(400, { error: 'too_short', field: 'new' }));
    const s = await changePassword('a', 'b').catch((x) => x);
    expect(s).toBeInstanceOf(FieldError);
    expect(s.field).toBe('new');
    expect(s.message).toBe('Use at least 8 characters.');
    vi.stubGlobal('fetch', respond(409, { error: 'conflict' }));
    await expect(changePassword('a', 'bbbbbbbb')).rejects.toBeInstanceOf(ConflictError);
    vi.stubGlobal('fetch', respond(403, { error: 'settings_not_allowed_here' }));
    await expect(changePassword('a', 'bbbbbbbb')).rejects.toBeInstanceOf(NotHereError);
    vi.stubGlobal('fetch', respond(500, { error: 'save_failed' }));
    await expect(changePassword('a', 'bbbbbbbb')).rejects.toBeInstanceOf(ApplyFailedError);
  });

  it('reads the error body once: 401 setup_needed and login_required keep their meaning', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'setup_needed' }));
    await expect(changePassword('a', 'bbbbbbbb')).rejects.toBeInstanceOf(SetupNeededError);
    vi.stubGlobal('fetch', respond(401, { error: 'login_required' }));
    const e = await changePassword('a', 'bbbbbbbb').catch((x) => x);
    expect(e).toBeInstanceOf(AuthError);
    expect(e).not.toBeInstanceOf(SetupNeededError);
  });
});

describe('getPublic', () => {
  it("sends this tab's viewer id, so 'full' answers for this viewer", async () => {
    const { getPublic } = await import('./api');
    const { setPublicStreams } = await import('./streams');
    const f = vi.fn(async (_url: string) => new Response(JSON.stringify({ name: 'S', layout: 1, cameras: [], full: false }), { status: 200 }));
    vi.stubGlobal('fetch', f);
    setPublicStreams('viewerviewerviewer01');
    try {
      await getPublic();
    } finally {
      setPublicStreams('');
    }
    expect(f.mock.calls[0][0]).toBe('/api/public?v=viewerviewerviewer01');
  });
});

describe('page build', () => {
  it('the polls pass the build the gateway names on to the page-update check', async () => {
    const { getCameras, getPublic, getSettings, getGroups } = await import('./api');
    const { testing } = await import('./update');
    for (const call of [getCameras, getPublic, getSettings, getGroups] as (() => Promise<unknown>)[]) {
      const reload = vi.fn();
      testing.reset('index-old.js', reload);
      sessionStorage.clear();
      const body = { name: 'S', layout: 1, cameras: [], groups: [], public: '', publicMax: 10, canEdit: true, comments: false, decoder: true };
      vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status: 200, headers: { 'X-Cctv-Build': 'index-new.js' } })));
      await call().catch(() => {});
      expect(reload, call.name).toHaveBeenCalledTimes(1);
    }
    testing.reset('', () => {});
  });
});
