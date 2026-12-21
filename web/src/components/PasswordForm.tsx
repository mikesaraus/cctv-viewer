// Change the page password: current, new, and the new one again. The server
// signs every other device out and gives this browser a fresh session.
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ApplyFailedError, ConflictError, FieldError, TooManyError, changePassword } from '../api';
import { MIN_PASSWORD } from './Setup';

type Name = 'current' | 'new' | 'confirm';
type Errors = Partial<Record<Name, string>>;
const ORDER: Name[] = ['current', 'new', 'confirm'];
const LABELS: Record<Name, string> = { current: 'Current password', new: 'New password', confirm: 'New password again' };

export type PasswordFormProps = {
  disabled: boolean;
  /** Errors the whole screen handles (signed out, not here); true if handled. */
  onError: (e: unknown) => boolean;
};

export function PasswordForm({ disabled, onError }: PasswordFormProps) {
  const [v, setV] = useState<Record<Name, string>>({ current: '', new: '', confirm: '' });
  const [errors, setErrors] = useState<Errors>({});
  const [formError, setFormError] = useState('');
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);
  const focusField = useRef<Name | null>(null);
  const form = useRef<HTMLFormElement>(null);

  useLayoutEffect(() => {
    const f = focusField.current;
    if (!f) return;
    focusField.current = null;
    form.current?.querySelector<HTMLInputElement>(`[name="${f}"]`)?.focus();
  });

  function showErrors(e: Errors) {
    focusField.current = ORDER.find((k) => e[k]) ?? null;
    setErrors(e);
  }

  async function submit(ev: Event) {
    ev.preventDefault();
    if (busy || disabled) return;
    setFormError('');
    setDone('');
    const e: Errors = {};
    if (!v.current) e.current = 'Enter the current password.';
    if (v.new.length < MIN_PASSWORD) e.new = `Use at least ${MIN_PASSWORD} characters.`;
    else if (v.new !== v.confirm) e.confirm = 'The passwords do not match.';
    if (Object.keys(e).length) {
      showErrors(e);
      return;
    }
    setErrors({});
    setBusy(true);
    try {
      await changePassword(v.current, v.new);
      setV({ current: '', new: '', confirm: '' });
      setDone('Password changed. Other devices must log in again.');
    } catch (err) {
      if (onError(err)) return;
      if (err instanceof FieldError && (err.field === 'current' || err.field === 'new')) {
        showErrors({ [err.field]: err.message });
      } else if (err instanceof ConflictError) {
        setFormError('The password was changed elsewhere. Reload and try again.');
      } else if (err instanceof TooManyError) {
        setFormError('Too many tries. Wait a few minutes.');
      } else if (err instanceof ApplyFailedError) {
        setFormError("Couldn't save the password. Nothing was changed.");
      } else if (err instanceof FieldError) {
        setFormError(err.message);
      } else {
        setFormError("Couldn't reach the server. Nothing was changed.");
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <section class="card" aria-labelledby="pw-h">
      <h2 id="pw-h">Page password</h2>
      <form class="pw-form" ref={form} noValidate onSubmit={submit}>
        {ORDER.map((name) => {
          const id = `pw-${name}`;
          const err = errors[name];
          return (
            <div class="field" key={name}>
              <label for={id}>{LABELS[name]}</label>
              <input
                id={id}
                name={name}
                type="password"
                autocomplete={name === 'current' ? 'current-password' : 'new-password'}
                value={v[name]}
                disabled={disabled}
                aria-invalid={err ? 'true' : undefined}
                aria-describedby={err ? `${id}-err` : undefined}
                onInput={(e) => setV((o) => ({ ...o, [name]: (e.target as HTMLInputElement).value }))}
              />
              {err && (
                <p class="field-error" id={`${id}-err`}>
                  {err}
                </p>
              )}
            </div>
          );
        })}
        <p class="form-error" role="alert">
          {formError}
        </p>
        <p class="form-done" role="status">
          {done}
        </p>
        <div class="form-actions">
          <button type="submit" class="btn primary" disabled={disabled} aria-disabled={busy ? 'true' : undefined}>
            {busy ? 'Saving…' : 'Change password'}
          </button>
        </div>
      </form>
    </section>
  );
}
