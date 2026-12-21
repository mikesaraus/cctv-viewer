// One camera full screen (route #/cam/<id>), playing cam.full: label, clock
// and status pill on top, swipe or ←/→ for the next camera, Esc or the back
// button for the grid. V380: a Top / Bottom / Both lens toggle (shared with
// the grid tile, see lens.ts) that only changes CSS on the one video element,
// so switching never reconnects. A stream with audio (Tapo): a speaker
// button and a volume slider (sound.ts), sharing the grid tile's sound state.
// Zoom: double tap or click for 200% (again for 100%), pinch, the wheel,
// +/−, or the − 100% + buttons; while zoomed a drag or the arrow keys move
// the picture (zoom.ts keeps it inside its edges) and Esc zooms out first.
// Zoom only scales the video already shown: no new stream or login.
// The Player mounts only once the view has stayed on a camera for
// SETTLE_MS, so swiping or arrowing through cameras opens no sockets and
// spends no camera logins on the ones passed over.
// ‹ and › at the side edges step to the previous and next camera (also while
// zoomed, when a swipe moves the picture), named with where they go, and the
// top bar shows where this camera is in the list (3 / 12).
// Where the browser allows it (not iPhone Safari), a button at the end of the
// top bar fills the screen with the page (fullscreen.ts); the grid leaves it.
import { useEffect, useRef, useState } from 'preact/hooks';
import { DOUBLE_TAP_ZOOM, MAX_ZOOM, NO_ZOOM, pan, pictureIn, zoomAt, type Frame, type View } from '../zoom';
import type { Camera } from '../api';
import { canFullScreen, enterFullScreen, exitFullScreen, useFullScreen } from '../fullscreen';
import { useIdle } from '../idle';
import { PHONE, useMedia } from '../media';
import { LENSES, useLens } from '../lens';
import { canSetVolume, useSound } from '../sound';
import { Clock } from './Clock';
import { Player } from './Player';
import { SoundButton } from './SoundButton';
import { useStreamView } from './Tile';

/** A drag steps to the next camera past this many px sideways. */
export const SWIPE_PX = 50;
/** Time on one camera before its Player mounts. */
export const SETTLE_MS = 300;
/** Two taps within this many ms and TAP_PX of each other are a double tap. */
export const DOUBLE_TAP_MS = 300;
/** A press that moves less than this is a tap, not a drag. */
const TAP_PX = 10;
/** The +/− steps. */
const ZOOM_STEPS = [1, 1.5, 2, 3, 4];
/** An arrow key moves a zoomed picture this share of the screen. */
const KEY_PAN = 0.15;

export type FullScreenProps = {
  cam: Camera;
  /** Whether this browser can play cam.codec (codecs.canPlay). */
  playable: boolean;
  now: number; // ms, ticks every second
  fetchedAt: number; // ms, when cam was fetched (cam.wait counts from here)
  /** Next (1) or previous (-1) camera. */
  onStep: (dir: 1 | -1) => void;
  /** Back to the grid. */
  onClose: () => void;
  onRefused: () => void;
  /** The public page's viewer cap refused this stream. */
  busy?: boolean;
  /** No sound button or volume, always muted (the public page). */
  noSound?: boolean;
  /** This camera's place in the step list and its neighbours' labels; no step buttons or count without it or with one camera. */
  around?: { place: number; total: number; prev: string; next: string };
};

export function FullScreen({ cam, playable, now, fetchedAt, onStep, onClose, onRefused, busy, noSound, around }: FullScreenProps) {
  const view = useStreamView(cam, cam.full, playable, now, fetchedAt, onRefused, busy);
  const { status, run, error, player } = view;
  const audio = view.audio && !noSound;
  const [lens, setLens] = useLens(cam.id, cam.lens ?? 'both'); // shared with the grid tile
  const sound = useSound(cam.id); // shared with the grid tile
  const cb = useRef({ onStep, onClose });
  cb.current = { onStep, onClose };
  const drag = useRef<{ id: number; x: number; y: number; lx: number; ly: number; pan: boolean } | null>(null);
  const fsRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const [zoom, setZoomState] = useState<View>(NO_ZOOM);
  const zoomNow = useRef(zoom);
  const setZoom = (v: View) => {
    zoomNow.current = v;
    setZoomState(v);
  };
  const [gesture, setGesture] = useState(false); // a finger or the mouse is moving it: no easing
  const fingers = useRef(new Map<number, { x: number; y: number }>());
  const pinch = useRef<{ d: number; mx: number; my: number; v: View } | null>(null);
  const lastTap = useRef<{ t: number; x: number; y: number } | null>(null);
  const lensNow = useRef(lens);
  lensNow.current = lens;

  /** The screen, the stage and the picture in it, now (see zoom.ts). */
  const frame = (): Frame => {
    const fs = fsRef.current;
    const st = stageRef.current;
    if (!fs || !st) return { W: 0, H: 0, ox: 0, oy: 0, pic: { x: 0, y: 0, w: 0, h: 0 } };
    const stage = { x: st.offsetLeft, y: st.offsetTop, w: st.offsetWidth, h: st.offsetHeight };
    const v = st.querySelector('video');
    const cover = cam.type === 'v380' && lensNow.current !== 'both'; // Top / Bottom crop to fill
    return {
      W: fs.clientWidth,
      H: fs.clientHeight,
      ox: stage.x,
      oy: stage.y,
      pic: pictureIn(stage, v?.videoWidth ?? 0, v?.videoHeight ?? 0, cover ? 'cover' : 'contain'),
    };
  };
  /** A pointer's position on the full-screen view. */
  const at = (e: { clientX: number; clientY: number }) => {
    const r = fsRef.current?.getBoundingClientRect();
    return { x: e.clientX - (r?.left ?? 0), y: e.clientY - (r?.top ?? 0) };
  };
  const zoomTo = (s: number, x?: number, y?: number) => {
    const f = frame();
    setZoom(zoomAt(zoomNow.current, s, x ?? f.W / 2, y ?? f.H / 2, f));
  };
  const step = (dir: 1 | -1) => {
    const s = zoomNow.current.s;
    const next = dir > 0 ? ZOOM_STEPS.find((z) => z > s + 0.01) : [...ZOOM_STEPS].reverse().find((z) => z < s - 0.01);
    zoomTo(next ?? (dir > 0 ? MAX_ZOOM : 1));
  };
  const stepRef = useRef(step);
  stepRef.current = step;
  const panBy = (dx: number, dy: number) => setZoom(pan(zoomNow.current, dx, dy, frame()));
  const panRef = useRef(panBy);
  panRef.current = panBy;

  // Another lens shows another picture: start again at 100%.
  useEffect(() => setZoom(NO_ZOOM), [lens]);
  // The screen turned or resized: keep the picture inside its edges.
  useEffect(() => {
    const onResize = () => setZoom(pan(zoomNow.current, 0, 0, frame()));
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  const back = useRef<HTMLButtonElement>(null);
  // Grid keys FullScreen by camera, so each step starts a fresh wait.
  const [settled, setSettled] = useState(false);

  useEffect(() => {
    // the tapped tile sits in the hidden grid: don't leave focus there
    back.current?.focus({ preventScroll: true });
    const id = setTimeout(() => setSettled(true), SETTLE_MS);
    return () => clearTimeout(id);
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return; // browser shortcuts
      if (e.shiftKey && e.key !== '+' && e.key !== '_') return; // + is Shift+= on many keyboards
      // the volume slider's own arrow keys; Esc still closes
      if (e.target instanceof HTMLInputElement && e.key !== 'Escape') return;
      const zoomed = zoomNow.current.s > 1;
      if (zoomed && e.key.startsWith('Arrow')) {
        // a zoomed picture: the arrows move it (held keys keep moving)
        const f = fsRef.current;
        const dx = (f?.clientWidth ?? 0) * KEY_PAN;
        const dy = (f?.clientHeight ?? 0) * KEY_PAN;
        const moves: Record<string, [number, number]> = { ArrowRight: [-dx, 0], ArrowLeft: [dx, 0], ArrowDown: [0, -dy], ArrowUp: [0, dy] };
        const by = moves[e.key];
        if (by) {
          panRef.current(by[0], by[1]);
          e.preventDefault();
        }
        return;
      }
      if (e.key === '+' || e.key === '=' || e.key === '-' || e.key === '_') {
        stepRef.current(e.key === '+' || e.key === '=' ? 1 : -1);
        e.preventDefault();
        return;
      }
      if (e.key === 'Escape' && zoomed) {
        setZoom(NO_ZOOM); // Esc zooms out first, the next one closes
        e.preventDefault();
        return;
      }
      const arrow = e.key === 'ArrowRight' || e.key === 'ArrowLeft';
      if (arrow && e.repeat) {
        e.preventDefault(); // a held key steps once, not ~30 cameras a second
        return;
      }
      if (e.key === 'ArrowRight') cb.current.onStep(1);
      else if (e.key === 'ArrowLeft') cb.current.onStep(-1);
      else if (e.key === 'Escape') cb.current.onClose();
      else return;
      e.preventDefault();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const idle = useIdle(); // the lens and sound controls fade after 10 s without the mouse
  // phones: the top bar is narrow and the camera stamps the time on the video, so no clock
  const phone = useMedia(PHONE);
  const full = useFullScreen();
  const down = (e: PointerEvent) => {
    // A press on a control is its own, not a drag: capturing it would send
    // the click to this view instead of the button (Chrome, with a mouse).
    if ((e.target as Element | null)?.closest?.('button, input, select, a, label')) return;
    const p = at(e);
    fingers.current.set(e.pointerId, p);
    if (fingers.current.size === 2) {
      // a second finger: ready to pinch (the first finger's drag stays until they move)
      const [a, b] = [...fingers.current.values()];
      pinch.current = { d: Math.hypot(a.x - b.x, a.y - b.y) || 1, mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2, v: zoomNow.current };
      return;
    }
    if (e.isPrimary === false) return; // a second finger
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, lx: p.x, ly: p.y, pan: zoomNow.current.s > 1 };
    // keep getting this pointer's moves and release past the window's edge
    try {
      fsRef.current?.setPointerCapture?.(e.pointerId);
    } catch {
      // not a live pointer (synthetic events)
    }
  };
  const move = (e: PointerEvent) => {
    if (!fingers.current.has(e.pointerId)) return;
    const p = at(e);
    fingers.current.set(e.pointerId, p);
    const pz = pinch.current;
    if (pz && fingers.current.size >= 2) {
      const [a, b] = [...fingers.current.values()];
      const d = Math.hypot(a.x - b.x, a.y - b.y);
      const mx = (a.x + b.x) / 2;
      const my = (a.y + b.y) / 2;
      const f = frame();
      setGesture(true);
      setZoom(pan(zoomAt(pz.v, (pz.v.s * d) / pz.d, pz.mx, pz.my, f), mx - pz.mx, my - pz.my, f));
      drag.current = null; // a pinch, not a swipe or a tap
      lastTap.current = null;
      return;
    }
    const d = drag.current;
    if (!d || d.id !== e.pointerId || !d.pan) return;
    setGesture(true);
    panBy(p.x - d.lx, p.y - d.ly);
    d.lx = p.x;
    d.ly = p.y;
  };
  const up = (e: PointerEvent) => {
    fingers.current.delete(e.pointerId);
    if (fingers.current.size < 2) pinch.current = null;
    if (fingers.current.size === 0) setGesture(false);
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return; // another finger: keep this drag
    drag.current = null;
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (Math.abs(dx) < TAP_PX && Math.abs(dy) < TAP_PX) {
      tapped(at(e));
      return;
    }
    lastTap.current = null;
    if (d.pan) {
      const p = at(e);
      panBy(p.x - d.lx, p.y - d.ly); // the last bit of the drag
      return; // a zoomed picture moved, no camera step
    }
    if (Math.abs(dx) > SWIPE_PX && Math.abs(dx) > Math.abs(dy)) onStep(dx < 0 ? 1 : -1);
  };
  /** A tap: the second of a quick pair zooms to 200% there, or back to 100%. */
  const tapped = (p: { x: number; y: number }) => {
    const now = Date.now();
    const t = lastTap.current;
    if (t && now - t.t <= DOUBLE_TAP_MS && Math.hypot(p.x - t.x, p.y - t.y) < TAP_PX * 3) {
      lastTap.current = null;
      if (zoomNow.current.s > 1) setZoom(NO_ZOOM);
      else zoomTo(DOUBLE_TAP_ZOOM, p.x, p.y);
      return;
    }
    lastTap.current = { t: now, ...p };
  };
  const cancel = (e: PointerEvent) => {
    fingers.current.delete(e.pointerId);
    pinch.current = null;
    drag.current = null;
    if (fingers.current.size === 0) setGesture(false);
  };
  const wheel = (e: WheelEvent) => {
    e.preventDefault();
    const p = at(e);
    // a trackpad pinch comes as a wheel with ctrlKey and small steps
    const k = e.ctrlKey ? 0.01 : 0.002;
    zoomTo(zoomNow.current.s * Math.exp(-e.deltaY * k), p.x, p.y);
  };
  const zoomed = zoom.s > 1;
  const steps = around && around.total > 1 ? around : null;
  const stop = { onPointerDown: (e: Event) => e.stopPropagation(), onPointerUp: (e: Event) => e.stopPropagation() };

  return (
    <div
      class={`fs ${cam.type} lens-${cam.type === 'v380' ? lens : 'both'}${idle ? ' idle' : ''}${zoomed ? ' zoomed' : ''}${gesture ? ' gesture' : ''}${audio ? ' has-sound' : ''}`}
      ref={fsRef}
      onPointerDown={down}
      onPointerMove={move}
      onPointerUp={up}
      onPointerCancel={cancel}
      onWheel={wheel}
    >
      <div
        class="stage"
        ref={stageRef}
        style={{ transform: zoomed ? `translate(${zoom.x}px, ${zoom.y}px) scale(${zoom.s})` : '' }}
      >
        {run && settled && (
          <Player {...player} audio={!noSound} muted={noSound || !sound.on} volume={sound.volume} onAutoMuted={() => sound.setOn(false)} />
        )}
      </div>
      <header class="fs-bar">
        <button type="button" class="back" ref={back} aria-label="Back to cameras" onClick={onClose}>
          ‹
        </button>
        <span class="label">{cam.label}</span>
        {steps && (
          <span class="fs-count" aria-label={`Camera ${steps.place} of ${steps.total}`}>
            {steps.place} / {steps.total}
          </span>
        )}
        {!phone && <Clock />}
        <span class={`pill ${status.kind}`}>{status.text}</span>
        {canFullScreen() && (
          <button
            type="button"
            class="fs-full"
            aria-label={full ? 'Exit full screen' : 'Full screen'}
            aria-pressed={full}
            title={full ? 'Exit full screen' : 'Full screen'}
            onClick={() => (full ? exitFullScreen() : enterFullScreen())}
          >
            <FullIcon out={full} />
          </button>
        )}
      </header>
      {error && <p class="detail">{error}</p>}
      {steps && (
        <>
          <button type="button" class="fs-step prev" aria-label={`Previous camera: ${steps.prev}`} title={`Previous camera: ${steps.prev}`} onClick={() => onStep(-1)} {...stop}>
            <Chevron d="M15 5l-7 7 7 7" />
          </button>
          <button type="button" class="fs-step next" aria-label={`Next camera: ${steps.next}`} title={`Next camera: ${steps.next}`} onClick={() => onStep(1)} {...stop}>
            <Chevron d="M9 5l7 7-7 7" />
          </button>
        </>
      )}
      <div class="fs-zoom" role="group" aria-label="Zoom" {...stop}>
        <button type="button" aria-label="Zoom out" disabled={!zoomed} onClick={() => step(-1)}>
          <span aria-hidden="true">−</span>
        </button>
        <button
          type="button"
          class="zoom-level"
          aria-label={`Zoom ${Math.round(zoom.s * 100)}%${zoomed ? ', back to 100%' : ''}`}
          onClick={() => setZoom(NO_ZOOM)}
        >
          {Math.round(zoom.s * 100)}%
        </button>
        <button type="button" aria-label="Zoom in" disabled={zoom.s >= MAX_ZOOM} onClick={() => step(1)}>
          <span aria-hidden="true">+</span>
        </button>
      </div>
      {cam.type === 'v380' && (
        <div class="lens" role="group" aria-label="Lens">
          {LENSES.map(([l, text]) => (
            <button
              type="button"
              key={l}
              aria-pressed={lens === l}
              onClick={() => setLens(l)}
            >
              {text}
            </button>
          ))}
        </div>
      )}
      {audio && (
        // A drag here moves the slider; it must not swipe to another camera.
        <div
          class="fs-sound"
          onPointerDown={(e) => e.stopPropagation()}
          onPointerUp={(e) => e.stopPropagation()}
        >
          <SoundButton label={cam.label} on={sound.on} onToggle={() => sound.setOn(!sound.on)} />
          {canSetVolume() && (
            <input
              type="range"
              min="0"
              max="1"
              step="0.05"
              aria-label="Volume"
              value={sound.on ? sound.volume : 0}
              onInput={(e) => {
                const v = Number((e.target as HTMLInputElement).value);
                if (v > 0) sound.setVolume(v);
                sound.setOn(v > 0);
              }}
            />
          )}
        </div>
      )}
    </div>
  );
}

/** Four corners pointing out (fill the screen) or in (leave it). */
function FullIcon({ out }: { out: boolean }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d={out ? 'M9 4v5H4M20 9h-5V4M15 20v-5h5M4 15h5v5' : 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5'} />
    </svg>
  );
}

function Chevron({ d }: { d: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" width="32" height="32" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
      <path d={d} />
    </svg>
  );
}
