import { Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './DeleteContainerModal.module.css';

/** Ownership category determining the risk disclosures shown before deletion. */
export type DeleteTargetKind = 'managed-app' | 'imported-app' | 'foreign-container';

/** Description of the container or app pending confirmation for deletion. */
export interface DeleteTarget {
  readonly kind: DeleteTargetKind;
  readonly name: string;
  readonly id?: string | undefined;
  readonly projectName?: string | undefined;
  readonly origin?: 'deploy' | 'import' | 'marketplace' | 'system' | undefined;
  readonly image?: string | undefined;
  readonly containerCount?: number | undefined;
}

/** Props for the deletion confirmation modal. */
interface DeleteContainerModalProps {
  readonly target: DeleteTarget;
  readonly isDeleting?: boolean;
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  readonly onClose: () => void;
}

/**
 * Confirms deletion of a managed app, imported Compose stack, or unmanaged container
 * with ownership-specific risk and cleanup disclosures.
 * @param props - Target metadata and confirmation/close callbacks.
 * @returns Confirmation dialog element.
 */
export function DeleteContainerModal(props: DeleteContainerModalProps): JSX.Element {
  const handleClose = (): void => {
    if (props.isDeleting) return;
    props.onClose();
  };
  const setDialogElement = useFocusTrap(handleClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) handleClose();
  };

  const titleText = (): string => {
    if (props.target.kind === 'foreign-container') return `Delete container ${props.target.name}?`;
    if (props.target.kind === 'imported-app') return `Delete imported app ${props.target.name}?`;
    return `Delete app ${props.target.name}?`;
  };

  const confirmLabel = (): string => {
    if (props.isDeleting) return 'Deleting...';
    if (props.target.kind === 'foreign-container') return 'Delete container only';
    return 'Delete app';
  };

  return (
    <div class={sharedStyles.modalBackdropTop} onClick={handleBackdropClick}>
      <section
        class={sharedStyles.modalDialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="delete-container-title"
        tabindex="-1"
      >
        <header class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Confirm deletion</p>
            <h2 id="delete-container-title">{titleText()}</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={props.isDeleting}
            onClick={handleClose}
          >
            ×
          </button>
        </header>

        <Show when={props.target.image || props.target.projectName}>
          <p class={styles.summary}>
            <Show when={props.target.image}>
              Image: <b>{props.target.image}</b>
            </Show>
            <Show when={props.target.image && props.target.projectName}> • </Show>
            <Show when={props.target.projectName}>
              Compose project: <b>{props.target.projectName}</b>
            </Show>
          </p>
        </Show>

        <Show
          when={
            props.target.kind === 'managed-app' &&
            props.target.origin !== 'import' &&
            props.target.origin !== 'system'
          }
        >
          <div class={`${sharedStyles.calloutDanger} ${styles.calloutStack}`} role="alert">
            <strong>All app data and volumes will be permanently deleted.</strong>
            <ul class={styles.riskList}>
              <li>Stops and removes all containers in this app stack.</li>
              <li>Removes the app&apos;s Compose workspace, local hostname route, and volumes.</li>
              <li>This action cannot be undone.</li>
            </ul>
          </div>
        </Show>

        <Show
          when={
            props.target.kind === 'imported-app' ||
            (props.target.kind === 'managed-app' &&
              (props.target.origin === 'import' || props.target.origin === 'system'))
          }
        >
          <div class={`${sharedStyles.calloutNotice} ${styles.calloutStack}`} role="alert">
            <strong>Imported app — external files and volumes are preserved.</strong>
            <ul class={styles.riskList}>
              <li>
                Stops and removes{' '}
                {props.target.containerCount && props.target.containerCount > 1
                  ? `all ${props.target.containerCount} containers in this stack`
                  : 'the container for this app'}
                .
              </li>
              <li>Removes Homestead&apos;s import record and stored normalized Compose copy.</li>
              <li>
                Does <b>not</b> delete your original external Compose file, host folders, or Docker
                volumes.
              </li>
            </ul>
          </div>
        </Show>

        <Show when={props.target.kind === 'foreign-container'}>
          <div class={`${sharedStyles.calloutNotice} ${styles.calloutStack}`} role="alert">
            <strong>This container is not managed by Homestead. Deletion cannot be undone.</strong>
            <ul class={styles.riskList}>
              <li>Only the container itself is removed (stops gracefully first if running).</li>
              <li>
                <b>No cleanup is performed:</b> named/anonymous Docker volumes, bind-mounted host
                folders, custom networks, pulled images, and external Compose files remain on disk.
              </li>
              <li>
                Other containers or services on this host may depend on it (for example, shared
                databases).
              </li>
              <Show when={props.target.projectName}>
                <li>
                  This container belongs to external Compose project{' '}
                  <b>{props.target.projectName}</b>. Deleting it here leaves that Compose file out
                  of sync; running <code>docker compose up</code> later may recreate it.
                </li>
              </Show>
            </ul>
          </div>
        </Show>

        <Show when={props.error}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {props.error}
          </div>
        </Show>

        <div class={sharedStyles.modalActions}>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            disabled={props.isDeleting}
            onClick={handleClose}
          >
            Cancel
          </button>
          <button
            type="button"
            class={sharedStyles.dangerAction}
            disabled={props.isDeleting}
            onClick={props.onConfirm}
          >
            {confirmLabel()}
          </button>
        </div>
      </section>
    </div>
  );
}
