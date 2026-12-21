// @vitest-environment jsdom
import { render } from 'preact';
import { useState } from 'preact/hooks';
import { act } from 'preact/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ghostStyle, move, useSortable } from './sortable';

describe('move', () => {
  it('moves an id to an index', () => {
    expect(move(['a', 'b', 'c'], 'a', 2)).toEqual(['b', 'c', 'a']);
    expect(move(['a', 'b', 'c'], 'c', 0)).toEqual(['c', 'a', 'b']);
    expect(move(['a', 'b', 'c'], 'b', 9)).toEqual(['a', 'c', 'b']);
    expect(move(['a', 'b'], 'x', 0)).toEqual(['a', 'b']);
  });
});

let lastGhost: unknown = null;

function List({ onDrop }: { onDrop: (ids: string[]) => void }) {
  const [ids, setIds] = useState(['a', 'b', 'c']);
  const s = useSortable(ids, setIds, onDrop);
  lastGhost = s.ghost;
  return (
    <ul>
      {ids.map((id) => (
        <li key={id} data-sort-id={id} class={s.dragging === id ? 'dragging' : ''} {...s.handle(id)}>
          {id}
          <button type="button">x</button>
        </li>
      ))}
    </ul>
  );
}

function pe(type: string, x: number, y: number, extra: object = {}) {
  const e = new MouseEvent(type, { bubbles: true, clientX: x, clientY: y, button: 0, ...extra });
  Object.assign(e, { pointerId: 1, isPrimary: true });
  return e;
}

describe('useSortable', () => {
  const root = document.createElement('div');
  document.body.append(root);
  afterEach(() => render(null, root));

  it('drags a over c, then drops the new order', () => {
    const onDrop = vi.fn();
    act(() => render(<List onDrop={onDrop} />, root));
    const items = () => [...root.querySelectorAll('li')];
    const c = items()[2];
    document.elementFromPoint = () => c;
    act(() => {
      items()[0].dispatchEvent(pe('pointerdown', 0, 0));
    });
    act(() => {
      window.dispatchEvent(pe('pointermove', 0, 40));
    });
    expect(items().map((l) => l.firstChild!.textContent)).toEqual(['b', 'c', 'a']);
    expect(root.querySelector('.dragging')?.textContent).toBe('ax');
    expect(lastGhost).toMatchObject({ id: 'a', top: 40 }); // follows the pointer
    act(() => {
      window.dispatchEvent(pe('pointerup', 0, 40));
    });
    expect(onDrop).toHaveBeenCalledWith(['b', 'c', 'a'], 'a');
    expect(root.querySelector('.dragging')).toBeNull();
  });

  it('a small wobble is a click, not a drag; a press on a button never drags', () => {
    const onDrop = vi.fn();
    act(() => render(<List onDrop={onDrop} />, root));
    const items = () => [...root.querySelectorAll('li')];
    document.elementFromPoint = () => items()[2];
    act(() => {
      items()[0].dispatchEvent(pe('pointerdown', 0, 0));
      window.dispatchEvent(pe('pointermove', 2, 2));
      window.dispatchEvent(pe('pointerup', 2, 2));
    });
    act(() => {
      items()[0].querySelector('button')!.dispatchEvent(pe('pointerdown', 0, 0));
      window.dispatchEvent(pe('pointermove', 0, 60));
      window.dispatchEvent(pe('pointerup', 0, 60));
    });
    expect(onDrop).not.toHaveBeenCalled();
    expect(items().map((l) => l.firstChild!.textContent)).toEqual(['a', 'b', 'c']);
  });

  it('a cancelled drag puts the order back', () => {
    const onDrop = vi.fn();
    act(() => render(<List onDrop={onDrop} />, root));
    const items = () => [...root.querySelectorAll('li')];
    document.elementFromPoint = () => items()[2];
    act(() => {
      items()[0].dispatchEvent(pe('pointerdown', 0, 0));
    });
    act(() => {
      window.dispatchEvent(pe('pointermove', 0, 40));
    });
    act(() => {
      window.dispatchEvent(pe('pointercancel', 0, 40));
    });
    expect(items().map((l) => l.firstChild!.textContent)).toEqual(['a', 'b', 'c']);
    expect(onDrop).not.toHaveBeenCalled();
  });
});

describe('ghostStyle', () => {
  it('gives px lengths, which Preact 11 no longer adds to numbers', () => {
    expect(ghostStyle({ id: 'a', left: 12.5, top: 40, width: 300, height: 64 })).toEqual({
      left: '12.5px', top: '40px', width: '300px', height: '64px',
    });
  });

  it('positions an element when used as its style', () => {
    const el = document.createElement('div');
    document.body.appendChild(el);
    render(<div class="g" style={ghostStyle({ id: 'a', left: 10, top: 20, width: 30, height: 40 })} />, el);
    const g = el.querySelector<HTMLElement>('.g')!;
    expect([g.style.left, g.style.top, g.style.width, g.style.height]).toEqual(['10px', '20px', '30px', '40px']);
    render(null, el);
    el.remove();
  });
});
