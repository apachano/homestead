import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { StatusBadge } from '@/components/StatusBadge';
import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, AppStatus, ImportedApp } from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import { AppComposePanel } from './AppComposePanel';
import styles from './AppDetailsModal.module.css';
import { AppLogsPanel } from './AppLogsPanel';
import { AppOverviewPanel } from './AppOverviewPanel';

/** Live app or imported project state and callbacks used by the app details dialog. */
interface AppDetailsModalProps {
  readonly app?: Accessor<AppStack>;
  readonly importedApp?: Accessor<ImportedApp>;
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly pendingContainers: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly busy: Accessor<boolean>;
  readonly status?: Accessor<AppStatus>;
  readonly actionError?: Accessor<string>;
  readonly onClose: () => void;
  readonly onStart?: () => void;
  readonly onStop?: () => void;
  readonly onRestart?: () => void;
  readonly onDelete: () => void;
  readonly onSaveConfiguration?: (domain: string, port: number) => Promise<void>;
  readonly onComposeApplied: () => void;
  readonly onStartContainer: (containerID: string) => void;
  readonly onStopContainer: (containerID: string) => void;
  readonly onRestartContainer: (containerID: string) => void;
}

/**
 * Presents app configuration (with stack container list), Compose file, and recent logs
 * for Homestead-managed apps, or read-only details and Compose copy for imported projects.
 * @param props - Managed or imported app data, containers, and action callbacks.
 * @returns App details dialog element.
 */
export function AppDetailsModal(props: AppDetailsModalProps): JSX.Element {
  const [activeTab, setActiveTab] = createSignal<'configuration' | 'compose' | 'logs'>('configuration');
  const [selectedLogContainerID, setSelectedLogContainerID] = createSignal('');
  const setDialogElement = useFocusTrap(props.onClose);

  /** Closes the dialog only when the backdrop itself was clicked. */
  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) props.onClose();
  };

  /** Opens the Logs tab pre-filtered to a specific container inside the stack. */
  const handleViewContainerLogs = (containerID: string): void => {
    setSelectedLogContainerID(containerID);
    setActiveTab('logs');
  };

  const isManaged = (): boolean => props.app !== undefined;
  const title = (): string => props.app?.().app_name ?? props.importedApp?.().project_name ?? '';
  const composeIdentifier = (): string => props.app?.().app_name ?? props.importedApp?.().project_name ?? '';
  let tabListElement: HTMLDivElement | undefined;

  const availableTabs = (): readonly ('configuration' | 'compose' | 'logs')[] =>
    ['configuration', 'compose', 'logs'];

  /** Implements roving keyboard navigation across visible tabs per the ARIA tab pattern. */
  const handleTabKeydown = (event: KeyboardEvent): void => {
    const tabs = availableTabs();
    const currentIndex = tabs.indexOf(activeTab());
    let nextIndex = currentIndex;
    if (event.key === 'ArrowRight') nextIndex = (currentIndex + 1) % tabs.length;
    else if (event.key === 'ArrowLeft') nextIndex = (currentIndex - 1 + tabs.length) % tabs.length;
    else if (event.key === 'Home') nextIndex = 0;
    else if (event.key === 'End') nextIndex = tabs.length - 1;
    else return;

    event.preventDefault();
    const nextTab = tabs[nextIndex];
    if (!nextTab) return;
    setActiveTab(nextTab);
    tabListElement?.querySelector<HTMLButtonElement>(`#${nextTab}-tab`)?.focus();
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
            <p class={sharedStyles.eyebrow}>{isManaged() ? 'Application' : 'Imported Application'}</p>
            <h2 id="app-details-title">{title()}</h2>
          </div>
          <Show
            when={props.status}
            fallback={<span class={styles.statusPill}>Imported</span>}
          >
            {(status) => <StatusBadge status={status()} busy={props.busy} />}
          </Show>
          <button type="button" class={sharedStyles.modalCloseButton} aria-label="Close" onClick={props.onClose}>×</button>
        </header>
        <div
          ref={tabListElement}
          class={styles.tabs}
          role="tablist"
          aria-label="Application details"
          onKeyDown={handleTabKeydown}
        >
          <button
            type="button"
            id="configuration-tab"
            role="tab"
            tabIndex={activeTab() === 'configuration' ? 0 : -1}
            aria-selected={activeTab() === 'configuration'}
            aria-controls="configuration-panel"
            class={activeTab() === 'configuration' ? styles.activeTab : styles.tab}
            onClick={() => setActiveTab('configuration')}
          >
            Configuration
          </button>
          <button
            type="button"
            id="compose-tab"
            role="tab"
            tabIndex={activeTab() === 'compose' ? 0 : -1}
            aria-selected={activeTab() === 'compose'}
            aria-controls="compose-panel"
            class={activeTab() === 'compose' ? styles.activeTab : styles.tab}
            onClick={() => setActiveTab('compose')}
          >
            Compose
          </button>
          <button
            type="button"
            id="logs-tab"
            role="tab"
            tabIndex={activeTab() === 'logs' ? 0 : -1}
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
                {...(props.app ? { app: props.app } : {})}
                {...(props.importedApp ? { importedApp: props.importedApp } : {})}
                containers={props.containers}
                pendingContainers={props.pendingContainers}
                dockerReachable={props.dockerReachable}
                busy={props.busy}
                actionError={props.actionError}
                {...(props.onStart ? { onStart: props.onStart } : {})}
                {...(props.onStop ? { onStop: props.onStop } : {})}
                {...(props.onRestart ? { onRestart: props.onRestart } : {})}
                onDelete={props.onDelete}
                {...(props.onSaveConfiguration ? { onSaveConfiguration: props.onSaveConfiguration } : {})}
                onStartContainer={props.onStartContainer}
                onStopContainer={props.onStopContainer}
                onRestartContainer={props.onRestartContainer}
                onViewContainerLogs={handleViewContainerLogs}
              />
            </Show>
          </div>
          <div
            id="compose-panel"
            class={styles.logsTabPanel}
            role="tabpanel"
            aria-labelledby="compose-tab"
            hidden={activeTab() !== 'compose'}
          >
            <Show when={activeTab() === 'compose'}>
              <AppComposePanel
                kind={isManaged() ? 'managed' : 'imported'}
                identifier={composeIdentifier()}
                busy={props.busy}
                onApplied={props.onComposeApplied}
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
              <AppLogsPanel
                appName={props.app?.().app_name}
                containers={props.containers}
                selectedContainerID={() => {
                  const chosen = selectedLogContainerID();
                  if (chosen) return chosen;
                  if (!props.app) return props.containers()[0]?.id ?? '';
                  return '';
                }}
                onSelectContainerID={setSelectedLogContainerID}
              />
            </Show>
          </div>
        </div>
      </section>
    </div>
  );
}
