import { fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal, Show, type JSX } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { useFocusTrap } from './useFocusTrap';

function DialogFixture(props: { readonly onClose: () => void }): JSX.Element {
  const ref = useFocusTrap(props.onClose);
  return (
    <div ref={ref} role="dialog" aria-modal="true" tabindex="-1">
      <button type="button">First</button>
    </div>
  );
}

describe('useFocusTrap', () => {
  it('calls onClose on Escape and cleans up the listener on unmount', () => {
    const onClose = vi.fn();
    const [open, setOpen] = createSignal(true);

    render(() => (
      <Show when={open()}>
        <DialogFixture onClose={onClose} />
      </Show>
    ));

    expect(screen.getByRole('dialog')).toBeTruthy();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    setOpen(false);
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
