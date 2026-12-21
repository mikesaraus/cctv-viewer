// Page update: the gateway names the page build it serves on every API reply
// (X-Cctv-Build: the files it loads from /assets/). When that differs from this page's own
// build, a newer page is out: reload, but not while something holds the page
// (Settings, Arrange, the login or setup form), and by itself only once per
// build, so a page that comes back old never loops.

/**
 * This page's build: the /assets/ files its document loaded (script and
 * stylesheet), as the gateway names them. '' in dev and tests.
 */
export function buildOf(doc: Document): string {
  return [...doc.querySelectorAll('script[src^="/assets/"], link[href^="/assets/"]')]
    .map((e) => (e.getAttribute('src') ?? e.getAttribute('href') ?? '').slice('/assets/'.length))
    .join(' ');
}
const ownBuild = (): string => (import.meta.env.PROD ? buildOf(document) : '');

const TRIED_KEY = 'cctv.reloadedFor';

let own = ownBuild();
let doReload: () => void = () => location.reload();
let newer = '';
let holds = 0;
let gen = 0; // a reset forgets holds taken before it
const subs = new Set<() => void>();

/** Note the build a gateway reply names. */
export function noteBuild(r: Response): void {
  const b = r.headers.get('X-Cctv-Build');
  if (!own || !b || b === own || b === newer) return;
  newer = b;
  subs.forEach((f) => f());
  maybeReload();
}

/** Whether a newer page is waiting (for the "new version" bar). */
export function updateReady(): boolean {
  return newer !== '';
}

/** Calls f when a newer page shows up; returns the unsubscribe. */
export function onUpdate(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

/** Holds the page (no automatic reload) until the returned release runs. */
export function holdReload(): () => void {
  holds++;
  let held = true;
  const g = gen;
  return () => {
    if (!held || g !== gen) return;
    held = false;
    holds--;
    maybeReload();
  };
}

/** Reloads now (the bar's button). */
export function reloadNow(): void {
  remember();
  doReload();
}

function maybeReload(): void {
  if (!newer || holds > 0) return;
  let tried = '';
  try {
    tried = sessionStorage.getItem(TRIED_KEY) ?? '';
  } catch {
    // storage blocked: still reload once (newer is set, so not again)
  }
  if (tried === newer) return; // came back old once already: the bar says so
  reloadNow();
}

function remember(): void {
  try {
    sessionStorage.setItem(TRIED_KEY, newer);
  } catch {
    // storage blocked
  }
}

export const testing = {
  /** Starts over as a page of build `build`, reloading with `reload`. */
  reset(build: string, reload: () => void): void {
    gen++;
    own = build;
    doReload = reload;
    newer = '';
    holds = 0;
    subs.clear();
  },
};
