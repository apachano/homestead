import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { HeaderMenu } from './HeaderMenu';

describe('HeaderMenu', () => {
  afterEach(() => cleanup());

  it('opens dropdown, invokes Updates and theme callbacks, and closes after selection', () => {
    const onOpenUpdates = vi.fn();
    const onToggleTheme = vi.fn();
    render(() => (
      <HeaderMenu
        mode={() => 'dark'}
        availableUpdateVersion={() => undefined}
        onOpenUpdates={onOpenUpdates}
        onToggleTheme={onToggleTheme}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Menu' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Updates' }));
    expect(onOpenUpdates).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Menu' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Light theme' }));
    expect(onToggleTheme).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('highlights available updates and closes on Escape or outside click', () => {
    render(() => (
      <div>
        <span data-testid="outside">Outside</span>
        <HeaderMenu
          mode={() => 'light'}
          availableUpdateVersion={() => '0.2.0'}
          onOpenUpdates={vi.fn()}
          onToggleTheme={vi.fn()}
        />
      </div>
    ));

    const trigger = screen.getByRole('button', { name: 'Menu (update available)' });
    fireEvent.click(trigger);
    expect(screen.getByRole('menuitem', { name: 'Update v0.2.0' })).toBeTruthy();
    expect(screen.getByRole('menuitem', { name: 'Dark theme' })).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(trigger);
    fireEvent.pointerDown(screen.getByTestId('outside'));
    expect(screen.queryByRole('menu')).toBeNull();
  });
});
