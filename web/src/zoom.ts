// Full-screen zoom: the stage (the video's box) is drawn with
// transform: translate(x, y) scale(s), origin at its top-left corner. These
// functions keep that view sensible: 100% to 400%, zooming around a point
// (the finger, the pointer, the screen centre), and never past the
// picture's edge, so no black shows where there is more picture to see.

/** A rectangle in screen (viewport) px. */
export type Rect = { x: number; y: number; w: number; h: number };
/** Scale and offset of the stage, in px. */
export type View = { s: number; x: number; y: number };
/**
 * The screen size (W × H), the stage's top-left corner at 100% (the
 * transform's origin, ox/oy) and the picture's rectangle at 100% (inside the
 * stage: letterboxed, or the whole stage).
 */
export type Frame = { W: number; H: number; ox: number; oy: number; pic: Rect };

export const NO_ZOOM: View = { s: 1, x: 0, y: 0 };
export const MIN_ZOOM = 1;
export const MAX_ZOOM = 4;
/** Double tap or double click: 200%, as in the Tapo app. */
export const DOUBLE_TAP_ZOOM = 2;

/** The picture inside the stage: object-fit contain letterboxes it, cover fills the stage. */
export function pictureIn(stage: Rect, videoW: number, videoH: number, fit: 'contain' | 'cover'): Rect {
  if (fit === 'cover' || !videoW || !videoH) return stage;
  const k = Math.min(stage.w / videoW, stage.h / videoH);
  const w = videoW * k;
  const h = videoH * k;
  return { x: stage.x + (stage.w - w) / 2, y: stage.y + (stage.h - h) / 2, w, h };
}

/** One axis: the offset that keeps the picture over the screen (or centred when it is smaller). */
function fit(t: number, s: number, screen: number, origin: number, picStart: number, picLen: number): number {
  const at = s * (picStart - origin); // the picture's start inside the scaled stage
  if (s * picLen <= screen) return (screen - s * picLen) / 2 - origin - at;
  const min = screen - origin - at - s * picLen; // picture's far edge at the screen's far edge
  const max = -origin - at; // picture's near edge at the screen's near edge
  return Math.min(max, Math.max(min, t)) + 0; // + 0: no -0
}

/** The view moved back inside the picture, at 100% to 400%. */
export function clampView(v: View, f: Frame): View {
  const s = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, v.s));
  if (s === 1) return NO_ZOOM;
  return { s, x: fit(v.x, s, f.W, f.ox, f.pic.x, f.pic.w), y: fit(v.y, s, f.H, f.oy, f.pic.y, f.pic.h) };
}

/** Zoom to s2 keeping the picture point under (px, py) where it is. */
export function zoomAt(v: View, s2: number, px: number, py: number, f: Frame): View {
  const s = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, s2));
  const u = (px - f.ox - v.x) / v.s; // stage point under the finger
  const w = (py - f.oy - v.y) / v.s;
  return clampView({ s, x: px - f.ox - u * s, y: py - f.oy - w * s }, f);
}

/** Move the zoomed picture by (dx, dy) screen px. */
export function pan(v: View, dx: number, dy: number, f: Frame): View {
  return clampView({ s: v.s, x: v.x + dx, y: v.y + dy }, f);
}
