// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DEFAULT_SITE_NAME, setSiteName, siteName, subscribeSiteName, testing } from './site';

afterEach(() => testing.reset());

describe('site name', () => {
  it('starts from the page title the server wrote', () => {
    document.title = 'Shop & Home';
    testing.reset();
    expect(siteName()).toBe('Shop & Home');
  });

  it('falls back to the default on a blank title', () => {
    document.title = '  ';
    testing.reset();
    expect(siteName()).toBe(DEFAULT_SITE_NAME);
    expect(DEFAULT_SITE_NAME).toBe('CCTV Viewer');
  });

  it('setSiteName updates the tab title and the iOS app title, and tells subscribers', () => {
    const meta = document.createElement('meta');
    meta.name = 'apple-mobile-web-app-title';
    meta.content = 'CCTV Viewer';
    document.head.append(meta);
    const seen = vi.fn<() => void>();
    const stop = subscribeSiteName(seen);
    setSiteName('Store');
    expect(siteName()).toBe('Store');
    expect(document.title).toBe('Store');
    expect(meta.content).toBe('Store');
    expect(seen).toHaveBeenCalledTimes(1);
    stop();
    setSiteName('Again');
    expect(seen).toHaveBeenCalledTimes(1);
    meta.remove();
  });
});
