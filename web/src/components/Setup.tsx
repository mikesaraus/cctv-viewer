// First-run setup: choose the page password (typed twice) and sign in.
import { useEffect, useState } from 'preact/hooks';
import { holdReload } from '../update';
import { setup } from '../api';

export const MIN_PASSWORD = 8;

export function Setup({ onDone, onAlreadySet }: { onDone: () => void; onAlreadySet: () => void }) {
  useEffect(() => holdReload(), []); // no automatic page update while open
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [remember, setRemember] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(e: Event) {
    e.preventDefault();
    if (busy) return;
    if (password.length < MIN_PASSWORD) {
      setError(`Use at least ${MIN_PASSWORD} characters.`);
      return;
    }
    if (password !== confirm) {
      setError('The passwords do not match.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const r = await setup(password, remember);
      if (r === 'ok') {
        onDone();
        return;
      }
      if (r === 'already_set') {
        onAlreadySet();
        return;
      }
      setError(r === 'not_here' ? 'Set up from a device on the home network.' : r.message);
    } catch {
      setError("Can't reach the server");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main class="login">
      <form onSubmit={submit}>
        <h1>Set a password</h1>
        <p class="hint">Choose the password for this page. You will use it to sign in from now on.</p>
        <label>
          <span>Password</span>
          <input
            type="password"
            name="password"
            autocomplete="new-password"
            autofocus
            required
            value={password}
            onInput={(e) => setPassword((e.target as HTMLInputElement).value)}
          />
        </label>
        <label>
          <span>Repeat password</span>
          <input
            type="password"
            name="confirm"
            autocomplete="new-password"
            required
            value={confirm}
            onInput={(e) => setConfirm((e.target as HTMLInputElement).value)}
          />
        </label>
        <label class="check">
          <input type="checkbox" checked={remember} onChange={(e) => setRemember((e.target as HTMLInputElement).checked)} />
          <span>Remember me on this device</span>
        </label>
        <p class="error" role="alert">{error}</p>
        <button type="submit" disabled={busy || !password}>
          {busy ? 'Saving…' : 'Set password'}
        </button>
      </form>
    </main>
  );
}
