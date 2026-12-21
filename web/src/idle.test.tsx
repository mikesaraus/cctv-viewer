// @vitest-environment jsdom
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { IDLE_MS, useIdle } from './idle';

function Probe() {
  return <p>{useIdle() ? 'idle' : 'active'}</p>;
}

describe('useIdle', () => {
  const root = document.createElement('div');
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    render(null, root);
    vi.useRealTimers();
  });

  it('goes idle after 10 s without activity and wakes on a mouse move', () => {
    act(() => render(<Probe />, root));
    expect(IDLE_MS).toBe(10_000);
    act(() => {
      vi.advanceTimersByTime(9_000);
    });
    expect(root.textContent).toBe('active');
    act(() => {
      window.dispatchEvent(new Event('pointermove'));
    });
    act(() => {
      vi.advanceTimersByTime(9_000);
    });
    expect(root.textContent).toBe('active'); // the move restarted the 10 s
    act(() => {
      vi.advanceTimersByTime(1_000);
    });
    expect(root.textContent).toBe('idle');
    act(() => {
      window.dispatchEvent(new Event('keydown'));
    });
    expect(root.textContent).toBe('active');
  });
});
