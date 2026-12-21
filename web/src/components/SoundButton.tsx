// Speaker toggle for a camera with audio, used on the grid tile and full screen.
// aria-pressed says whether its sound is on; the label names the camera.

export type SoundButtonProps = {
  label: string;
  on: boolean;
  onToggle: () => void;
  class?: string;
};

export function SoundButton({ label, on, onToggle, class: cls }: SoundButtonProps) {
  return (
    <button
      type="button"
      class={`sound${cls ? ` ${cls}` : ''}`}
      aria-pressed={on}
      aria-label={`Sound: ${label}`}
      title={on ? 'Mute' : 'Sound on'}
      onClick={onToggle}
    >
      <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false">
        <path d="M4 9h4l5-4v14l-5-4H4z" fill="currentColor" />
        {on ? (
          <path d="M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
        ) : (
          <path d="M16.5 9.5l5 5M21.5 9.5l-5 5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
        )}
      </svg>
    </button>
  );
}
