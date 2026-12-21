// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { useLens, type Lens } from './lens';

let root: HTMLElement;
let current: [Lens, (l: Lens) => void];
function Probe({ id, server }: { id: string; server: Lens }) {
  current = useLens(id, server);
  return <span>{current[0]}</span>;
}
const show = (server: Lens) => act(() => render(<Probe id="cam" server={server} />, root));

beforeEach(() => {
  localStorage.clear();
  root = document.createElement('div');
  document.body.appendChild(root);
});
afterEach(() => {
  render(null, root);
  root.remove();
});

describe('useLens', () => {
  it('uses the server lens when nothing is stored', () => {
    show('top');
    expect(current[0]).toBe('top');
  });

  it('keeps the override while the server lens is unchanged', () => {
    localStorage.setItem('cctv.lens.cam', JSON.stringify({ lens: 'bottom', base: 'top' }));
    show('top');
    expect(current[0]).toBe('bottom');
  });

  it('drops the override and its key when the server lens changed', () => {
    localStorage.setItem('cctv.lens.cam', JSON.stringify({ lens: 'bottom', base: 'top' }));
    show('both');
    expect(current[0]).toBe('both');
    expect(localStorage.getItem('cctv.lens.cam')).toBeNull();
  });

  it('migrates an old plain value as base both', () => {
    localStorage.setItem('cctv.lens.cam', 'top');
    show('both');
    expect(current[0]).toBe('top');
    // server lens is not both: the old value is dropped
    render(null, root);
    show('bottom');
    expect(current[0]).toBe('bottom');
    expect(localStorage.getItem('cctv.lens.cam')).toBeNull();
  });

  it('ignores junk', () => {
    localStorage.setItem('cctv.lens.cam', '{"lens":"sideways","base":"both"}');
    show('top');
    expect(current[0]).toBe('top');
    localStorage.setItem('cctv.lens.cam', 'sideways');
    render(null, root);
    show('top');
    expect(current[0]).toBe('top');
  });

  it('choosing stores lens and the server base', () => {
    show('top');
    act(() => current[1]('bottom'));
    expect(current[0]).toBe('bottom');
    expect(JSON.parse(localStorage.getItem('cctv.lens.cam')!)).toEqual({ lens: 'bottom', base: 'top' });
  });
});
