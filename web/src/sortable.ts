// Drag and drop reordering for the grid's Arrange mode and the Settings list,
// with pointer events (mouse, touch and pen alike). Items carry
// data-sort-id; the list reorders live while the pointer moves and
// onDrop gets the final order.
import { useRef, useState } from 'preact/hooks';

/** ids with id moved to index to (clamped). */
export function move(ids: string[], id: string, to: number): string[] {
  const from = ids.indexOf(id);
  if (from < 0) return ids;
  const out = ids.slice();
  out.splice(from, 1);
  out.splice(Math.min(Math.max(to, 0), out.length), 0, id);
  return out;
}

/** Pixels the pointer must travel before a press becomes a drag. */
export const DRAG_PX = 6;

/** The lifted copy that follows the pointer (position: fixed, viewport px). */
export type Ghost = { id: string; left: number; top: number; width: number; height: number };

/** Pixels from the window's top or bottom edge where a drag scrolls the page. */
const EDGE_PX = 56;

export type Sortable = {
  /** The id being dragged, null when none. Its slot shows where it lands. */
  dragging: string | null;
  /** Where to draw the lifted copy; null when not dragging. */
  ghost: Ghost | null;
  /** Spread on the element a drag starts from (the item, or its handle). */
  handle: (id: string) => { onPointerDown: (e: PointerEvent) => void };
};

/**
 * ids is the current order; onMove gets each new order while dragging,
 * onDrop the final one and the moved id (only if the order changed). A press on a button, link or
 * input inside the item does not start a drag.
 */
/** Inline style for the drag copy. Preact 11 no longer adds px to numbers. */
export function ghostStyle(g: Ghost): Record<string, string> {
  return { left: `${g.left}px`, top: `${g.top}px`, width: `${g.width}px`, height: `${g.height}px` };
}

export function useSortable(ids: string[], onMove: (ids: string[]) => void, onDrop: (ids: string[], id: string) => void): Sortable {
  const [dragging, setDragging] = useState<string | null>(null);
  const [ghost, setGhost] = useState<Ghost | null>(null);
  const cur = useRef(ids);
  cur.current = ids;
  const cb = useRef({ onMove, onDrop });
  cb.current = { onMove, onDrop };

  const handle = (id: string) => ({
    onPointerDown: (e: PointerEvent) => {
      if (e.button !== 0 || e.isPrimary === false) return;
      const t = e.target as Element | null;
      if (t?.closest('button, a, input, select, textarea') && !t.closest('[data-sort-handle]')) return;
      const start = { x: e.clientX, y: e.clientY };
      const before = cur.current;
      const item = t?.closest('[data-sort-id]')?.getBoundingClientRect();
      const grab = { x: start.x - (item?.left ?? start.x), y: start.y - (item?.top ?? start.y) };
      let active = false;
      const moveTo = (ev: PointerEvent) => {
        if (ev.pointerId !== e.pointerId) return;
        if (!active) {
          if (Math.hypot(ev.clientX - start.x, ev.clientY - start.y) < DRAG_PX) return;
          active = true;
          setDragging(id);
        }
        ev.preventDefault();
        setGhost({ id, left: ev.clientX - grab.x, top: ev.clientY - grab.y, width: item?.width ?? 0, height: item?.height ?? 0 });
        if (ev.clientY < EDGE_PX) window.scrollBy(0, -16);
        else if (ev.clientY > window.innerHeight - EDGE_PX) window.scrollBy(0, 16);
        const over = document.elementFromPoint(ev.clientX, ev.clientY)?.closest('[data-sort-id]');
        const overId = over?.getAttribute('data-sort-id');
        if (!overId || overId === id) return;
        const to = cur.current.indexOf(overId);
        if (to >= 0) cb.current.onMove(move(cur.current, id, to));
      };
      const end = (ev: PointerEvent) => {
        if (ev.pointerId !== e.pointerId) return;
        window.removeEventListener('pointermove', moveTo);
        window.removeEventListener('pointerup', end);
        window.removeEventListener('pointercancel', end);
        if (!active) return;
        setDragging(null);
        setGhost(null);
        if (ev.type === 'pointercancel') cb.current.onMove(before);
        else if (cur.current.join('\u0000') !== before.join('\u0000')) cb.current.onDrop(cur.current, id);
      };
      window.addEventListener('pointermove', moveTo);
      window.addEventListener('pointerup', end);
      window.addEventListener('pointercancel', end);
    },
  });
  return { dragging, ghost, handle };
}
