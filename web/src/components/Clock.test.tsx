// @vitest-environment jsdom
// The live date and 12 h clock in the grid header and full screen.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { Clock, formatClock, formatDate } from './Clock';

let root: HTMLElement;
beforeEach(() => {
  vi.useFakeTimers();
  root = document.createElement('div');
  document.body.append(root);
});
afterEach(() => {
  act(() => render(null, root));
  root.remove();
  vi.useRealTimers();
});

describe('formatDate', () => {
  it('is local YYYY-MM-DD with zero padding', () => {
    expect(formatDate(new Date(2026, 0, 2, 3, 4, 5))).toBe('2026-01-02');
    expect(formatDate(new Date(2026, 11, 31, 23, 59, 59))).toBe('2026-12-31');
  });
});

describe('formatClock', () => {
  it('formats h:MM:SS AM/PM: midnight is 12 AM, noon 12 PM', () => {
    expect(formatClock(new Date(2026, 0, 2, 3, 4, 5))).toBe('3:04:05 AM');
    expect(formatClock(new Date(2026, 0, 2, 0, 0, 0))).toBe('12:00:00 AM');
    expect(formatClock(new Date(2026, 0, 2, 12, 0, 9))).toBe('12:00:09 PM');
    expect(formatClock(new Date(2026, 0, 2, 23, 59, 59))).toBe('11:59:59 PM');
  });
});

describe('Clock', () => {
  const part = (c: string) => root.querySelector(`.clock .${c}`)!.textContent;

  it('shows the date then the time, ticks each second, and turns the date at midnight', () => {
    vi.setSystemTime(new Date(2026, 11, 21, 23, 59, 58));
    act(() => render(<Clock />, root));
    expect(part('clock-date')).toBe('2026-12-21');
    expect(part('clock-time')).toBe('11:59:58 PM');
    expect(root.querySelector('time.clock')!.getAttribute('datetime')).toBe('2026-12-21T23:59:58');
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(part('clock-date')).toBe('2026-12-22');
    expect(part('clock-time')).toBe('12:00:00 AM');
  });

  it('stops its timer on unmount', () => {
    act(() => render(<Clock />, root));
    expect(vi.getTimerCount()).toBe(1);
    act(() => render(null, root));
    expect(vi.getTimerCount()).toBe(0);
  });
});
