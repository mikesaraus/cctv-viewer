// The site name (the browser tab title, the grid and login headings and the
// installed app's name) and the public view's name (/public's tab title and
// heading). A blank site name goes back to the default; a blank public view
// name follows the site name.
import { useEffect, useRef, useState } from 'preact/hooks';
import { FieldError, getSiteNames, saveSiteNames } from '../api';
import { DEFAULT_SITE_NAME, setSiteName, siteName } from '../site';

const MAX = 40;

export type SiteNameFormProps = {
  disabled: boolean;
  /** Errors the whole screen handles (signed out, not here); true if handled. */
  onError: (e: unknown) => boolean;
};

type Field = 'name' | 'publicName';

export function SiteNameForm({ disabled, onError }: SiteNameFormProps) {
  const [v, setV] = useState({ name: siteName(), publicName: '' });
  const [err, setErr] = useState<{ field: Field; message: string } | null>(null);
  const [formError, setFormError] = useState('');
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);
  const fields = { name: useRef<HTMLInputElement>(null), publicName: useRef<HTMLInputElement>(null) };
  const touched = useRef(false); // typed before the saved names came: keep what was typed

  useEffect(() => {
    let live = true;
    getSiteNames().then(
      (n) => live && !touched.current && setV(n),
      (e) => live && onError(e), // otherwise: the fields keep this page's name and a blank public name
    );
    return () => {
      live = false;
    };
  }, []);

  const set = (f: Field) => (e: Event) => {
    touched.current = true;
    const value = (e.target as HTMLInputElement).value;
    setV((o) => ({ ...o, [f]: value }));
  };

  async function submit(ev: Event) {
    ev.preventDefault();
    if (busy || disabled) return;
    setErr(null);
    setFormError('');
    setDone('');
    setBusy(true);
    try {
      const saved = await saveSiteNames(v);
      setSiteName(saved.name);
      setV(saved);
      setDone('Saved.');
    } catch (e) {
      if (onError(e)) return;
      if (e instanceof FieldError && (e.field === 'name' || e.field === 'publicName')) {
        setErr({ field: e.field, message: e.message });
        fields[e.field].current?.focus();
      } else {
        setFormError("Couldn't save the names. Nothing was changed.");
      }
    } finally {
      setBusy(false);
    }
  }

  const input = (f: Field, id: string, label: string, placeholder: string, hint: string) => {
    const bad = err?.field === f;
    return (
      <div class="field">
        <label for={id}>{label}</label>
        <input
          id={id}
          name={f === 'name' ? 'siteName' : 'publicName'}
          ref={fields[f]}
          type="text"
          autocomplete="off"
          maxLength={MAX}
          placeholder={placeholder}
          value={v[f]}
          disabled={disabled}
          aria-invalid={bad ? 'true' : undefined}
          aria-describedby={bad ? `${id}-err` : `${id}-hint`}
          onInput={set(f)}
        />
        {bad ? (
          <p class="field-error" id={`${id}-err`}>
            {err.message}
          </p>
        ) : (
          <p class="hint" id={`${id}-hint`}>
            {hint}
          </p>
        )}
      </div>
    );
  };

  return (
    <section class="card" aria-labelledby="site-h">
      <h2 id="site-h">Site name</h2>
      <form class="pw-form" noValidate onSubmit={submit}>
        {input(
          'name',
          'site-name',
          'Name',
          DEFAULT_SITE_NAME,
          `Shown in the browser tab, on the camera grid and on the login page. Leave blank for ${DEFAULT_SITE_NAME}.`,
        )}
        {input(
          'publicName',
          'public-name',
          'Public view name',
          v.name.trim() || DEFAULT_SITE_NAME,
          'Shown in the browser tab and heading of the public view (/public). Leave blank to use the site name.',
        )}
        <p class="form-error" role="alert">
          {formError}
        </p>
        <p class="form-done" role="status">
          {done}
        </p>
        <div class="form-actions">
          <button type="submit" class="btn primary" disabled={disabled} aria-disabled={busy ? 'true' : undefined}>
            {busy ? 'Saving…' : 'Save names'}
          </button>
        </div>
      </form>
    </section>
  );
}
