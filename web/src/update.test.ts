// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { buildOf, holdReload, noteBuild, onUpdate, reloadNow, testing, updateReady } from './update';

const reply = (build?: string) => new Response('{}', { headers: build ? { 'X-Cctv-Build': build } : {} });
let reload = vi.fn<() => void>();

beforeEach(() => {
  sessionStorage.clear();
  reload = vi.fn<() => void>();
  testing.reset('index-old.js', reload);
});
afterEach(() => testing.reset('', () => {}));

describe('page update', () => {
  it('does nothing while the gateway serves this build, or says nothing', () => {
    noteBuild(reply('index-old.js'));
    noteBuild(reply());
    expect(updateReady()).toBe(false);
    expect(reload).not.toHaveBeenCalled();
  });

  it('reloads at once when a newer build is served and nothing holds the page', () => {
    noteBuild(reply('index-new.js'));
    expect(reload).toHaveBeenCalledTimes(1);
    noteBuild(reply('index-new.js')); // the next poll before the reload lands
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('waits while held (Settings, Arrange, login), says an update is ready, reloads on release', () => {
    const seen = vi.fn();
    const off = onUpdate(seen);
    const release = holdReload();
    noteBuild(reply('index-new.js'));
    expect(reload).not.toHaveBeenCalled();
    expect(updateReady()).toBe(true);
    expect(seen).toHaveBeenCalled();
    release();
    expect(reload).toHaveBeenCalledTimes(1);
    off();
  });

  it('two holds: reloads only when both are released', () => {
    const a = holdReload();
    const b = holdReload();
    noteBuild(reply('index-new.js'));
    a();
    a(); // releasing twice counts once
    expect(reload).not.toHaveBeenCalled();
    b();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('reloads by itself only once per build: if the page is still old after that, it just says so', () => {
    noteBuild(reply('index-new.js'));
    expect(reload).toHaveBeenCalledTimes(1);
    testing.reset('index-old.js', reload); // the reload came back with the old page
    noteBuild(reply('index-new.js'));
    expect(reload).toHaveBeenCalledTimes(1);
    expect(updateReady()).toBe(true);
    reloadNow(); // the Reload button still works
    expect(reload).toHaveBeenCalledTimes(2);
  });

  it('never acts without its own build name (the dev server and tests)', () => {
    testing.reset('', reload);
    noteBuild(reply('index-new.js'));
    expect(updateReady()).toBe(false);
    expect(reload).not.toHaveBeenCalled();
  });

  it("reads this page's build from its own document as the gateway names it", () => {
    const doc = new DOMParser().parseFromString(
      `<head><script type="module" crossorigin src="/assets/index-BMyOieIE.js"></script>
       <link rel="stylesheet" crossorigin href="/assets/index-BaAgY2HS.css"><link rel="icon" href="/icon.svg"></head>`,
      'text/html',
    );
    expect(buildOf(doc)).toBe('index-BMyOieIE.js index-BaAgY2HS.css');
  });
});
