// @vitest-environment jsdom
// The public page's "Too many viewers" tile: set by a refused stream that
// nothing else explains, gone once /api/public explains the camera otherwise.
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { Camera } from '../api';

class FakeWS extends EventTarget {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static all: FakeWS[] = [];
  readyState = FakeWS.CONNECTING;
  binaryType = 'blob';
  constructor(public url: string) {
    super();
    FakeWS.all.push(this);
  }
  send() {}
  close() {
    this.drop();
  }
  drop() {
    if (this.readyState === FakeWS.CLOSED) return;
    this.readyState = FakeWS.CLOSED;
    this.dispatchEvent(Object.assign(new Event('close'), { code: 1006 }));
  }
}
vi.stubGlobal('WebSocket', FakeWS);
vi.stubGlobal('MediaSource', { isTypeSupported: () => true });
HTMLMediaElement.prototype.play = () => Promise.resolve();
HTMLMediaElement.prototype.pause = () => {};

const { Grid, POLL_MS } = await import('./Grid');
const { setPublicStreams } = await import('../streams');

let cam: Camera;
let full: boolean;
let root: HTMLElement;

beforeEach(() => {
  vi.useFakeTimers();
  FakeWS.all = [];
  cam = { id: 'p1', label: 'Front', type: 'v380', codec: 'h264', grid: 'pg1', full: 'pf1', reach: 'online', state: 'ok', wait: 0 };
  full = true;
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ name: 'Store', layout: 1, cameras: [cam], full }), { status: 200 })));
  setPublicStreams('viewerviewerviewer01');
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  setPublicStreams('');
  vi.useRealTimers();
});

const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const pill = () => root.querySelector('.pill')!.textContent;

it('drops "Too many viewers" once the camera is asleep', async () => {
  act(() => render(<Grid mode="public" onSignedOut={() => {}} onLogout={() => {}} />, root));
  await flush();
  await flush();
  expect(FakeWS.all.length).toBeGreaterThan(0);
  act(() => FakeWS.all[FakeWS.all.length - 1].drop()); // upgrade refused
  await flush();
  await flush();
  expect(pill()).toBe('Too many viewers – try again shortly');
  cam = { ...cam, reach: 'offline' }; // the V380 fell asleep
  await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
  await flush();
  expect(pill()).toBe('Asleep – open it in the V380 app to wake it');
});

it('a refused stream while the viewer limit is not reached is not "Too many viewers" (go2rtc restarting)', async () => {
  full = false;
  cam = { ...cam, grid: 'pg2', full: 'pf2' }; // attempts are paced per stream: a fresh one
  act(() => render(<Grid mode="public" onSignedOut={() => {}} onLogout={() => {}} />, root));
  await flush();
  await flush();
  act(() => FakeWS.all[FakeWS.all.length - 1].drop()); // refused: go2rtc is restarting
  await flush();
  await flush();
  expect(root.querySelector('.pill')?.textContent ?? '').not.toContain('Too many viewers');
});
