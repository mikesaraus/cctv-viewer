// "Idle" after a while with no mouse, touch or key activity: the camera
// controls (sound, lens) fade away until the next movement.
import { useEffect, useState } from 'preact/hooks';

export const IDLE_MS = 10_000;

const EVENTS = ['pointermove', 'pointerdown', 'keydown', 'wheel', 'touchstart'] as const;

export function useIdle(ms = IDLE_MS): boolean {
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    let timer = setTimeout(() => setIdle(true), ms);
    const wake = () => {
      clearTimeout(timer);
      setIdle(false);
      timer = setTimeout(() => setIdle(true), ms);
    };
    for (const e of EVENTS) window.addEventListener(e, wake, { passive: true, capture: true });
    return () => {
      clearTimeout(timer);
      for (const e of EVENTS) window.removeEventListener(e, wake, { capture: true });
    };
  }, [ms]);
  return idle;
}
