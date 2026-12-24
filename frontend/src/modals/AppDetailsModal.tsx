import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { StatusBadge } from '@/components/StatusBadge';
import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, AppStatus } from '@/types/appTypes';
import styles from './AppDetailsModal.module.css';
import { AppLogsPanel } from './AppLogsPanel';
import { AppOverviewPanel } from './AppOverviewPanel';

/** Live app state and callbacks used by the app details dialog. */
interface AppDetailsModalProps {
  readonly app: Accessor<AppStack>;
  readonly busy: Accessor<boolean>;
  readonly status: Accessor<AppStatus>;
  readonly actionError?: Accessor<string>;
  readonly onClose: () => void;
  readonly onStart: () => void;
  readonly onStop: () => void;
  readonly onDelete: () => void;
  readonly onSaveConfiguration: (domain: string, port: number) => Promise<void>;
}

/** Presents app configuration and a separate tab for recent logs. */
export function AppDetailsModal(props: AppDetailsModalProps): JSX.Element {
  const [activeTab, setActiveTab] = createSignal<'configuration' | 'logs'>('configuration');
  const setDialogElement = useFocusTrap(props.onClose);

  /** Closes the dialog only when the backdrop itself was clicked. */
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
        aria-labelledby="app-details-title"
        tabindex="-1"
      >
        <header class={styles.header}>
          <div>
            <p class={sharedStyles.eyebrow}>Application</p>
            <h2 id="app-details-title">{props.app().app_name}</h2>
          </div>
          <StatusBadge status={props.status} busy={props.busy} />
          <button type="button" class={sharedStyles.modalCloseButton} aria-label="Close" onClick={props.onClose}>×</button>
        </header>
        <div class={styles.tabs} role="tablist" aria-label="Application details">
          <button
            type="button"
            id="configuration-tab"
            role="tab"
            aria-selected={activeTab() === 'configuration'}
            aria-controls="configuration-panel"
            class={activeTab() === 'configuration' ? styles.activeTab : styles.tab}
            onClick={() => setActiveTab('configuration')}
          >
            Configuration
          </button>
          <button
            type="button"
            id="logs-tab"
            role="tab"
            aria-selected={activeTab() === 'logs'}
            aria-controls="logs-panel"
            class={activeTab() === 'logs' ? styles.activeTab : styles.tab}
            onClick={() => setActiveTab('logs')}
          >
            Logs
          </button>
        </div>
        <div class={styles.tabContent}>
          <div
            id="configuration-panel"
            class={styles.configurationPanel}
            role="tabpanel"
            aria-labelledby="configuration-tab"
            hidden={activeTab() !== 'configuration'}
          >
            <Show when={activeTab() === 'configuration'}>
              <AppOverviewPanel
                app={props.app}
                busy={props.busy}
                actionError={props.actionError}
                onStart={props.onStart}
                onStop={props.onStop}
                onDelete={props.onDelete}
                onSaveConfiguration={props.onSaveConfiguration}
              />
            </Show>
          </div>
          <div
            id="logs-panel"
            class={styles.logsTabPanel}
            role="tabpanel"
            aria-labelledby="logs-tab"
            hidden={activeTab() !== 'logs'}
          >
            <Show when={activeTab() === 'logs'}>
              <AppLogsPanel appName={props.app().app_name} />
            </Show>
          </div>
        </div>
      </section>
    </div>
  );
}
