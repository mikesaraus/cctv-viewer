// The browser's own full screen (no address bar, no system bars), for the
// whole page: the full-screen view remounts for each camera, so filling the
// screen with the page keeps it filled while stepping through cameras.
// iPhone Safari offers none for a page (only its own video player, which
// would drop the lens crop, zoom and our buttons): canFullScreen() is false
// there and the button is left out; Add to Home Screen hides Safari's bars.
// Older Safari has only the webkit-prefixed names.
import { useEffect, useState } from 'preact/hooks';

type Doc = Document & {
  webkitFullscreenEnabled?: boolean;
  webkitFullscreenElement?: Element | null;
  webkitExitFullscreen?: () => Promise<void> | void;
};
type Html = HTMLElement & { webkitRequestFullscreen?: () => Promise<void> | void };

const doc = () => document as Doc;

/** Whether this browser lets the page fill the screen. */
export function canFullScreen(): boolean {
  return typeof document !== 'undefined' && !!(doc().fullscreenEnabled || doc().webkitFullscreenEnabled);
}

/** Whether the page fills the screen now. */
export function isFullScreen(): boolean {
  return typeof document !== 'undefined' && !!(doc().fullscreenElement || doc().webkitFullscreenElement);
}

/** A refusal (no tap behind it, a policy) leaves things as they were. */
const settle = (r: Promise<void> | void) => {
  if (r && typeof r.catch === 'function') r.catch(() => {});
};

export function enterFullScreen(): void {
  const html = document.documentElement as Html;
  try {
    if (html.requestFullscreen) settle(html.requestFullscreen());
    else settle(html.webkitRequestFullscreen?.());
  } catch {
    // an old browser that throws instead of rejecting
  }
}

/** Leaves full screen; nothing when the page is not in it. */
export function exitFullScreen(): void {
  if (!isFullScreen()) return; // exiting twice rejects
  try {
    if (document.exitFullscreen) settle(document.exitFullscreen());
    else settle(doc().webkitExitFullscreen?.());
  } catch {
    // as above
  }
}

/** isFullScreen() as state, kept current however full screen ends (Esc, the system back gesture). */
export function useFullScreen(): boolean {
  const [on, setOn] = useState(isFullScreen);
  useEffect(() => {
    const update = () => setOn(isFullScreen());
    update();
    document.addEventListener('fullscreenchange', update);
    document.addEventListener('webkitfullscreenchange', update);
    return () => {
      document.removeEventListener('fullscreenchange', update);
      document.removeEventListener('webkitfullscreenchange', update);
    };
  }, []);
  return on;
}
