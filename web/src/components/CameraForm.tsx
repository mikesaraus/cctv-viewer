// Add or edit one camera: a full-screen sheet on a phone, a centred panel on
// a wide screen. Sends the full form (the Frontend contract); login fields
// only when typed, newId only when the id changed.
import type { ComponentChildren, RefObject } from 'preact';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import {
  ApplyFailedError,
  FieldError,
  putCamera,
  type CameraForm as Body,
  type SettingsCamera,
  type SettingsList,
} from '../api';
import { LENSES, type Lens } from '../lens';
import { useDialog } from './dialog';

export type CameraFormProps = {
  /** The camera to edit; undefined: add a new one. */
  cam?: SettingsCamera;
  /** The gateway runs the V380 decoder (V380 cameras can be added). */
  decoder: boolean;
  /** Ids of the cameras already in the list (an added camera may not reuse one). */
  ids?: string[];
  /** Saved: the server's new list and the camera's (new) id. */
  onSaved: (list: SettingsList, id: string) => void;
  onCancel: () => void;
  /** Errors the whole screen handles (signed out, not here, gone); true if handled. */
  onError: (e: unknown) => boolean;
};

type Draft = {
  type: 'tapo' | 'v380';
  id: string;
  address: string;
  label: string;
  quality: 'sd' | 'hd';
  device: string;
  lens: Lens;
  user: string;
  password: string;
  port: string;
  probe: string;
};

type Errors = Partial<Record<keyof Draft, string>>;

// Field order on screen: the first invalid one gets focus.
const ORDER: (keyof Draft)[] = ['type', 'id', 'address', 'label', 'quality', 'device', 'lens', 'user', 'password', 'port', 'probe'];
const KNOWN = new Set<string>(ORDER);
const DUPLICATE_ID = 'Another camera already has this id.';
const SAVED = 'saved — leave blank to keep';
const ID_HINT = 'tapo-<model>-loc<n>-<nn>';

function draftOf(cam?: SettingsCamera): Draft {
  return {
    type: cam?.type ?? 'tapo',
    id: cam?.id ?? '',
    address: cam?.address ?? '',
    label: cam?.label ?? '',
    quality: cam?.quality ?? 'sd',
    device: cam?.device ?? '',
    lens: cam?.lens ?? 'both',
    user: '',
    password: '',
    port: cam?.port ? String(cam.port) : '',
    probe: cam?.probe ? String(cam.probe) : '',
  };
}

const portOk = (s: string) => s === '' || (/^\d{1,5}$/.test(s) && +s >= 1 && +s <= 65535);

/** Checks the browser can make without the server; the server checks the rest. */
function check(d: Draft, adding: boolean, ids: string[]): Errors {
  const e: Errors = {};
  if (!d.id.trim()) e.id = 'Enter an id.';
  else if (adding && ids.includes(d.id.trim())) e.id = DUPLICATE_ID;
  if (!d.address.trim()) e.address = "Enter the camera's IPv4 address.";
  if (!d.label.trim()) e.label = 'Enter a label.';
  if (d.type === 'v380' && !/^\d+$/.test(d.device.trim())) e.device = 'Use digits only.';
  if (adding && d.type === 'tapo' && !d.user) e.user = "Enter the camera's username.";
  if (adding && !d.password) e.password = "Enter the camera's password.";
  if (!portOk(d.port.trim())) e.port = 'Use a number from 1 to 65535, or leave it blank.';
  if (!portOk(d.probe.trim())) e.probe = 'Use a number from 1 to 65535, or leave it blank.';
  return e;
}

function bodyOf(d: Draft, cam?: SettingsCamera): Body {
  const b: Body = {
    type: d.type,
    address: d.address.trim(),
    label: d.label.trim(),
    port: d.port.trim() ? +d.port.trim() : 0, // 0: the type's default
    probe: d.probe.trim() ? +d.probe.trim() : 0,
  };
  if (!cam) b.create = true;
  if (cam && d.id.trim() !== cam.id) b.newId = d.id.trim();
  if (d.type === 'tapo') b.quality = d.quality;
  else {
    b.device = d.device.trim();
    b.lens = d.lens;
  }
  const login: Body['login'] = {};
  if (d.type === 'tapo' && d.user) login.user = d.user;
  if (d.password) login.password = d.password;
  if (login.user !== undefined || login.password !== undefined) b.login = login;
  return b;
}

/** "address is not IPv4" -> "Address is not IPv4." */
export function sentence(s: string): string {
  const t = s.trim();
  if (!t) return 'Not accepted.';
  return t[0].toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? '' : '.');
}

const fid = (name: string) => `cf-${name}`;
const describedBy = (name: string, error?: string, hint?: string) =>
  [error ? `${fid(name)}-err` : '', hint ? `${fid(name)}-hint` : ''].filter(Boolean).join(' ') || undefined;

type TextFieldProps = {
  name: keyof Draft;
  label: string;
  value: string;
  onValue: (v: string) => void;
  error?: string;
  hint?: string;
  type?: 'text' | 'password';
  placeholder?: string;
  inputMode?: 'numeric' | 'decimal' | 'text';
  maxLength?: number;
  autocomplete?: string;
};

function TextField(p: TextFieldProps) {
  return (
    <div class="field">
      <label for={fid(p.name)}>{p.label}</label>
      <input
        id={fid(p.name)}
        name={p.name}
        type={(p.type ?? 'text') as 'text'}
        value={p.value}
        placeholder={p.placeholder}
        inputMode={p.inputMode}
        maxLength={p.maxLength}
        autocomplete={p.autocomplete ?? 'off'}
        autoCapitalize="off"
        spellcheck={false}
        aria-invalid={p.error ? 'true' : undefined}
        aria-describedby={describedBy(p.name, p.error, p.hint)}
        onInput={(e) => p.onValue((e.target as HTMLInputElement).value)}
      />
      {p.error && <p class="field-error" id={`${fid(p.name)}-err`}>{p.error}</p>}
      {p.hint && <p class="field-hint" id={`${fid(p.name)}-hint`}>{p.hint}</p>}
    </div>
  );
}

type Choice<T extends string> = { value: T; label: string; disabled?: boolean; hint?: string };

function Radios<T extends string>(p: {
  name: keyof Draft;
  legend: string;
  value: T;
  choices: Choice<T>[];
  onValue: (v: T) => void;
  error?: string;
}) {
  return (
    <fieldset class="field radios">
      <legend>{p.legend}</legend>
      <div class="radio-row">
        {p.choices.map((c) => (
          <label class={c.disabled ? 'radio disabled' : 'radio'} key={c.value}>
            <input
              type="radio"
              name={p.name}
              value={c.value}
              checked={p.value === c.value}
              disabled={c.disabled}
              aria-invalid={p.error ? 'true' : undefined}
              aria-describedby={describedBy(p.name, p.error, c.hint)}
              onChange={() => p.onValue(c.value)}
            />
            <span>{c.label}</span>
            {c.hint && (
              <span class="radio-hint" id={`${fid(p.name)}-hint`}>
                {c.hint}
              </span>
            )}
          </label>
        ))}
      </div>
      {p.error && <p class="field-error" id={`${fid(p.name)}-err`}>{p.error}</p>}
    </fieldset>
  );
}

function Sheet(p: { box: RefObject<HTMLDivElement | null>; title: string; children: ComponentChildren }) {
  return (
    <div class="overlay">
      <div class="sheet" role="dialog" aria-modal="true" aria-labelledby="cf-title" ref={p.box}>
        <h2 id="cf-title">{p.title}</h2>
        {p.children}
      </div>
    </div>
  );
}

export function CameraForm({ cam, decoder, ids = [], onSaved, onCancel, onError }: CameraFormProps) {
  const adding = !cam;
  const [d, setD] = useState<Draft>(() => draftOf(cam));
  const [errors, setErrors] = useState<Errors>({});
  const [formError, setFormError] = useState('');
  const [busy, setBusy] = useState(false);
  const [portsOpen, setPortsOpen] = useState(false);
  const focusField = useRef<keyof Draft | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const save = useRef<HTMLButtonElement>(null);
  useDialog(box, () => !busy && onCancel());

  // A disabled Save dropped focus: give it back once the form error shows.
  useLayoutEffect(() => {
    if (formError && !busy && (document.activeElement === document.body || !document.activeElement)) save.current?.focus();
  }, [formError, busy]);

  // After an error render: focus the first field with an error.
  useLayoutEffect(() => {
    const f = focusField.current;
    if (!f || !form.current) return;
    focusField.current = null;
    const el =
      form.current.querySelector<HTMLInputElement>(`[name="${f}"]:checked`) ??
      form.current.querySelector<HTMLInputElement>(`[name="${f}"]`);
    el?.focus();
  });

  const set = <K extends keyof Draft>(k: K) => (v: Draft[K]) => setD((o) => ({ ...o, [k]: v }));

  function showErrors(e: Errors) {
    const first = ORDER.find((k) => e[k]);
    if (first === 'port' || first === 'probe') setPortsOpen(true);
    focusField.current = first ?? null;
    setErrors(e);
  }

  async function submit(ev: Event) {
    ev.preventDefault();
    if (busy) return;
    setFormError('');
    const local = check(d, adding, ids);
    if (Object.keys(local).length) {
      showErrors(local);
      return;
    }
    setErrors({});
    setBusy(true);
    try {
      const list = await putCamera(cam ? cam.id : d.id.trim(), bodyOf(d, cam));
      onSaved(list, d.id.trim());
      return;
    } catch (e) {
      if (onError(e)) return;
      if (e instanceof FieldError) {
        const f = e.field as keyof Draft;
        const onScreen = KNOWN.has(f) && !(f === 'type' && !adding) && !(f === 'user' && d.type === 'v380');
        if (onScreen) showErrors({ [f]: sentence(e.message) });
        else setFormError(sentence(e.message));
      } else if (e instanceof ApplyFailedError) {
        setFormError("Couldn't save. Nothing was changed.");
      } else {
        setFormError("Couldn't reach the server. Nothing was changed.");
      }
    } finally {
      setBusy(false);
    }
  }

  const saved = !!cam?.login.set;
  const typeName = d.type === 'tapo' ? 'Tapo' : 'V380';
  return (
    <Sheet box={box} title={cam ? `Edit ${cam.label}` : 'Add camera'}>
      <form ref={form} noValidate onSubmit={submit}>
        <div class="sheet-body">
          {adding ? (
            <Radios
              name="type"
              legend="Type"
              value={d.type}
              onValue={set('type')}
              error={errors.type}
              choices={[
                { value: 'tapo', label: 'Tapo' },
                { value: 'v380', label: 'V380', disabled: !decoder, hint: decoder ? undefined : 'needs the V380 decoder' },
              ]}
            />
          ) : (
            <p class="field static">
              <span class="static-name">Type</span> {typeName}
            </p>
          )}
          <TextField
            name="id"
            label="Id"
            value={d.id}
            onValue={set('id')}
            error={errors.id}
            placeholder={ID_HINT.replace('tapo', d.type)}
            hint={adding ? "Lowercase letters, digits and -. Use the router's reservation name." : 'Changing it renames the camera.'}
          />
          <TextField
            name="address"
            label="Address"
            value={d.address}
            onValue={set('address')}
            error={errors.address}
            inputMode="decimal"
            placeholder="e.g. 192.168.20.50"
          />
          <TextField
            name="label"
            label="Label"
            value={d.label}
            onValue={set('label')}
            error={errors.label}
            maxLength={40}
            hint="Shown on the camera tile."
          />
          {d.type === 'tapo' ? (
            <Radios
              name="quality"
              legend="Quality"
              value={d.quality}
              onValue={set('quality')}
              error={errors.quality}
              choices={[
                { value: 'sd', label: 'SD' },
                { value: 'hd', label: 'HD' },
              ]}
            />
          ) : (
            <>
              <TextField
                name="device"
                label="Device number"
                value={d.device}
                onValue={set('device')}
                error={errors.device}
                inputMode="numeric"
              />
              <Radios
                name="lens"
                legend="Default lens"
                value={d.lens}
                onValue={set('lens')}
                error={errors.lens}
                choices={LENSES.map(([value, label]) => ({ value, label }))}
              />
            </>
          )}
          <fieldset class="field group">
            <legend>Login</legend>
            {d.type === 'tapo' && (
              <TextField
                name="user"
                label="Tapo username"
                type="password"
                autocomplete="new-password"
                value={d.user}
                onValue={set('user')}
                error={errors.user}
                placeholder={saved ? SAVED : undefined}
              />
            )}
            <TextField
              name="password"
              label={d.type === 'tapo' ? 'Tapo password' : 'V380 password'}
              type="password"
              autocomplete="new-password"
              value={d.password}
              onValue={set('password')}
              error={errors.password}
              placeholder={saved ? SAVED : undefined}
            />
          </fieldset>
          <details class="field group" open={portsOpen} onToggle={(e) => setPortsOpen((e.target as HTMLDetailsElement).open)}>
            <summary>Ports (optional)</summary>
            <TextField
              name="port"
              label="Stream port"
              value={d.port}
              onValue={set('port')}
              error={errors.port}
              inputMode="numeric"
              placeholder={d.type === 'tapo' ? '554' : '8800'}
            />
            <TextField
              name="probe"
              label="Probe port"
              value={d.probe}
              onValue={set('probe')}
              error={errors.probe}
              inputMode="numeric"
              placeholder={d.type === 'tapo' ? '2020' : 'same as stream port'}
              hint="Leave blank for the default."
            />
          </details>
        </div>
        <p class="form-error" role="alert">
          {formError}
        </p>
        <div class="sheet-actions">
          <button type="button" class="btn" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button type="submit" class="btn primary" ref={save} disabled={busy}>
            {busy ? 'Saving…' : 'Save'}
          </button>
        </div>
      </form>
    </Sheet>
  );
}
