// A CSS media query as state, kept current as the window changes: for
// layouts that differ in structure, not only in style.
import { useEffect, useState } from 'preact/hooks';

const matches = (q: string) => typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia(q).matches;

export function useMedia(query: string): boolean {
  const [on, setOn] = useState(() => matches(query));
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia(query);
    const update = () => setOn(mq.matches);
    update();
    mq.addEventListener('change', update);
    return () => mq.removeEventListener('change', update);
  }, [query]);
  return on;
}

/**
 * Phones: the grid is one camera per row (styles.css), so it shows every
 * camera on one page whatever size is chosen, and offers no sizes.
 */
export const PHONE = '(max-width: 639px)';

/** Where the header's tools take a row of their own (styles.css uses the same width). */
export const NARROW_HEADER = '(max-width: 899px)';
