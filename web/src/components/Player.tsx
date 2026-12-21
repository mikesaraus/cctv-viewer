// <Player>: go2rtc's vendored video-rtc element, wrapped so that it is gentle
// with camera logins.
//
// What the vendored VideoRTC does on its own (go2rtc v1.11.0):
// - reconnects from onclose after RECONNECT_TIMEOUT (15 s) measured from the
//   start of the previous attempt;
// - but connectedCallback (tab visible again, back on screen) and a failed
//   WebRTC peer connection call onconnect() at once, without that limit;
// - when WebRTC wins over MSE it closes the WebSocket itself (we use MSE
//   only, see the mode setting below);
// - ignores {"type":"error"} frames except "webrtc/offer" ones, so a stream
//   error followed by the gateway dropping the socket (close 1006) is just a
//   reconnect 15 s later.
// - its `src` setter connects at once, even for a player below the fold
//   (its own IntersectionObserver only disconnects it 5 s later), and a tab
//   becoming visible reconnects every player, on screen or not.
// CctvVideo adds: at most one attempt per stream every 20 s, whoever asks,
// unless the last attempt on that stream reached playing (ruling R21: a new
// player for a stream that was just live, grid <-> full screen, connects at
// once; the gateway's login budget and holder decide camera logins); a
// hold time (the camera's login-budget wait from /api/cameras, or 60 s after
// an error frame other than "producer reconnecting" (ruling R24), kept per
// stream so a remounted player honours it too)
// before the next attempt; no attempts while the tab is hidden or the player
// is off screen (our own IntersectionObserver replaces upstream's); emptying
// the <video> when it stops, so the browser frees its decoder; and events for
// the tile.
import { useEffect, useRef } from 'preact/hooks';
import { VideoRTC } from '../vendor/video-rtc.js';
import { hasAudio } from '../codecs';
import { streamPath } from '../streams';
import { isTransientError, maskSecrets } from '../status';

/**
 * No two attempts on one stream within this time, across players, unless the
 * earlier one reached playing (ruling R21). Equal to the gateway's login
 * budget gap (20 s per camera, cmd/cctv-viewer/main.go), so a retry is not
 * refused just for coming early. It also defers the vendored element's own
 * 15 s reconnect.
 */
export const MIN_ATTEMPT_INTERVAL = 20_000;
/** After go2rtc reports a stream error, wait this long before trying again. */
export const ERROR_HOLD = 60_000;

/** Share of the player that must be in the viewport for it to run. */
export const VISIBLE_THRESHOLD = 0.1;

// Per stream (ws URL), so they outlive a player: remounting must not reset them.
type Attempt = { at: number; played: boolean }; // at: ms
const lastAttempt = new Map<string, Attempt>();
const errorHolds = new Map<string, { until: number; detail: string }>(); // after an error frame

class CctvVideo extends VideoRTC {
  /** No attempt before this time (ms since epoch). */
  holdUntil = 0;
  /** In the viewport (always true without IntersectionObserver). */
  onScreen = !('IntersectionObserver' in window);
  private observer: IntersectionObserver | null = null;
  private lastError = '';
  private deferTID = 0;
  private idle = true; // stopped (or never started): the next start is fresh
  private errorWs: WebSocket | null = null;
  private opened = false;
  private attempt: Attempt | null = null; // this element's latest attempt

  onconnect(): boolean {
    if (!this.isConnected || !this.wsURL || this.ws || this.pc) return false;
    if (this.visibilityCheck && document.hidden) return false; // visibilitychange restarts it
    if (!this.onScreen) return false; // the observer restarts it
    const key = String(this.wsURL);
    const now = Date.now();
    const prev = lastAttempt.get(key);
    const at = Math.max(
      prev && !prev.played ? prev.at + MIN_ATTEMPT_INTERVAL : 0,
      this.holdUntil,
      errorHolds.get(key)?.until ?? 0,
    );
    if (now < at) {
      this.defer(at - now);
      return false;
    }
    this.attempt = { at: now, played: false };
    lastAttempt.set(key, this.attempt);
    this.errorWs = null;
    this.opened = false;
    const started = super.onconnect();
    if (started && this.idle) {
      this.idle = false;
      this.dispatchEvent(new Event('cctv-start'));
    }
    return started;
  }

  onopen(): string[] {
    this.opened = true;
    const modes = super.onopen();
    const ws = this.ws;
    this.onmessage!['cctv'] = (msg: { type?: string; value?: unknown }) => {
      if (msg.type === 'mse' && typeof msg.value === 'string') {
        this.dispatchEvent(new CustomEvent('cctv-audio', { detail: hasAudio(msg.value) }));
        return;
      }
      if (msg.type !== 'error') return;
      // The gateway drops the connection right after this frame; onclose
      // then sees it as this error, not as a plain disconnect.
      this.errorWs = ws;
      this.lastError = maskSecrets(String(msg.value ?? ''));
      this.dispatchEvent(new CustomEvent('cctv-error', { detail: this.lastError }));
    };
    return modes;
  }

  onclose(): boolean {
    if (this.ws && this.errorWs === this.ws && isTransientError(this.lastError)) {
      // Ruling R24: go2rtc was reconnecting the camera by itself. No error
      // hold, but this attempt counts as not played: the 20 s floor applies.
      if (this.attempt) this.attempt.played = false;
    } else if (this.ws && this.errorWs === this.ws) {
      errorHolds.set(String(this.wsURL), { until: Date.now() + ERROR_HOLD, detail: this.lastError });
    } else if (this.ws && !this.opened) {
      // Upgrade refused (login wait, login rejected, session gone…): the
      // browser can't see the HTTP status, the camera list can.
      this.dispatchEvent(new Event('cctv-refused'));
    }
    return super.onclose(); // its reconnect goes through onconnect above
  }

  oninit() {
    super.oninit(); // creates this.video; upstream's observer stays off (visibilityThreshold 0)
    this.video.addEventListener('playing', () => {
      if (this.attempt && this.ws) this.attempt.played = true;
    });
    if (!('IntersectionObserver' in window)) return;
    this.observer = new IntersectionObserver((entries) => {
      for (const e of entries) {
        const on = e.isIntersecting && e.intersectionRatio >= VISIBLE_THRESHOLD;
        if (on === this.onScreen) continue;
        this.onScreen = on;
        if (!on) this.disconnectedCallback(); // stops after DISCONNECT_TIMEOUT (5 s)
        else if (this.isConnected) this.connectedCallback(); // gated onconnect
      }
    }, { threshold: VISIBLE_THRESHOLD });
    this.observer.observe(this);
  }

  disconnectedCallback() {
    this.clearDefer();
    super.disconnectedCallback();
  }

  ondisconnect() {
    this.clearDefer();
    this.idle = true;
    super.ondisconnect();
    // Upstream only removes the src attribute, which leaves the <video> holding
    // its MediaSource and so a hardware decoder. A TV browser (Samsung Tizen)
    // has only a few: without load() every stop (off screen, full screen,
    // hidden tab) used one up until no tile could play.
    this.video?.load();
  }

  /** Ends the stream for good (the element is about to be removed). */
  stop() {
    this.observer?.disconnect();
    this.observer = null;
    this.wsURL = '';
    clearTimeout(this.reconnectTID);
    clearTimeout(this.disconnectTID);
    this.reconnectTID = 0;
    this.disconnectTID = 0;
    this.ondisconnect();
  }

  private defer(ms: number) {
    if (this.deferTID) return;
    this.deferTID = window.setTimeout(() => {
      this.deferTID = 0;
      this.onconnect();
    }, ms);
  }

  private clearDefer() {
    clearTimeout(this.deferTID);
    this.deferTID = 0;
  }
}

/** The stream's error hold, if one is running: a new player shows it too. */
export function activeStreamError(stream: string): string | undefined {
  const h = errorHolds.get(streamURL(stream));
  return h && h.until > Date.now() ? h.detail : undefined;
}

function streamURL(stream: string): string {
  // what video-rtc's src setter makes of our relative URL
  return 'ws' + location.origin.substring(4) + streamPath(stream);
}

const TAG = 'cctv-video';
if (!customElements.get(TAG)) customElements.define(TAG, CctvVideo);

export type PlayerProps = {
  stream: string;
  /** No attempt before this time (ms since epoch). */
  holdUntil?: number;
  onPlaying?: () => void;
  onWaiting?: () => void;
  /** A fresh start (first mount, or back from hidden/off-screen). */
  onStart?: () => void;
  /** go2rtc reported a stream error (text with URL credentials masked). */
  onError?: (detail: string) => void;
  /** The WebSocket upgrade was refused. */
  onRefused?: () => void;
  /** Sound off (default true). Changing it never reconnects. */
  muted?: boolean;
  /** 0..1 (default 1). */
  volume?: number;
  /** go2rtc's answer: whether the stream has an audio track this browser can play. */
  onAudio?: (has: boolean) => void;
  /** The browser muted a player that should have sound (autoplay blocked). */
  onAutoMuted?: () => void;
  /**
   * Ask go2rtc for the audio track (default true). Off where the page never
   * plays sound: a Samsung TV browser can't play a Tapo stream with its FLAC.
   */
  audio?: boolean;
};

export function Player(props: PlayerProps) {
  const box = useRef<HTMLDivElement>(null);
  const el = useRef<CctvVideo | null>(null);
  const cb = useRef(props);
  cb.current = props;

  useEffect(() => {
    const v = document.createElement(TAG) as CctvVideo;
    // MSE only (ruling R19). With WebRTC, video-rtc closes the stream
    // WebSocket once the peer connection plays, but the gateway's login
    // budget, grace period and holder all count a viewer by that WebSocket's
    // lifetime. MSE keeps every viewer on the proxied WebSocket. video-rtc
    // uses ManagedMediaSource (iOS 17+) by itself when present.
    v.mode = 'mse';
    // Always ask for audio, even while muted: a consumer that asks for it
    // later makes go2rtc log in to the camera again to add the track
    // (docs/superpowers/specs/2026-12-20-tapo-sound-design.md). Only a page
    // that never plays sound (/public, /minimal) asks for video alone.
    v.media = props.audio === false ? 'video' : 'video,audio';
    v.visibilityCheck = true; // tab hidden: disconnect after 5 s
    v.visibilityThreshold = 0; // off screen: our observer (see oninit) does it
    v.holdUntil = props.holdUntil ?? 0;
    v.addEventListener('cctv-start', () => cb.current.onStart?.());
    v.addEventListener('cctv-error', (e) => cb.current.onError?.((e as CustomEvent<string>).detail));
    v.addEventListener('cctv-refused', () => cb.current.onRefused?.());
    v.addEventListener('cctv-audio', (e) => cb.current.onAudio?.((e as CustomEvent<boolean>).detail));

    box.current!.appendChild(v); // creates v.video
    const video = v.video;
    video.muted = props.muted ?? true;
    video.volume = props.volume ?? 1;
    video.controls = false;
    video.playsInline = true;
    video.addEventListener('playing', () => cb.current.onPlaying?.());
    video.addEventListener('volumechange', () => {
      if (video.muted && cb.current.muted === false) cb.current.onAutoMuted?.();
    });
    for (const ev of ['waiting', 'pause', 'emptied', 'ended', 'error']) {
      video.addEventListener(ev, () => cb.current.onWaiting?.());
    }

    const held = activeStreamError(props.stream);
    if (held) cb.current.onError?.(held);
    v.src = streamPath(props.stream);
    el.current = v;
    return () => {
      el.current = null;
      v.stop();
      v.remove();
    };
  }, [props.stream]);

  useEffect(() => {
    const v = el.current;
    if (v && props.holdUntil) v.holdUntil = Math.max(v.holdUntil, props.holdUntil);
  }, [props.holdUntil]);

  useEffect(() => {
    const video = el.current?.video;
    if (!video) return;
    video.muted = props.muted ?? true;
    video.volume = props.volume ?? 1;
  }, [props.muted, props.volume]);

  return <div class="player" ref={box} />;
}
