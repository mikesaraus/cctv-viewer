// @vitest-environment jsdom
// Full-screen view: swipe and keys step, Esc/back close, clock, lens toggle,
// status pill and R11.
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import type { Camera } from '../api';
import type { FullScreenProps } from './FullScreen';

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
  open() {
    this.readyState = 1;
    this.dispatchEvent(new Event('open'));
  }
  message(data: string) {
    this.dispatchEvent(Object.assign(new Event('message'), { data }));
  }
}

vi.stubGlobal('WebSocket', FakeWS);
HTMLMediaElement.prototype.play = () => Promise.resolve();
HTMLMediaElement.prototype.pause = () => {};

const { FullScreen, SETTLE_MS } = await import('./FullScreen');
const { resetSound, useSound } = await import('../sound');
const { fakeFullScreen } = await import('../fullscreen.fake');

let root: HTMLElement;
let n = 0; // a fresh stream per test: attempts are paced per stream
let onStep: Mock<(dir: 1 | -1) => void>;
let onClose: Mock<() => void>;

const cam = (over: Partial<Camera> = {}): Camera => ({
  id: `c${n}`, label: `Cam ${n}`, type: 'tapo', codec: 'h264', grid: `c${n}`, full: `c${n}`,
  reach: 'online', state: 'ok', wait: 0, ...over,
});
const show = (c: Camera, playable = true, extra: Partial<FullScreenProps> = {}) =>
  act(() => render(
    <FullScreen cam={c} playable={playable} now={Date.now()} fetchedAt={Date.now()}
      onStep={onStep} onClose={onClose} onRefused={() => {}} {...extra} />,
    root,
  ));
/** Stays on the camera long enough for its Player to mount. */
const settle = () =>
  act(() => {
    vi.advanceTimersByTime(SETTLE_MS);
  });
const view = () => root.querySelector('.fs') as HTMLElement;
const pointer = (type: string, x: number, y: number, pointerId = 1, isPrimary = true) =>
  act(() => {
    view().dispatchEvent(new PointerEvent(type, { bubbles: true, clientX: x, clientY: y, pointerId, isPrimary }));
  });
const drag = (dx: number, dy: number) => {
  pointer('pointerdown', 200, 300);
  pointer('pointermove', 200 + dx / 2, 300 + dy / 2);
  pointer('pointerup', 200 + dx, 300 + dy);
};
const key = (k: string, init: KeyboardEventInit = {}) =>
  act(() => {
    window.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, ...init }));
  });
const button = (text: string) =>
  [...root.querySelectorAll('button')].find((b) => b.textContent === text || b.getAttribute('aria-label') === text)!;

beforeEach(() => {
  localStorage.clear();
  resetSound();
  vi.useFakeTimers();
  FakeWS.all = [];
  n++;
  onStep = vi.fn<(dir: 1 | -1) => void>();
  onClose = vi.fn<() => void>();
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  render(null, root);
  root.remove();
  vi.useRealTimers();
});

describe('FullScreen', () => {
  it('plays the full stream of the camera once settled on it', () => {
    show(cam());
    expect(root.querySelector('cctv-video')).toBeNull();
    expect(root.querySelector('.pill')!.textContent).toBe('Connecting…');
    act(() => {
      vi.advanceTimersByTime(SETTLE_MS - 1);
    });
    expect(FakeWS.all).toHaveLength(0);
    settle();
    expect(FakeWS.all).toHaveLength(1);
    expect(FakeWS.all[0].url).toBe(`ws://${location.host}/api/ws?src=c${n}`);
    expect(root.textContent).toContain(`Cam ${n}`);
  });

  it('steps on a horizontal swipe over 50 px: left = next, right = previous', () => {
    show(cam());
    drag(-51, 0);
    expect(onStep).toHaveBeenLastCalledWith(1);
    drag(80, 20);
    expect(onStep).toHaveBeenLastCalledWith(-1);
    expect(onStep).toHaveBeenCalledTimes(2);
  });

  it('does not step on a short or mostly vertical drag', () => {
    show(cam());
    drag(-50, 0);
    drag(30, 0);
    drag(60, 90); // more vertical than horizontal
    expect(onStep).not.toHaveBeenCalled();
  });

  it('ignores a second finger and keeps the first finger\'s drag', () => {
    show(cam());
    pointer('pointerdown', 200, 300, 1, true);
    pointer('pointerdown', 400, 300, 2, false); // second finger
    pointer('pointerup', 100, 300, 2, false); // second finger swipes 300 px
    expect(onStep).not.toHaveBeenCalled();
    pointer('pointerup', 120, 300, 1, true); // first finger: 80 px left
    expect(onStep).toHaveBeenCalledTimes(1);
    expect(onStep).toHaveBeenLastCalledWith(1);
  });

  it('does not step on a drag by a non-primary pointer alone', () => {
    show(cam());
    pointer('pointerdown', 400, 300, 7, false);
    pointer('pointerup', 100, 300, 7, false);
    expect(onStep).not.toHaveBeenCalled();
  });

  it('forgets a drag the browser cancelled', () => {
    show(cam());
    pointer('pointerdown', 200, 300);
    pointer('pointercancel', 200, 300);
    pointer('pointerup', 100, 300);
    expect(onStep).not.toHaveBeenCalled();
  });

  it('steps with the arrow keys and closes with Esc', () => {
    show(cam());
    key('ArrowRight');
    expect(onStep).toHaveBeenLastCalledWith(1);
    key('ArrowLeft');
    expect(onStep).toHaveBeenLastCalledWith(-1);
    key('ArrowLeft', { altKey: true }); // browser back shortcut: not ours
    key('ArrowRight', { repeat: true }); // held key: auto-repeat must not cycle
    key('ArrowLeft', { repeat: true });
    expect(onStep).toHaveBeenCalledTimes(2);
    expect(onClose).not.toHaveBeenCalled();
    key('Escape');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('drops the settle wait when left before it ends', () => {
    show(cam());
    act(() => {
      vi.advanceTimersByTime(100); // Preact's own after-paint timers run
    });
    act(() => render(null, root)); // stepped away within 300 ms
    act(() => {
      vi.advanceTimersByTime(100);
    });
    expect(vi.getTimerCount()).toBe(0); // no settle timer, no clock left behind
    vi.advanceTimersByTime(10 * SETTLE_MS);
    expect(FakeWS.all).toHaveLength(0);
  });

  it('focuses the back button on mount', () => {
    show(cam());
    expect(document.activeElement).toBe(button('Back to cameras'));
  });

  it('closes with the on-screen back button', () => {
    show(cam());
    act(() => button('Back to cameras').click());
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('stops listening for keys on unmount', () => {
    show(cam());
    act(() => render(null, root));
    key('ArrowRight');
    key('Escape');
    expect(onStep).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows the date and a 12 h local clock that ticks every second and stops on unmount', () => {
    vi.setSystemTime(new Date(2026, 11, 20, 21, 59, 58));
    show(cam({ codec: 'h265' }), false); // no player: only the clock's and the idle timer run
    expect(root.querySelector('.fs-bar .clock .clock-date')!.textContent).toBe('2026-12-20');
    expect(root.querySelector('.clock-time')!.textContent).toBe('9:59:58 PM');
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(root.querySelector('.clock-time')!.textContent).toBe('9:59:59 PM');
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(root.querySelector('.clock-time')!.textContent).toBe('10:00:00 PM');
    expect(vi.getTimerCount()).toBe(2); // the clock and the 10 s idle timer
    act(() => render(null, root));
    expect(vi.getTimerCount()).toBe(0);
  });

  it('shows the tile status in the pill', () => {
    show(cam({ reach: 'offline' }));
    expect(root.querySelector('.pill')!.textContent).toBe('Offline');
    expect(FakeWS.all).toHaveLength(0);
    show(cam());
    expect(root.querySelector('.pill')!.textContent).toBe('Connecting…');
    settle();
    act(() => {
      root.querySelector('video')!.dispatchEvent(new Event('playing'));
    });
    expect(root.querySelector('.pill')!.textContent).toBe('Live');
  });

  it('creates no player for a codec the browser cannot play (R11)', () => {
    show(cam({ type: 'v380', codec: 'h265' }), false);
    vi.advanceTimersByTime(120_000);
    expect(root.querySelector('cctv-video')).toBeNull();
    expect(FakeWS.all).toHaveLength(0);
    expect(root.querySelector('.pill')!.textContent).toBe("This browser can't play H.265");
  });

  it('hides the lens and sound controls (and the cursor) after 10 s without the mouse; a tap brings them back', () => {
    show(cam({ type: 'v380', codec: 'h265', full: `c${n}-v380`, grid: `c${n}-v380` }));
    const fs = root.querySelector('.fs')!;
    expect(fs.classList.contains('idle')).toBe(false);
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(fs.classList.contains('idle')).toBe(true);
    act(() => {
      window.dispatchEvent(new Event('pointerdown'));
    });
    expect(fs.classList.contains('idle')).toBe(false);
  });

  it('has no lens toggle for a Tapo', () => {
    show(cam());
    expect(root.querySelector('.lens')).toBeNull();
  });

  it('switches the V380 lens with CSS only: same player, no new WebSocket', () => {
    show(cam({ type: 'v380', codec: 'h265', full: `c${n}-v380`, grid: `c${n}-v380` }));
    settle();
    const player = root.querySelector('cctv-video');
    expect(FakeWS.all).toHaveLength(1);
    expect(view().classList.contains('lens-both')).toBe(true);
    expect(button('Both').getAttribute('aria-pressed')).toBe('true');
    for (const [label, cls] of [['Top', 'lens-top'], ['Bottom', 'lens-bottom'], ['Both', 'lens-both']]) {
      act(() => button(label).click());
      expect(view().classList.contains(cls)).toBe(true);
      expect(button(label).getAttribute('aria-pressed')).toBe('true');
      expect(root.querySelector('cctv-video')).toBe(player);
    }
    vi.advanceTimersByTime(60_000);
    expect(FakeWS.all).toHaveLength(1);
    expect(FakeWS.all[0].readyState).toBe(0); // still the first socket, not closed
  });

  // Chrome sends the click to the element holding the pointer capture, so
  // a press on a control must not be captured by the view.
  it('a press on a control (lens, back) is not captured: the click reaches the button', () => {
    show(cam({ type: 'v380', codec: 'h265', full: `c${n}-v380`, grid: `c${n}-v380` }));
    const capture = vi.fn();
    view().setPointerCapture = capture;
    const press = (el: Element) =>
      act(() => {
        for (const type of ['pointerdown', 'pointerup'])
          el.dispatchEvent(new PointerEvent(type, { bubbles: true, clientX: 10, clientY: 10, pointerId: 1, isPrimary: true }));
      });
    press(button('Top'));
    press(root.querySelector('.fs .back')!);
    expect(capture).not.toHaveBeenCalled();
    press(view().querySelector('.stage')!); // the picture itself still drags
    expect(capture).toHaveBeenCalledTimes(1);
  });

  describe('remembered lens', () => {
    const v380 = (id: string) => cam({ id, type: 'v380', codec: 'h265', full: id, grid: id });
    const remount = (c: Camera) => {
      act(() => render(null, root));
      show(c);
    };

    it('comes back on reopening and is kept per camera', () => {
      show(v380('lensA'));
      act(() => button('Top').click());
      expect(JSON.parse(localStorage.getItem('cctv.lens.lensA')!)).toEqual({ lens: 'top', base: 'both' });
      remount(v380('lensA'));
      expect(view().classList.contains('lens-top')).toBe(true);
      expect(button('Top').getAttribute('aria-pressed')).toBe('true');
      remount(v380('lensB'));
      expect(view().classList.contains('lens-both')).toBe(true);
      act(() => button('Bottom').click());
      remount(v380('lensA'));
      expect(view().classList.contains('lens-top')).toBe(true);
    });

    it('falls back to both on a bad stored value', () => {
      localStorage.setItem('cctv.lens.lensC', 'sideways');
      show(v380('lensC'));
      expect(view().classList.contains('lens-both')).toBe(true);
    });

    it('works when storage throws', () => {
      const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
        throw new Error('blocked');
      });
      const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
        throw new Error('blocked');
      });
      try {
        show(v380('lensD'));
        expect(view().classList.contains('lens-both')).toBe(true);
        act(() => button('Top').click());
        expect(view().classList.contains('lens-top')).toBe(true);
      } finally {
        get.mockRestore();
        set.mockRestore();
      }
    });
  });

  it('does not step when tapping the lens buttons', () => {
    show(cam({ type: 'v380', codec: 'h265' }));
    act(() => button('Top').click());
    expect(onStep).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe('FullScreen sound', () => {
  const MSE_AUDIO = '{"type":"mse","value":"video/mp4; codecs=\\"avc1.420029,flac\\""}';
  const withAudio = () =>
    act(() => {
      const ws = FakeWS.all[FakeWS.all.length - 1] as FakeWS & { open(): void; message(d: string): void };
      ws.open();
      ws.message(MSE_AUDIO);
    });
  const video = () => root.querySelector('video') as HTMLVideoElement;
  const slider = () => root.querySelector('input[type="range"]') as HTMLInputElement | null;
  const sound = () => root.querySelector('.fs .sound') as HTMLButtonElement | null;
  const slide = (v: string) =>
    act(() => {
      slider()!.value = v;
      slider()!.dispatchEvent(new Event('input', { bubbles: true }));
    });

  it('shows a speaker button and a volume slider once the stream has audio', () => {
    show(cam());
    settle();
    expect(sound()).toBeNull();
    withAudio();
    expect(sound()!.getAttribute('aria-pressed')).toBe('false');
    expect(slider()!.getAttribute('aria-label')).toBe('Volume');
    expect(video().muted).toBe(true);
    expect(root.querySelector('.fs')!.classList.contains('has-sound')).toBe(true); // zoom keeps the bottom left
  });

  it('has no sound controls without audio', () => {
    show(cam({ type: 'v380', codec: 'h265' }));
    settle();
    expect(sound()).toBeNull();
    expect(slider()).toBeNull();
    // the styles centre the zoom above a V380's lens bar when the right side is empty
    expect(root.querySelector('.fs')!.classList.contains('has-sound')).toBe(false);
  });

  it('turns the sound on and off', () => {
    show(cam());
    settle();
    withAudio();
    act(() => sound()!.click());
    expect(video().muted).toBe(false);
    act(() => sound()!.click());
    expect(video().muted).toBe(true);
  });

  it('starts with sound when the camera had sound on in the grid', () => {
    let turnOn = () => {};
    function GridTile() {
      const s = useSound(`c${n}`);
      turnOn = () => s.setOn(true);
      return null;
    }
    const other = document.createElement('div');
    act(() => render(<GridTile />, other));
    act(() => turnOn());
    show(cam());
    settle();
    withAudio();
    expect(video().muted).toBe(false);
    expect(sound()!.getAttribute('aria-pressed')).toBe('true');
    render(null, other);
  });

  it('the slider sets the volume, turns the sound on and is remembered', () => {
    show(cam());
    settle();
    withAudio();
    slide('0.3');
    expect(video().volume).toBeCloseTo(0.3);
    expect(video().muted).toBe(false);
    expect(localStorage.getItem('cctv.volume')).toBe('0.3');
  });

  it('arrow keys on the slider change the volume, not the camera', () => {
    show(cam());
    settle();
    withAudio();
    act(() => {
      slider()!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    });
    expect(onStep).not.toHaveBeenCalled();
    key('Escape'); // Esc still closes from anywhere
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('dragging on the sound controls does not swipe to another camera', () => {
    show(cam());
    settle();
    withAudio();
    const at = (type: string, x: number) =>
      act(() => {
        slider()!.dispatchEvent(new PointerEvent(type, { bubbles: true, clientX: x, clientY: 300, pointerId: 1, isPrimary: true }));
      });
    at('pointerdown', 100);
    at('pointerup', 300);
    expect(onStep).not.toHaveBeenCalled();
  });
});

describe('FullScreen zoom', () => {
  // jsdom has no layout: a 1000×500 screen with the stage filling it.
  const sized = () => {
    const fs = view();
    const stage = root.querySelector('.stage') as HTMLElement;
    for (const [el, w, h] of [[fs, 1000, 500], [stage, 1000, 500]] as const) {
      Object.defineProperty(el, 'clientWidth', { configurable: true, value: w });
      Object.defineProperty(el, 'clientHeight', { configurable: true, value: h });
      Object.defineProperty(el, 'offsetWidth', { configurable: true, value: w });
      Object.defineProperty(el, 'offsetHeight', { configurable: true, value: h });
    }
    return stage;
  };
  const transform = () => (root.querySelector('.stage') as HTMLElement).style.transform;
  const tap = (x: number, y: number) => {
    pointer('pointerdown', x, y);
    pointer('pointerup', x, y);
  };
  const doubleTap = (x: number, y: number) => {
    tap(x, y);
    act(() => {
      vi.advanceTimersByTime(120);
    });
    tap(x, y);
  };
  const pct = () => root.querySelector('.fs-zoom .zoom-level')!.textContent;

  it('a double tap zooms to 200% around the tapped point; another zooms back to 100%', () => {
    show(cam());
    sized();
    doubleTap(250, 125);
    expect(transform()).toBe('translate(-250px, -125px) scale(2)');
    expect(pct()).toBe('200%');
    doubleTap(250, 125);
    expect(transform()).toBe('');
    expect(pct()).toBe('100%');
  });

  it('a single tap, or two taps far apart in time, do not zoom', () => {
    show(cam());
    sized();
    tap(250, 125);
    act(() => {
      vi.advanceTimersByTime(500);
    });
    tap(250, 125);
    expect(transform()).toBe('');
  });

  it('while zoomed a drag moves the picture and does not switch camera; at 100% it swipes', () => {
    show(cam());
    sized();
    doubleTap(500, 250); // 200%, centred: translate(-500, -250)
    drag(-120, 40);
    expect(onStep).not.toHaveBeenCalled();
    expect(transform()).toBe('translate(-620px, -210px) scale(2)');
    doubleTap(500, 250);
    drag(-120, 0);
    expect(onStep).toHaveBeenCalledWith(1);
  });

  it('while zoomed the arrow keys move the picture; Esc zooms out first, then closes', () => {
    show(cam());
    sized();
    doubleTap(500, 250);
    key('ArrowRight');
    key('ArrowDown');
    expect(onStep).not.toHaveBeenCalled();
    expect(transform()).toBe('translate(-650px, -325px) scale(2)'); // 15% of the screen per press
    key('Escape');
    expect(onClose).not.toHaveBeenCalled();
    expect(transform()).toBe('');
    key('Escape');
    expect(onClose).toHaveBeenCalled();
  });

  it('+ and − (keys and buttons) step 100 → 150 → 200 → 300 → 400%; the level button resets', () => {
    show(cam());
    sized();
    expect(button('Zoom out').disabled).toBe(true);
    key('+');
    expect(pct()).toBe('150%');
    act(() => button('Zoom in').click());
    expect(pct()).toBe('200%');
    key('=');
    key('+');
    expect(pct()).toBe('400%');
    expect(button('Zoom in').disabled).toBe(true);
    key('-');
    expect(pct()).toBe('300%');
    act(() => (root.querySelector('.fs-zoom .zoom-level') as HTMLButtonElement).click());
    expect(pct()).toBe('100%');
    expect(transform()).toBe('');
  });

  it('the mouse wheel zooms around the pointer', () => {
    show(cam());
    sized();
    act(() => {
      view().dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY: -347, clientX: 250, clientY: 125 }));
    });
    expect(pct()).toBe('200%');
    // about 200% (e^0.694), the point under the pointer staying put
    const [, x, y, s] = /translate\((.+)px, (.+)px\) scale\((.+)\)/.exec(transform())!.map(Number);
    expect((250 - x) / s).toBeCloseTo(250, 2);
    expect((125 - y) / s).toBeCloseTo(125, 2);
  });

  it('pinching with two fingers zooms', () => {
    show(cam());
    sized();
    pointer('pointerdown', 400, 250, 1, true);
    pointer('pointerdown', 600, 250, 2, false);
    pointer('pointermove', 300, 250, 1, true);
    pointer('pointermove', 700, 250, 2, false); // fingers twice as far apart
    pointer('pointerup', 300, 250, 1, true);
    pointer('pointerup', 700, 250, 2, false);
    expect(pct()).toBe('200%');
    expect(onStep).not.toHaveBeenCalled();
  });

  it('switching the V380 lens goes back to 100%', () => {
    show(cam({ type: 'v380', codec: 'h265' }));
    sized();
    doubleTap(500, 250);
    act(() => button('Top').click());
    expect(transform()).toBe('');
  });
});

describe('FullScreen clock', () => {
  let phone: boolean;
  let listeners: Set<() => void>;
  beforeEach(() => {
    phone = true;
    listeners = new Set();
    vi.stubGlobal('matchMedia', (q: string) => ({
      get matches() {
        return q === '(max-width: 639px)' && phone;
      },
      media: q,
      addEventListener: (_: string, f: () => void) => listeners.add(f),
      removeEventListener: (_: string, f: () => void) => listeners.delete(f),
    }));
  });
  afterEach(() => vi.unstubAllGlobals());
  const barClock = () => root.querySelector('.fs-bar .clock');
  const anyClock = () => root.querySelector('.fs .clock');

  it('on a phone, is left out: the camera stamps the time on the video', () => {
    show(cam());
    expect(anyClock()).toBeNull();
  });

  it('on a wider screen, sits in the top bar', () => {
    phone = false;
    show(cam());
    expect(barClock()).not.toBeNull();
  });

  it('comes back when the phone is turned or the window widened', () => {
    show(cam());
    phone = false;
    act(() => listeners.forEach((f) => f()));
    expect(barClock()).not.toBeNull();
  });
});

// The browser's own full screen: no address bar or system bars, for phones.
describe('FullScreen full screen button', () => {
  let fake: ReturnType<typeof fakeFullScreen> | null = null;
  afterEach(() => {
    fake?.undo();
    fake = null;
  });
  const toggle = () => root.querySelector('.fs-bar .fs-full') as HTMLButtonElement | null;

  it('is left out where the browser cannot fill the screen (iPhone Safari)', () => {
    show(cam());
    expect(toggle()).toBeNull();
  });

  it('fills the screen with the whole page, and again leaves it', () => {
    fake = fakeFullScreen();
    show(cam());
    expect(toggle()!.getAttribute('aria-label')).toBe('Full screen');
    expect(toggle()!.getAttribute('aria-pressed')).toBe('false');
    act(() => toggle()!.click());
    // the page, not this view: stepping to the next camera remounts the view and must stay full screen
    expect(fake.enter).toHaveBeenCalledTimes(1);
    expect(fake.enter.mock.contexts[0]).toBe(document.documentElement);
    expect(toggle()!.getAttribute('aria-label')).toBe('Exit full screen');
    expect(toggle()!.getAttribute('aria-pressed')).toBe('true');
    act(() => toggle()!.click());
    expect(fake.exit).toHaveBeenCalledTimes(1);
    expect(toggle()!.getAttribute('aria-label')).toBe('Full screen');
    expect(onClose).not.toHaveBeenCalled();
    expect(onStep).not.toHaveBeenCalled();
  });

  it('shows full screen when it opens already in it (the next camera)', () => {
    fake = fakeFullScreen({ on: true });
    show(cam());
    expect(toggle()!.getAttribute('aria-label')).toBe('Exit full screen');
  });

  it('follows the browser leaving full screen on its own', () => {
    fake = fakeFullScreen({ on: true });
    show(cam());
    act(() => fake!.leave());
    expect(toggle()!.getAttribute('aria-label')).toBe('Full screen');
  });

  it("works with Safari's webkit names (older iPad)", () => {
    fake = fakeFullScreen({ prefix: 'webkit' });
    show(cam());
    act(() => toggle()!.click());
    expect(fake.enter).toHaveBeenCalledTimes(1);
    expect(toggle()!.getAttribute('aria-label')).toBe('Exit full screen');
    act(() => toggle()!.click());
    expect(fake.exit).toHaveBeenCalledTimes(1);
  });

  it('a browser that refuses leaves the view as it was', async () => {
    fake = fakeFullScreen();
    fake.enter.mockImplementation(() => Promise.reject(new TypeError('not allowed')));
    show(cam());
    act(() => toggle()!.click());
    await act(async () => {
      await Promise.resolve();
    });
    expect(toggle()!.getAttribute('aria-label')).toBe('Full screen');
  });
});

// Buttons for the next and previous camera: a swipe is easy to miss, and
// while zoomed a swipe moves the picture instead.
describe('FullScreen step buttons', () => {
  const around = { place: 3, total: 12, prev: 'Gate', next: 'Shop' };
  const prev = () => root.querySelector('.fs-step.prev') as HTMLButtonElement | null;
  const next = () => root.querySelector('.fs-step.next') as HTMLButtonElement | null;
  const count = () => root.querySelector('.fs-bar .fs-count')?.textContent ?? null;

  it('step to the previous and next camera, naming where they go', () => {
    show(cam(), true, { around });
    expect(prev()!.getAttribute('aria-label')).toBe('Previous camera: Gate');
    expect(prev()!.getAttribute('title')).toBe('Previous camera: Gate');
    expect(next()!.getAttribute('aria-label')).toBe('Next camera: Shop');
    expect(next()!.getAttribute('title')).toBe('Next camera: Shop');
    act(() => next()!.click());
    expect(onStep).toHaveBeenLastCalledWith(1);
    act(() => prev()!.click());
    expect(onStep).toHaveBeenLastCalledWith(-1);
    expect(onStep).toHaveBeenCalledTimes(2);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('a press on them is not a tap, drag or swipe of the picture', () => {
    show(cam(), true, { around });
    act(() => {
      next()!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: 300, clientY: 300, pointerId: 1, isPrimary: true }));
      next()!.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, clientX: 200, clientY: 300, pointerId: 1, isPrimary: true }));
    });
    expect(onStep).not.toHaveBeenCalled(); // no swipe from the press; the click does the step
  });

  it('show where this camera is in the list', () => {
    show(cam(), true, { around });
    expect(count()).toBe('3 / 12');
    expect(root.querySelector('.fs-bar .fs-count')!.getAttribute('aria-label')).toBe('Camera 3 of 12');
  });

  it('still step while zoomed in, when a swipe moves the picture', () => {
    show(cam(), true, { around });
    act(() => button('Zoom in').click());
    expect(root.querySelector('.fs')!.classList.contains('zoomed')).toBe(true);
    act(() => next()!.click());
    expect(onStep).toHaveBeenCalledWith(1);
  });

  it('are left out with only one camera, or none known', () => {
    show(cam(), true, { around: { place: 1, total: 1, prev: 'Same', next: 'Same' } });
    expect(prev()).toBeNull();
    expect(next()).toBeNull();
    expect(count()).toBeNull();
    show(cam());
    expect(prev()).toBeNull();
    expect(count()).toBeNull();
  });
});
