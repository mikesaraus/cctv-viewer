// @vitest-environment jsdom
// Sound store: one camera with sound at a time, volume remembered.
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { loadVolume, resetSound, useSound, VOLUME_KEY, type Sound } from './sound';

let root: HTMLElement;
const seen: Record<string, Sound> = {};
function Probe({ id }: { id: string }) {
  seen[id] = useSound(id);
  return null;
}
const mount = (...ids: string[]) =>
  act(() => render(<>{ids.map((id) => <Probe key={id} id={id} />)}</>, root));

beforeEach(() => {
  localStorage.clear();
  resetSound();
  root = document.createElement('div');
  document.body.appendChild(root);
});
afterEach(() => {
  render(null, root);
  root.remove();
});

describe('sound', () => {
  it('starts muted for every camera', () => {
    mount('a', 'b');
    expect(seen.a.on).toBe(false);
    expect(seen.b.on).toBe(false);
  });

  it('plays sound for one camera at a time', () => {
    mount('a', 'b');
    act(() => seen.a.setOn(true));
    expect(seen.a.on).toBe(true);
    act(() => seen.b.setOn(true));
    expect(seen.a.on).toBe(false);
    expect(seen.b.on).toBe(true);
    act(() => seen.a.setOn(false)); // muting a camera without sound changes nothing
    expect(seen.b.on).toBe(true);
    act(() => seen.b.setOn(false));
    expect(seen.b.on).toBe(false);
  });

  it('shares the state between views of one camera (grid and full screen)', () => {
    mount('a');
    act(() => seen.a.setOn(true));
    render(null, root);
    mount('a');
    expect(seen.a.on).toBe(true);
  });

  it('remembers the volume in this browser', () => {
    mount('a');
    expect(seen.a.volume).toBe(1);
    act(() => seen.a.setVolume(0.4));
    expect(seen.a.volume).toBe(0.4);
    expect(localStorage.getItem(VOLUME_KEY)).toBe('0.4');
    expect(loadVolume()).toBe(0.4);
  });

  it('falls back to full volume for a missing or bad stored value', () => {
    for (const bad of ['x', '-1', '2', '']) {
      localStorage.setItem(VOLUME_KEY, bad);
      expect(loadVolume()).toBe(1);
    }
  });

  it('turning sound on at volume 0 brings the volume back', () => {
    mount('a');
    act(() => seen.a.setVolume(0));
    act(() => seen.a.setOn(true));
    expect(seen.a.on).toBe(true);
    expect(seen.a.volume).toBe(1);
  });
});
