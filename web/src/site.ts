// The site name: the tab title, the grid and login headings and the
// installed app's name. The server writes it into the page's <title>, so the
// page starts with it; Settings → General changes it.
import { useEffect, useState } from 'preact/hooks';

export const DEFAULT_SITE_NAME = 'CCTV Viewer';

const fromPage = () => (typeof document === 'undefined' ? '' : document.title.trim()) || DEFAULT_SITE_NAME;

let name = fromPage();
const subs = new Set<() => void>();

export function siteName(): string {
  return name;
}

/** Shows a newly saved name everywhere on this page. */
export function setSiteName(next: string): void {
  name = next.trim() || DEFAULT_SITE_NAME;
  document.title = name;
  document.querySelector<HTMLMetaElement>('meta[name="apple-mobile-web-app-title"]')?.setAttribute('content', name);
  for (const f of [...subs]) f();
}

export function subscribeSiteName(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

/** The site name, kept current. */
export function useSiteName(): string {
  const [n, setN] = useState(name);
  useEffect(() => {
    setN(name);
    return subscribeSiteName(() => setN(name));
  }, []);
  return n;
}

export const testing = {
  reset() {
    name = fromPage();
    subs.clear();
  },
};
