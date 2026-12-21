// One camera in the grid: label, status pill, and a Player while the status
// allows the stream to run (status.wantsPlayer, ruling R11). A V380 tile also
// has the Top / Bottom / Both lens toggle, shared with full screen (lens.ts);
// a tile whose stream has audio (Tapo) has a speaker button (sound.ts). Both
// show on hover or focus (always on touch screens, styles.css .hover-ctl).
import { useEffect, useRef, useState } from 'preact/hooks';
import type { Camera } from '../api';
import { LENSES, useLens } from '../lens';
import { useSound } from '../sound';
import { tileStatus, wantsPlayer, type TileStatus } from '../status';
import { Player, type PlayerProps } from './Player';
import { SoundButton } from './SoundButton';

/** The public page's viewer cap refused the stream (it retries by itself). */
export const BUSY: TileStatus = { kind: 'busy', text: 'Too many viewers – try again shortly' };

export type StreamView = {
  status: TileStatus;
  /** Whether a Player may run (status.wantsPlayer). */
  run: boolean;
  /** The last go2rtc error frame, while the status is "Stream error". */
  error?: string;
  /** The running stream has an audio track this browser can play. */
  audio: boolean;
  /** Props for the Player, when run is true. */
  player: PlayerProps;
};

/**
 * Status and Player wiring for one stream of a camera, shared by the grid
 * tile (cam.grid) and the full-screen view (cam.full).
 */
export function useStreamView(
  cam: Camera,
  stream: string,
  playable: boolean,
  now: number, // ms, ticks every second
  fetchedAt: number, // ms, when cam was fetched (cam.wait counts from here)
  onRefused: () => void,
  busy = false, // public page: the viewer cap refused this stream
  paused = false, // no player (the grid, hidden under full screen)
): StreamView {
  const [playing, setPlaying] = useState(false);
  const since = useRef(0); // ms: player (re)started or stalled
  const ran = useRef(false);
  const [error, setError] = useState<string>();
  const [audio, setAudio] = useState(false);

  const waitLeft = Math.max(0, Math.ceil(cam.wait - (now - fetchedAt) / 1000));
  const shown = { ...cam, wait: waitLeft };
  // Whether the player runs doesn't depend on the no-video time (novideo and
  // connecting both run), so decide that first and restart the clock when a
  // player comes back (from busy, offline…), before computing the status.
  const run = !paused && wantsPlayer(tileStatus(shown, playable, playing, 0, error), playable);
  if (run && !ran.current) since.current = Date.now();
  ran.current = run;
  const secondsWithoutVideo = playing ? 0 : Math.max(0, (now - since.current) / 1000);
  const status = busy && !playing ? BUSY : tileStatus(shown, playable, playing, secondsWithoutVideo, error);

  useEffect(() => {
    if (!run) {
      setPlaying(false);
      setError(undefined);
      setAudio(false);
    }
  }, [run]);

  return {
    status,
    run,
    error: status.kind === 'error' ? error : undefined,
    audio: run && audio,
    player: {
      stream,
      holdUntil: cam.wait > 0 ? fetchedAt + cam.wait * 1000 : undefined,
      onStart: () => {
        since.current = Date.now();
      },
      onPlaying: () => {
        setPlaying(true);
        setError(undefined);
      },
      onWaiting: () => {
        since.current = Date.now();
        setPlaying(false);
      },
      onError: setError,
      onRefused,
      onAudio: setAudio,
    },
  };
}

export type TileProps = {
  cam: Camera;
  /** Whether this browser can play cam.codec (codecs.canPlay). */
  playable: boolean;
  now: number; // ms, ticks every second
  fetchedAt: number; // ms, when cam was fetched (cam.wait counts from here)
  onLive: (id: string, live: boolean) => void;
  onRefused: () => void;
  /** Tap: open this camera full screen. */
  onOpen?: (id: string) => void;
  /**
   * No player: the grid is hidden under full screen. It stops at once, so full
   * screen gets the browser's decoders (a TV has only a few) and the camera's
   * sound never plays twice; it reconnects when the grid shows again.
   */
  paused?: boolean;
  /** The public page's viewer cap refused this stream. */
  busy?: boolean;
  /** No sound button, always muted, video only (/public and /minimal: no sound there). */
  noSound?: boolean;
  /** Never plays: /minimal, for a TV that decodes one video at a time. */
  still?: boolean;
};

export function Tile({ cam, playable, now, fetchedAt, onLive, onRefused, onOpen, paused, busy, noSound, still }: TileProps) {
  const view = useStreamView(cam, cam.grid, playable, now, fetchedAt, onRefused, busy, paused || still);
  const { run, error, player } = view;
  // A still tile whose camera could play invites a tap; one that can't
  // (offline, asleep, busy…) says why, as a playing tile would.
  const invite = still && wantsPlayer(view.status, playable);
  const status: TileStatus = invite ? { kind: 'select', text: 'Select to view' } : view.status;
  const audio = view.audio && !noSound;
  const [lens, setLens] = useLens(cam.id, cam.lens ?? 'both');
  const sound = useSound(cam.id);
  const v380 = cam.type === 'v380';

  useEffect(() => onLive(cam.id, status.kind === 'live'), [cam.id, status.kind]);
  useEffect(() => () => onLive(cam.id, false), [cam.id]);

  const open = onOpen && (() => onOpen(cam.id));
  return (
    <figure
      class={`tile ${cam.type}${v380 ? ` lens-${lens}` : ''}`}
      data-cam={cam.id}
      role={open ? 'button' : undefined}
      tabIndex={open ? 0 : undefined}
      onClick={open}
      onKeyDown={open && ((e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          open();
        }
      })}
    >
      {run && (
        <Player {...player} audio={!noSound} muted={noSound || !sound.on} volume={sound.volume} onAutoMuted={() => sound.setOn(false)} />
      )}
      {invite && <span class="play" aria-hidden="true">▶</span>}
      <figcaption>
        <span class="label">{cam.label}</span>
        <span class={`pill ${status.kind}`}>{status.text}</span>
      </figcaption>
      {error && <p class="detail">{error}</p>}
      {(v380 || audio) && (
        // Taps and keys here choose a lens or the sound; they must not open full screen.
        <div class="ctl" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
          {v380 && (
            <div class="lens hover-ctl" role="group" aria-label="Lens">
              {LENSES.map(([l, text]) => (
                <button type="button" key={l} aria-pressed={lens === l} onClick={() => setLens(l)}>
                  {text}
                </button>
              ))}
            </div>
          )}
          {audio && (
            <SoundButton class="hover-ctl" label={cam.label} on={sound.on} onToggle={() => sound.setOn(!sound.on)} />
          )}
        </div>
      )}
    </figure>
  );
}
