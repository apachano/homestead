import { Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './DeleteContainerModal.module.css';

interface DisableSafeModeModalProps {
  /** Optional description of the protected action that triggered this warning (e.g. "deploy a custom app"). */
  readonly actionLabel?: string | undefined;
  readonly isDisabling?: boolean;
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  readonly onClose: () => void;
}

/**
 * Shared warning dialog explaining all risks of turning off Safe Mode.
 * Shown both from Settings -> Security & Core ("Disable" button) and whenever
 * a user attempts a protected action while Safe Mode is enabled.
 */
export function DisableSafeModeModal(props: DisableSafeModeModalProps): JSX.Element {
  const handleClose = (): void => {
    if (props.isDisabling) return;
    props.onClose();
  };
  const setDialogElement = useFocusTrap(handleClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) handleClose();
  };

  return (
    <div class={sharedStyles.modalBackdropTop} onClick={handleBackdropClick}>
      <section
        class={sharedStyles.modalDialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="disable-safe-mode-title"
        tabindex="-1"
      >
        <header class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Safe Mode</p>
            <h2 id="disable-safe-mode-title">Disable Safe Mode?</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={props.isDisabling}
            onClick={handleClose}
          >
            ×
          </button>
        </header>

        <Show when={props.actionLabel}>
          {(label) => (
            <p class={styles.summary}>
              Turning off Safe Mode is required to <b>{label()}</b>.
            </p>
          )}
        </Show>

        <div class={`${sharedStyles.calloutDanger} ${styles.calloutStack}`} role="alert">
          <strong>Disabling Safe Mode unlocks advanced actions that can break your server:</strong>
          <ul class={styles.riskList}>
            <li>
              <b>Deploy Custom App</b> and <b>Import</b> accept Compose configurations outside
              Marketplace review (including host-level privileges and mounts).
            </li>
            <li>
              Unlocks raw <b>Compose</b> editing, arbitrary image updates, and{' '}
              <b>Migrate to Managed</b> on Marketplace apps.
            </li>
            <li>
              Unlocks migrating <b>Caddy</b> or <b>Rauthy</b> to Marketplace, switching proxy/SSO
              modes, and renaming the server hostname — misconfigurations can break HTTPS,{' '}
              <code>.local</code> routing, or SSO login.
            </li>
          </ul>
        </div>

        <div class={`${sharedStyles.calloutInfo} ${styles.calloutStack}`}>
          <p>
            Existing app containers and data volumes will <b>not</b> be deleted, and{' '}
            <code>docker-socket-proxy</code> always remains locked.
          </p>
        </div>

        <Show when={props.error}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {props.error}
          </div>
        </Show>

        <div class={sharedStyles.modalActions}>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            disabled={props.isDisabling}
            onClick={handleClose}
          >
            Cancel
          </button>
          <button
            type="button"
            class={sharedStyles.dangerAction}
            disabled={props.isDisabling}
            onClick={props.onConfirm}
          >
            {props.isDisabling ? 'Disabling...' : 'Turn off Safe Mode'}
          </button>
        </div>
      </section>
    </div>
  );
}
