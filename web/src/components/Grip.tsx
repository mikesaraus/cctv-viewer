// The ⋮⋮ drag handle of a sortable row (Settings' cameras and layouts):
// drag it, or focus it and press ↑/↓ (the row's onKeyDown).
export type GripProps = {
  /** What it moves, e.g. "Front door": the button says "Move Front door". */
  name: string;
  /** The id of the hint that explains dragging and ↑/↓. */
  hint: string;
  onPointerDown: (e: PointerEvent) => void;
  onKeyDown: (e: KeyboardEvent) => void;
};

export function Grip({ name, hint, onPointerDown, onKeyDown }: GripProps) {
  return (
    <button
      type="button"
      class="grip"
      data-sort-handle
      aria-label={`Move ${name}`}
      aria-describedby={hint}
      title="Drag to reorder"
      onPointerDown={onPointerDown}
      onKeyDown={onKeyDown}
    >
      <svg viewBox="0 0 10 16" width="10" height="16" aria-hidden="true">
        <circle cx="2" cy="2" r="1.5" />
        <circle cx="8" cy="2" r="1.5" />
        <circle cx="2" cy="8" r="1.5" />
        <circle cx="8" cy="8" r="1.5" />
        <circle cx="2" cy="14" r="1.5" />
        <circle cx="8" cy="14" r="1.5" />
      </svg>
    </button>
  );
}
