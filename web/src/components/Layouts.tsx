// Settings → Layouts: the layout groups' settings. A group is a named pick
// of cameras in its own order with its own grid size; it is made and edited
// on the camera grid (View → New layout, Arrange). Here: the list, which one
// is the public view at /public (no login), its link and the viewer limit,
// and the layouts' order in the View menu (drag a ⋮⋮ handle, or ↑/↓ on it).
// Every write answers with the new list, which replaces ours.
import { useEffect, useRef, useState } from "preact/hooks";
import {
  ApplyFailedError,
  ConflictError,
  FieldError,
  NotFoundError,
  NotHereError,
  getGroups,
  setGroupOrder,
  setPublic,
  setPublicMax,
  type Group,
  type GroupList,
} from "../api";
import { columns, type Layout } from "../layout";
import { ghostStyle, move, useSortable } from "../sortable";
import { sentence } from "./CameraForm";
import { Grip } from "./Grip";

export type LayoutsProps = {
  /** Errors that change the whole screen (signed out, setup needed); true if handled. */
  onError: (e: unknown) => boolean;
  /** Edit: open the layout in Arrange on the camera grid. */
  onEdit?: (id: string) => void;
};

const NOT_HERE = "Layouts can only be changed from the home network.";
const MAX_VIEWERS = 50;

/** The address of the public view on this server. */
export const publicURL = () => `${location.origin}/public`;

/**
 * Copies text without the clipboard API, which browsers give only to https
 * pages and localhost (this page is usually plain http on the LAN).
 */
function copyByCommand(text: string): boolean {
  const back = document.activeElement as HTMLElement | null;
  const t = document.createElement("textarea");
  t.value = text;
  t.setAttribute("readonly", "");
  t.style.position = "fixed";
  t.style.opacity = "0";
  document.body.appendChild(t);
  t.focus();
  t.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    t.remove();
    back?.focus();
  }
}

const count = (n: number) => `${n} camera${n === 1 ? "" : "s"}`;
/** The grid size in a layout's row: the count before it already says how many cameras. */
const gridText = (l: Layout) =>
  l === "all"
    ? "all on one page"
    : l === 1
      ? "one per page"
      : `${columns(l)} × ${columns(l)} grid`;

export function Layouts({ onError, onEdit }: LayoutsProps) {
  const [data, setData] = useState<GroupList | null>(null);
  const [loadFailed, setLoadFailed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("");
  const [alert, setAlert] = useState("");
  const [maxText, setMaxText] = useState("");
  const alive = useRef(true);
  const listRef = useRef<HTMLUListElement>(null);
  const gripTo = useRef<string | null>(null); // after a keyboard move: that row's handle

  const show = (list: GroupList) => {
    setData(list);
    setMaxText(String(list.publicMax));
  };

  const load = async () => {
    setLoadFailed(false);
    try {
      const list = await getGroups();
      if (alive.current) show(list);
    } catch (e) {
      if (alive.current && !onError(e)) setLoadFailed(true);
    }
  };

  useEffect(() => {
    alive.current = true;
    load();
    return () => {
      alive.current = false;
    };
  }, []);

  const clearMessages = () => {
    setStatus("");
    setAlert("");
  };

  /** A failed write: says why. */
  const failed = (e: unknown, what: string) => {
    if (onError(e)) return;
    if (e instanceof NotHereError) setAlert(NOT_HERE);
    else if (e instanceof NotFoundError) {
      setAlert("That layout is gone. The list was reloaded.");
      load();
    } else if (e instanceof FieldError)
      setAlert(`${what}: ${sentence(e.message)}`);
    else if (e instanceof ApplyFailedError)
      setAlert(`${what}: the change couldn't be saved.`);
    else setAlert(`${what}: can't reach the server.`);
  };

  /** Runs one write unless another is running. */
  const run = async (f: () => Promise<void>) => {
    if (busy) return;
    clearMessages();
    setBusy(true);
    try {
      await f();
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  // The View menu's order: drag a handle, or ↑/↓ on it.
  const ids = data?.groups.map((g) => g.id) ?? [];
  const reorderLocal = (next: string[]) =>
    setData(
      (d) =>
        d && {
          ...d,
          groups: next
            .map((id) => d.groups.find((g) => g.id === id)!)
            .filter(Boolean),
        },
    );
  const sort = useSortable(ids, reorderLocal, (next, id) => reorder(next, id));

  const reorder = (next: string[], id: string) =>
    run(async () => {
      const name = data?.groups.find((g) => g.id === id)?.name ?? id;
      try {
        show(await setGroupOrder(next));
        setStatus(
          `${name} moved to position ${next.indexOf(id) + 1} of ${next.length}.`,
        );
      } catch (e) {
        if (e instanceof ConflictError)
          setAlert("The layouts changed elsewhere. The list was reloaded.");
        else failed(e, "Couldn't save the new order");
        load(); // back to the order the server has
      }
    });

  const moveKey = (id: string) => (e: KeyboardEvent) => {
    e.stopPropagation();
    if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    e.preventDefault();
    const i = ids.indexOf(id);
    const to = e.key === "ArrowUp" ? i - 1 : i + 1;
    if (to < 0 || to >= ids.length || busy) return;
    const next = move(ids, id, to);
    reorderLocal(next);
    gripTo.current = id;
    reorder(next, id);
  };

  // A keyed row that moved may have lost focus: give it back to its handle.
  useEffect(() => {
    const g = gripTo.current;
    if (!g) return;
    const el = listRef.current?.querySelector<HTMLElement>(
      `li[data-id="${CSS.escape(g)}"] .grip`,
    );
    if (el && document.activeElement !== el) el.focus();
  }, [data]);

  const sortable = !!data && data.canEdit && data.groups.length > 1;

  const togglePublic = (g: Group) =>
    run(async () => {
      const id = data?.public === g.id ? "" : g.id;
      try {
        show(await setPublic(id));
        setStatus(
          id ? `${g.name} is now the public view.` : "The public view is off.",
        );
      } catch (e) {
        failed(e, "Couldn't change the public view");
      }
    });

  const saveMax = (text = maxText) => {
    if (!data) return;
    const n = Number(text.trim());
    if (text.trim() === "" || !Number.isFinite(n)) {
      setMaxText(String(data.publicMax));
      return;
    }
    const v = Math.min(MAX_VIEWERS, Math.max(1, Math.round(n)));
    setMaxText(String(v));
    if (v === data.publicMax) return;
    run(async () => {
      try {
        show(await setPublicMax(v));
        setStatus(`Up to ${v} public viewer${v === 1 ? "" : "s"} at a time.`);
      } catch (e) {
        setMaxText(String(data.publicMax));
        failed(e, "Couldn't save the viewer limit");
      }
    });
  };

  // The value shown, as a number (what − and + step from).
  const shownMax = data
    ? Number.isFinite(Number(maxText)) && maxText.trim() !== ""
      ? Number(maxText)
      : data.publicMax
    : 0;
  const stepMax = (d: number) =>
    saveMax(
      String(Math.min(MAX_VIEWERS, Math.max(1, Math.round(shownMax) + d))),
    );

  const copy = async () => {
    clearMessages();
    try {
      if (navigator.clipboard) await navigator.clipboard.writeText(publicURL());
      else if (!copyByCommand(publicURL())) throw new Error("copy refused");
      setStatus("Link copied.");
    } catch {
      setAlert("Couldn't copy. Select the link and copy it.");
    }
  };

  return (
    <section class="card" aria-labelledby="layouts-h">
      <h2 id="layouts-h">Layouts</h2>
      <p class="hint">
        A layout is a set of cameras in its own order, picked from the camera
        grid's View menu. Make one there with View → New layout. Edit opens a
        layout on the grid to rename, resize, rearrange or delete it. One layout
        can be public: anyone who can reach this server sees it at /public,
        without the page password, video only.
      </p>
      <p class="msg ok" role="status">
        {status}
      </p>
      <p class="msg bad" role="alert">
        {alert}
      </p>
      {data === null && !loadFailed && <p class="empty">Loading…</p>}
      {loadFailed && (
        <p class="empty">
          Couldn't load the layouts.{" "}
          <button type="button" class="btn" onClick={load}>
            Retry
          </button>
        </p>
      )}
      {data && (
        <>
          {data.groups.length === 0 ? (
            <p class="empty">
              No layouts yet. Make one on the camera grid: View → New layout.
            </p>
          ) : (
            <>
              {sortable && (
                <p class="hint" id="layouts-move-hint">
                  The View menu lists the layouts in this order. Drag a layout
                  by its handle, or focus the handle and press ↑ or ↓.
                </p>
              )}
              <ul class="cams groups" ref={listRef}>
                {data.groups.map((g) => {
                  const isPublic = data.public === g.id;
                  const state = {
                    "aria-disabled": busy ? ("true" as const) : undefined,
                  };
                  return (
                    <li
                      class={`cam group-row${sort.dragging === g.id ? " dragging" : ""}`}
                      key={g.id}
                      data-id={g.id}
                      data-sort-id={g.id}
                    >
                      {sortable && (
                        <Grip
                          name={g.name}
                          hint="layouts-move-hint"
                          {...sort.handle(g.id)}
                          onKeyDown={moveKey(g.id)}
                        />
                      )}
                      <div class="cam-info">
                        <div class="cam-title">
                          <span class="cam-label group-name">{g.name}</span>
                          {isPublic && <span class="badge public">public</span>}
                        </div>
                        <div class="cam-meta group-meta">
                          {count(g.cameras.length)} · {gridText(g.layout)}
                        </div>
                        {isPublic && (
                          <div class="public-link">
                            <a
                              href={publicURL()}
                              target="_blank"
                              rel="noopener"
                            >
                              {publicURL()}
                            </a>
                            <button
                              type="button"
                              class="btn small"
                              aria-label="Copy link"
                              onClick={copy}
                            >
                              Copy
                            </button>
                          </div>
                        )}
                      </div>
                      <div class="cam-actions">
                        <button
                          type="button"
                          class="switch"
                          role="switch"
                          aria-checked={isPublic ? "true" : "false"}
                          aria-label={`Public: ${g.name}`}
                          {...state}
                          onClick={() => togglePublic(g)}
                        >
                          <span class="track" aria-hidden="true">
                            <span class="knob" />
                          </span>
                          <span class="switch-text" aria-hidden="true">
                            Public
                          </span>
                        </button>
                        {onEdit && (
                          <button
                            type="button"
                            class="btn"
                            aria-label={`Edit ${g.name}`}
                            {...state}
                            onClick={() => !busy && onEdit(g.id)}
                          >
                            Edit
                          </button>
                        )}
                      </div>
                    </li>
                  );
                })}
              </ul>
              {sort.ghost && (
                <div
                  class="cam-ghost"
                  aria-hidden="true"
                  style={ghostStyle(sort.ghost)}
                >
                  {data.groups.find((g) => g.id === sort.ghost!.id)?.name}
                </div>
              )}
            </>
          )}
          <div class="setting-row">
            <div class="setting-text">
              <label for="public-max" class="setting-label">
                Public viewers
              </label>
              <p class="field-hint" id="public-max-hint">
                How many people can watch the public view at once, 1 to{" "}
                {MAX_VIEWERS}.
              </p>
            </div>
            <div class="stepper">
              <button
                type="button"
                aria-label="Fewer public viewers"
                disabled={shownMax <= 1}
                onClick={() => stepMax(-1)}
              >
                <span aria-hidden="true">−</span>
              </button>
              <input
                id="public-max"
                name="publicMax"
                type="number"
                inputMode="numeric"
                min={1}
                max={MAX_VIEWERS}
                value={maxText}
                aria-describedby="public-max-hint"
                onInput={(e) =>
                  setMaxText((e.target as HTMLInputElement).value)
                }
                onBlur={() => saveMax()}
                onKeyDown={(e) => {
                  if (e.key === "Enter") (e.target as HTMLInputElement).blur();
                }}
              />
              <button
                type="button"
                aria-label="More public viewers"
                disabled={shownMax >= MAX_VIEWERS}
                onClick={() => stepMax(1)}
              >
                <span aria-hidden="true">+</span>
              </button>
            </div>
          </div>
        </>
      )}
    </section>
  );
}
