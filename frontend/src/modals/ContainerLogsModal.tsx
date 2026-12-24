import type { JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerTelemetry } from '@/types/containerTypes';
import styles from './AppDetailsModal.module.css';
import { AppLogsPanel } from './AppLogsPanel';

/** Props for the single-container logs dialog. */
interface ContainerLogsModalProps {
  readonly container: ContainerTelemetry;
  readonly onClose: () => void;
}

/**
 * Displays a bounded tail of combined stdout/stderr logs for any discovered container.
 * @param props - Target container metadata and close callback.
 * @returns Container logs dialog element.
 */
export function ContainerLogsModal(props: ContainerLogsModalProps): JSX.Element {
  const setDialogElement = useFocusTrap(props.onClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) props.onClose();
  };

  return (
    <div class={sharedStyles.modalBackdrop} onClick={handleBackdropClick}>
      <section
        class={styles.dialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="container-logs-title"
        tabindex="-1"
      >
        <header class={styles.header}>
          <div>
            <p class={sharedStyles.eyebrow}>Container Logs</p>
            <h2 id="container-logs-title">{props.container.name}</h2>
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
        <div class={styles.logsTabPanel}>
          <AppLogsPanel fixedContainerID={props.container.id} />
        </div>
      </section>
    </div>
  );
}
