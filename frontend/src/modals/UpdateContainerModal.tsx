import { Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './DeleteContainerModal.module.css';

/** Description of the container or app pending confirmation for image refresh. */
export interface UpdateTarget {
  readonly kind: 'container' | 'app';
  readonly name: string;
  readonly id?: string | undefined;
  readonly image?: string | undefined;
  readonly projectName?: string | undefined;
  readonly isMultiContainerStack?: boolean | undefined;
}

/** Props for the container/app image update confirmation dialog. */
interface UpdateContainerModalProps {
  readonly target: UpdateTarget;
  readonly isUpdating?: boolean | undefined;
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  readonly onClose: () => void;
}

/**
 * Confirms an image refresh update, highlighting the update scope and warning about
 * potential sibling-service compatibility risks when updating one container in a stack.
 * @param props - Target metadata, progress/error state, and confirmation callbacks.
 * @returns Confirmation dialog element.
 */
export function UpdateContainerModal(props: UpdateContainerModalProps): JSX.Element {
  const setDialogElement = useFocusTrap(props.onClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) props.onClose();
  };

  const titleText = (): string =>
    props.target.kind === 'app'
      ? `Update app ${props.target.name}?`
      : `Update container ${props.target.name}?`;

  const confirmLabel = (): string => {
    if (props.isUpdating) return 'Updating...';
    return props.target.kind === 'app' ? 'Pull & update stack' : 'Pull & update container';
  };

  return (
    <div class={sharedStyles.modalBackdropTop} onClick={handleBackdropClick}>
      <section
        class={sharedStyles.modalDialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="update-container-title"
        tabindex="-1"
      >
        <header class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Confirm image update</p>
            <h2 id="update-container-title">{titleText()}</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            onClick={props.onClose}
          >
            ×
          </button>
        </header>

        <Show when={props.target.image || props.target.projectName}>
          <p class={styles.summary}>
            <Show when={props.target.image}>Image: <b>{props.target.image}</b></Show>
            <Show when={props.target.image && props.target.projectName}> • </Show>
            <Show when={props.target.projectName}>Compose project: <b>{props.target.projectName}</b></Show>
          </p>
        </Show>

        <div class={`${sharedStyles.calloutInfo} ${styles.calloutStack}`}>
          <strong>
            {props.target.kind === 'app'
              ? 'Scope: Whole app stack (docker compose pull && up -d)'
              : 'Scope: Single container only (docker compose pull <service> && up -d --no-deps <service>)'}
          </strong>
          <ul class={styles.riskList}>
            <li>Pulls the latest image matching the current tag and recreates the container(s).</li>
            <li>Named volumes and persistent data are preserved.</li>
            <li>The container will briefly restart while applying the update.</li>
          </ul>
        </div>

        <Show when={props.target.kind === 'container' && props.target.isMultiContainerStack}>
          <div class={`${sharedStyles.calloutNotice} ${styles.calloutStack}`} role="alert">
            <strong>Single-container stack update warning</strong>
            <p class={styles.summary}>
              This container belongs to a multi-container Compose stack. Updating it alone with{' '}
              <code>--no-deps</code> may introduce version mismatches with sibling services (for example,
              database schemas or shared APIs). Consider updating the whole stack instead.
            </p>
          </div>
        </Show>

        <Show when={props.error}>
          <div class={sharedStyles.calloutDanger} role="alert">{props.error}</div>
        </Show>

        <div class={sharedStyles.modalActions}>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            disabled={props.isUpdating}
            onClick={props.onClose}
          >
            Cancel
          </button>
          <button
            type="button"
            class={sharedStyles.primaryAction}
            disabled={props.isUpdating}
            onClick={props.onConfirm}
          >
            {confirmLabel()}
          </button>
        </div>
      </section>
    </div>
  );
}
