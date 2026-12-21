// Which video codecs this browser can play. MSE only (ruling R19): the
// player never uses WebRTC, see components/Player.tsx.

export type Codec = 'h264' | 'h265';

/** The browser features canPlay looks at; tests pass their own. */
export type CodecEnv = {
  /** ManagedMediaSource (iOS 17+) or MediaSource; undefined: no MSE. */
  mediaSource?: { isTypeSupported(type: string): boolean };
};

const MSE_TYPE: Record<Codec, string> = {
  h264: 'video/mp4; codecs="avc1.640029"',
  h265: 'video/mp4; codecs="hvc1.1.6.L153.B0"',
};

/** The same choice video-rtc's VideoMSE makes: ManagedMediaSource first. */
export function browserEnv(): CodecEnv {
  const w = globalThis as unknown as {
    ManagedMediaSource?: CodecEnv['mediaSource'];
    MediaSource?: CodecEnv['mediaSource'];
  };
  return { mediaSource: w.ManagedMediaSource ?? w.MediaSource };
}

export function canPlay(codec: Codec, env: CodecEnv = browserEnv()): boolean {
  try {
    return env.mediaSource?.isTypeSupported(MSE_TYPE[codec]) ?? false;
  } catch {
    return false;
  }
}

/**
 * Whether go2rtc's MSE answer (`video/mp4; codecs="avc1.420029,flac"`) has an
 * audio track: go2rtc sends one only if the camera has audio and this
 * browser can play it (FLAC, AAC or Opus).
 */
export function hasAudio(mime: string): boolean {
  const codecs = /codecs="([^"]*)"/.exec(mime)?.[1] ?? '';
  return codecs.split(',').some((c) => /^(flac|mp4a|opus)/.test(c.trim()));
}
