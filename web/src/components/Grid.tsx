// The camera grid: polls /api/cameras every 5 s while the tab is visible.
// The same list feeds the full-screen view: while a camera is open the grid
// stays mounted but hidden (display:none), so its tiles' players are off
// screen and disconnect (Player's IntersectionObserver).
//
// A layout (all, 1, 2×2, 3×3, 4×4) splits the cameras into pages: only the
// tiles of the page shown exist, so only those cameras stream. Swipe,
// ←/→ or the pager change page. On a phone (one camera per row) every
// camera of the view shows on one page and the sizes are not offered; the
// chosen size stays for wider screens. Arrange mode reorders the cameras for
// every device (the order is cameras.conf's, shared with Settings).
//
// The view picker shows All cameras or one layout group (/api/groups): the
// group's cameras in the group's order, at the group's grid size unless this
// browser picked another one for it. Arrange on a group edits the group (name,
// size, cameras, order; delete), and the View menu's "+ New layout" opens
// Arrange on a new, empty one. Both only where Settings may be changed.
//
// mode 'public' is the /public page (PublicView): /api/public instead of
// /api/cameras, the public layout's name as the title, no Settings, Log out,
// Arrange, view picker or sound.
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  AuthError,
  NoPublicView,
  SetupNeededError,
  getCameras,
  getGroups,
  getPublicViewers,
  getPublic,
  getSettings,
  type Camera,
  type Group,
  type PublicList,
  type SettingsCamera,
} from '../api';
import { browserEnv, canPlay } from '../codecs';
import { exitFullScreen } from '../fullscreen';
import { useIdle } from '../idle';
import {
  PUBLIC_LAYOUT_KEY,
  columns,
  loadGroup,
  loadGroupLayout,
  loadLayout,
  loadOverride,
  pageCount,
  pageItems,
  pageOf,
  saveGroup,
  saveGroupLayout,
  saveLayout,
  saveOverride,
  type Layout,
} from '../layout';
import { step } from '../nav';
import { useSiteName } from '../site';
import { NARROW_HEADER, PHONE, useMedia } from '../media';
import { Arrange, type ArrangeGroup } from './Arrange';
import { Clock } from './Clock';
import { FullScreen, SWIPE_PX } from './FullScreen';
import { GroupPicker, LayoutPicker, Pager, SizeMenu } from './LayoutControls';
import { Popover } from './Popover';
import { Tile } from './Tile';

/** Settings gear (Lucide "settings", ISC license). */
function GearIcon() {
  return (
    <svg {...ICON}>
      <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z" />
      <circle cx="12" cy="12" r="3" />
    </svg>
  );
}

const ICON = { viewBox: '0 0 24 24', width: 16, height: 16, fill: 'none', stroke: 'currentColor', 'stroke-width': 2, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' } as const;

function MoreIcon() {
  return (
    <svg {...ICON} width={18} height={18}>
      <circle cx="5" cy="12" r="1" />
      <circle cx="12" cy="12" r="1" />
      <circle cx="19" cy="12" r="1" />
    </svg>
  );
}

function ArrangeIcon() {
  return (
    <svg {...ICON}>
      <rect x="3" y="3" width="7" height="7" rx="1" />
      <rect x="14" y="3" width="7" height="7" rx="1" />
      <rect x="3" y="14" width="7" height="7" rx="1" />
      <path d="M17.5 14v7M14 17.5h7" />
    </svg>
  );
}

function LogoutIcon() {
  return (
    <svg {...ICON}>
      <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
      <path d="m16 17 5-5-5-5" />
      <path d="M21 12H9" />
    </svg>
  );
}

export const POLL_MS = 5_000;

/** The View menu value of "+ New layout". */
const NEW_LAYOUT = '__new__';

export { mergeOrder } from './order';

/**
 * Whether a refused public stream was the viewer cap: the browser can't see
 * the upgrade's 429, but /api/public says whether the limit is reached
 * (full), and the other refusals show there too (camera not listed, a login
 * wait, a rejected login, offline). A refusal while go2rtc restarts is none
 * of these: the player just retries.
 */
export function busyFrom(p: PublicList, id: string): boolean {
  const c = p.cameras.find((x) => x.id === id);
  return !!p.full && !!c && c.state === 'ok' && c.wait <= 0 && c.reach !== 'offline' && c.reach !== 'refused';
}

export type GridProps = {
  onSignedOut: () => void;
  onLogout: () => void;
  /** The server has no page password yet: show the setup screen. */
  onSetupNeeded?: () => void;
  /** The Settings button (and the empty state's button). */
  onSettings?: () => void;
  /** The camera shown full screen (route #/cam/<id>); null: the grid. */
  openId?: string | null;
  /** A tile was tapped. */
  onOpen?: (id: string) => void;
  /** Swipe or arrow key in full screen: show this camera instead. */
  onSwitch?: (id: string) => void;
  /** Back to the grid (Esc, back button, or openId is not a camera). */
  onClose?: () => void;
  /**
   * The /public page (see the top of this file), or /minimal: no video in the
   * grid and video only in full screen, for a TV browser that decodes one
   * video at a time and can't play the Tapo's FLAC audio.
   */
  mode?: 'public' | 'minimal';
  /** Open Arrange on this layout once it is known (Settings → Layouts → Edit). */
  arrange?: string | null;
  /** The arrange request was handled (opened, or the layout is gone). */
  onArrangeOpened?: () => void;
};

const noop = () => {};

/** The /minimal page (GridProps.mode). */
export const isMinimalPath = (path: string) => /^\/minimal\/?$/.test(path);

export function Grid({
  onSignedOut,
  onLogout,
  onSetupNeeded,
  onSettings,
  openId = null,
  onOpen,
  onSwitch = noop,
  onClose = noop,
  mode,
  arrange = null,
  onArrangeOpened = noop,
}: GridProps) {
  const pub = mode === 'public';
  const minimal = mode === 'minimal';
  const site = useSiteName();
  const [pubInfo, setPubInfo] = useState<{ name: string; layout: Layout } | null>(null);
  const [noView, setNoView] = useState(false);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [cams, setCams] = useState<Camera[] | null>(null);
  const [fetchedAt, setFetchedAt] = useState(0);
  const [failed, setFailed] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [live, setLive] = useState<Record<string, boolean>>({});
  const env = useMemo(browserEnv, []);
  const [allLayout, setAllLayout] = useState<Layout>(loadLayout);
  const [groups, setGroups] = useState<Group[]>([]);
  const [groupId, setGroupId] = useState(loadGroup);
  const [layoutTick, setLayoutTick] = useState(0); // a group size was picked
  const [page, setPage] = useState(0);
  const [arranging, setArranging] = useState(false);
  const arrangingRef = useRef(false);
  arrangingRef.current = arranging;
  const [draft, setDraft] = useState<ArrangeGroup | null>(null); // a new layout in Arrange
  const [canEdit, setCanEdit] = useState(false);
  const [savedCams, setSavedCams] = useState<SettingsCamera[]>([]); // Settings' list: labels of cameras switched off
  const [publicId, setPublicId] = useState('');
  const [publicViewers, setPublicViewers] = useState(0);
  const [groupsLoaded, setGroupsLoaded] = useState(false);
  const [settingsLoaded, setSettingsLoaded] = useState(false);
  const idle = useIdle();
  const swipe = useRef<{ id: number; x: number; y: number } | null>(null);
  const swiped = useRef(false);

  const group = groups.find((g) => g.id === groupId);
  const phone = useMedia(PHONE);
  // The size chosen for this view; a phone shows every camera regardless
  // (one per row), keeping the choice for wider screens.
  const chosen = useMemo(
    () =>
      pub
        ? loadOverride(PUBLIC_LAYOUT_KEY, pubInfo?.layout ?? 'all')
        : group
          ? loadGroupLayout(group.id, group.layout)
          : allLayout,
    [pub, pubInfo?.layout, group?.id, group?.layout, allLayout, layoutTick],
  );
  const layout: Layout = phone ? 'all' : chosen;
  // The cameras of this view, in its order (a group leaves out cameras gone).
  const shownCams = useMemo(() => {
    if (!cams || !group) return cams;
    const byId = new Map(cams.map((c) => [c.id, c]));
    return group.cameras.flatMap((id) => byId.get(id) ?? []);
  }, [cams, group]);

  // Arrange on a layout: its running cameras, and grey cards for members
  // switched off (named from the settings list), in the layout's order.
  const layoutCards = useMemo(() => {
    const out: { cams: Camera[]; off: string[] } = { cams: [], off: [] };
    if (!cams || !group) return out;
    const running = new Map(cams.map((c) => [c.id, c]));
    const saved = new Map(savedCams.map((c) => [c.id, c]));
    for (const id of group.cameras) {
      const r = running.get(id);
      const s = saved.get(id);
      if (r) out.cams.push(r);
      else if (s) {
        out.cams.push({ id, label: s.label, type: s.type as Camera['type'], codec: 'h264', grid: '', full: '', reach: 'unknown', state: 'ok', wait: 0 });
        out.off.push(id);
      }
    }
    return out;
  }, [cams, group, savedCams]);

  const setLayout = (l: Layout) => {
    if (pub) {
      saveOverride(PUBLIC_LAYOUT_KEY, l, pubInfo?.layout ?? 'all');
      setLayoutTick((t) => t + 1);
    } else if (group) {
      saveGroupLayout(group.id, l, group.layout);
      setLayoutTick((t) => t + 1);
    } else {
      setAllLayout(l);
      saveLayout(l);
    }
    // keep the first camera of the current page in view
    if (shownCams) setPage(pageOf(l, shownCams.length, page * (layout === 'all' ? 0 : layout)));
  };

  const chooseGroup = (id: string) => {
    if (id === NEW_LAYOUT) {
      setDraft({ name: '', cameras: [], layout: 'all' });
      setArranging(true);
      return;
    }
    setGroupId(id);
    saveGroup(id);
    setPage(0);
  };

  const refreshGroups = useCallback(async () => {
    if (pub) return;
    try {
      const l = await getGroups();
      setGroups(l.groups);
      setPublicId(l.public);
      setGroupsLoaded(true);
      setPublicViewers(l.public ? await getPublicViewers() : 0);
    } catch {
      // keep the views shown; the camera poll reports sign-out and outages
    }
  }, [pub]);

  const showPublic = (p: PublicList) => {
    setCams(p.cameras);
    // "Too many viewers" only while nothing else explains the camera
    // (asleep, offline, a login wait or rejected, no longer public).
    setBusy((m) => {
      const keep = Object.keys(m).filter((id) => m[id] && busyFrom(p, id));
      return keep.length === Object.keys(m).length ? m : Object.fromEntries(keep.map((id) => [id, true]));
    });
    setPubInfo({ name: p.name, layout: p.layout });
    setNoView(false);
  };

  const refresh = useCallback(async () => {
    try {
      if (pub) showPublic(await getPublic());
      else setCams(await getCameras());
      setFetchedAt(Date.now());
      setFailed(false);
    } catch (e) {
      if (e instanceof NoPublicView) {
        setCams([]);
        setPubInfo(null);
        setNoView(true);
        setFetchedAt(Date.now());
        setFailed(false);
      } else if (e instanceof SetupNeededError) onSetupNeeded?.();
      else if (e instanceof AuthError) onSignedOut();
      else setFailed(true);
    }
  }, [pub, onSignedOut, onSetupNeeded]);

  // Public page: a refused stream. If /api/public explains nothing else, it
  // was the viewer cap; the player retries by itself.
  const refusedPublic = useCallback(async (id: string) => {
    try {
      const p = await getPublic();
      showPublic(p);
      setFetchedAt(Date.now());
      if (busyFrom(p, id)) setBusy((m) => (m[id] ? m : { ...m, [id]: true }));
    } catch {
      refresh();
    }
  }, [refresh]);

  useEffect(() => {
    refresh();
    refreshGroups();
    const poll = setInterval(() => {
      if (document.hidden) return;
      refresh();
      refreshGroups();
    }, POLL_MS);
    const tick = setInterval(() => setNow(Date.now()), 1000);
    const onVisible = () => {
      if (!document.hidden) refresh();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(poll);
      clearInterval(tick);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [refresh, refreshGroups]);

  const onLive = useCallback((id: string, on: boolean) => {
    setLive((m) => (!!m[id] === on ? m : { ...m, [id]: on }));
    if (on) setBusy((m) => (m[id] ? { ...m, [id]: false } : m));
  }, []);

  const liveCount = shownCams ? shownCams.filter((c) => live[c.id]).length : 0;
  const open = openId === null ? undefined : cams?.find((c) => c.id === openId);
  const unknown = openId !== null && cams !== null && !open;
  useEffect(() => {
    if (unknown) onClose();
  }, [unknown]);
  // Back on the grid: leave the browser's full screen (the full-screen view's button).
  // Stepping to the next camera keeps a camera open, and keeps it.
  const wasOpen = useRef(false);
  useEffect(() => {
    if (wasOpen.current && !open) exitFullScreen();
    wasOpen.current = !!open;
  }, [!!open]);

  // Arrange only where Settings may be changed (page password, home network).
  // The settings list also names the cameras switched off, which Arrange on
  // a layout shows as grey cards; it is read again with every poll, but only
  // where Arrange is offered (off the home network it never is).
  const pollSettings = useRef(true);
  const refreshSettings = useCallback(() => {
    if (pub) return;
    getSettings().then(
      (l) => {
        pollSettings.current = l.canEdit;
        setCanEdit(l.canEdit);
        setSavedCams(l.cameras);
        setSettingsLoaded(true);
      },
      () => {
        setCanEdit(false);
        setSettingsLoaded(true);
      },
    );
  }, [pub]);
  useEffect(() => {
    refreshSettings();
    const t = setInterval(() => {
      if (!document.hidden && !arrangingRef.current && pollSettings.current) refreshSettings();
    }, POLL_MS);
    return () => clearInterval(t);
  }, [refreshSettings]);

  // Settings → Layouts → Edit: show that layout and open Arrange on it.
  useEffect(() => {
    if (!arrange || !groupsLoaded || !settingsLoaded || !cams) return;
    if (canEdit && groups.some((g) => g.id === arrange)) {
      chooseGroup(arrange);
      setDraft(null);
      setArranging(true);
    }
    onArrangeOpened();
  }, [arrange, groupsLoaded, settingsLoaded, cams, canEdit, groups]);

  const total = shownCams?.length ?? 0;
  const pages = pageCount(layout, total);
  const shown = Math.min(page, pages - 1);
  const pageCams = shownCams ? pageItems(shownCams, layout, shown) : [];

  // Back from full screen on the page of the camera last shown there.
  useEffect(() => {
    if (!open || !shownCams || !shownCams.includes(open)) return;
    setPage(pageOf(layout, shownCams.length, shownCams.indexOf(open)));
  }, [open?.id]);

  // Full screen steps through this view's cameras (all of them for a camera
  // opened by link that is not in the view).
  const stepCams = shownCams && open && shownCams.includes(open) ? shownCams : cams ?? [];
  const stepList = stepCams.map((c) => c.id);
  const labelOf = (id: string) => stepCams.find((c) => c.id === id)?.label ?? id;
  // the full-screen view's ‹ › buttons and its "3 / 12"
  const around = open && stepList.includes(open.id)
    ? {
        place: stepList.indexOf(open.id) + 1,
        total: stepList.length,
        prev: labelOf(step(stepList, open.id, -1)),
        next: labelOf(step(stepList, open.id, 1)),
      }
    : undefined;

  // ←/→ (and PageUp/PageDown) change page on the grid.
  useEffect(() => {
    if (open || arranging || pages <= 1) return;
    const onKey = (e: KeyboardEvent) => {
      const t = e.target;
      if (t instanceof HTMLElement && (t.closest('input, textarea, select, [role="radiogroup"]') || t.isContentEditable)) return;
      const dir = e.key === 'ArrowRight' || e.key === 'PageDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'PageUp' ? -1 : 0;
      if (!dir || e.altKey || e.ctrlKey || e.metaKey) return;
      e.preventDefault();
      if (!e.repeat) setPage((shown + dir + pages) % pages);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, arranging, pages, shown]);

  const swipeDown = (e: PointerEvent) => {
    if (e.isPrimary === false || e.pointerType === 'mouse') return;
    swipe.current = { id: e.pointerId, x: e.clientX, y: e.clientY };
  };
  const swipeUp = (e: PointerEvent) => {
    const d = swipe.current;
    if (!d || d.id !== e.pointerId) return;
    swipe.current = null;
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (pages > 1 && Math.abs(dx) > SWIPE_PX && Math.abs(dx) > Math.abs(dy)) {
      swiped.current = true; // the tap that ends a swipe must not open full screen
      setTimeout(() => {
        swiped.current = false; // no click came (the swipe ended off a tile)
      }, 0);
      setPage((shown + (dx < 0 ? 1 : -1) + pages) % pages);
    }
  };

  const narrow = useMedia(NARROW_HEADER);
  const tools = !!cams && cams.length > 0 && !arranging;
  const viewPicker = cams && (groups.length > 0 || canEdit) && (
    <GroupPicker
      groups={groups}
      value={group ? group.id : ''}
      total={cams.length}
      publicId={publicId}
      onChange={chooseGroup}
      onNew={canEdit ? () => chooseGroup(NEW_LAYOUT) : undefined}
    />
  );

  return (
    <>
      <div class={`page${idle ? ' idle' : ''}`} style={open ? { display: 'none' } : undefined}>
        <header class="bar">
          <div class="bar-title">
            <h1>{site}</h1>
            <span class="count">
              {shownCams ? (minimal ? `${shownCams.length} cameras` : `${liveCount} of ${shownCams.length} live`) : ''}
              {!pub && publicViewers > 0 && <PublicViewers n={publicViewers} />}
            </span>
          </div>
          {tools && !narrow && (
            <div class="bar-tools">
              <div class="tool-group">
                {viewPicker && (
                  <>
                    {viewPicker}
                    <span class="tool-sep" aria-hidden="true" />
                  </>
                )}
                <SizeMenu value={layout} onChange={setLayout} />
              </div>
              <Pager page={shown} pages={pages} onPage={setPage} />
            </div>
          )}
          {tools && narrow && !phone && (
            // narrow windows: View goes up beside the Menu; every size is one tap on a centered row
            <div class="bar-tools narrow">
              <LayoutPicker value={layout} onChange={setLayout} />
              <Pager page={shown} pages={pages} onPage={setPage} />
            </div>
          )}
          <div class="bar-end">
            {tools && narrow && viewPicker && <div class="tool-group">{viewPicker}</div>}
            {!pub && (
              <Popover label="Menu" buttonClass="tool-btn icon ghost" role="menu" align="end" button={<MoreIcon />}>
                {() => (
                  <div class="more-menu">
                    {canEdit && cams && cams.length > 0 && !arranging && (
                      <button type="button" role="menuitem" class="menu-item" onClick={() => setArranging(true)}>
                        <ArrangeIcon />
                        Arrange
                      </button>
                    )}
                    <button type="button" role="menuitem" class="menu-item" onClick={onSettings}>
                      <GearIcon />
                      Settings
                    </button>
                    <hr class="menu-sep" />
                    <button type="button" role="menuitem" class="menu-item" onClick={onLogout}>
                      <LogoutIcon />
                      Log out
                    </button>
                  </div>
                )}
              </Popover>
            )}
          </div>
        </header>
        {!arranging && (
          <div class="corner-clock">
            <Clock />
          </div>
        )}
        {failed && <p class="notice">Can't reach the server, retrying…</p>}
        {cams === null && !failed && <p class="notice">Loading…</p>}
        {pub && noView && <p class="notice">No public view right now. Try again later.</p>}
        {pub && !noView && cams && cams.length === 0 && <p class="notice">No cameras to show right now.</p>}
        {!pub && cams && cams.length === 0 && (
          <p class="notice">
            No cameras yet.{' '}
            <button type="button" class="logout" onClick={onSettings}>
              Open Settings
            </button>
          </p>
        )}
        {arranging && shownCams && cams && (
          <Arrange
            key={draft ? 'new' : (group?.id ?? 'all')}
            cams={draft ? [] : group ? layoutCards.cams : shownCams}
            off={draft || !group ? undefined : layoutCards.off}
            isPublic={!!group && group.id === publicId}
            all={cams}
            layout={layout}
            group={draft ?? group}
            onSignedOut={onSignedOut}
            onSetupNeeded={onSetupNeeded}
            onDone={(saved) => {
              setArranging(false);
              setDraft(null);
              if (saved) refresh();
            }}
            onSaved={(l, id) => {
              setGroups(l.groups);
              setArranging(false);
              setDraft(null);
              if (id) chooseGroup(id);
              // the browser's own size for this layout gives way to the saved one
              const g = l.groups.find((x) => x.id === id);
              if (g) saveGroupLayout(g.id, g.layout, g.layout);
              setLayoutTick((t) => t + 1);
            }}
            onDeleted={(l) => {
              const gone = group?.id;
              if (l) setGroups(l.groups);
              else setGroups((gs) => gs.filter((g) => g.id !== gone)); // it was already gone
              setArranging(false);
              setDraft(null);
              chooseGroup('');
              refreshGroups();
            }}
          />
        )}
        <main
          class={`grid${columns(layout) ? ` fit cols-${columns(layout)}` : ''}`}
          style={columns(layout) ? { '--cols': columns(layout) } : undefined}
          hidden={arranging}
          aria-label={pages > 1 ? `Cameras, page ${shown + 1} of ${pages}` : 'Cameras'}
          onPointerDown={swipeDown}
          onPointerUp={swipeUp}
          onPointerCancel={() => {
            swipe.current = null;
          }}
          onClickCapture={(e) => {
            if (swiped.current) {
              swiped.current = false;
              e.stopPropagation();
              e.preventDefault();
            }
          }}
        >
          {!arranging && pageCams.map((cam) => (
            <Tile
              key={cam.id}
              cam={cam}
              playable={canPlay(cam.codec, env)}
              now={now}
              fetchedAt={fetchedAt}
              onLive={onLive}
              onRefused={pub ? () => refusedPublic(cam.id) : refresh}
              busy={busy[cam.id]}
              noSound={pub || minimal}
              still={minimal}
              onOpen={onOpen}
              paused={!!open} // hidden under full screen: it plays there
            />
          ))}
        </main>
      </div>
      {open && cams && (
        <FullScreen
          key={open.id}
          cam={open}
          playable={canPlay(open.codec, env)}
          now={now}
          fetchedAt={fetchedAt}
          onStep={(dir) => onSwitch(step(stepList, open.id, dir))}
          onClose={onClose}
          onRefused={pub ? () => refusedPublic(open.id) : refresh}
          busy={busy[open.id]}
          noSound={pub || minimal}
          around={around}
        />
      )}
    </>
  );
}

/** How many people watch the public view now: an eye and the number. */
function PublicViewers({ n }: { n: number }) {
  const says = `${n} ${n === 1 ? 'person' : 'people'} watching the public view`;
  return (
    <span class="pub-viewers" title={says} aria-label={says} role="img">
      <svg {...ICON} width="13" height="13" aria-hidden="true">
        <path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z" />
        <circle cx="12" cy="12" r="3" />
      </svg>
      <span aria-hidden="true">{n}</span>
    </span>
  );
}
