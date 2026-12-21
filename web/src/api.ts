// Client for the gateway's API (internal/server, internal/auth).
//
// Error style: login() and setup() return a status value for the outcomes the
// form shows itself. Everything else resolves with its result and throws a
// typed error for the rest: AuthError (401 login_required), SetupNeededError
// (401 setup_needed), FieldError (400 / wrong current password: a field and a
// plain message), NotHereError (403), NotFoundError (404), ConflictError
// (409), TooManyError (429), ApplyFailedError (500 apply_failed/save_failed).
// Any other status throws a plain Error naming the HTTP status.
import type { Layout } from './layout';
import type { Lens } from './lens';
import { publicListPath } from './streams';
import { noteBuild } from './update';

/** A GET whose reply also tells the page-update check which page build the gateway serves. */
async function get(url: string, init: RequestInit): Promise<Response> {
  const r = await fetch(url, init);
  noteBuild(r);
  return r;
}

export type Camera = {
  id: string;
  label: string;
  type: 'tapo' | 'v380';
  codec: 'h264' | 'h265';
  grid: string; // go2rtc stream name for /api/ws?src=
  full: string;
  reach: 'online' | 'refused' | 'offline' | 'unknown';
  state: 'ok' | 'login_rejected';
  wait: number; // seconds before a cold stream may log in
  lens?: Lens; // v380: the lens the server shows by default
};

/** The session is missing or expired: show the login screen. */
export class AuthError extends Error {
  constructor() {
    super('not signed in');
    this.name = 'AuthError';
  }
}

/** No page password is set yet: show the first-run setup screen. */
export class SetupNeededError extends Error {
  constructor() {
    super('setup needed');
    this.name = 'SetupNeededError';
  }
}

/** A field was refused (400), with a message fit to show under it. */
export class FieldError extends Error {
  field: string;
  constructor(field: string, message: string) {
    super(message);
    this.name = 'FieldError';
    this.field = field;
  }
}

/** 403: settings and setup only work from the home network. */
export class NotHereError extends Error {
  constructor() {
    super('settings are only allowed from the home network');
    this.name = 'NotHereError';
  }
}

/** 404: the camera is gone. */
export class NotFoundError extends Error {
  constructor() {
    super('not found');
    this.name = 'NotFoundError';
  }
}

/** 409 on a password change: it changed under us. */
export class ConflictError extends Error {
  constructor() {
    super('conflict');
    this.name = 'ConflictError';
  }
}

/** 429: too many failed attempts. */
export class TooManyError extends Error {
  constructor() {
    super('too many attempts');
    this.name = 'TooManyError';
  }
}

/** 500: the server could not apply or save the change (it rolled back). */
export class ApplyFailedError extends Error {
  constructor() {
    super('the change could not be applied');
    this.name = 'ApplyFailedError';
  }
}

type ErrBody = { error?: string; field?: string; message?: string };

async function errBody(r: Response): Promise<ErrBody> {
  try {
    return ((await r.json()) as ErrBody) ?? {};
  } catch {
    return {};
  }
}

const FIXED: Record<string, string> = {
  too_short: 'Use at least 8 characters.',
  too_long: 'Use at most 72 bytes.',
  wrong_password: 'Wrong password.',
};

/** Throws the typed error for a failed response (never returns). */
async function fail(what: string, r: Response): Promise<never> {
  return failWith(what, r, await errBody(r));
}

/** fail() for a response whose body was already read into b. */
function failWith(what: string, r: Response, b: ErrBody): never {
  if (r.status === 401) throw b.error === 'setup_needed' ? new SetupNeededError() : new AuthError();
  if (r.status === 403) throw new NotHereError();
  if (r.status === 404) throw new NotFoundError();
  if (r.status === 409 && b.error === 'conflict') throw new ConflictError();
  if (r.status === 429) throw new TooManyError();
  if (r.status === 400 && b.error && b.field) throw new FieldError(b.field, b.message || FIXED[b.error] || 'Not accepted.');
  if (r.status === 500 && (b.error === 'apply_failed' || b.error === 'save_failed')) throw new ApplyFailedError();
  throw new Error(`${what}: HTTP ${r.status}`);
}

const JSON_HEADERS = { 'Content-Type': 'application/json' };

function write(method: string, url: string, body: unknown): Promise<Response> {
  return fetch(url, { method, credentials: 'same-origin', headers: JSON_HEADERS, body: JSON.stringify(body) });
}

export async function getCameras(): Promise<Camera[]> {
  const r = await get('/api/cameras', { credentials: 'same-origin', cache: 'no-store' });
  if (r.status === 401) return fail('cameras', r);
  if (!r.ok) throw new Error(`cameras: HTTP ${r.status}`);
  return (await r.json()) as Camera[];
}

export async function login(password: string, remember: boolean): Promise<'ok' | 'wrong' | 'too_many'> {
  const r = await fetch('/api/login', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ password, remember }),
  });
  if (r.ok) return 'ok'; // 204
  if (r.status === 401) {
    if ((await errBody(r)).error === 'setup_needed') throw new SetupNeededError();
    return 'wrong';
  }
  if (r.status === 429) return 'too_many';
  throw new Error(`login: HTTP ${r.status}`);
}

export async function logout(): Promise<void> {
  await fetch('/api/logout', { method: 'POST', credentials: 'same-origin' });
}

export async function getSetup(): Promise<{ needed: boolean }> {
  const r = await get('/api/setup', { credentials: 'same-origin', cache: 'no-store' });
  if (!r.ok) throw new Error(`setup: HTTP ${r.status}`);
  return (await r.json()) as { needed: boolean };
}

/** First-run: set the page password. Signs in on success. */
export async function setup(
  password: string,
  remember: boolean,
): Promise<'ok' | 'already_set' | 'not_here' | { field: string; message: string }> {
  const r = await write('POST', '/api/setup', { password, remember });
  if (r.ok) return 'ok';
  if (r.status === 409) return 'already_set';
  if (r.status === 403) return 'not_here';
  if (r.status === 400) {
    const b = await errBody(r);
    return { field: b.field || 'password', message: b.message || FIXED[b.error ?? ''] || 'Not accepted.' };
  }
  throw new Error(`setup: HTTP ${r.status}`);
}

export type SettingsCamera = {
  id: string;
  type: 'tapo' | 'v380';
  address: string;
  label: string;
  enabled: boolean;
  quality?: 'sd' | 'hd';
  device?: string;
  lens?: Lens;
  port: number;
  probe: number;
  login: { set: boolean };
};

export type PendingKind = 'new' | 'changed' | 'removed';

/** Camera changes saved but not running yet (they wait for applyChanges). */
export type Pending = {
  count: number;
  cameras: Record<string, PendingKind>;
  /** Cameras removed from the saved list that still run until Apply. */
  removed: { id: string; label: string; type: string }[];
};

export type SettingsList = {
  canEdit: boolean;
  comments: boolean; // cameras.conf has comments that a save would drop
  decoder: boolean;
  cameras: SettingsCamera[];
  pending: Pending;
};

/** The full form PUT sends; login only when it is being changed. */
export type CameraForm = {
  /** Add: the server refuses an id that already exists instead of editing it. */
  create?: boolean;
  newId?: string;
  type: 'tapo' | 'v380';
  address: string;
  label: string;
  quality?: 'sd' | 'hd';
  device?: string;
  lens?: Lens;
  port: number;
  probe: number;
  login?: { user?: string; password?: string };
};

async function list(what: string, r: Response): Promise<SettingsList> {
  if (!r.ok) return fail(what, r);
  const l = (await r.json()) as SettingsList;
  l.pending ??= { count: 0, cameras: {}, removed: [] };
  return l;
}

const cam = (id: string) => `/api/settings/cameras/${encodeURIComponent(id)}`;

export async function getSettings(): Promise<SettingsList> {
  return list('settings', await get('/api/settings/cameras', { credentials: 'same-origin', cache: 'no-store' }));
}

export async function putCamera(id: string, body: CameraForm): Promise<SettingsList> {
  return list('save camera', await write('PUT', cam(id), body));
}

export async function deleteCamera(id: string): Promise<SettingsList> {
  return list('delete camera', await write('DELETE', cam(id), {}));
}

export async function setEnabled(id: string, on: boolean): Promise<SettingsList> {
  return list('enable camera', await write('POST', `${cam(id)}/enabled`, { enabled: on }));
}

/** The cameras in a new order (all of them, or the ones the grid shows). No go2rtc restart. */
export async function setOrder(ids: string[]): Promise<SettingsList> {
  return list('reorder cameras', await write('POST', '/api/settings/order', { ids }));
}

/** Starts every saved camera change: one go2rtc restart each, at most. */
export async function applyChanges(): Promise<SettingsList> {
  return list('apply changes', await write('POST', '/api/settings/apply', {}));
}

/** Puts the saved camera list back to what is running. */
export async function undoChanges(): Promise<SettingsList> {
  return list('undo changes', await write('POST', '/api/settings/undo', {}));
}

export async function changePassword(current: string, next: string): Promise<'ok'> {
  const r = await write('POST', '/api/settings/password', { current, new: next });
  if (r.ok) return 'ok';
  const b = await errBody(r); // a body can be read only once
  if (r.status === 401 && b.error === 'wrong_password') throw new FieldError(b.field || 'current', FIXED.wrong_password);
  return failWith('password', r, b);
}

/** The site name and the public view's own name ('' = the site name). */
export type SiteNames = { name: string; publicName: string };

export async function getSiteNames(): Promise<SiteNames> {
  const r = await get('/api/settings/site', { credentials: 'same-origin', cache: 'no-store' });
  if (!r.ok) return fail('site name', r);
  return (await r.json()) as SiteNames;
}

/** Saves both names (a blank name means the default, a blank public name the site name); returns what was saved. */
export async function saveSiteNames(n: SiteNames): Promise<SiteNames> {
  const r = await write('PUT', '/api/settings/site', n);
  if (!r.ok) return fail('site name', r);
  const b = (await r.json()) as Partial<SiteNames>;
  return { name: b.name ?? n.name, publicName: b.publicName ?? '' };
}

/** A layout group: a saved view of some cameras, in its own order. */
export type Group = { id: string; name: string; cameras: string[]; layout: Layout };

export type GroupList = { groups: Group[]; public: string; publicMax: number; canEdit: boolean };

/** The parts of a group a create or edit sends. */
export type GroupForm = { name: string; cameras: string[]; layout: Layout };

async function groupList(what: string, r: Response): Promise<GroupList> {
  if (!r.ok) return fail(what, r);
  return (await r.json()) as GroupList;
}

const grp = (id: string) => `/api/groups/${encodeURIComponent(id)}`;

/** How many viewers have a public stream open now (signed in). */
export async function getPublicViewers(): Promise<number> {
  const r = await get('/api/public/viewers', { credentials: 'same-origin', cache: 'no-store' });
  if (!r.ok) return fail('public viewers', r);
  return ((await r.json()) as { viewers: number }).viewers;
}

export async function getGroups(): Promise<GroupList> {
  return groupList('layouts', await get('/api/groups', { credentials: 'same-origin', cache: 'no-store' }));
}

export async function createGroup(g: GroupForm): Promise<GroupList> {
  return groupList('add layout', await write('POST', '/api/groups', g));
}

export async function updateGroup(id: string, g: GroupForm): Promise<GroupList> {
  return groupList('save layout', await write('PUT', grp(id), g));
}

export async function deleteGroup(id: string): Promise<GroupList> {
  return groupList('delete layout', await write('DELETE', grp(id), {}));
}

/** Make group id public ('' for none); publicMax (1-50) if given. */
export async function setPublic(id: string, publicMax?: number): Promise<GroupList> {
  return groupList('public view', await write('POST', '/api/groups/public', publicMax ? { id, publicMax } : { id }));
}

/** The layouts' order in the View menu: every layout id once (else ConflictError). */
export async function setGroupOrder(ids: string[]): Promise<GroupList> {
  return groupList('layout order', await write('POST', '/api/groups/order', { ids }));
}

/** Change only the public viewer limit (1-50); the public layout stays as the server has it. */
export async function setPublicMax(publicMax: number): Promise<GroupList> {
  return groupList('viewer limit', await write('POST', '/api/groups/public', { publicMax }));
}

/** GET /api/public: the public layout (no login). */
export type PublicList = {
  name: string;
  layout: Layout;
  cameras: Camera[];
  /** The viewer limit is reached: a refused stream was "Too many viewers". */
  full?: boolean;
};

/** No layout is public right now (404 no_public_view). */
export class NoPublicView extends Error {
  constructor() {
    super('no public view');
    this.name = 'NoPublicView';
  }
}

export async function getPublic(): Promise<PublicList> {
  // credentials 'omit': the public page never sends or takes a session cookie
  const r = await get(publicListPath(), { credentials: 'omit', cache: 'no-store' });
  if (r.status === 404) throw new NoPublicView();
  if (!r.ok) throw new Error(`public: HTTP ${r.status}`);
  return (await r.json()) as PublicList;
}
