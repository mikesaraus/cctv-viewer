import { describe, expect, it } from 'vitest';
import { DOUBLE_TAP_ZOOM, MAX_ZOOM, NO_ZOOM, clampView, pan, pictureIn, zoomAt, type Frame } from './zoom';

// A 1000×500 screen; the stage and the picture fill it.
const full: Frame = { W: 1000, H: 500, ox: 0, oy: 0, pic: { x: 0, y: 0, w: 1000, h: 500 } };
// A phone in portrait: 400×800 screen, the 16:9 stage (400×225) in the middle.
const phone: Frame = { W: 400, H: 800, ox: 0, oy: 287.5, pic: { x: 0, y: 287.5, w: 400, h: 225 } };

describe('zoom', () => {
  it('defaults: 200% on double tap, 100% to 400%', () => {
    expect(DOUBLE_TAP_ZOOM).toBe(2);
    expect(MAX_ZOOM).toBe(4);
    expect(NO_ZOOM).toEqual({ s: 1, x: 0, y: 0 });
  });

  it('zooms around the point tapped: that point stays under the finger', () => {
    const v = zoomAt(NO_ZOOM, 2, 250, 125, full);
    expect(v).toEqual({ s: 2, x: -250, y: -125 });
    // the picture point under (250,125) before is still there: (250 - x) / s = 250
    expect((250 - v.x) / v.s).toBe(250);
  });

  it('never shows past the picture edge: zooming out from a corner pulls the picture back in', () => {
    const corner = { s: 4, x: -3000, y: -1500 }; // 400%, bottom-right corner
    expect(zoomAt(corner, 2, 0, 0, full)).toEqual({ s: 2, x: -1000, y: -500 });
  });

  it('keeps zoom between 100% and 400%', () => {
    expect(zoomAt(NO_ZOOM, 9, 500, 250, full).s).toBe(4);
    expect(zoomAt({ s: 2, x: -500, y: -250 }, 0.3, 500, 250, full)).toEqual(NO_ZOOM);
  });

  it('pans while zoomed, stopping at the edges', () => {
    const v = { s: 2, x: -500, y: -250 };
    expect(pan(v, 100, -40, full)).toEqual({ s: 2, x: -400, y: -290 });
    expect(pan(v, 9999, 9999, full)).toEqual({ s: 2, x: 0, y: 0 });
    expect(pan(v, -9999, -9999, full)).toEqual({ s: 2, x: -1000, y: -500 });
    expect(pan(NO_ZOOM, 50, 50, full)).toEqual(NO_ZOOM); // nothing to move at 100%
  });

  it('a picture smaller than the screen stays centred on that side (phone in portrait)', () => {
    // at 200% the picture is 800×450: wider than the screen, still shorter
    const v = zoomAt(NO_ZOOM, 2, 200, 400, phone);
    expect(v.s).toBe(2);
    expect(v.x).toBe(-200); // the tapped middle stays in the middle
    // vertically centred: picture top = oy + y + s*(pic.y - oy) = (800 - 450) / 2
    expect(phone.oy + v.y + v.s * (phone.pic.y - phone.oy)).toBe(175);
    expect(pan(v, 0, 300, phone)).toEqual(v); // nothing to move up or down
  });

  it('finds the picture inside the stage: letterboxed (contain) or filling it (cover)', () => {
    const stage = { x: 100, y: 0, w: 800, h: 450 };
    // a V380 1920×2160 (two lenses stacked) in a 16:9 stage: 400 wide, centred
    expect(pictureIn(stage, 1920, 2160, 'contain')).toEqual({ x: 300, y: 0, w: 400, h: 450 });
    expect(pictureIn(stage, 1920, 1080, 'contain')).toEqual(stage);
    expect(pictureIn(stage, 1920, 2160, 'cover')).toEqual(stage); // lens Top or Bottom
    expect(pictureIn(stage, 0, 0, 'contain')).toEqual(stage); // size not known yet
  });

  it('re-fits a view after the screen changed size (rotation)', () => {
    const v = { s: 2, x: -1000, y: -500 };
    const smaller: Frame = { W: 600, H: 300, ox: 0, oy: 0, pic: { x: 0, y: 0, w: 600, h: 300 } };
    expect(clampView(v, smaller)).toEqual({ s: 2, x: -600, y: -300 });
  });
});
