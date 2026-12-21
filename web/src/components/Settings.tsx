// Settings, in three tabs: the camera list (add, edit, switch on/off,
// remove), the layouts (Layouts.tsx) and General (site name, page password). Every write
// answers with the new list, which replaces ours. A camera save goes to disk
// at once but waits for Apply when it needs a go2rtc restart: the Apply bar
// starts all of them with one restart. The status dots come from
// /api/cameras, read on open, on Retry and once a few seconds after a save
// or an Apply.
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "preact/hooks";
import { holdReload } from "../update";
import {
  ApplyFailedError,
  AuthError,
  FieldError,
  NotFoundError,
  NotHereError,
  SetupNeededError,
  applyChanges,
  deleteCamera,
  getCameras,
  getSettings,
  setEnabled,
  setOrder,
  undoChanges,
  type Camera,
  type PendingKind,
  type SettingsCamera,
  type SettingsList,
} from "../api";
import { CameraForm } from "./CameraForm";
import { Layouts } from "./Layouts";
import { useDialog } from "./dialog";
import { Grip } from "./Grip";
import { PasswordForm } from "./PasswordForm";
import { SiteNameForm } from "./SiteNameForm";
import { ghostStyle, move, useSortable } from "../sortable";

export type SettingsProps = {
  onBack: () => void;
  /** Settings → Layouts → Edit: leave for the grid with that layout in Arrange. */
  onEditLayout?: (id: string) => void;
  /** The number of camera changes waiting for Apply, whenever it changes (0 on leaving). */
  onPending?: (count: number) => void;
  /** Goes up when the browser's Back tried to leave: show the leave prompt as Back does. */
  leaveRequest?: number;
  onSignedOut: () => void;
  onSetupNeeded: () => void;
};

/** How long after a save the status dots are read again. */
export const DOTS_AFTER_MS = 5_000;

const SAVED = "Saved.";
const SAVED_PENDING =
  "Saved. Press Apply now when you are done: until then the cameras run as before.";
const APPLIED = "Applied. Cameras reconnect in a few seconds.";
const APPLY_FAILED =
  "Couldn't apply. The cameras run as before; your changes are still saved.";
const savedText = (l: SettingsList) =>
  l.pending.count > 0 ? SAVED_PENDING : SAVED;
const changes = (n: number) =>
  `${n} ${n === 1 ? "change" : "changes"} not applied`;

const TAB_KEY = "cctv.settings.tab";
type Tab = "cameras" | "layouts" | "general";
const TAB_NAMES: Record<Tab, string> = {
  cameras: "Cameras",
  layouts: "Layouts",
  general: "General",
};
function keptTab(): Tab {
  try {
    const t = sessionStorage.getItem(TAB_KEY);
    if (t === "cameras" || t === "layouts" || t === "general") return t;
    if (t === "password") return "general"; // the tab's old name
  } catch {
    // storage blocked: start on Cameras
  }
  return "cameras";
}
const NOT_HERE = "Settings can only be changed from the home network.";
const COMMENTS =
  "Saving rewrites the camera list; its hand-written comments move out. See cameras.example.conf.";

type Dot = { kind: "on" | "off" | "warn" | "bad" | "unknown"; text: string };

/**
 * The status dot for a row: grey when switched off or not known yet. live is
 * /api/cameras by id, null until read. A camera on but missing from it is
 * not running: without a login, or just saved and still starting.
 */
export function dotFor(
  cam: SettingsCamera,
  live: Map<string, Camera> | null,
  pending?: PendingKind,
): Dot {
  if (pending === "new")
    return cam.enabled
      ? { kind: "off", text: "Not running yet" }
      : { kind: "off", text: "Off" };
  // A switch on or off waiting for Apply: say what runs until then.
  if (pending === "changed" && live) {
    if (!cam.enabled && live.has(cam.id))
      return { kind: "warn", text: "On until you apply" };
    if (cam.enabled && !live.has(cam.id))
      return { kind: "off", text: "Off until you apply" };
  }
  if (!cam.enabled) return { kind: "off", text: "Off" };
  if (!live) return { kind: "unknown", text: "Checking…" };
  const l = live.get(cam.id);
  if (!l)
    return cam.login.set
      ? { kind: "unknown", text: "Starting…" }
      : { kind: "off", text: "Not running" };
  if (l.state === "login_rejected")
    return { kind: "bad", text: "Login rejected" };
  switch (l.reach) {
    case "online":
      return { kind: "on", text: "Online" };
    case "offline":
      return cam.type === "v380"
        ? { kind: "warn", text: "Asleep" }
        : { kind: "bad", text: "Offline" };
    case "refused":
      return { kind: "warn", text: cam.type === "v380" ? "Busy" : "Refused" };
    default:
      return { kind: "unknown", text: "Checking…" };
  }
}

type Form = { cam?: SettingsCamera } | null;

const ADD = "\u0000add"; // focus target: the Add camera button (never a valid id)

export function Settings({
  onBack,
  onEditLayout,
  onPending,
  leaveRequest = 0,
  onSignedOut,
  onSetupNeeded,
}: SettingsProps) {
  useEffect(() => holdReload(), []); // no automatic page update while open
  const [data, setData] = useState<SettingsList | null>(null);
  const [loadFailed, setLoadFailed] = useState(false);
  const [live, setLive] = useState<Map<string, Camera> | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [form, setForm] = useState<Form>(null);
  const [confirm, setConfirm] = useState<SettingsCamera | null>(null);
  const [status, setStatus] = useState("");
  const [alert, setAlert] = useState("");
  const [tab, setTab] = useState<Tab>(keptTab);
  const [applying, setApplying] = useState<"apply" | "undo" | null>(null);
  const [applyFailed, setApplyFailed] = useState(false);
  // Where to go once the leave prompt is answered (Back, or Edit a layout).
  const [leaving, setLeaving] = useState<null | (() => void)>(null);
  const alive = useRef(true);
  const dotsTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const focusTo = useRef<string | null>(null);
  const gripTo = useRef<string | null>(null); // after a keyboard move: that row's handle
  const listRef = useRef<HTMLUListElement>(null);
  const addRef = useRef<HTMLButtonElement>(null);

  const loadDots = useCallback(async () => {
    try {
      const cams = await getCameras();
      if (alive.current) setLive(new Map(cams.map((c) => [c.id, c])));
    } catch {
      // the dots stay as they are; the list itself still works
    }
  }, []);

  const load = useCallback(async () => {
    setLoadFailed(false);
    try {
      const list = await getSettings();
      if (alive.current) setData(list);
    } catch (e) {
      if (!alive.current) return;
      if (e instanceof SetupNeededError) onSetupNeeded();
      else if (e instanceof AuthError) onSignedOut();
      else setLoadFailed(true);
    }
  }, [onSignedOut, onSetupNeeded]);

  useEffect(() => {
    alive.current = true;
    load();
    loadDots();
    return () => {
      alive.current = false;
      clearTimeout(dotsTimer.current);
    };
  }, []);

  // Move focus after a save or removal (runs after a closing dialog gave it back).
  useLayoutEffect(() => {
    const g = gripTo.current;
    if (g !== null) {
      gripTo.current = null;
      listRef.current
        ?.querySelector<HTMLElement>(`li[data-id="${CSS.escape(g)}"] .grip`)
        ?.focus();
      return;
    }
    const t = focusTo.current;
    if (t === null) return;
    focusTo.current = null;
    const row = [...(listRef.current?.children ?? [])].find(
      (li) => (li as HTMLElement).dataset.id === t,
    );
    ((row as HTMLElement | undefined) ?? addRef.current)?.focus();
  });

  const saved = (list: SettingsList) => {
    setData(list);
    setApplyFailed(false);
    clearTimeout(dotsTimer.current);
    dotsTimer.current = setTimeout(loadDots, DOTS_AFTER_MS);
  };

  const clearMessages = () => {
    setStatus("");
    setAlert("");
  };

  /** Errors that change the whole screen; true if handled. */
  const screenError = (e: unknown): boolean => {
    if (e instanceof SetupNeededError) {
      onSetupNeeded();
      return true;
    }
    if (e instanceof AuthError) {
      onSignedOut();
      return true;
    }
    if (e instanceof NotHereError) {
      setForm(null);
      setConfirm(null);
      setData((d) => d && { ...d, canEdit: false });
      return true;
    }
    if (e instanceof NotFoundError) {
      setForm(null);
      setConfirm(null);
      setAlert("That camera is gone. The list was reloaded.");
      load();
      return true;
    }
    return false;
  };

  const rowError = (e: unknown, what: string) => {
    if (screenError(e)) return;
    if (e instanceof FieldError) setAlert(`${what}: ${e.message}`);
    else if (e instanceof ApplyFailedError)
      setAlert("Couldn't save. Nothing was changed.");
    else setAlert(`${what}: can't reach the server.`);
  };

  // Drag and drop (or ↑/↓ on a row's handle): the same order as the grid's.
  const ids = data?.cameras.map((c) => c.id) ?? [];
  const reorderLocal = (next: string[]) =>
    setData(
      (d) =>
        d && {
          ...d,
          cameras: next
            .map((id) => d.cameras.find((c) => c.id === id)!)
            .filter(Boolean),
        },
    );
  const sort = useSortable(ids, reorderLocal, (next, id) => reorder(next, id));

  async function reorder(next: string[], id: string) {
    const cam = data?.cameras.find((c) => c.id === id);
    clearMessages();
    setBusyId(id);
    try {
      saved(await setOrder(next));
      setStatus(
        `${cam?.label ?? id} moved to position ${next.indexOf(id) + 1} of ${next.length}.`,
      );
    } catch (e) {
      rowError(e, "Couldn't save the new order");
      load(); // back to the order the server has
    } finally {
      if (alive.current) setBusyId(null);
    }
  }

  const moveKey = (id: string) => (e: KeyboardEvent) => {
    const i = ids.indexOf(id);
    const to = e.key === "ArrowUp" ? i - 1 : e.key === "ArrowDown" ? i + 1 : -1;
    e.stopPropagation();
    if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    e.preventDefault();
    if (to < 0 || to >= ids.length || busyId !== null) return;
    const next = move(ids, id, to);
    reorderLocal(next);
    gripTo.current = id;
    reorder(next, id);
  };

  async function toggle(cam: SettingsCamera) {
    const on = !cam.enabled;
    clearMessages();
    setBusyId(cam.id);
    try {
      const list = await setEnabled(cam.id, on);
      saved(list);
      setStatus(savedText(list));
    } catch (e) {
      rowError(e, `Couldn't switch ${cam.label} ${on ? "on" : "off"}`);
    } finally {
      if (alive.current) setBusyId(null);
    }
  }

  async function remove(cam: SettingsCamera) {
    clearMessages();
    setBusyId(cam.id);
    try {
      const list = await deleteCamera(cam.id);
      const at = data?.cameras.findIndex((c) => c.id === cam.id) ?? -1;
      focusTo.current = list.cameras[at]?.id ?? ADD; // the next row, else Add camera
      setConfirm(null);
      saved(list);
      setStatus(`${cam.label} removed. ${savedText(list)}`);
    } catch (e) {
      setConfirm(null);
      rowError(e, `Couldn't remove ${cam.label}`);
    } finally {
      if (alive.current) setBusyId(null);
    }
  }

  /** Apply (or undo) every pending change; true when it worked. */
  async function settle(what: "apply" | "undo"): Promise<boolean> {
    clearMessages();
    setApplying(what);
    try {
      const list = await (what === "apply" ? applyChanges() : undoChanges());
      if (!alive.current) return true;
      saved(list);
      setStatus(
        what === "apply"
          ? APPLIED
          : "Changes undone. The saved list is what runs now.",
      );
      return true;
    } catch (e) {
      if (!alive.current || screenError(e)) return false;
      if (e instanceof ApplyFailedError) setApplyFailed(true);
      else
        setAlert(
          `Couldn't ${what === "apply" ? "apply" : "undo"}: can't reach the server.`,
        );
      return false;
    } finally {
      if (alive.current) setApplying(null);
    }
  }

  const off = !data?.canEdit;
  const pending = !off && data ? data.pending : null;
  const leave = (go: () => void) => {
    if (pending && pending.count > 0) setLeaving(() => go);
    else go();
  };
  const back = () => leave(onBack);

  const pendingCount = pending?.count ?? 0;
  useEffect(() => {
    onPending?.(pendingCount);
  }, [pendingCount]);
  useEffect(() => () => onPending?.(0), []);
  // A browser Back asked to leave (App counts the asks). Only asks made
  // while this Settings is open count: the count outlives a visit.
  const seenLeave = useRef(leaveRequest);
  useEffect(() => {
    if (leaveRequest === seenLeave.current) return;
    seenLeave.current = leaveRequest;
    back();
  }, [leaveRequest]);

  const shownTabs: Tab[] = off
    ? ["cameras", "general"]
    : ["cameras", "layouts", "general"];
  const current = shownTabs.includes(tab) ? tab : "cameras";
  const tabRefs = useRef<Partial<Record<Tab, HTMLButtonElement | null>>>({});
  const choose = (t: Tab, focus = false) => {
    setTab(t);
    try {
      sessionStorage.setItem(TAB_KEY, t);
    } catch {
      // not kept: fine
    }
    if (focus) tabRefs.current[t]?.focus();
  };
  const tabKey = (e: KeyboardEvent) => {
    const i = shownTabs.indexOf(current);
    const n = shownTabs.length;
    const to =
      e.key === "ArrowRight"
        ? (i + 1) % n
        : e.key === "ArrowLeft"
          ? (i - 1 + n) % n
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? n - 1
              : -1;
    if (to < 0) return;
    e.preventDefault();
    choose(shownTabs[to], true);
  };

  return (
    <div class="page settings">
      <header class="bar">
        <button type="button" class="logout" onClick={back}>
          <span aria-hidden="true">←</span> Back
        </button>
        <h1>Settings</h1>
      </header>
      <main
        class="settings-main"
        aria-busy={data === null && !loadFailed ? "true" : undefined}
      >
        <p class="msg ok" role="status">
          {status}
        </p>
        <p class="msg bad" role="alert">
          {alert}
        </p>
        {data === null && !loadFailed && <p class="notice">Loading…</p>}
        {loadFailed && (
          <p class="notice">
            Couldn't load settings.{" "}
            <button
              type="button"
              class="btn"
              onClick={() => {
                load();
                loadDots();
              }}
            >
              Retry
            </button>
          </p>
        )}
        {data && (
          <>
            {off && <p class="banner">{NOT_HERE}</p>}
            <div
              class="tabs"
              role="tablist"
              aria-label="Settings sections"
              onKeyDown={tabKey}
            >
              {shownTabs.map((t) => (
                <button
                  key={t}
                  type="button"
                  role="tab"
                  id={`tab-${t}`}
                  class="tab"
                  aria-selected={t === current ? "true" : "false"}
                  aria-controls="settings-panel"
                  tabIndex={t === current ? 0 : -1}
                  ref={(el) => {
                    tabRefs.current[t] = el;
                  }}
                  onClick={() => choose(t)}
                >
                  {TAB_NAMES[t]}
                </button>
              ))}
            </div>
            <div
              role="tabpanel"
              id="settings-panel"
              aria-labelledby={`tab-${current}`}
            >
              {current === "cameras" && (
                <section class="card" aria-labelledby="cams-h">
                  <h2 id="cams-h">Cameras</h2>
                  {data.comments && <p class="banner">{COMMENTS}</p>}
                  {data.cameras.length > 1 && !off && (
                    <p class="hint" id="move-hint">
                      Drag a camera by its handle to change the order, or focus
                      the handle and press ↑ or ↓. The camera grid uses the same
                      order.
                    </p>
                  )}
                  {data.cameras.length === 0 &&
                  (off || data.pending.removed.length === 0) ? (
                    <p class="empty">No cameras yet. Add one.</p>
                  ) : (
                    <ul class="cams" ref={listRef}>
                      {data.cameras.map((cam) => (
                        <CameraRow
                          key={cam.id}
                          cam={cam}
                          dragging={sort.dragging === cam.id}
                          grip={
                            off
                              ? undefined
                              : {
                                  ...sort.handle(cam.id),
                                  onKeyDown: moveKey(cam.id),
                                }
                          }
                          dot={dotFor(cam, live, data.pending.cameras[cam.id])}
                          pending={data.pending.cameras[cam.id]}
                          readOnly={off}
                          busy={busyId !== null}
                          onToggle={() => toggle(cam)}
                          onEdit={() => {
                            clearMessages();
                            setForm({ cam });
                          }}
                          onRemove={() => {
                            clearMessages();
                            setConfirm(cam);
                          }}
                        />
                      ))}
                      {!off &&
                        data.pending.removed.map((r) => (
                          <li
                            key={`removed-${r.id}`}
                            class="cam removed"
                            data-id={r.id}
                          >
                            <div class="cam-info">
                              <div class="cam-title">
                                <s class="cam-label">{r.label}</s>
                                <span class="badge pending">Removed</span>
                              </div>
                              <div class="cam-meta">
                                {r.id} · {r.type} · runs until you apply
                              </div>
                            </div>
                          </li>
                        ))}
                    </ul>
                  )}
                  {sort.ghost && (
                    <div
                      class="cam-ghost"
                      aria-hidden="true"
                      style={ghostStyle(sort.ghost)}
                    >
                      {data.cameras.find((c) => c.id === sort.ghost!.id)?.label}
                    </div>
                  )}
                  <div class="form-actions">
                    <button
                      type="button"
                      class="btn primary"
                      ref={addRef}
                      disabled={off}
                      onClick={() => {
                        clearMessages();
                        setForm({});
                      }}
                    >
                      Add camera
                    </button>
                  </div>
                </section>
              )}
              {current === "layouts" && (
                <Layouts
                  onEdit={
                    onEditLayout && ((id) => leave(() => onEditLayout(id)))
                  }
                  // "That camera is gone" is the camera list's; Layouts says its own.
                  onError={(e) =>
                    !(e instanceof NotFoundError) && screenError(e)
                  }
                />
              )}
              {current === "general" && (
                <>
                  <SiteNameForm disabled={off} onError={screenError} />
                  <PasswordForm disabled={off} onError={screenError} />
                </>
              )}
            </div>
          </>
        )}
      </main>
      {pending && pending.count > 0 && (
        <div class="apply-bar" role="region" aria-label="Changes not applied">
          <p class="apply-text">
            {applyFailed && <span class="apply-failed">{APPLY_FAILED} </span>}
            {changes(pending.count)}
          </p>
          <div class="apply-actions">
            <button
              type="button"
              class="btn"
              disabled={applying !== null}
              onClick={() => settle("undo")}
            >
              {applying === "undo" ? "Undoing…" : "Undo all"}
            </button>
            <button
              type="button"
              class="btn primary"
              disabled={applying !== null}
              onClick={() => settle("apply")}
            >
              {applying === "apply" ? "Applying…" : "Apply now"}
            </button>
          </div>
        </div>
      )}
      {leaving && pending && (
        <LeaveDialog
          count={pending.count}
          busy={applying !== null}
          onCancel={() => setLeaving(null)}
          onLater={() => {
            setLeaving(null);
            leaving();
          }}
          onApply={async () => {
            if (await settle("apply")) leaving();
            else if (alive.current) setLeaving(null);
          }}
        />
      )}
      {form && data && (
        <CameraForm
          cam={form.cam}
          decoder={data.decoder}
          ids={data.cameras.map((c) => c.id)}
          onCancel={() => setForm(null)}
          onError={screenError}
          onSaved={(list, id) => {
            focusTo.current = id;
            setForm(null);
            saved(list);
            setStatus(savedText(list));
          }}
        />
      )}
      {confirm && (
        <RemoveDialog
          cam={confirm}
          busy={busyId === confirm.id}
          onCancel={() => setConfirm(null)}
          onRemove={() => remove(confirm)}
        />
      )}
    </div>
  );
}

type RowProps = {
  cam: SettingsCamera;
  /** The drag handle's events; none in read-only mode. */
  grip?: {
    onPointerDown: (e: PointerEvent) => void;
    onKeyDown: (e: KeyboardEvent) => void;
  };
  dragging?: boolean;
  dot: Dot;
  /** Read-only mode: the controls are disabled. */
  readOnly: boolean;
  /** A write is running: the controls ignore presses but keep focus. */
  busy: boolean;
  onToggle: () => void;
  onEdit: () => void;
  onRemove: () => void;
  /** Saved but not running yet: "new" or "changed". */
  pending?: PendingKind;
};

const PENDING_NAMES: Record<PendingKind, string> = {
  new: "New",
  changed: "Changed",
  removed: "Removed",
};

function CameraRow({
  cam,
  grip,
  dragging,
  dot,
  readOnly,
  busy,
  onToggle,
  onEdit,
  onRemove,
  pending,
}: RowProps) {
  // Not `disabled` while busy: a disabled button loses keyboard focus.
  const guard = (f: () => void) => () => {
    if (!busy) f();
  };
  const state = {
    disabled: readOnly,
    "aria-disabled": busy ? ("true" as const) : undefined,
  };
  return (
    <li
      class={`cam${dragging ? " dragging" : ""}`}
      tabIndex={-1}
      data-id={cam.id}
      data-sort-id={cam.id}
    >
      {grip && <Grip name={cam.label} hint="move-hint" {...grip} />}
      <div class="cam-info">
        <div class="cam-title">
          <span class="cam-label">{cam.label}</span>
          <span class={`cam-state ${dot.kind}`}>
            <span class={`dot ${dot.kind}`} aria-hidden="true" />
            {dot.text}
          </span>
          {pending && (
            <span class="badge pending">{PENDING_NAMES[pending]}</span>
          )}
          {!cam.login.set && <span class="badge">login missing</span>}
        </div>
        <div class="cam-meta">
          {cam.id} · {cam.type} · {cam.address}
        </div>
      </div>
      <div class="cam-actions">
        <button
          type="button"
          class="switch"
          role="switch"
          aria-checked={cam.enabled ? "true" : "false"}
          aria-label={`Turn ${cam.label} on/off`}
          {...state}
          onClick={guard(onToggle)}
        >
          <span class="track" aria-hidden="true">
            <span class="knob" />
          </span>
          <span class="switch-text" aria-hidden="true">
            {cam.enabled ? "On" : "Off"}
          </span>
        </button>
        <button
          type="button"
          class="btn"
          aria-label={`Edit ${cam.label}`}
          {...state}
          onClick={guard(onEdit)}
        >
          Edit
        </button>
        <button
          type="button"
          class="btn danger"
          aria-label={`Remove ${cam.label}`}
          {...state}
          onClick={guard(onRemove)}
        >
          Remove
        </button>
      </div>
    </li>
  );
}

function RemoveDialog(p: {
  cam: SettingsCamera;
  busy: boolean;
  onCancel: () => void;
  onRemove: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useDialog(box, () => !p.busy && p.onCancel(), cancel);
  return (
    <div class="overlay center">
      <div
        class="sheet small"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="rm-q"
        ref={box}
      >
        <p id="rm-q" class="confirm-q">
          Remove {p.cam.label}? Its saved login is deleted too.
        </p>
        <div class="sheet-actions">
          <button
            type="button"
            class="btn"
            ref={cancel}
            disabled={p.busy}
            onClick={p.onCancel}
          >
            Cancel
          </button>
          <button
            type="button"
            class="btn danger solid"
            disabled={p.busy}
            onClick={p.onRemove}
          >
            {p.busy ? "Removing…" : "Remove"}
          </button>
        </div>
      </div>
    </div>
  );
}

function LeaveDialog(p: {
  count: number;
  busy: boolean;
  onCancel: () => void;
  onLater: () => void;
  onApply: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const apply = useRef<HTMLButtonElement>(null);
  useDialog(box, () => !p.busy && p.onCancel(), apply);
  return (
    <div class="overlay center">
      <div
        class="sheet small"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="leave-q"
        aria-describedby="leave-d"
        ref={box}
      >
        <p id="leave-q" class="confirm-q">
          {p.count === 1 ? "1 change is" : `${p.count} changes are`} saved but
          not applied.
        </p>
        <p id="leave-d" class="confirm-d">
          Apply now restarts the changed cameras once. Later keeps them saved:
          they start on the next Apply or gateway start.
        </p>
        <div class="sheet-actions">
          <button
            type="button"
            class="btn"
            disabled={p.busy}
            onClick={p.onCancel}
          >
            Cancel
          </button>
          <button
            type="button"
            class="btn"
            disabled={p.busy}
            onClick={p.onLater}
          >
            Later
          </button>
          <button
            type="button"
            class="btn primary"
            ref={apply}
            disabled={p.busy}
            onClick={p.onApply}
          >
            {p.busy ? "Applying…" : "Apply now"}
          </button>
        </div>
      </div>
    </div>
  );
}
