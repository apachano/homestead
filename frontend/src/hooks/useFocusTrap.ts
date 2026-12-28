import { onCleanup, onMount } from 'solid-js';

/** Interactive descendants eligible for keyboard focus within a dialog. */
const FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * Traps keyboard focus in a dialog and restores focus when it closes.
 * @param onClose - Callback invoked when Escape is pressed.
 * @returns A ref callback for the dialog element.
 */
export function useFocusTrap(onClose: () => void): (element: HTMLElement) => void {
  const previouslyFocused =
    document.activeElement instanceof HTMLElement ? document.activeElement : null;
  let dialogElement: HTMLElement | undefined;

  /** Returns true when this dialog is the top-most open dialog in DOM order. */
  const isTopDialog = (): boolean => {
    if (!dialogElement) return false;
    const dialogs = document.querySelectorAll('[role="dialog"]');
    return dialogs[dialogs.length - 1] === dialogElement;
  };

  /** Handles Escape dismissal and keeps Tab navigation inside the top-most dialog. */
  const handleKeydown = (event: KeyboardEvent): void => {
    if (!isTopDialog()) return;
    if (event.key === 'Escape') {
      onClose();
      return;
    }
    if (event.key !== 'Tab' || !dialogElement) return;

    const focusableElements = Array.from(
      dialogElement.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
    );
    const firstElement = focusableElements[0];
    const lastElement = focusableElements[focusableElements.length - 1];
    if (!firstElement || !lastElement) {
      event.preventDefault();
      dialogElement.focus();
      return;
    }
    if (
      event.shiftKey &&
      (document.activeElement === firstElement || !dialogElement.contains(document.activeElement))
    ) {
      event.preventDefault();
      lastElement.focus();
    } else if (
      !event.shiftKey &&
      (document.activeElement === lastElement || !dialogElement.contains(document.activeElement))
    ) {
      event.preventDefault();
      firstElement.focus();
    }
  };

  onMount((): void => {
    window.addEventListener('keydown', handleKeydown);
    dialogElement?.querySelector<HTMLElement>(FOCUSABLE_SELECTOR)?.focus();
  });

  onCleanup((): void => {
    window.removeEventListener('keydown', handleKeydown);
    previouslyFocused?.focus();
  });

  return (element: HTMLElement): void => {
    dialogElement = element;
  };
}
