import { For, Show, type Accessor, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerTelemetry } from '@/types/containerTypes';
import styles from './CoreServicesModal.module.css';

interface CoreServicesModalProps {
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly onOpenSecurity: () => void;
  readonly onClose: () => void;
}

/**
 * Displays the grouped Core Services stack (docker-socket-proxy, Caddy, Rauthy)
 * as a single read-only view while Safe Mode is enabled.
 */
export function CoreServicesModal(props: CoreServicesModalProps): JSX.Element {
  const dialogRef = useFocusTrap(props.onClose);

  const roleLabel = (name: string): string => {
    const clean = name.replace(/^\//, '');
    if (clean.startsWith('homestead-docker-socket-proxy')) return 'System · Docker API proxy';
    if (clean === 'homestead-caddy') return 'Core Proxy · Local HTTPS';
    if (clean === 'homestead-rauthy') return 'Core Auth · Rauthy SSO & Passkeys';
    return 'Core service';
  };

  return (
    <div
      class={sharedStyles.modalBackdrop}
      role="presentation"
      onClick={(event) => {
        if (event.target === event.currentTarget) props.onClose();
      }}
    >
      <div
        ref={dialogRef}
        class={sharedStyles.modalDialog}
        role="dialog"
        aria-modal="true"
        aria-label="Core Services"
      >
        <div class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Protected by Safe Mode</p>
            <h2>Core Services</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            onClick={props.onClose}
          >
            ×
          </button>
        </div>

        <p class={styles.description}>
          Each service runs in its own isolated Compose project underneath. Turn off{' '}
          <b>Safe Mode</b> in Security &amp; Core to manage Caddy or Rauthy as regular apps with
          zero container recreation or data loss. <code>docker-socket-proxy</code> always stays
          protected.
        </p>

        <ul class={styles.list}>
          <For each={props.containers()}>
            {(container) => {
              const running = (): boolean => container.status === 'running';
              return (
                <li class={styles.item}>
                  <div class={styles.meta}>
                    <div class={styles.titleRow}>
                      <strong>{container.name.replace(/^\//, '')}</strong>
                      <span class={running() ? styles.badgeRunning : styles.badgeStopped}>
                        {container.status}
                      </span>
                    </div>
                    <span class={styles.sub}>{roleLabel(container.name)}</span>
                    <span class={styles.sub}>
                      {container.image} · <code>{container.id.slice(0, 12)}</code>
                    </span>
                  </div>
                </li>
              );
            }}
          </For>
        </ul>

        <Show when={props.containers().length === 0}>
          <p class={styles.description}>No core service containers are currently running.</p>
        </Show>

        <div class={sharedStyles.modalActions}>
          <button type="button" class={sharedStyles.secondaryAction} onClick={props.onClose}>
            Close
          </button>
          <button
            type="button"
            class={sharedStyles.primaryAction}
            onClick={() => {
              props.onClose();
              props.onOpenSecurity();
            }}
          >
            Security &amp; Core settings →
          </button>
        </div>
      </div>
    </div>
  );
}
