// Where a player's stream WebSocket goes: /api/ws (signed in) or, on the
// public page, /api/public/ws with this tab's viewer id (the gateway counts
// public viewers by it, not by socket or address).
let viewer = '';

/** Public mode with this viewer id; '' goes back to the signed-in path. */
export function setPublicStreams(viewerId: string): void {
  viewer = viewerId;
}

/** The stream's WebSocket path (relative to this page's origin). */
export function streamPath(stream: string): string {
  const src = encodeURIComponent(stream);
  return viewer ? `/api/public/ws?src=${src}&v=${viewer}` : `/api/ws?src=${src}`;
}

/** GET /api/public's path: with the viewer id, its `full` answers for this tab. */
export function publicListPath(): string {
  return viewer ? `/api/public?v=${viewer}` : '/api/public';
}
