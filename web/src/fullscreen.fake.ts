// Tests only: a browser Fullscreen API on jsdom's document, which has none.
// `prefix: 'webkit'` fakes Safari's older webkit-prefixed names instead.
import { vi } from 'vitest';

type Doc = Record<string, unknown>;
const NAMES = {
  std: { enabled: 'fullscreenEnabled', element: 'fullscreenElement', request: 'requestFullscreen', exit: 'exitFullscreen', change: 'fullscreenchange' },
  webkit: { enabled: 'webkitFullscreenEnabled', element: 'webkitFullscreenElement', request: 'webkitRequestFullscreen', exit: 'webkitExitFullscreen', change: 'webkitfullscreenchange' },
};

export function fakeFullScreen({ prefix = 'std' as 'std' | 'webkit', on = false } = {}) {
  const n = NAMES[prefix];
  const doc = document as unknown as Doc;
  const html = document.documentElement as unknown as Doc;
  let el: Element | null = on ? document.documentElement : null;
  const set = (v: Element | null) => {
    el = v;
    document.dispatchEvent(new Event(n.change));
  };
  Object.defineProperty(document, n.enabled, { configurable: true, get: () => true });
  Object.defineProperty(document, n.element, { configurable: true, get: () => el });
  const enter = vi.fn(function (this: Element) {
    set(this);
    return Promise.resolve();
  });
  const exit = vi.fn(() => {
    set(null);
    return Promise.resolve();
  });
  html[n.request] = enter;
  doc[n.exit] = exit;
  /** The browser left full screen on its own (Esc, the system back gesture). */
  const leave = () => set(null);
  const undo = () => {
    for (const k of [n.enabled, n.element, n.exit]) delete doc[k];
    delete html[n.request];
  };
  return { enter, exit, leave, undo };
}
