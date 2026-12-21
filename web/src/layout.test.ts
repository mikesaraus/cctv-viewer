// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { LAYOUT_KEY, columns, loadLayout, pageCount, pageItems, pageOf, saveLayout, layoutShort, type Layout } from './layout';

const ten = Array.from({ length: 10 }, (_, i) => `c${i}`);

describe('layout', () => {
  afterEach(() => localStorage.clear());

  it('remembers the choice per browser, all by default', () => {
    expect(loadLayout()).toBe('all');
    saveLayout(4);
    expect(loadLayout()).toBe(4);
    saveLayout('all');
    expect(loadLayout()).toBe('all');
    localStorage.setItem(LAYOUT_KEY, '7');
    expect(loadLayout()).toBe('all');
  });

  it('pages: 10 cameras at 4 a page are 3 pages, the last with 2', () => {
    expect(pageCount(4, 10)).toBe(3);
    expect(pageItems(ten, 4, 0)).toEqual(['c0', 'c1', 'c2', 'c3']);
    expect(pageItems(ten, 4, 2)).toEqual(['c8', 'c9']);
    expect(pageItems(ten, 4, 9)).toEqual(['c8', 'c9']); // clamped after a camera was removed
    expect(pageOf(4, 10, 9)).toBe(2);
  });

  it('all is one page; no cameras is one empty page', () => {
    expect(pageCount('all', 10)).toBe(1);
    expect(pageItems(ten, 'all', 0)).toHaveLength(10);
    expect(pageCount(9, 0)).toBe(1);
    expect(pageItems([], 'all', 0)).toEqual([]);
  });

  it('columns', () => {
    expect([columns(1), columns(4), columns(9), columns(16), columns('all')]).toEqual([1, 2, 3, 4, 0]);
  });
});

describe('layoutShort', () => {
  it('is the size button label: All, 1, 2×2, 3×3, 4×4', () => {
    expect(['all', 1, 4, 9, 16].map((l) => layoutShort(l as Layout))).toEqual(['All', '1', '2×2', '3×3', '4×4']);
  });
});
