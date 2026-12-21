// Arrange mode: the cameras as cards (no video, so no camera logins), in the
// chosen layout's pages. Drag a card, or focus it and use the arrow keys.
//
// On All cameras, Save order writes the new order for every device (no
// go2rtc restart). On a layout (group), Arrange edits the whole layout: its
// name, grid size, which cameras (a remove button on each card, an "Other
// cameras" tray to add from) and their order; Save sends it in one request,
// and Delete layout removes it. A new layout starts empty.
import { useEffect, useRef, useState } from 'preact/hooks';
import { holdReload } from '../update';
import {
  AuthError,
  FieldError,
  NotFoundError,
  NotHereError,
  SetupNeededError,
  createGroup,
  deleteGroup,
  setOrder,
  updateGroup,
  type Camera,
  type GroupList,
} from '../api';
import { columns, pageCount, pageItems, type Layout } from '../layout';
import { ghostStyle, move, useSortable } from '../sortable';
import { useDialog } from './dialog';
import { LayoutPicker } from './LayoutControls';
import { mergeOrder } from './order';

/** The layout Arrange edits; no id for a new one. */
export type ArrangeGroup = { id?: string; name: string; cameras: string[]; layout: Layout };

export type ArrangeProps = {
  cams: Camera[];
  layout: Layout;
  onDone: (saved: boolean) => void;
  /** Saves the new order; default: the shared camera order (cameras.conf). */
  save?: (ids: string[]) => Promise<unknown>;
  onSignedOut: () => void;
  onSetupNeeded?: () => void;
  /** Edit this layout instead of the camera order. cams: its running members, in order. */
  group?: ArrangeGroup;
  /** Every running camera (the tray offers the ones not in the layout). */
  all?: Camera[];
  /** The layout was saved: the new list and its id. */
  onSaved?: (list: GroupList, id: string) => void;
  /** The layout was deleted; null when it was already gone (no new list). */
  onDeleted?: (list: GroupList | null) => void;
  /** Members shown as grey "Off" cards: switched off, so not running. */
  off?: string[];
  /** The layout is the public one: deleting it empties /public. */
  isPublic?: boolean;
};

const NAME_MAX = 40; // the server's limit (internal/groups)

export function Arrange(p: ArrangeProps) {
  useEffect(() => holdReload(), []); // no automatic page update while open
  const { cams, onDone, onSignedOut, onSetupNeeded, save: saveOrder = setOrder, group, all = cams } = p;
  const [ids, setIds] = useState(() => cams.map((c) => c.id));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [said, setSaid] = useState('');
  const [name, setName] = useState(group?.name ?? '');
  const [size, setSize] = useState<Layout>(group?.layout ?? p.layout);
  const [errs, setErrs] = useState<{ name?: string; cameras?: string }>({});
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const focusId = useRef<string | null>(null);
  const byId = new Map(all.concat(cams).map((c) => [c.id, c]));
  const changed = ids.join('\u0000') !== cams.map((c) => c.id).join('\u0000');
  const offIds = new Set(p.off ?? []);
  // Something a Cancel would throw away (the order; a layout's name and size too).
  const dirty = changed || (!!group && (name !== group.name || size !== group.layout));
  const cancel = () => {
    if (dirty) setConfirmDiscard(true);
    else onDone(false);
  };
  const sort = useSortable(ids, setIds, announce);
  const layout = group ? size : p.layout;
  const others = group ? all.filter((c) => !ids.includes(c.id)) : [];

  function announce(order: string[], id: string) {
    const c = byId.get(id);
    if (c) setSaid(`${c.label}: position ${order.indexOf(id) + 1} of ${order.length}`);
  }

  useEffect(() => {
    if (!focusId.current) return;
    document.querySelector<HTMLElement>(`[data-sort-id="${CSS.escape(focusId.current)}"]`)?.focus();
    focusId.current = null;
  });

  const key = (id: string) => (e: KeyboardEvent) => {
    const i = ids.indexOf(id);
    const to =
      e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? i - 1
      : e.key === 'ArrowRight' || e.key === 'ArrowDown' ? i + 1
      : e.key === 'Home' ? 0
      : e.key === 'End' ? ids.length - 1
      : null;
    if (to === null || to < 0 || to >= ids.length) return;
    e.preventDefault();
    e.stopPropagation();
    const next = move(ids, id, to);
    focusId.current = id;
    setIds(next);
    announce(next, id);
  };

  /** Errors every save shares; true when handled. */
  function common(e: unknown, what: string): boolean {
    if (e instanceof SetupNeededError) onSetupNeeded?.();
    else if (e instanceof AuthError) onSignedOut();
    else if (e instanceof NotHereError) setError(`The ${what} can only be changed from the home network.`);
    else return false;
    return true;
  }

  async function save() {
    if (group) return saveGroup(group);
    setSaving(true);
    setError('');
    try {
      await saveOrder(ids);
      onDone(true);
    } catch (e) {
      if (!common(e, 'order')) setError("Couldn't save the order. Check the connection and try again.");
      setSaving(false);
    }
  }

  async function saveGroup(g: ArrangeGroup) {
    const n = name.trim();
    const bad = { name: n ? undefined : 'Give the layout a name.', cameras: ids.length ? undefined : 'Add at least one camera.' };
    setErrs(bad);
    setError('');
    if (bad.name || bad.cameras) {
      if (bad.name) nameRef.current?.focus();
      return;
    }
    // Members not running (switched off) keep their slots.
    const body = { name: n, cameras: mergeOrder(g.cameras, ids, new Set(cams.map((c) => c.id))), layout: size };
    setSaving(true);
    try {
      const list = g.id ? await updateGroup(g.id, body) : await createGroup(body);
      const id = g.id ?? list.groups.find((x) => x.name === n)?.id ?? '';
      p.onSaved?.(list, id);
    } catch (e) {
      setSaving(false);
      if (common(e, 'layout')) return;
      if (e instanceof FieldError && (e.field === 'name' || e.field === 'cameras')) {
        setErrs({ [e.field]: e.message.charAt(0).toUpperCase() + e.message.slice(1) + '.' });
        if (e.field === 'name') nameRef.current?.focus();
      } else if (e instanceof FieldError) setError(e.message);
      else if (e instanceof NotFoundError) setError('This layout is gone. Cancel to see the current ones.');
      else setError("Couldn't save the layout. Check the connection and try again.");
    }
  }

  async function remove(id: string) {
    setSaving(true);
    setError('');
    try {
      const list = await deleteGroup(id);
      setConfirmDelete(false);
      p.onDeleted?.(list);
    } catch (e) {
      setSaving(false);
      setConfirmDelete(false);
      if (e instanceof NotFoundError) p.onDeleted?.(null);
      else if (!common(e, 'layout')) setError("Couldn't delete the layout. Check the connection and try again.");
    }
  }

  const add = (id: string) => {
    setIds((cur) => [...cur, id]);
    setErrs((x) => ({ ...x, cameras: undefined }));
    const c = byId.get(id);
    if (c) setSaid(`${c.label} added at position ${ids.length + 1}`);
  };
  const drop = (id: string) => {
    const at = ids.indexOf(id);
    const next = ids.filter((x) => x !== id);
    setIds(next);
    const c = byId.get(id);
    if (c) setSaid(`${c.label} removed from the layout`);
    // focus the card that took its place, else the one before it
    focusId.current = next[at] ?? next[at - 1] ?? null;
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !saving && !confirmDelete && !confirmDiscard) cancel();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [saving, confirmDelete, confirmDiscard, dirty]);

  const pages = pageCount(layout, ids.length);
  const cols = columns(layout);
  return (
    <section class="arrange" aria-labelledby="arrange-h">
      <div class="arrange-head">
        <div>
          <h2 id="arrange-h">{!group ? 'Arrange cameras' : group.id ? 'Edit layout' : 'New layout'}</h2>
          <p class="arrange-hint">
            {group
              ? 'Add cameras from Other cameras below. Drag a camera to its place, or select it and use the arrow keys.'
              : 'Drag a camera to its place, or select it and use the arrow keys. The order is the same on every device and in Settings.'}
          </p>
        </div>
        <div class="arrange-actions">
          {group?.id && (
            <button type="button" class="btn danger" disabled={saving} onClick={() => setConfirmDelete(true)}>
              Delete layout
            </button>
          )}
          <button type="button" class="btn" disabled={saving} onClick={cancel}>
            Cancel
          </button>
          <button type="button" class="btn primary" disabled={saving || (!group && !changed)} onClick={save}>
            {saving ? 'Saving…' : group ? 'Save layout' : 'Save order'}
          </button>
        </div>
      </div>
      {group && (
        <div class="arrange-fields">
          <label class="field arrange-name">
            <span>Name</span>
            <input
              type="text"
              name="name"
              ref={nameRef}
              value={name}
              maxLength={NAME_MAX}
              autocomplete="off"
              aria-invalid={errs.name ? 'true' : undefined}
              aria-describedby={errs.name ? 'arrange-name-err' : undefined}
              onInput={(e) => {
                setName((e.currentTarget as HTMLInputElement).value);
                setErrs((x) => ({ ...x, name: undefined }));
              }}
            />
            {errs.name && (
              <span class="field-error" id="arrange-name-err">
                {errs.name}
              </span>
            )}
          </label>
          <div class="arrange-size">
            <span id="arrange-size-l">Grid size</span>
            <LayoutPicker value={size} onChange={setSize} />
          </div>
        </div>
      )}
      {error && (
        <p class="arrange-error" role="alert">
          {error}
        </p>
      )}
      <p class="sr-only" role="status">
        {said}
      </p>
      {sort.ghost && byId.get(sort.ghost.id) && (
        <div
          class="arrange-card ghost"
          aria-hidden="true"
          style={ghostStyle(sort.ghost)}
        >
          <CardBody
            label={byId.get(sort.ghost.id)!.label}
            type={byId.get(sort.ghost.id)!.type}
            pos={ids.indexOf(sort.ghost.id) + 1}
            off={offIds.has(sort.ghost.id)}
          />
        </div>
      )}
      {Array.from({ length: pages }, (_, p) => {
        const items = pageItems(ids, layout, p);
        return (
          <div class="arrange-page" key={p}>
            {pages > 1 && <h3 class="arrange-page-h">Page {p + 1}</h3>}
            <ol
              class={`arrange-grid${cols ? ' fixed' : ''}`}
              style={cols ? { '--cols': cols } : undefined}
              start={p * (layout === 'all' ? 0 : layout) + 1}
              aria-label={pages > 1 ? `Page ${p + 1}` : 'Cameras'}
            >
              {items.map((id) => {
                const c = byId.get(id);
                if (!c) return null;
                const pos = ids.indexOf(id) + 1;
                return (
                  <li
                    key={id}
                    data-sort-id={id}
                    class={`arrange-card${sort.dragging === id ? ' dragging' : ''}${offIds.has(id) ? ' off' : ''}`}
                    tabIndex={0}
                    aria-label={`${c.label}${offIds.has(id) ? ', switched off' : ''}, position ${pos} of ${ids.length}`}
                    aria-roledescription="movable camera"
                    onKeyDown={key(id)}
                    {...sort.handle(id)}
                  >
                    <CardBody label={c.label} type={c.type} pos={pos} off={offIds.has(id)} />
                    {group && (
                      <button
                        type="button"
                        class="arrange-remove"
                        aria-label={`Remove ${c.label} from the layout`}
                        title="Remove from the layout"
                        disabled={saving}
                        onClick={() => drop(id)}
                      >
                        <span aria-hidden="true">×</span>
                      </button>
                    )}
                  </li>
                );
              })}
            </ol>
          </div>
        );
      })}
      {group && ids.length === 0 && <p class="arrange-empty">No cameras in this layout yet. Add some below.</p>}
      {group && (
        <div class="arrange-tray" role="group" aria-labelledby="arrange-tray-h">
          <h3 id="arrange-tray-h">Other cameras</h3>
          {errs.cameras && (
            <p class="field-error" id="arrange-cams-err">
              {errs.cameras}
            </p>
          )}
          {others.length === 0 ? (
            <p class="arrange-empty">Every running camera is in this layout.</p>
          ) : (
            <ul>
              {others.map((c) => (
                <li key={c.id}>
                  <button
                    type="button"
                    class="btn"
                    aria-label={`Add ${c.label}`}
                    disabled={saving}
                    onClick={() => add(c.id)}
                  >
                    {c.label}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {confirmDelete && group?.id && (
        <DeleteDialog
          name={group.name}
          busy={saving}
          isPublic={!!p.isPublic}
          onCancel={() => setConfirmDelete(false)}
          onDelete={() => remove(group.id!)}
        />
      )}
      {confirmDiscard && (
        <DiscardDialog
          what={!group ? 'order' : group.id ? 'layout' : 'new'}
          onKeep={() => setConfirmDiscard(false)}
          onDiscard={() => {
            setConfirmDiscard(false);
            onDone(false);
          }}
        />
      )}
    </section>
  );
}

function DiscardDialog(p: { what: 'order' | 'layout' | 'new'; onKeep: () => void; onDiscard: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const keep = useRef<HTMLButtonElement>(null);
  useDialog(box, p.onKeep, keep);
  return (
    <div class="overlay center">
      <div class="sheet small" role="alertdialog" aria-modal="true" aria-labelledby="discard-q" ref={box}>
        <p id="discard-q" class="confirm-q">
          {p.what === 'order'
            ? 'Discard the new camera order?'
            : p.what === 'new'
              ? 'Discard this new layout?'
              : 'Discard your changes to this layout?'}
        </p>
        <div class="sheet-actions">
          <button type="button" class="btn" ref={keep} onClick={p.onKeep}>
            Keep editing
          </button>
          <button type="button" class="btn danger solid" onClick={p.onDiscard}>
            Discard
          </button>
        </div>
      </div>
    </div>
  );
}

function DeleteDialog(p: { name: string; busy: boolean; isPublic: boolean; onCancel: () => void; onDelete: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useDialog(box, () => !p.busy && p.onCancel(), cancel);
  return (
    <div class="overlay center">
      <div class="sheet small" role="alertdialog" aria-modal="true" aria-labelledby="del-q" ref={box}>
        <p id="del-q" class="confirm-q">
          Delete the layout {p.name}? The cameras stay; only this view goes.
          {p.isPublic && ' It is the public view: /public will show nothing until another layout is made public.'}
        </p>
        <div class="sheet-actions">
          <button type="button" class="btn" ref={cancel} disabled={p.busy} onClick={p.onCancel}>
            Cancel
          </button>
          <button type="button" class="btn danger solid" disabled={p.busy} onClick={p.onDelete}>
            {p.busy ? 'Deleting…' : 'Delete'}
          </button>
        </div>
      </div>
    </div>
  );
}

function CardBody({ label, type, pos, off }: { label: string; type: string; pos: number; off?: boolean }) {
  return (
    <>
      <span class="arrange-grip" aria-hidden="true">
        <svg viewBox="0 0 10 16" width="10" height="16">
          <circle cx="2" cy="2" r="1.5" />
          <circle cx="8" cy="2" r="1.5" />
          <circle cx="2" cy="8" r="1.5" />
          <circle cx="8" cy="8" r="1.5" />
          <circle cx="2" cy="14" r="1.5" />
          <circle cx="8" cy="14" r="1.5" />
        </svg>
      </span>
      <span class="arrange-pos" aria-hidden="true">
        {pos}
      </span>
      <span class="arrange-label">{label}</span>
      <span class="arrange-type" aria-hidden="true">
        {off && <span class="arrange-off">Off · </span>}
        {type === 'v380' ? 'V380' : 'Tapo'}
      </span>
    </>
  );
}
