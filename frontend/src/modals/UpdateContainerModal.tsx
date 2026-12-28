import { Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './DeleteContainerModal.module.css';

/** Description of the container, custom app, or Marketplace app pending confirmation for update/upgrade. */
export interface UpdateTarget {
  readonly kind: 'container' | 'app' | 'marketplace-app';
  readonly name: string;
  readonly id?: string | undefined;
  readonly image?: string | undefined;
  readonly projectName?: string | undefined;
  readonly currentVersion?: string | undefined;
  readonly targetVersion?: string | undefined;
  readonly isMultiContainerStack?: boolean | undefined;
}

/** Props for the container/app image update or Marketplace upgrade confirmation dialog. */
interface UpdateContainerModalProps {
  readonly target: UpdateTarget;
  readonly isUpdating?: boolean | undefined;
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  readonly onClose: () => void;
}

/**
 * Confirms an image refresh or Marketplace catalog upgrade, highlighting the update scope
 * and warning about potential sibling-service compatibility risks for single-container updates.
 * @param props - Target metadata, progress/error state, and confirmation callbacks.
 * @returns Confirmation dialog element.
 */
export function UpdateContainerModal(props: UpdateContainerModalProps): JSX.Element {
  const handleClose = (): void => {
    if (props.isUpdating) return;
    props.onClose();
  };
  const setDialogElement = useFocusTrap(handleClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) handleClose();
  };

  const eyebrowText = (): string =>
    props.target.kind === 'marketplace-app'
      ? 'Confirm Marketplace upgrade'
      : 'Confirm image update';

  const titleText = (): string => {
    if (props.target.kind === 'marketplace-app') {
      return props.target.targetVersion
        ? `Upgrade ${props.target.name} to v${props.target.targetVersion}?`
        : `Upgrade ${props.target.name}?`;
    }
    return props.target.kind === 'app'
      ? `Update app ${props.target.name}?`
      : `Update container ${props.target.name}?`;
  };

  const confirmLabel = (): string => {
    if (props.isUpdating) {
      return props.target.kind === 'marketplace-app' ? 'Upgrading...' : 'Updating...';
    }
    if (props.target.kind === 'marketplace-app') {
      return props.target.targetVersion
        ? `Upgrade to v${props.target.targetVersion}`
        : 'Upgrade app';
    }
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
            <p class={sharedStyles.eyebrow}>{eyebrowText()}</p>
            <h2 id="update-container-title">{titleText()}</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={props.isUpdating}
            onClick={handleClose}
          >
            ×
          </button>
        </header>

        <Show when={props.target.image || props.target.projectName || props.target.currentVersion}>
          <p class={styles.summary}>
            <Show when={props.target.currentVersion && props.target.targetVersion}>
              Version: <b>v{props.target.currentVersion}</b> → <b>v{props.target.targetVersion}</b>
            </Show>
            <Show when={props.target.image}>
              Image: <b>{props.target.image}</b>
            </Show>
            <Show when={props.target.image && props.target.projectName}> • </Show>
            <Show when={props.target.projectName}>
              Compose project: <b>{props.target.projectName}</b>
            </Show>
          </p>
        </Show>

        <div class={`${sharedStyles.calloutInfo} ${styles.calloutStack}`}>
          <Show
            when={props.target.kind === 'marketplace-app'}
            fallback={
              <>
                <strong>
                  {props.target.kind === 'app'
                    ? 'Scope: Whole app stack (docker compose pull && up -d)'
                    : 'Scope: Single container only (docker compose pull <service> && up -d --no-deps <service>)'}
                </strong>
                <ul class={styles.riskList}>
                  <li>
                    Pulls the latest image matching the current tag and recreates the container(s).
                  </li>
                  <li>Named volumes and persistent data are preserved.</li>
                  <li>The container will briefly restart while applying the update.</li>
                </ul>
              </>
            }
          >
            <strong>Scope: Full Marketplace Compose upgrade</strong>
            <ul class={styles.riskList}>
              <li>
                Backs up the current <code>docker-compose.yml</code> before applying the new catalog
                template.
              </li>
              <li>
                Validates the template against Homestead security policy and restores the previous
                file automatically if deployment fails.
              </li>
              <li>Named volumes and persistent app data are preserved.</li>
            </ul>
          </Show>
        </div>

        <Show when={props.target.kind === 'container' && props.target.isMultiContainerStack}>
          <div class={`${sharedStyles.calloutNotice} ${styles.calloutStack}`} role="alert">
            <strong>Single-container stack update warning</strong>
            <p class={styles.summary}>
              This container belongs to a multi-container Compose stack. Updating it alone with{' '}
              <code>--no-deps</code> may introduce version mismatches with sibling services (for
              example, database schemas or shared APIs). Consider updating the whole stack instead.
            </p>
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
