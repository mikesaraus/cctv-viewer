// What a camera tile shows, and whether it may run a Player.
import type { Camera } from './api';

export type TileKind =
  | 'live' | 'connecting' | 'reconnecting' | 'offline' | 'asleep' | 'busy' | 'rejected'
  | 'waiting' | 'unsupported' | 'novideo' | 'error'
  | 'select'; // /minimal: a still tile whose camera can be viewed

export type TileStatus = { kind: TileKind; text: string };

/**
 * Whether a go2rtc error frame is transient (ruling R24): go2rtc is
 * reconnecting the camera by itself ("mse: streams: producer reconnecting",
 * the prefix may vary), and the gateway is dropping the stream's viewers so
 * that reconnects go through its login budget. The player tries again under
 * the usual 20 s floor, without the 60 s error hold.
 */
export function isTransientError(detail: string): boolean {
  return detail.includes('producer reconnecting');
}

/** Seconds without playback before a tile says "No video". */
export const NO_VIDEO_AFTER = 20;

/**
 * Precedence, top to bottom: login rejected, offline (a V380: asleep), V380 busy, live
 * (ruling R20: a playing stream outranks the camera's budget wait), waiting
 * for the login budget, codec unsupported, stream error, no video,
 * connecting (or reconnecting, same rank, after a transient error frame).
 * streamError is the last go2rtc error frame of the tile's player.
 */
export function tileStatus(
  cam: Camera,
  playable: boolean,
  playing: boolean,
  secondsWithoutVideo: number,
  streamError?: string,
): TileStatus {
  if (cam.state === 'login_rejected') return { kind: 'rejected', text: 'Login rejected – check the password in Settings, or restart the camera in its app' };
  // A battery V380 in power-saving mode sleeps and then answers no
  // connection; only its phone app (through the V380 cloud) wakes it.
  if (cam.reach === 'offline' && cam.type === 'v380') return { kind: 'asleep', text: 'Asleep – open it in the V380 app to wake it' };
  if (cam.reach === 'offline') return { kind: 'offline', text: 'Offline' };
  if (cam.type === 'v380' && cam.reach === 'refused') return { kind: 'busy', text: 'Busy (phone app open?)' };
  if (playing) return { kind: 'live', text: 'Live' };
  if (cam.wait > 0) return { kind: 'waiting', text: `Waiting ${Math.ceil(cam.wait)} s` };
  if (!playable) return { kind: 'unsupported', text: `This browser can't play ${cam.codec === 'h265' ? 'H.265' : 'H.264'}` };
  const reconnecting = streamError !== undefined && isTransientError(streamError);
  if (streamError && !reconnecting) return { kind: 'error', text: 'Stream error' };
  if (secondsWithoutVideo >= NO_VIDEO_AFTER) return { kind: 'novideo', text: 'No video' };
  if (reconnecting) return { kind: 'reconnecting', text: 'Reconnecting…' };
  return { kind: 'connecting', text: 'Connecting…' };
}

const RUNS: ReadonlySet<TileKind> = new Set(['live', 'connecting', 'reconnecting', 'novideo', 'waiting', 'error']);

/**
 * Whether the tile may hold a Player. Ruling R11: never for a codec the
 * browser can't play, whatever the status says, because go2rtc logs in to the
 * camera (and starts the V380 decoder) before it learns the browser can't
 * take the stream. A Player kept while "waiting" or after an error makes no
 * attempt before its hold time (see Player).
 */
export function wantsPlayer(status: TileStatus, playable: boolean): boolean {
  return playable && RUNS.has(status.kind);
}

/** Hides URL credentials (`://user:pass@` -> `://***@`). */
export function maskSecrets(s: string): string {
  return s.replace(/:\/\/[^\s/]*@/g, '://***@');
}
