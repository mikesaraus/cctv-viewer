// The login screen: one password field and "Keep me signed in".
import { useEffect, useState } from 'preact/hooks';
import { holdReload } from '../update';
import { useSiteName } from '../site';
import { SetupNeededError, login } from '../api';

export function Login({ onDone, onSetupNeeded }: { onDone: () => void; onSetupNeeded?: () => void }) {
  useEffect(() => holdReload(), []); // no automatic page update while open
  const site = useSiteName();
  const [password, setPassword] = useState('');
  const [remember, setRemember] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(e: Event) {
    e.preventDefault();
    if (busy || !password) return;
    setBusy(true);
    setError('');
    try {
      const r = await login(password, remember);
      if (r === 'ok') {
        onDone();
        return;
      }
      setPassword('');
      setError(r === 'wrong' ? 'Wrong password' : 'Too many attempts – try again in a few minutes');
    } catch (err) {
      if (err instanceof SetupNeededError && onSetupNeeded) {
        onSetupNeeded();
        return;
      }
      setError("Can't reach the server");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main class="login">
      <form onSubmit={submit}>
        <h1>{site}</h1>
        <label>
          <span>Password</span>
          <input
            type="password"
            name="password"
            autocomplete="current-password"
            autofocus
            required
            value={password}
            onInput={(e) => setPassword((e.target as HTMLInputElement).value)}
          />
        </label>
        <label class="check">
          <input type="checkbox" checked={remember} onChange={(e) => setRemember((e.target as HTMLInputElement).checked)} />
          <span>Keep me signed in</span>
        </label>
        <p class="error" role="alert">{error}</p>
        <button type="submit" disabled={busy || !password}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
      </form>
    </main>
  );
}
