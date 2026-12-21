// The grid toolbar's layout picker (all, 1, 2×2, 3×3, 4×4), its compact
// header button (SizeMenu) and the pager.
import { LAYOUTS, columns, layoutName, layoutShort, type Layout } from '../layout';
import { Popover } from './Popover';

/** A small picture of the layout: n × n squares, or "All". */
function Glyph({ layout }: { layout: Layout }) {
  if (layout === 'all') return <span class="glyph-all">All</span>;
  const n = columns(layout);
  return (
    <span class="glyph" style={{ '--n': n }} aria-hidden="true">
      {Array.from({ length: layout }, (_, i) => (
        <i key={i} />
      ))}
    </span>
  );
}

export function LayoutPicker({
  value,
  onChange,
  onPick,
}: {
  value: Layout;
  onChange: (l: Layout) => void;
  /** After a click (not an arrow key): SizeMenu closes. */
  onPick?: () => void;
}) {
  // A radio group: Tab reaches the chosen one, the arrow keys pick another.
  const key = (e: KeyboardEvent) => {
    const dir = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (!dir) return;
    e.preventDefault();
    e.stopPropagation(); // not the grid's page keys
    const next = LAYOUTS[(LAYOUTS.indexOf(value) + dir + LAYOUTS.length) % LAYOUTS.length];
    onChange(next);
    const group = (e.currentTarget as HTMLElement).closest('[role="radiogroup"]');
    requestAnimationFrame(() => group?.querySelector<HTMLElement>('[aria-checked="true"]')?.focus());
  };
  return (
    <div class="seg" role="radiogroup" aria-label="Cameras per page">
      {LAYOUTS.map((l) => (
        <button
          type="button"
          role="radio"
          key={String(l)}
          aria-checked={value === l}
          aria-label={layoutName(l)}
          title={layoutName(l)}
          tabIndex={value === l ? 0 : -1}
          onClick={() => {
            onChange(l);
            onPick?.();
          }}
          onKeyDown={key}
        >
          <Glyph layout={l} />
        </button>
      ))}
    </div>
  );
}

function GridIcon() {
  return (
    <svg class="lead" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <rect x="3" y="3" width="7" height="7" rx="1.5" />
      <rect x="14" y="3" width="7" height="7" rx="1.5" />
      <rect x="3" y="14" width="7" height="7" rx="1.5" />
      <rect x="14" y="14" width="7" height="7" rx="1.5" />
    </svg>
  );
}

function Chevron() {
  return (
    <svg class="chev" viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="m6 9 6 6 6-6" />
    </svg>
  );
}

/** The header's grid size: one button showing the current size, opening the picker. */
export function SizeMenu({ value, onChange }: { value: Layout; onChange: (l: Layout) => void }) {
  return (
    <Popover
      label={`Cameras per page: ${layoutName(value)}`}
      buttonClass="tool-btn size-btn"
      role="dialog"
      button={
        <>
          <GridIcon />
          <span class="size-label">{layoutShort(value)}</span>
          <Chevron />
        </>
      }
    >
      {(close) => (
        <div class="size-pop">
          <p class="pop-title">Cameras per page</p>
          <LayoutPicker value={value} onChange={onChange} onPick={close} />
        </div>
      )}
    </Popover>
  );
}

export function Pager({ page, pages, onPage }: { page: number; pages: number; onPage: (p: number) => void }) {
  if (pages <= 1) return null;
  return (
    <nav class="pager" aria-label="Pages">
      <button type="button" aria-label="Previous page" onClick={() => onPage((page - 1 + pages) % pages)}>
        <span aria-hidden="true">‹</span>
      </button>
      <span class="pager-pos" aria-live="polite">
        <span class="pos-long">
          Page {page + 1} of {pages}
        </span>
        <span class="pos-short" aria-hidden="true">
          {page + 1} / {pages}
        </span>
      </span>
      <button type="button" aria-label="Next page" onClick={() => onPage((page + 1) % pages)}>
        <span aria-hidden="true">›</span>
      </button>
    </nav>
  );
}

/**
 * The view picker: All cameras or one of the layout groups. With onNew, the
 * last option "+ New layout" (value __new__) calls it instead of onChange.
 */
const plural = (n: number) => `${n} camera${n === 1 ? '' : 's'}`;

function LayersIcon() {
  return (
    <svg class="lead" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="m12 2 9 5-9 5-9-5 9-5z" />
      <path d="m3 12 9 5 9-5" />
      <path d="m3 17 9 5 9-5" />
    </svg>
  );
}

function Check() {
  return (
    <svg class="view-check" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M20 6 9 17l-5-5" />
    </svg>
  );
}

/**
 * The public view's layout: a globe in the "public" badge's pill (Settings →
 * Layouts), named for screen readers, with a tooltip on the whole circle.
 */
function Globe() {
  return (
    <span class="badge public view-public-badge" title="Public view">
      <svg class="view-public" role="img" aria-label="Public view" viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="9" />
        <path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" />
      </svg>
    </span>
  );
}

function Plus() {
  return (
    <svg class="view-check" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true">
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

/**
 * The header's View menu: All cameras or one layout, with camera counts, a ✓
 * on the one shown and a globe badge on the public view's layout (the pill of
 * Settings → Layouts' "public" badge); "New layout" at the end where layouts
 * can be made.
 */
export function GroupPicker({
  groups,
  value,
  total,
  onChange,
  onNew,
  publicId = '',
}: {
  groups: { id: string; name: string; cameras?: string[] }[];
  /** The group shown, '' for All cameras. */
  value: string;
  /** The layout chosen for the public view ('' for none). */
  publicId?: string;
  /** How many cameras All cameras shows. */
  total?: number;
  onChange: (id: string) => void;
  onNew?: () => void;
}) {
  const shown = groups.find((g) => g.id === value)?.name ?? 'All cameras';
  const rows = [{ id: '', name: 'All cameras', count: total }, ...groups.map((g) => ({ id: g.id, name: g.name, count: g.cameras?.length }))];
  return (
    <Popover
      label={`View: ${shown}`}
      buttonClass="tool-btn view-btn"
      role="menu"
      button={
        <>
          <LayersIcon />
          <span class="view-label">{shown}</span>
          <Chevron />
        </>
      }
    >
      {() => (
        <div class="view-menu">
          <p class="pop-title" aria-hidden="true">
            Layout View
          </p>
          {rows.map((r) => (
            <button
              type="button"
              role="menuitemradio"
              aria-checked={r.id === value ? 'true' : 'false'}
              class="menu-item view-item"
              key={r.id}
              data-value={r.id}
              onClick={() => r.id !== value && onChange(r.id)}
            >
              <Check />
              <span class="view-item-name">{r.name}</span>
              {publicId !== '' && r.id === publicId && <Globe />}
              {r.count !== undefined && <span class="view-item-meta">{plural(r.count)}</span>}
            </button>
          ))}
          {onNew && (
            <>
              <hr class="menu-sep" />
              <button type="button" role="menuitem" class="menu-item view-item new" data-value="__new__" onClick={onNew}>
                <Plus />
                <span class="view-item-name">New layout</span>
              </button>
            </>
          )}
        </div>
      )}
    </Popover>
  );
}
