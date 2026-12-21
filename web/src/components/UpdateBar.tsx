import { useEffect, useState } from 'preact/hooks';
import { onUpdate, reloadNow, updateReady } from '../update';

/**
 * "A new version of this page is ready": shown while something holds the
 * page (Settings, Arrange, login), which then reloads by itself once left.
 */
export function UpdateBar() {
  const [ready, setReady] = useState(updateReady);
  useEffect(() => onUpdate(() => setReady(true)), []);
  if (!ready) return null;
  return (
    <div class="update-bar" role="status">
      <span>A new version of this page is ready.</span>
      <button type="button" class="btn small" onClick={reloadNow}>
        Reload
      </button>
    </div>
  );
}
