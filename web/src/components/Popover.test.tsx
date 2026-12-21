// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { Popover } from './Popover';

let root: HTMLElement;
beforeEach(() => {
  root = document.createElement('div');
  document.body.append(root);
});
afterEach(() => {
  act(() => render(null, root));
  root.remove();
});

const trigger = () => root.querySelector<HTMLButtonElement>('.popover > button')!;
const panel = () => root.querySelector<HTMLElement>('.popover-panel')!;
const key = (el: Element, k: string) => act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true })); });

describe('Popover menu', () => {
  const picked = vi.fn<(s: string) => void>();
  const mount = () =>
    act(() =>
      render(
        <>
          <Popover label="Menu" button="⋯" role="menu">
            {() => (
              <>
                <button type="button" role="menuitem" onClick={() => picked('a')}>A</button>
                <button type="button" role="menuitem" onClick={() => picked('b')}>B</button>
              </>
            )}
          </Popover>
          <button type="button" id="elsewhere">x</button>
        </>,
        root,
      ),
    );

  it('starts closed, opens on click with focus on the first item, and says so', () => {
    mount();
    expect(panel().hidden).toBe(true);
    expect(trigger().getAttribute('aria-haspopup')).toBe('menu');
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(trigger().getAttribute('aria-controls')).toBe(panel().id);
    act(() => trigger().click());
    expect(panel().hidden).toBe(false);
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement!.textContent).toBe('A');
  });

  it('moves between items with the arrow keys, Home and End, wrapping', () => {
    mount();
    act(() => trigger().click());
    key(document.activeElement!, 'ArrowDown');
    expect(document.activeElement!.textContent).toBe('B');
    key(document.activeElement!, 'ArrowDown');
    expect(document.activeElement!.textContent).toBe('A');
    key(document.activeElement!, 'End');
    expect(document.activeElement!.textContent).toBe('B');
    key(document.activeElement!, 'Home');
    expect(document.activeElement!.textContent).toBe('A');
    key(document.activeElement!, 'ArrowUp');
    expect(document.activeElement!.textContent).toBe('B');
  });

  it('runs an item and closes', () => {
    mount();
    act(() => trigger().click());
    act(() => root.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')[1].click());
    expect(picked).toHaveBeenLastCalledWith('b');
    expect(panel().hidden).toBe(true);
    expect(document.activeElement).toBe(trigger()); // focus is not lost
  });

  it('Esc closes and gives focus back to the button, without reaching the page', () => {
    const pageKeys = vi.fn<() => void>();
    document.addEventListener('keydown', pageKeys);
    mount();
    act(() => trigger().click());
    key(document.activeElement!, 'Escape');
    expect(panel().hidden).toBe(true);
    expect(document.activeElement).toBe(trigger());
    expect(pageKeys).not.toHaveBeenCalled();
    document.removeEventListener('keydown', pageKeys);
  });

  it('a click outside or focus moving away closes it', () => {
    mount();
    act(() => trigger().click());
    act(() => { document.body.dispatchEvent(new Event('pointerdown', { bubbles: true })); });
    expect(panel().hidden).toBe(true);
    act(() => trigger().click());
    act(() => root.querySelector<HTMLButtonElement>('#elsewhere')!.focus());
    expect(panel().hidden).toBe(true);
  });

  it('the button toggles it shut', () => {
    mount();
    act(() => trigger().click());
    act(() => trigger().click());
    expect(panel().hidden).toBe(true);
  });
});

describe('Popover on screen', () => {
  const at = (left: number, width: number) =>
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const l = this.classList.contains('popover-panel') ? left + (parseFloat(this.style.left) || 0) - (parseFloat(this.style.right) || 0) : 0;
      return { left: l, right: l + width, top: 0, bottom: 0, width, height: 0, x: l, y: 0, toJSON() {} } as DOMRect;
    });
  const open = (align: 'start' | 'end') => {
    act(() =>
      render(
        <Popover label="Size" button="▦" role="dialog" align={align}>
          {() => <button type="button">x</button>}
        </Popover>,
        root,
      ),
    );
    act(() => trigger().click());
  };
  afterEach(() => vi.restoreAllMocks());

  it('shifts left when it would run past the right edge', () => {
    at(window.innerWidth - 100, 200); // 100 px too far right
    open('start');
    expect(panel().style.left).toBe('-108px'); // and 8 px clear of the edge
  });

  it('shifts right when it would run past the left edge', () => {
    at(-50, 200);
    open('end');
    expect(panel().style.right).toBe('-58px');
  });

  it('stays put when it fits', () => {
    at(100, 200);
    open('start');
    expect(panel().style.left).toBe('');
    expect(panel().style.right).toBe('');
  });
});

describe('Popover menu with a current choice', () => {
  it('opens with focus on the checked item', () => {
    act(() =>
      render(
        <Popover label="View" button="v" role="menu">
          {() => (
            <>
              <button type="button" role="menuitemradio" aria-checked="false">A</button>
              <button type="button" role="menuitemradio" aria-checked="true">B</button>
              <button type="button" role="menuitem">New</button>
            </>
          )}
        </Popover>,
        root,
      ),
    );
    act(() => trigger().click());
    expect(document.activeElement!.textContent).toBe('B');
    key(document.activeElement!, 'ArrowDown');
    expect(document.activeElement!.textContent).toBe('New');
    act(() => (document.activeElement as HTMLButtonElement).click());
    expect(panel().hidden).toBe(true);
  });
});

describe('Popover dialog', () => {
  it('focuses the chosen control on open, and close() shuts it', () => {
    act(() =>
      render(
        <Popover label="Size" button="▦" role="dialog">
          {(close) => (
            <>
              <button type="button" role="radio" aria-checked="false">1</button>
              <button type="button" role="radio" aria-checked="true" onClick={close}>4</button>
            </>
          )}
        </Popover>,
        root,
      ),
    );
    expect(trigger().getAttribute('aria-haspopup')).toBe('dialog');
    act(() => trigger().click());
    expect(document.activeElement!.textContent).toBe('4');
    act(() => (document.activeElement as HTMLButtonElement).click());
    expect(panel().hidden).toBe(true);
    expect(document.activeElement).toBe(trigger());
  });
});
