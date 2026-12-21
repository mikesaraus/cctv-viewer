// Sound for cameras whose stream carries audio (Tapo). At most one camera
// plays sound at a time; turning one on turns any other off. Which one is
// kept in memory only, so every page load starts muted (browsers block
// autoplay with sound anyway). The volume is shared by all cameras and kept
// in this browser's localStorage under cctv.volume.
// See docs/superpowers/specs/2026-12-20-tapo-sound-design.md.
import { useCallback, useEffect, useState } from 'preact/hooks';

export const VOLUME_KEY = 'cctv.volume';

export type Sound = {
  /** This camera's sound is on. */
  on: boolean;
  /** 0..1, shared by all cameras. */
  volume: number;
  setOn: (on: boolean) => void;
  setVolume: (volume: number) => void;
};

/** The stored volume, or 1 if none or unreadable. */
export function loadVolume(): number {
  try {
    const raw = localStorage.getItem(VOLUME_KEY);
    const v = raw === null || raw === '' ? NaN : Number(raw);
    if (v >= 0 && v <= 1) return v;
  } catch {
    // storage blocked: full volume
  }
  return 1;
}

let soundOn: string | null = null;
let volume: number | null = null; // loaded on first use
const listeners = new Set<() => void>();

const notify = () => {
  for (const fn of listeners) fn();
};

function storeVolume(v: number) {
  volume = v;
  try {
    localStorage.setItem(VOLUME_KEY, String(v));
  } catch {
    // storage blocked or full: the volume just won't outlive the page
  }
}

/** For tests: nobody has sound, the volume is read again. */
export function resetSound() {
  soundOn = null;
  volume = null;
  notify();
}

/** One camera's sound state, kept in step across all its views. */
export function useSound(id: string): Sound {
  const [, redraw] = useState(0);
  useEffect(() => {
    const fn = () => redraw((n) => n + 1);
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  }, []);
  if (volume === null) volume = loadVolume();
  const setOn = useCallback(
    (on: boolean) => {
      if (on) {
        soundOn = id;
        if ((volume ?? loadVolume()) === 0) storeVolume(1); // sound on must be audible
      } else if (soundOn === id) {
        soundOn = null;
      } else {
        return;
      }
      notify();
    },
    [id],
  );
  const setVolume = useCallback((v: number) => {
    storeVolume(Math.min(1, Math.max(0, v)));
    notify();
  }, []);
  return { on: soundOn === id, volume, setOn, setVolume };
}

let settable: boolean | null = null;

/** Whether this browser lets a page set the volume (iOS does not: always 1). */
export function canSetVolume(): boolean {
  if (settable === null) {
    try {
      const a = document.createElement('audio');
      a.volume = 0.5;
      settable = a.volume === 0.5;
    } catch {
      settable = false;
    }
  }
  return settable;
}
