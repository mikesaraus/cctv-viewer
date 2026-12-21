// Modal dialog behaviour shared by the camera form and the remove confirm:
// focus moves in on open, Tab stays inside, Escape closes, and focus goes
// back to whatever had it before (the caller may move it on afterwards).
import type { RefObject } from 'preact';
import { useLayoutEffect, useRef } from 'preact/hooks';

const FOCUSABLE = 'button:not([disabled]), input:not([disabled]), summary, [href], [tabindex]:not([tabindex="-1"])';

function focusables(box: HTMLElement): HTMLElement[] {
  return [...box.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => !el.closest('details:not([open]) > :not(summary)'));
}

/**
 * box: the dialog element. first: the element to focus on open (default:
 * the first focusable one). onClose runs on Escape.
 */
export function useDialog(box: RefObject<HTMLElement | null>, onClose: () => void, first?: RefObject<HTMLElement | null>) {
  const close = useRef(onClose);
  close.current = onClose;
  // A layout effect: focus is inside before the next key press can land.
  useLayoutEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const el = box.current;
    if (el) (first?.current ?? focusables(el)[0] ?? el).focus();
    const onKey = (e: KeyboardEvent) => {
      const b = box.current;
      if (!b) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        close.current();
        return;
      }
      if (e.key !== 'Tab') return;
      const all = focusables(b);
      if (!all.length) return;
      const [head, tail] = [all[0], all[all.length - 1]];
      const active = document.activeElement as HTMLElement | null;
      if (e.shiftKey && (active === head || !b.contains(active))) {
        e.preventDefault();
        tail.focus();
      } else if (!e.shiftKey && (active === tail || !b.contains(active))) {
        e.preventDefault();
        head.focus();
      }
    };
    document.addEventListener('keydown', onKey);
    const overflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden'; // the page behind doesn't scroll
    return () => {
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = overflow;
      if (opener?.isConnected) opener.focus();
    };
  }, []);
}
