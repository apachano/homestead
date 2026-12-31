import { createEffect, createSignal, Show, untrack, type Accessor, type JSX } from 'solid-js';

import { StatusBadge } from '@/components/StatusBadge';
import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, AppStatus, ImportedApp } from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import { deriveImportedStatus, type ImportedStackStatus } from '@/utils/containerStatus';
import { AppComposePanel } from './AppComposePanel';
import { AppConfigurationPanel } from './AppConfigurationPanel';
import styles from './AppDetailsModal.module.css';
import { AppDetailsPanel } from './AppDetailsPanel';
import { AppLogsPanel } from './AppLogsPanel';

/** Which tab should be active when opening the unified details modal. */
export type DetailsTab = 'details' | 'configuration' | 'compose' | 'logs';

/** Discriminated target displayed inside the unified details modal. */
interface AppDetailsModalProps {
  readonly app?: Accessor<AppStack>;
  readonly importedApp?: Accessor<ImportedApp>;
  readonly container?: Accessor<ContainerTelemetry>;
  readonly initialTab?: DetailsTab | undefined;
  readonly onTabChange?: (tab: DetailsTab) => void;
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly pendingContainers: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly busy: Accessor<boolean>;
  readonly safeMode?: Accessor<boolean>;
  readonly onRequestDisableSafeMode?:
    ((actionLabel: string, onDisabled?: () => void) => void) | undefined;
  readonly status?: Accessor<AppStatus>;
  readonly actionError?: Accessor<string>;
  readonly actionNotice?: Accessor<string>;
  readonly onClose: () => void;
  readonly onStart?: () => void;
  readonly onStop?: () => void;
  readonly onRestart?: () => void;
  readonly onUpdate?: () => void;
  readonly onUpgradeMarketplace?: () => void;
  readonly onDetach?: () => Promise<void>;
  readonly onCheckUpdates?: () => void;
  readonly isCheckingUpdates?: Accessor<boolean>;
  readonly onDelete: () => void;
  readonly onDeleteContainer?: (container: ContainerTelemetry) => void;
  readonly onUpdateContainer?: (container: ContainerTelemetry) => void;
  readonly onImportContainer?: (containerID: string) => void;
  readonly onPromoteSystemApp?: (id: 'caddy' | 'rauthy') => Promise<void>;
  readonly onSaveConfiguration?: (
    domain: string,
    port: number,
    requireSSO?: boolean,
  ) => Promise<void>;
  readonly onComposeApplied: () => void;
  readonly onStartContainer: (containerID: string) => void;
  readonly onStopContainer: (containerID: string) => void;
  readonly onRestartContainer: (containerID: string) => void;
}

/**
 * Unified details modal reused for Marketplace, Managed, Imported, System, and Foreign targets.
 * - Details tab is always shown with containers list and lifecycle actions.
 * - Configuration tab is shown for eligible modes (Marketplace, Managed, Imported).
 * - Compose tab is hidden while Safe Mode is enabled (read-only for System/Marketplace/Foreign).
 * - Logs tab is always shown.
 * @param props - Target metadata, matched containers, initial tab, and lifecycle callbacks.
 * @returns Details dialog element.
 */
export function AppDetailsModal(props: AppDetailsModalProps): JSX.Element {
  const [activeTab, setActiveTab] = createSignal<DetailsTab>(props.initialTab ?? 'details');
  const [selectedLogContainerID, setSelectedLogContainerID] = createSignal('');
  const setDialogElement = useFocusTrap(props.onClose);

  /** Closes the dialog only when the backdrop itself was clicked. */
  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) props.onClose();
  };

  const selectTab = (tab: DetailsTab): void => {
    setActiveTab(tab);
    props.onTabChange?.(tab);
  };

  /** Opens the Logs tab pre-filtered to a specific container inside the stack. */
  const handleViewContainerLogs = (containerID: string): void => {
    setSelectedLogContainerID(containerID);
    selectTab('logs');
  };

  const isContainerView = (): boolean => props.container !== undefined;
  const isManaged = (): boolean => props.app !== undefined;
  const isSafeModeOn = (): boolean => props.safeMode?.() === true;
  const showConfigurationTab = (): boolean => !isContainerView();
  const showComposeTab = (): boolean => !isSafeModeOn();
  const isRauthyContainer = (): boolean =>
    isContainerView() && props.container?.().name.replace(/^\//, '') === 'homestead-rauthy';
  const eyebrow = (): string => {
    if (isRauthyContainer()) return 'System';
    if (isManaged()) {
      return props.app?.().source === 'marketplace' ? 'Marketplace' : 'Managed';
    }
    if (isContainerView()) {
      return props.container?.().origin === 'foreign' ? 'Foreign' : 'System';
    }
    return 'Managed (Imported)';
  };
  const title = (): string => {
    if (isRauthyContainer()) return 'rauthy';
    if (
      isContainerView() &&
      props.container?.().origin === 'foreign' &&
      props.container?.().project_name &&
      props.containers().length > 1
    ) {
      return props.container?.().project_name ?? '';
    }
    return (
      props.app?.().app_name ?? props.importedApp?.().project_name ?? props.container?.().name ?? ''
    );
  };
  const composeKind = (): 'managed' | 'imported' | 'container' => {
    if (isManaged()) return 'managed';
    if (isContainerView()) return 'container';
    return 'imported';
  };
  const composeIdentifier = (): string =>
    props.app?.().app_name ?? props.importedApp?.().project_name ?? props.container?.().id ?? '';
  let tabListElement: HTMLDivElement | undefined;

  const availableTabs = (): readonly DetailsTab[] => {
    const tabs: DetailsTab[] = ['details'];
    if (showConfigurationTab()) tabs.push('configuration');
    if (showComposeTab()) tabs.push('compose');
    tabs.push('logs');
    return tabs;
  };

  let lastInitialTab = props.initialTab;
  createEffect((): void => {
    const requested = props.initialTab;
    if (requested === undefined || requested === lastInitialTab) return;
    lastInitialTab = requested;
    const tabs = untrack(availableTabs);
    setActiveTab(tabs.includes(requested) ? requested : 'details');
  });

  createEffect((): void => {
    const tabs = availableTabs();
    if (!tabs.includes(activeTab())) {
      selectTab('details');
    }
  });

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
    selectTab(nextTab);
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
            <p class={sharedStyles.eyebrow}>{eyebrow()}</p>
            <h2 id="app-details-title">{title()}</h2>
          </div>
          <div class={styles.headerStatus}>
            <Show
              when={props.status}
              fallback={
                <Show
                  when={props.container?.()}
                  fallback={((): JSX.Element => {
                    const importedStatus = (): ImportedStackStatus =>
                      deriveImportedStatus(props.containers(), props.pendingContainers());
                    const pillClass = (): string | undefined => {
                      if (importedStatus() === 'updating') return styles.statusPillUpdating;
                      if (importedStatus() === 'running') return styles.statusPillRunning;
                      return styles.statusPill;
                    };
                    return <span class={pillClass()}>{importedStatus()}</span>;
                  })()}
                >
                  {(container) => {
                    const displayStatus = (): string => {
                      if (props.containers().length > 1) {
                        return deriveImportedStatus(props.containers(), props.pendingContainers());
                      }
                      const isUpdating =
                        container().update_in_progress === true ||
                        props.pendingContainers()[container().id] === 'updating';
                      return isUpdating ? 'updating' : container().status;
                    };
                    const statusPillClass = (): string | undefined => {
                      const status = displayStatus();
                      if (status === 'updating') return styles.statusPillUpdating;
                      if (status === 'running') return styles.statusPillRunning;
                      return styles.statusPill;
                    };
                    return <span class={statusPillClass()}>{displayStatus()}</span>;
                  }}
                </Show>
              }
            >
              {(status) => (
                <>
                  <Show when={props.app?.()?.update_error}>
                    <span class={styles.statusPillFailed}>Update failed</span>
                  </Show>
                  <StatusBadge status={status()} busy={props.busy} />
                </>
              )}
            </Show>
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
        <div
          ref={tabListElement}
          class={styles.tabs}
          role="tablist"
          aria-label="Application details"
          onKeyDown={handleTabKeydown}
        >
          <button
            type="button"
            id="details-tab"
            role="tab"
            tabIndex={activeTab() === 'details' ? 0 : -1}
            aria-selected={activeTab() === 'details'}
            aria-controls="details-panel"
            class={activeTab() === 'details' ? styles.activeTab : styles.tab}
            onClick={() => selectTab('details')}
          >
            Details
          </button>
          <Show when={showConfigurationTab()}>
            <button
              type="button"
              id="configuration-tab"
              role="tab"
              tabIndex={activeTab() === 'configuration' ? 0 : -1}
              aria-selected={activeTab() === 'configuration'}
              aria-controls="configuration-panel"
              class={activeTab() === 'configuration' ? styles.activeTab : styles.tab}
              onClick={() => selectTab('configuration')}
            >
              Configuration
            </button>
          </Show>
          <Show when={showComposeTab()}>
            <button
              type="button"
              id="compose-tab"
              role="tab"
              tabIndex={activeTab() === 'compose' ? 0 : -1}
              aria-selected={activeTab() === 'compose'}
              aria-controls="compose-panel"
              class={activeTab() === 'compose' ? styles.activeTab : styles.tab}
              onClick={() => selectTab('compose')}
            >
              Compose
            </button>
          </Show>
          <button
            type="button"
            id="logs-tab"
            role="tab"
            tabIndex={activeTab() === 'logs' ? 0 : -1}
            aria-selected={activeTab() === 'logs'}
            aria-controls="logs-panel"
            class={activeTab() === 'logs' ? styles.activeTab : styles.tab}
            onClick={() => selectTab('logs')}
          >
            Logs
          </button>
        </div>
        <div class={styles.tabContent}>
          <div
            id="details-panel"
            class={styles.logsTabPanel}
            role="tabpanel"
            aria-labelledby="details-tab"
            hidden={activeTab() !== 'details'}
          >
            <Show when={activeTab() === 'details'}>
              <AppDetailsPanel
                {...(props.app ? { app: props.app } : {})}
                {...(props.importedApp ? { importedApp: props.importedApp } : {})}
                {...(props.container ? { container: props.container } : {})}
                containers={props.containers}
                pendingContainers={props.pendingContainers}
                dockerReachable={props.dockerReachable}
                busy={props.busy}
                {...(props.safeMode ? { safeMode: props.safeMode } : {})}
                {...(props.onRequestDisableSafeMode
                  ? { onRequestDisableSafeMode: props.onRequestDisableSafeMode }
                  : {})}
                actionError={props.actionError}
                actionNotice={props.actionNotice}
                {...(props.onStart ? { onStart: props.onStart } : {})}
                {...(props.onStop ? { onStop: props.onStop } : {})}
                {...(props.onRestart ? { onRestart: props.onRestart } : {})}
                {...(props.onUpdate ? { onUpdate: props.onUpdate } : {})}
                {...(props.onUpgradeMarketplace
                  ? { onUpgradeMarketplace: props.onUpgradeMarketplace }
                  : {})}
                {...(props.onDetach ? { onDetach: props.onDetach } : {})}
                {...(props.onCheckUpdates ? { onCheckUpdates: props.onCheckUpdates } : {})}
                {...(props.isCheckingUpdates ? { isCheckingUpdates: props.isCheckingUpdates } : {})}
                onDelete={props.onDelete}
                onDeleteContainer={props.onDeleteContainer}
                onImportContainer={props.onImportContainer}
                {...(props.onPromoteSystemApp
                  ? { onPromoteSystemApp: props.onPromoteSystemApp }
                  : {})}
                onStartContainer={props.onStartContainer}
                onStopContainer={props.onStopContainer}
                onRestartContainer={props.onRestartContainer}
                onUpdateContainer={props.onUpdateContainer}
                onViewContainerLogs={handleViewContainerLogs}
              />
            </Show>
          </div>
          <Show when={showConfigurationTab()}>
            <div
              id="configuration-panel"
              class={styles.configurationPanel}
              role="tabpanel"
              aria-labelledby="configuration-tab"
              hidden={activeTab() !== 'configuration'}
            >
              <Show when={activeTab() === 'configuration'}>
                <AppConfigurationPanel
                  {...(props.app ? { app: props.app } : {})}
                  {...(props.importedApp ? { importedApp: props.importedApp } : {})}
                  busy={props.busy}
                  {...(props.onSaveConfiguration
                    ? { onSaveConfiguration: props.onSaveConfiguration }
                    : {})}
                />
              </Show>
            </div>
          </Show>
          <Show when={showComposeTab()}>
            <div
              id="compose-panel"
              class={styles.logsTabPanel}
              role="tabpanel"
              aria-labelledby="compose-tab"
              hidden={activeTab() !== 'compose'}
            >
              <Show when={activeTab() === 'compose'}>
                <AppComposePanel
                  kind={composeKind()}
                  identifier={composeIdentifier()}
                  busy={props.busy}
                  {...(props.onRequestDisableSafeMode
                    ? { onRequestDisableSafeMode: props.onRequestDisableSafeMode }
                    : {})}
                  onApplied={props.onComposeApplied}
                />
              </Show>
            </div>
          </Show>
          <div
            id="logs-panel"
            class={styles.logsTabPanel}
            role="tabpanel"
            aria-labelledby="logs-tab"
            hidden={activeTab() !== 'logs'}
          >
            <Show when={activeTab() === 'logs'}>
              <Show
                when={props.container?.() && props.containers().length === 1}
                fallback={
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
                }
              >
                <AppLogsPanel fixedContainerID={props.containers()[0]?.id ?? ''} />
              </Show>
            </Show>
          </div>
        </div>
      </section>
    </div>
  );
}
