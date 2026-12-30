import { createEffect, createSignal, onCleanup, Show, type Accessor, type JSX } from 'solid-js';

import type { ThemeMode } from '@/context/ThemeContext';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './HeaderMenu.module.css';

/** Inputs and actions for the header overflow dropdown menu. */
interface HeaderMenuProps {
  readonly mode: Accessor<ThemeMode>;
  readonly availableUpdateVersion: Accessor<string | undefined>;
  readonly onOpenSettings?: () => void;
  readonly onOpenUpdates: () => void;
  readonly onToggleTheme: () => void;
  readonly onSignOut?: (() => void) | undefined;
}

/**
 * Collapses manager updates and theme switching into a single header dropdown menu.
 * @param props - Reactive theme/update state and action callbacks.
 * @returns Trigger button and conditionally rendered menu element.
 */
export function HeaderMenu(props: HeaderMenuProps): JSX.Element {
  const [isOpen, setIsOpen] = createSignal(false);
  let containerElement: HTMLDivElement | undefined;

  const closeMenu = (): void => {
    setIsOpen(false);
  };

  const handleToggle = (): void => {
    setIsOpen((open) => !open);
  };

  const handleOpenSettings = (): void => {
    closeMenu();
    props.onOpenSettings?.();
  };

  const handleOpenUpdates = (): void => {
    closeMenu();
    props.onOpenUpdates();
  };

  const handleToggleTheme = (): void => {
    closeMenu();
    props.onToggleTheme();
  };

  const handlePointerDown = (event: PointerEvent): void => {
    if (
      containerElement &&
      event.target instanceof Node &&
      !containerElement.contains(event.target)
    ) {
      closeMenu();
    }
  };

  const handleKeydown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      closeMenu();
    }
  };

  createEffect((): void => {
    if (!isOpen()) return;
    document.addEventListener('pointerdown', handlePointerDown);
    window.addEventListener('keydown', handleKeydown);
    onCleanup((): void => {
      document.removeEventListener('pointerdown', handlePointerDown);
      window.removeEventListener('keydown', handleKeydown);
    });
  });

  const updatesLabel = (): string => {
    const version = props.availableUpdateVersion();
    return version ? `Update v${version}` : 'Updates';
  };

  return (
    <div class={styles.wrapper} ref={containerElement}>
      <button
        type="button"
        class={`${sharedStyles.secondaryAction} ${styles.trigger}`}
        aria-haspopup="menu"
        aria-expanded={isOpen()}
        aria-label={props.availableUpdateVersion() ? 'Menu (update available)' : 'Menu'}
        onClick={handleToggle}
      >
        <Show when={props.availableUpdateVersion()}>
          <span class={styles.updateDot} aria-hidden="true" />
        </Show>
        <span>Menu</span>
        <span aria-hidden="true">▾</span>
      </button>
      <Show when={isOpen()}>
        <div class={styles.menu} role="menu" aria-label="Manager actions">
          <Show when={props.onOpenSettings}>
            <button
              type="button"
              role="menuitem"
              class={styles.menuItem}
              onClick={handleOpenSettings}
            >
              Settings
            </button>
          </Show>
          <button
            type="button"
            role="menuitem"
            class={props.availableUpdateVersion() ? styles.menuItemHighlight : styles.menuItem}
            onClick={handleOpenUpdates}
          >
            {updatesLabel()}
          </button>
          <button type="button" role="menuitem" class={styles.menuItem} onClick={handleToggleTheme}>
            {props.mode() === 'dark' ? 'Light' : 'Dark'} theme
          </button>
          <Show when={props.onSignOut}>
            {(signOut) => (
              <button
                type="button"
                role="menuitem"
                class={styles.menuItem}
                onClick={() => {
                  closeMenu();
                  signOut()();
                }}
              >
                Sign out
              </button>
            )}
          </Show>
        </div>
      </Show>
    </div>
  );
}
