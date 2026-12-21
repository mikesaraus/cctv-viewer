// The /public page: the one layout group made public in Settings → Layouts,
// for anyone who can reach the server, without the page password. Video
// only (the gateway drops the sound), counted per viewer id (one per tab,
// kept across reloads so a reload is not a second viewer).
import { useState } from 'preact/hooks';
import { setPublicStreams } from '../streams';
import { Grid } from './Grid';

export { busyFrom } from './Grid';
export { PUBLIC_LAYOUT_KEY } from '../layout';

const VIEWER_KEY = 'cctv.public.viewer';

/** This tab's viewer id: 24 random a-z0-9 characters, kept in sessionStorage. */
export function viewerId(): string {
  try {
    const kept = sessionStorage.getItem(VIEWER_KEY);
    if (kept && /^[a-z0-9]{16,64}$/.test(kept)) return kept;
  } catch {
    // private mode: a fresh id each load
  }
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  const id = [...bytes].map((b) => (b % 36).toString(36)).join('');
  try {
    sessionStorage.setItem(VIEWER_KEY, id);
  } catch {
    // private mode
  }
  return id;
}

/** Whether this page is the public view (/public, with or without a trailing slash). */
export const isPublicPath = (path: string) => /^\/public\/?$/.test(path);

export type PublicViewProps = {
  openId?: string | null;
  onOpen?: (id: string) => void;
  onSwitch?: (id: string) => void;
  onClose?: () => void;
};

const noop = () => {};

export function PublicView(props: PublicViewProps) {
  // Before the first render, so the first players already use the public path.
  useState(() => setPublicStreams(viewerId()));
  return <Grid mode="public" onSignedOut={noop} onLogout={noop} {...props} />;
}
