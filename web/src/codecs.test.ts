import { afterEach, describe, expect, it, vi } from 'vitest';
import { canPlay, hasAudio, type CodecEnv } from './codecs';

const avcOnly: CodecEnv = {
  mediaSource: { isTypeSupported: (t: string) => t === 'video/mp4; codecs="avc1.640029"' },
};

afterEach(() => vi.unstubAllGlobals());

describe('canPlay (MSE only, ruling R19)', () => {
  it('uses MSE isTypeSupported', () => {
    expect(canPlay('h264', avcOnly)).toBe(true);
    expect(canPlay('h265', avcOnly)).toBe(false);
  });

  it('ignores WebRTC: RTC caps with video/H265 but MSE rejecting hvc1 is not playable', () => {
    vi.stubGlobal('RTCRtpReceiver', {
      getCapabilities: () => ({ codecs: [{ mimeType: 'video/H264' }, { mimeType: 'video/H265' }] }),
    });
    vi.stubGlobal('MediaSource', { isTypeSupported: (t: string) => !t.includes('hvc1') });
    expect(canPlay('h265')).toBe(false);
    expect(canPlay('h264')).toBe(true);
  });

  it('prefers ManagedMediaSource (iOS) over MediaSource', () => {
    vi.stubGlobal('MediaSource', { isTypeSupported: () => false });
    vi.stubGlobal('ManagedMediaSource', { isTypeSupported: () => true });
    expect(canPlay('h265')).toBe(true);
  });

  it('is false without MSE', () => {
    expect(canPlay('h264', { mediaSource: undefined })).toBe(false);
    expect(canPlay('h265', { mediaSource: undefined })).toBe(false);
  });

  it('treats a throwing isTypeSupported as unsupported', () => {
    const env: CodecEnv = { mediaSource: { isTypeSupported: () => { throw new Error('x'); } } };
    expect(canPlay('h264', env)).toBe(false);
  });

  it('probes the H.265 MSE type from the plan', () => {
    const seen: string[] = [];
    canPlay('h265', { mediaSource: { isTypeSupported: (t: string) => (seen.push(t), false) } });
    expect(seen).toEqual(['video/mp4; codecs="hvc1.1.6.L153.B0"']);
  });
});

describe('hasAudio', () => {
  it('finds audio in go2rtc MSE answers', () => {
    expect(hasAudio('video/mp4; codecs="avc1.420029,flac"')).toBe(true);
    expect(hasAudio('video/mp4; codecs="avc1.640029,mp4a.40.2"')).toBe(true);
    expect(hasAudio('video/mp4; codecs="avc1.640029,opus"')).toBe(true);
  });
  it('finds none in video-only answers', () => {
    expect(hasAudio('video/mp4; codecs="avc1.420029"')).toBe(false);
    expect(hasAudio('video/mp4; codecs="hvc1.1.6.L153.B0"')).toBe(false);
    expect(hasAudio('')).toBe(false);
  });
});
