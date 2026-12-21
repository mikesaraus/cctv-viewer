// A button that opens a small panel under it: the grid header's size picker
// and its ⋯ menu. Esc closes it and gives focus back to the button; a click
// outside or Tab away closes it too. With role "menu" the panel's items are
// menuitems (or menuitemradios) that ↑/↓/Home/End move between; any item
// click closes it.
import type { ComponentChildren } from 'preact';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';

export type PopoverProps = {
  /** The button's accessible name. */
  label: string;
  /** What the button shows. */
  button: ComponentChildren;
  buttonClass?: string;
  /** "menu": a list of menuitems; "dialog": any controls (the size picker). */
  role: 'menu' | 'dialog';
  /** Line the panel up with the button's left or right edge. */
  align?: 'start' | 'end';
  /** The panel's contents; close() shuts it (and focuses the button). */
  children: (close: () => void) => ComponentChildren;
};

const ITEM = '[role="menuitem"], [role="menuitemradio"]';
const items = (panel: HTMLElement | null) => [...(panel?.querySelectorAll<HTMLElement>(ITEM) ?? [])].filter((e) => !e.hasAttribute('disabled'));

/** Room kept between an open panel and the window's edges. */
const EDGE = 8;

/** Moves an open panel sideways just enough to stay EDGE px inside the window. */
function keepOnScreen(p: HTMLElement, align: 'start' | 'end') {
  p.style.left = '';
  p.style.right = '';
  const r = p.getBoundingClientRect();
  const vw = document.documentElement.clientWidth || window.innerWidth;
  let dx = 0;
  if (r.right > vw - EDGE) dx = vw - EDGE - r.right;
  if (r.left + dx < EDGE) dx = EDGE - r.left;
  if (!dx) return;
  if (align === 'end') p.style.right = `${-dx}px`;
  else p.style.left = `${dx}px`;
}

export function Popover({ label, button, buttonClass, role, align = 'start', children }: PopoverProps) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const wrap = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  const close = (focus = true) => {
    setOpen(false);
    if (focus) trigger.current?.focus();
  };

  // On open, focus moves into the panel: the checked item or control (a
  // menu's current choice, a dialog's chosen radio), else the first.
  useLayoutEffect(() => {
    if (!open) return;
    const p = panel.current;
    if (p) keepOnScreen(p, align);
    const first =
      p?.querySelector<HTMLElement>('[aria-checked="true"]') ??
      (role === 'menu' ? items(p)[0] : p?.querySelector<HTMLElement>('button, select, input'));
    first?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const outside = (e: Event) => {
      if (!wrap.current?.contains(e.target as Node)) close(false);
    };
    const resized = () => close(false); // its place was worked out for the old width
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    window.addEventListener('resize', resized);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
      window.removeEventListener('resize', resized);
    };
  }, [open]);

  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation(); // not full screen's or Arrange's Esc
      close();
      return;
    }
    if (role !== 'menu') return;
    const list = items(panel.current);
    const i = list.indexOf(document.activeElement as HTMLElement);
    const n = list.length;
    const to =
      e.key === 'ArrowDown' ? (i + 1) % n : e.key === 'ArrowUp' ? (i - 1 + n) % n : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (to < 0 || n === 0) return;
    e.preventDefault();
    e.stopPropagation(); // not the grid's page keys
    list[to].focus();
  };

  return (
    <div class={`popover${open ? ' open' : ''}`} ref={wrap} onKeyDown={onKey}>
      <button
        type="button"
        ref={trigger}
        class={buttonClass}
        aria-label={label}
        title={label}
        aria-haspopup={role === 'menu' ? 'menu' : 'dialog'}
        aria-expanded={open ? 'true' : 'false'}
        aria-controls={id}
        onClick={() => (open ? close() : setOpen(true))}
      >
        {button}
      </button>
      <div
        id={id}
        ref={panel}
        class={`popover-panel ${align}`}
        role={role}
        aria-label={label}
        hidden={!open}
        onClick={(e) => {
          if (role === 'menu' && (e.target as HTMLElement).closest(ITEM)) close();
        }}
      >
        {children(() => close())}
      </div>
    </div>
  );
}
