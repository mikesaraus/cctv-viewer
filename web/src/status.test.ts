import { describe, expect, it } from 'vitest';
import type { Camera } from './api';
import { isTransientError, maskSecrets, tileStatus, wantsPlayer, type TileKind } from './status';

const cam = (over: Partial<Camera> = {}): Camera => ({
  id: 'tc70', label: 'TC70', type: 'tapo', codec: 'h264', grid: 'tc70', full: 'tc70',
  reach: 'online', state: 'ok', wait: 0, ...over,
});

describe('tileStatus precedence', () => {
  it('login rejected beats everything', () => {
    expect(tileStatus(cam({ state: 'login_rejected', reach: 'offline', wait: 600 }), false, true, 99))
      .toEqual({ kind: 'rejected', text: 'Login rejected – check the password in Settings, or restart the camera in its app' });
  });

  it('offline', () => {
    expect(tileStatus(cam({ reach: 'offline', wait: 5 }), false, true, 99))
      .toEqual({ kind: 'offline', text: 'Offline' });
  });

  it('v380 offline is asleep (battery V380s sleep; the phone app wakes them)', () => {
    expect(tileStatus(cam({ type: 'v380', codec: 'h265', reach: 'offline', wait: 5 }), true, true, 99))
      .toEqual({ kind: 'asleep', text: 'Asleep – open it in the V380 app to wake it' });
    expect(wantsPlayer(tileStatus(cam({ type: 'v380', codec: 'h265', reach: 'offline' }), true, false, 0), true)).toBe(false);
  });

  it('v380 refused is busy', () => {
    expect(tileStatus(cam({ type: 'v380', codec: 'h265', reach: 'refused', wait: 5 }), false, true, 99))
      .toEqual({ kind: 'busy', text: 'Busy (phone app open?)' });
  });

  it('waiting shows the seconds left', () => {
    expect(tileStatus(cam({ wait: 12 }), false, false, 99))
      .toEqual({ kind: 'waiting', text: 'Waiting 12 s' });
  });

  it('unsupported codec', () => {
    expect(tileStatus(cam({ type: 'v380', codec: 'h265' }), false, false, 99))
      .toEqual({ kind: 'unsupported', text: "This browser can't play H.265" });
  });

  it('a stream error beats no video', () => {
    expect(tileStatus(cam(), true, false, 99, 'streams: dial tcp: i/o timeout'))
      .toEqual({ kind: 'error', text: 'Stream error' });
  });

  it('no video after 20 s without playback', () => {
    expect(tileStatus(cam(), true, false, 20)).toEqual({ kind: 'novideo', text: 'No video' });
    expect(tileStatus(cam(), true, false, 19.9)).toEqual({ kind: 'connecting', text: 'Connecting…' });
  });

  it('live', () => {
    expect(tileStatus(cam(), true, true, 0)).toEqual({ kind: 'live', text: 'Live' });
  });

  it('playing ranks above waiting (ruling R20)', () => {
    expect(tileStatus(cam({ wait: 12 }), true, true, 0)).toEqual({ kind: 'live', text: 'Live' });
    expect(tileStatus(cam({ wait: 12 }), true, true, 0, 'old error').kind).toBe('live');
  });

  it('playing stays below rejected, offline and busy', () => {
    expect(tileStatus(cam({ state: 'login_rejected' }), true, true, 0).kind).toBe('rejected');
    expect(tileStatus(cam({ reach: 'offline' }), true, true, 0).kind).toBe('offline');
    expect(tileStatus(cam({ type: 'v380', codec: 'h265', reach: 'refused' }), true, true, 0).kind).toBe('busy');
  });

  // Ruling R24: go2rtc is reconnecting the camera by itself; not a stream error.
  const reconnecting = 'mse: streams: producer reconnecting';

  it('producer reconnecting shows Reconnecting…, not a stream error', () => {
    expect(tileStatus(cam(), true, false, 0, reconnecting)).toEqual({ kind: 'reconnecting', text: 'Reconnecting…' });
    expect(tileStatus(cam(), true, false, 3, 'streams: producer reconnecting').kind).toBe('reconnecting');
  });

  it('reconnecting ranks like connecting', () => {
    expect(tileStatus(cam(), true, false, 20, reconnecting).kind).toBe('novideo');
    expect(tileStatus(cam({ wait: 12 }), true, false, 0, reconnecting).kind).toBe('waiting');
    expect(tileStatus(cam(), true, true, 0, reconnecting).kind).toBe('live');
    expect(tileStatus(cam({ reach: 'offline' }), true, false, 0, reconnecting).kind).toBe('offline');
    expect(tileStatus(cam({ type: 'v380', codec: 'h265' }), false, false, 0, reconnecting).kind).toBe('unsupported');
  });

  it('connecting otherwise', () => {
    expect(tileStatus(cam(), true, false, 0)).toEqual({ kind: 'connecting', text: 'Connecting…' });
    expect(tileStatus(cam({ reach: 'unknown' }), true, false, 3).kind).toBe('connecting');
    // only a V380 is "busy" when its port is refused
    expect(tileStatus(cam({ reach: 'refused' }), true, false, 3).kind).toBe('connecting');
  });
});

describe('wantsPlayer (ruling R11)', () => {
  const all: TileKind[] = ['live', 'connecting', 'reconnecting', 'offline', 'busy', 'rejected', 'waiting', 'unsupported', 'novideo', 'error'];

  it('never creates a Player for a codec the browser cannot play', () => {
    const cams = [
      cam({ type: 'v380', codec: 'h265' }),
      cam({ type: 'v380', codec: 'h265', wait: 12 }),
      cam({ type: 'v380', codec: 'h265', reach: 'unknown' }),
    ];
    for (const c of cams) {
      for (const playing of [false, true]) {
        for (const secs of [0, 30]) {
          for (const err of [undefined, 'x']) {
            expect(wantsPlayer(tileStatus(c, false, playing, secs, err), false)).toBe(false);
          }
        }
      }
    }
    for (const kind of all) expect(wantsPlayer({ kind, text: '' }, false)).toBe(false);
  });

  it('creates a Player only while the stream may run', () => {
    const yes = all.filter((kind) => wantsPlayer({ kind, text: '' }, true));
    expect(yes.sort()).toEqual(['connecting', 'error', 'live', 'novideo', 'reconnecting', 'waiting']);
  });
});

describe('isTransientError', () => {
  it('matches go2rtc\'s producer reconnecting, whatever the prefix', () => {
    expect(isTransientError('mse: streams: producer reconnecting')).toBe(true);
    expect(isTransientError('streams: producer reconnecting')).toBe(true);
    expect(isTransientError('mse: streams: wrong user/pass')).toBe(false);
    expect(isTransientError('mse: streams: i/o timeout')).toBe(false);
  });
});

describe('maskSecrets', () => {
  it('hides credentials in URLs', () => {
    expect(maskSecrets('streams: rtsp://user:pa:ss@10.0.0.1:554/stream2 failed'))
      .toBe('streams: rtsp://***@10.0.0.1:554/stream2 failed');
    expect(maskSecrets('rtsp://u:p@ss@host/x and tcp://a:b@c')).toBe('rtsp://***@host/x and tcp://***@c');
    expect(maskSecrets('no url here')).toBe('no url here');
  });
});
