// @vitest-environment jsdom
// The wrapper's pacing rules: at most one attempt per stream every 20 s,
// a 60 s hold after a go2rtc error frame (close 1006 follows it), the
// camera's login wait honoured, and R11 at the tile level.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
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
  sent: string[] = [];
  constructor(public url: string) {
    super();
    FakeWS.all.push(this);
  }
  send(s: string) {
    this.sent.push(s);
  }
  close() {
    this.drop();
  }
  open() {
    this.readyState = FakeWS.OPEN;
    this.dispatchEvent(new Event('open'));
  }
  message(data: string) {
    this.dispatchEvent(Object.assign(new Event('message'), { data }));
  }
  drop() {
    if (this.readyState === FakeWS.CLOSED) return;
    this.readyState = FakeWS.CLOSED;
    this.dispatchEvent(Object.assign(new Event('close'), { code: 1006 }));
  }
}

vi.stubGlobal('WebSocket', FakeWS);
HTMLMediaElement.prototype.play = () => Promise.resolve();
HTMLMediaElement.prototype.pause = () => {};

const { Player, MIN_ATTEMPT_INTERVAL, ERROR_HOLD } = await import('./Player');
const { Tile } = await import('./Tile');
const { resetSound } = await import('../sound');

let root: HTMLElement;
let stream = 0; // a fresh stream per test: attempts are paced per stream

beforeEach(() => {
  vi.useFakeTimers();
  FakeWS.all = [];
  root = document.createElement('div');
  document.body.appendChild(root);
  stream++;
  resetSound();
});

afterEach(() => {
  render(null, root);
  root.remove();
  vi.useRealTimers();
});

const last = () => FakeWS.all[FakeWS.all.length - 1];
const mount = (props: Partial<Parameters<typeof Player>[0]> = {}) =>
  act(() => render(<Player stream={`s${stream}`} {...props} />, root));

describe('Player pacing', () => {
  it('connects once to the proxied stream URL', () => {
    mount();
    expect(FakeWS.all).toHaveLength(1);
    expect(last().url).toBe(`ws://${location.host}/api/ws?src=s${stream}`);
    // ruling R19: MSE only, so the WebSocket lives as long as the viewer
    expect((root.querySelector('cctv-video') as HTMLElement & { mode: string }).mode).toBe('mse');
  });

  // Review fix M4: the floor matches the gateway's login budget gap (20 s,
  // cmd/cctv-viewer/main.go), so a retry is never refused just for coming early.
  it('retries a failed connect no sooner than 20 s', () => {
    expect(MIN_ATTEMPT_INTERVAL).toBe(20_000);
    const onRefused = vi.fn();
    mount({ onRefused });
    last().drop(); // upgrade refused (e.g. 429)
    expect(onRefused).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(19_999);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('paces restarts from visibility/DOM too, not just its own reconnects', () => {
    mount();
    const el = root.querySelector('cctv-video') as HTMLElement & { connectedCallback(): void; ondisconnect(): void };
    last().open();
    el.ondisconnect(); // e.g. tab hidden for 5 s
    el.connectedCallback(); // tab visible again at once
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('paces per stream across remounts', () => {
    mount();
    act(() => render(null, root));
    mount();
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('treats close 1006 after an error frame as that error and holds 60 s', () => {
    const onError = vi.fn();
    mount({ onError });
    last().open();
    last().message('{"type":"error","value":"mse: streams: dial rtsp://u:p@cam/x: i/o timeout"}');
    last().drop(); // the gateway drops the connection after the error frame
    expect(onError).toHaveBeenCalledWith('mse: streams: dial rtsp://***@cam/x: i/o timeout');
    vi.advanceTimersByTime(ERROR_HOLD - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('honours the camera wait (holdUntil)', () => {
    mount({ holdUntil: Date.now() + 40_000 });
    expect(FakeWS.all).toHaveLength(0);
    vi.advanceTimersByTime(39_999);
    expect(FakeWS.all).toHaveLength(0);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(1);
  });

  // ruling R21: the 20 s floor only paces retries of attempts that never played
  const play = () =>
    act(() => {
      root.querySelector('video')!.dispatchEvent(new Event('playing'));
    });

  it('lets a new player on a stream that played connect at once', () => {
    mount();
    last().open();
    play();
    act(() => render(null, root)); // e.g. V380 grid -> full screen, same stream
    mount();
    expect(FakeWS.all).toHaveLength(2);
  });

  it('still waits 20 s after an attempt that closed without playing', () => {
    mount();
    last().open();
    act(() => render(null, root));
    mount();
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('paces again once a later attempt fails without playing', () => {
    mount();
    last().open();
    play();
    act(() => render(null, root));
    mount(); // at once: the last attempt played
    expect(FakeWS.all).toHaveLength(2);
    last().drop(); // this one never played
    act(() => render(null, root));
    mount();
    expect(FakeWS.all).toHaveLength(2);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(3);
  });

  it('keeps the 60 s error hold even after the stream played', () => {
    mount();
    last().open();
    play();
    last().message('{"type":"error","value":"mse: streams: EOF"}');
    last().drop();
    act(() => render(null, root));
    mount();
    vi.advanceTimersByTime(ERROR_HOLD - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  // Ruling R24: go2rtc is reconnecting the camera by itself. Transient: no
  // 60 s hold, but the next attempt keeps the 20 s floor.
  const reconnecting = '{"type":"error","value":"mse: streams: producer reconnecting"}';

  it('treats producer reconnecting as transient: no 60 s hold, retry after 20 s', () => {
    const onError = vi.fn();
    mount({ onError });
    last().open();
    last().message(reconnecting);
    last().drop(); // the gateway drops the connection after any error frame
    expect(onError).toHaveBeenCalledWith('mse: streams: producer reconnecting');
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('starts no error hold for a new player after producer reconnecting', () => {
    const onError = vi.fn();
    mount();
    last().open();
    last().message(reconnecting);
    last().drop();
    act(() => render(null, root));
    mount({ onError });
    expect(onError).not.toHaveBeenCalled(); // no held "Stream error"
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('keeps the 20 s floor after producer reconnecting even if the attempt played', () => {
    mount();
    last().open();
    play();
    last().message(reconnecting);
    last().drop();
    act(() => render(null, root));
    mount(); // R21 would allow at once after a played attempt; not after this
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('stops for good on unmount', () => {
    mount();
    last().open();
    act(() => render(null, root));
    expect(last().readyState).toBe(FakeWS.CLOSED);
    vi.advanceTimersByTime(10 * ERROR_HOLD);
    expect(FakeWS.all).toHaveLength(1);
  });
});

describe('Tile (ruling R11)', () => {
  const v380 = (): Camera => ({
    id: `v${stream}`, label: 'V380', type: 'v380', codec: 'h265', grid: `v${stream}`, full: `v${stream}`,
    reach: 'online', state: 'ok', wait: 0,
  });
  const tile = (cam: Camera, playable: boolean) =>
    act(() => render(
      <Tile cam={cam} playable={playable} now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} />,
      root,
    ));

  it('creates no player and opens no WebSocket for a codec the browser cannot play', () => {
    tile(v380(), false);
    tile({ ...v380(), wait: 12 }, false); // "waiting" outranks "unsupported", still no player
    vi.advanceTimersByTime(120_000);
    expect(root.querySelector('cctv-video')).toBeNull();
    expect(FakeWS.all).toHaveLength(0);
    expect(root.textContent).toContain('Waiting 12 s');
  });

  it('runs a player when the codec is playable', () => {
    tile(v380(), true);
    expect(root.querySelector('cctv-video')).not.toBeNull();
    expect(FakeWS.all).toHaveLength(1);
    expect(root.textContent).toContain('Connecting…');
  });
});

describe('Tile remounts (polish round)', () => {
  const tapo = (over: Partial<Camera> = {}): Camera => ({
    id: `t${stream}`, label: 'Tapo', type: 'tapo', codec: 'h264', grid: `t${stream}`, full: `t${stream}`,
    reach: 'online', state: 'ok', wait: 0, ...over,
  });
  const tile = (cam: Camera) =>
    act(() => render(
      <Tile cam={cam} playable now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} />,
      root,
    ));

  it('keeps the 60 s error hold and "Stream error" across a remount', () => {
    tile(tapo());
    expect(FakeWS.all).toHaveLength(1);
    act(() => {
      last().open();
      last().message('{"type":"error","value":"mse: streams: i/o timeout"}');
      last().drop(); // close 1006
    });
    expect(root.textContent).toContain('Stream error');
    vi.advanceTimersByTime(10_000);
    tile(tapo({ reach: 'offline' })); // player unmounted
    expect(root.querySelector('cctv-video')).toBeNull();
    tile(tapo()); // player remounted, 10 s after the error
    expect(root.querySelector('cctv-video')).not.toBeNull();
    expect(root.textContent).toContain('Stream error');
    expect(root.textContent).toContain('mse: streams: i/o timeout');
    vi.advanceTimersByTime(ERROR_HOLD - 10_000 - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('shows Reconnecting… for producer reconnecting and tries again after 20 s', () => {
    tile(tapo());
    act(() => {
      last().open();
      last().message('{"type":"error","value":"mse: streams: producer reconnecting"}');
      last().drop();
    });
    expect(root.textContent).toContain('Reconnecting…');
    expect(root.textContent).not.toContain('Stream error');
    expect(root.textContent).not.toContain('producer reconnecting'); // no error detail line
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL);
    expect(FakeWS.all).toHaveLength(2);
  });

  it('restarts the no-video clock when a player comes back', () => {
    tile(tapo({ type: 'v380', codec: 'h265', reach: 'refused' }));
    expect(root.textContent).toContain('Busy');
    vi.advanceTimersByTime(30_000);
    tile(tapo({ type: 'v380', codec: 'h265', reach: 'online' }));
    expect(root.textContent).toContain('Connecting…');
    expect(root.textContent).not.toContain('No video');
    vi.advanceTimersByTime(20_000);
    tile(tapo({ type: 'v380', codec: 'h265', reach: 'online' }));
    expect(root.textContent).toContain('No video');
  });
});

describe('Player off screen (polish round)', () => {
  class FakeIO {
    static all: FakeIO[] = [];
    targets: Element[] = [];
    constructor(public cb: IntersectionObserverCallback, public opts?: IntersectionObserverInit) {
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
  const show = (visible: boolean) =>
    act(() => {
      for (const io of FakeIO.all) {
        for (const target of io.targets) {
          const entry = { target, isIntersecting: visible, intersectionRatio: visible ? 1 : 0 };
          io.cb([entry as unknown as IntersectionObserverEntry], io as unknown as IntersectionObserver);
        }
      }
    });
  const setHidden = (hidden: boolean) => {
    Object.defineProperty(document, 'hidden', { value: hidden, configurable: true });
    document.dispatchEvent(new Event('visibilitychange'));
  };

  beforeEach(() => {
    FakeIO.all = [];
    vi.stubGlobal('IntersectionObserver', FakeIO);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.stubGlobal('WebSocket', FakeWS);
    Object.defineProperty(document, 'hidden', { value: false, configurable: true });
  });

  it('uses one observer with the visibility threshold', () => {
    mount();
    expect(FakeIO.all).toHaveLength(1);
    expect(FakeIO.all[0].opts?.threshold).toBe(0.1);
  });

  it('opens no WebSocket for a player that has never been on screen', () => {
    mount();
    show(false);
    vi.advanceTimersByTime(120_000);
    expect(FakeWS.all).toHaveLength(0);
  });

  it('opens no WebSocket when the tab becomes visible with the player off screen', () => {
    mount();
    show(false);
    setHidden(true);
    vi.advanceTimersByTime(10_000);
    setHidden(false);
    vi.advanceTimersByTime(120_000);
    expect(FakeWS.all).toHaveLength(0);
  });

  it('connects when scrolled into view, still under the 20 s gate', () => {
    mount();
    show(true);
    expect(FakeWS.all).toHaveLength(1);
    last().open();
    show(false);
    vi.advanceTimersByTime(5_000); // upstream DISCONNECT_TIMEOUT
    expect(last().readyState).toBe(FakeWS.CLOSED);
    vi.advanceTimersByTime(1_000);
    show(true); // 6 s after the first attempt
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(MIN_ATTEMPT_INTERVAL - 6_000 - 1);
    expect(FakeWS.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeWS.all).toHaveLength(2);
  });

  // A stopped <video> keeps its MediaSource, and so a hardware decoder, until
  // load() empties it: a TV browser (Samsung Tizen) has only a few.
  it('empties the video when it goes off screen, freeing its decoder', () => {
    const load = vi.spyOn(HTMLMediaElement.prototype, 'load');
    mount();
    show(true);
    last().open();
    const v = (root.querySelector('cctv-video') as unknown as { video: HTMLVideoElement }).video;
    load.mockClear();
    show(false);
    vi.advanceTimersByTime(5_000); // upstream DISCONNECT_TIMEOUT
    expect(load.mock.contexts).toContain(v);
    expect(v.hasAttribute('src')).toBe(false);
    load.mockRestore();
  });

  it('stops observing on unmount', () => {
    mount();
    act(() => render(null, root));
    expect(FakeIO.all[0].targets).toHaveLength(0);
  });
});

const MSE_AUDIO = '{"type":"mse","value":"video/mp4; codecs=\\"avc1.420029,flac\\""}';
const MSE_VIDEO = '{"type":"mse","value":"video/mp4; codecs=\\"avc1.420029\\""}';

describe('Player sound', () => {
  const video = () => root.querySelector('video') as HTMLVideoElement;

  // Asking for audio only later would make go2rtc log in to the camera again
  // to add the track (docs/superpowers/specs/2026-12-20-tapo-sound-design.md).
  it('always asks for video and audio, and starts muted', () => {
    mount();
    expect((root.querySelector('cctv-video') as HTMLElement & { media: string }).media).toBe('video,audio');
    expect(video().muted).toBe(true);
  });

  it("reports whether go2rtc's answer has an audio track", () => {
    const onAudio = vi.fn();
    mount({ onAudio });
    act(() => {
      last().open();
      last().message(MSE_AUDIO);
    });
    expect(onAudio).toHaveBeenLastCalledWith(true);
    act(() => last().message(MSE_VIDEO));
    expect(onAudio).toHaveBeenLastCalledWith(false);
  });

  it('empties the video when it is removed, freeing its decoder', () => {
    const load = vi.spyOn(HTMLMediaElement.prototype, 'load');
    mount();
    last().open();
    const v = video();
    load.mockClear();
    act(() => render(null, root));
    expect(load.mock.contexts).toContain(v);
    load.mockRestore();
  });

  // A Samsung TV browser can't play a Tapo stream with its FLAC audio: the
  // /minimal page asks go2rtc for video only.
  it('asks go2rtc for video only when audio is off', () => {
    type Media = { media: string; codecs: (ok: (t: string) => boolean) => string };
    mount({ audio: false });
    const el = root.querySelector('cctv-video') as unknown as Media;
    expect(el.media).toBe('video');
    expect(el.codecs(() => true)).not.toMatch(/flac|mp4a|opus/);
    expect(el.codecs(() => true)).toMatch(/avc1/);
    act(() => render(null, root));
    mount();
    expect((root.querySelector('cctv-video') as unknown as Media).media).toBe('video,audio');
  });

  it('applies the muted and volume props without reconnecting', () => {
    mount({ muted: false, volume: 0.3 });
    expect(video().muted).toBe(false);
    expect(video().volume).toBeCloseTo(0.3);
    mount({ muted: true, volume: 0.8 });
    expect(video().muted).toBe(true);
    expect(video().volume).toBeCloseTo(0.8);
    expect(FakeWS.all).toHaveLength(1);
  });

  it('reports when the browser mutes a player that should have sound', () => {
    const onAutoMuted = vi.fn();
    mount({ muted: false, onAutoMuted });
    act(() => {
      video().muted = true; // autoplay with sound blocked: video-rtc mutes and retries
      video().dispatchEvent(new Event('volumechange'));
    });
    expect(onAutoMuted).toHaveBeenCalledTimes(1);
  });
});

describe('Tile controls', () => {
  const cam = (type: 'tapo' | 'v380', id: string): Camera => ({
    id, label: `Cam ${id}`, type, codec: type === 'tapo' ? 'h264' : 'h265', grid: id, full: id,
    reach: 'online', state: 'ok', wait: 0,
  });
  const onOpen = vi.fn();
  const tilesWith = (paused: boolean, ...cams: Camera[]) =>
    act(() => render(
      <>
        {cams.map((c) => (
          <Tile key={c.id} cam={c} playable paused={paused} now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} onOpen={onOpen} />
        ))}
      </>,
      root,
    ));
  const tiles = (...cams: Camera[]) => tilesWith(false, ...cams);
  const sound = (id: string) => root.querySelector(`[data-cam="${id}"] .sound`) as HTMLButtonElement | null;
  const videoOf = (id: string) => root.querySelector(`[data-cam="${id}"] video`) as HTMLVideoElement;
  const answer = (ws: FakeWS, msg: string) =>
    act(() => {
      ws.open();
      ws.message(msg);
    });

  it('shows the sound button only once the stream has audio', () => {
    const id = `a${stream}`;
    tiles(cam('tapo', id));
    expect(sound(id)).toBeNull();
    answer(last(), MSE_AUDIO);
    expect(sound(id)).not.toBeNull();
    expect(sound(id)!.getAttribute('aria-pressed')).toBe('false');
    expect(sound(id)!.classList.contains('hover-ctl')).toBe(true);
  });

  it('has no sound button for a stream without audio', () => {
    const id = `n${stream}`;
    tiles(cam('tapo', id));
    answer(last(), MSE_VIDEO);
    expect(sound(id)).toBeNull();
  });

  it('turns sound on and off without opening full screen', () => {
    const id = `b${stream}`;
    onOpen.mockClear();
    tiles(cam('tapo', id));
    answer(last(), MSE_AUDIO);
    act(() => sound(id)!.click());
    expect(videoOf(id).muted).toBe(false);
    expect(sound(id)!.getAttribute('aria-pressed')).toBe('true');
    act(() => sound(id)!.click());
    expect(videoOf(id).muted).toBe(true);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it('plays sound from one tile at a time', () => {
    const a = `x${stream}`;
    const b = `y${stream}`;
    tiles(cam('tapo', a), cam('tapo', b));
    const [wa, wb] = FakeWS.all;
    answer(wa, MSE_AUDIO);
    answer(wb, MSE_AUDIO);
    act(() => sound(a)!.click());
    act(() => sound(b)!.click());
    expect(videoOf(a).muted).toBe(true);
    expect(videoOf(b).muted).toBe(false);
  });

  // The grid stays mounted (hidden) under full screen. Its tiles stop at once,
  // so full screen gets the browser's decoders (a TV has only a few) and the
  // camera's sound never plays twice.
  it('a paused tile drops its player and closes its stream at once', () => {
    const id = `q${stream}`;
    tiles(cam('tapo', id));
    answer(last(), MSE_AUDIO);
    tilesWith(true, cam('tapo', id));
    expect(root.querySelector(`[data-cam="${id}"] cctv-video`)).toBeNull();
    expect(last().readyState).toBe(FakeWS.CLOSED);
  });

  it('a paused tile that was live reconnects at once and keeps its sound setting', () => {
    const id = `r${stream}`;
    tiles(cam('tapo', id));
    answer(last(), MSE_AUDIO);
    act(() => {
      videoOf(id).dispatchEvent(new Event('playing'));
    });
    act(() => sound(id)!.click());
    tilesWith(true, cam('tapo', id));
    tiles(cam('tapo', id));
    expect(FakeWS.all).toHaveLength(2); // R21: it had played, no 20 s floor
    answer(last(), MSE_AUDIO);
    expect(sound(id)!.getAttribute('aria-pressed')).toBe('true');
    expect(videoOf(id).muted).toBe(false);
  });

  // /minimal: tiles never play (a TV decodes one video at a time).
  it('a still tile has no player and invites a tap', () => {
    const id = `s${stream}`;
    act(() => render(
      <Tile cam={cam('tapo', id)} playable still now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} onOpen={onOpen} />,
      root,
    ));
    vi.advanceTimersByTime(60_000);
    act(() => render(
      <Tile cam={cam('tapo', id)} playable still now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} onOpen={onOpen} />,
      root,
    ));
    expect(root.querySelector('cctv-video')).toBeNull();
    expect(FakeWS.all).toHaveLength(0);
    expect(root.querySelector('.pill')!.textContent).toBe('Select to view');
    expect(root.querySelector('.tile .play')).not.toBeNull();
  });

  it("a still tile still shows a camera that can't be viewed", () => {
    const id = `o${stream}`;
    act(() => render(
      <Tile cam={{ ...cam('tapo', id), reach: 'offline' }} playable still now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} />,
      root,
    ));
    expect(root.querySelector('.pill')!.textContent).toBe('Offline');
    expect(root.querySelector('.tile .play')).toBeNull();
  });

  it('marks the V380 lens buttons as hover controls', () => {
    const id = `v${stream}`;
    tiles(cam('v380', id));
    const lens = root.querySelector(`[data-cam="${id}"] .lens`)!;
    expect(lens.classList.contains('hover-ctl')).toBe(true);
  });
});

describe('public streams', () => {
  it('connects through /api/public/ws with the viewer id once set', async () => {
    const { setPublicStreams } = await import('../streams');
    setPublicStreams('abcdefghijklmnop0123');
    try {
      mount();
      expect(last().url).toBe(`ws://${location.host}/api/public/ws?src=s${stream}&v=abcdefghijklmnop0123`);
    } finally {
      setPublicStreams('');
    }
  });

  it('shows "Too many viewers" on a tile the cap refused, and no sound button', () => {
    const cam = { id: 'p1', label: 'P1', type: 'tapo', codec: 'h264', grid: `s${stream}`, full: 'f', reach: 'online', state: 'ok', wait: 0 } as const;
    act(() =>
      render(<Tile cam={cam} playable now={Date.now()} fetchedAt={Date.now()} onLive={() => {}} onRefused={() => {}} busy noSound />, root),
    );
    expect(root.querySelector('.pill')!.textContent).toBe('Too many viewers – try again shortly');
    last().open();
    last().message(JSON.stringify({ type: 'mse', value: 'video/mp4; codecs="avc1.640029,mp4a.40.2"' }));
    expect(root.querySelector('.sound')).toBeNull();
  });
});
