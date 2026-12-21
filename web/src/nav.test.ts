import { describe, expect, it } from 'vitest';
import { SETTINGS_HASH, camFromHash, camHash, isSettingsHash, step } from './nav';

describe('step', () => {
  const ids = ['a', 'b', 'c'];

  it('moves forward and back', () => {
    expect(step(ids, 'a', 1)).toBe('b');
    expect(step(ids, 'b', -1)).toBe('a');
  });

  it('wraps around', () => {
    expect(step(ids, 'c', 1)).toBe('a');
    expect(step(ids, 'a', -1)).toBe('c');
  });

  it('goes to the first id when current is unknown', () => {
    expect(step(ids, 'zzz', 1)).toBe('a');
    expect(step(ids, 'zzz', -1)).toBe('a');
  });

  it('stays put with one camera', () => {
    expect(step(['a'], 'a', 1)).toBe('a');
    expect(step(['a'], 'a', -1)).toBe('a');
  });
});

describe('route', () => {
  it('reads the camera id from #/cam/<id>', () => {
    expect(camFromHash('#/cam/fake-tapo')).toBe('fake-tapo');
    expect(camFromHash('#/cam/a%20b')).toBe('a b');
  });

  it('is the grid for anything else', () => {
    expect(camFromHash('')).toBeNull();
    expect(camFromHash('#')).toBeNull();
    expect(camFromHash('#/')).toBeNull();
    expect(camFromHash('#/cam/')).toBeNull();
    expect(camFromHash('#/cam/a/b')).toBeNull();
    expect(camFromHash('#/other/a')).toBeNull();
    expect(camFromHash('#/cam/%E0%A4%A')).toBeNull(); // bad escape
  });

  it('round-trips through camHash', () => {
    for (const id of ['fake-v380', 'a b', 'x/y']) expect(camFromHash(camHash(id))).toBe(id);
  });
});

describe('settings route', () => {
  it('recognises #settings only', () => {
    expect(SETTINGS_HASH).toBe('#settings');
    expect(isSettingsHash('#settings')).toBe(true);
    for (const h of ['', '#', '#/settings', '#settings/x', '#/cam/settings', '#Settings']) expect(isSettingsHash(h)).toBe(false);
  });

  it('is not a camera route', () => {
    expect(camFromHash('#settings')).toBeNull();
  });
});
