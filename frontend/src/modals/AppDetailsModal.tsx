import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { StatusBadge } from '@/components/StatusBadge';
import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, AppStatus, ImportedApp } from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import { deriveImportedStatus, type ImportedStackStatus } from '@/utils/containerStatus';
import { AppComposePanel } from './AppComposePanel';
import styles from './AppDetailsModal.module.css';
import { AppLogsPanel } from './AppLogsPanel';
import { AppOverviewPanel } from './AppOverviewPanel';
import { ContainerDetailsPanel } from './ContainerDetailsPanel';

/** Which tab should be active when opening the unified details modal. */
export type DetailsTab = 'primary' | 'compose' | 'logs';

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
 * Unified details modal reused for managed apps, imported Compose projects, and
 * individual unmanaged/standalone/infrastructure containers.
 * - Managed / Imported apps show Configuration | Compose | Logs.
 * - Unmanaged containers show Details | Compose (read-only/blank) | Logs.
 * @param props - Target metadata, matched containers, initial tab, and lifecycle callbacks.
 * @returns Details dialog element.
 */
export function AppDetailsModal(props: AppDetailsModalProps): JSX.Element {
  const [activeTab, setActiveTab] = createSignal<DetailsTab>(props.initialTab ?? 'primary');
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
  const isForeignContainer = (): boolean =>
    isContainerView() && props.container?.().origin === 'foreign';
  const showConfigurationTab = (): boolean => !isForeignContainer();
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

  const availableTabs = (): readonly DetailsTab[] =>
    showConfigurationTab() ? ['primary', 'compose', 'logs'] : ['primary', 'compose', 'logs'];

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
                  const isUpdating = (): boolean =>
                    container().update_in_progress === true ||
                    props.pendingContainers()[container().id] === 'updating';
                  const statusPillClass = (): string | undefined => {
                    if (isUpdating()) return styles.statusPillUpdating;
                    if (container().status === 'running') return styles.statusPillRunning;
                    return styles.statusPill;
                  };
                  return (
                    <span class={statusPillClass()}>
                      {isUpdating() ? 'updating' : container().status}
                    </span>
                  );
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
            id="primary-tab"
            role="tab"
            tabIndex={activeTab() === 'primary' ? 0 : -1}
            aria-selected={activeTab() === 'primary'}
            aria-controls="primary-panel"
            class={activeTab() === 'primary' ? styles.activeTab : styles.tab}
            onClick={() => selectTab('primary')}
          >
            {isContainerView() ? 'Details' : 'Configuration'}
          </button>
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
            id="primary-panel"
            class={styles.configurationPanel}
            role="tabpanel"
            aria-labelledby="primary-tab"
            hidden={activeTab() !== 'primary'}
          >
            <Show when={activeTab() === 'primary'}>
              <Show
                when={props.container}
                fallback={
                  <AppOverviewPanel
                    {...(props.app ? { app: props.app } : {})}
                    {...(props.importedApp ? { importedApp: props.importedApp } : {})}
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
                    {...(props.isCheckingUpdates
                      ? { isCheckingUpdates: props.isCheckingUpdates }
                      : {})}
                    onDelete={props.onDelete}
                    {...(props.onSaveConfiguration
                      ? { onSaveConfiguration: props.onSaveConfiguration }
                      : {})}
                    onStartContainer={props.onStartContainer}
                    onStopContainer={props.onStopContainer}
                    onRestartContainer={props.onRestartContainer}
                    onUpdateContainer={props.onUpdateContainer}
                    onViewContainerLogs={handleViewContainerLogs}
                  />
                }
              >
                {(containerAccessor) => (
                  <ContainerDetailsPanel
                    container={containerAccessor()}
                    pending={props.pendingContainers}
                    dockerReachable={props.dockerReachable}
                    {...(props.safeMode ? { safeMode: props.safeMode } : {})}
                    {...(props.onRequestDisableSafeMode
                      ? { onRequestDisableSafeMode: props.onRequestDisableSafeMode }
                      : {})}
                    actionError={props.actionError}
                    onStart={props.onStartContainer}
                    onStop={props.onStopContainer}
                    onRestart={props.onRestartContainer}
                    onUpdate={props.onUpdateContainer}
                    onImport={(id) => props.onImportContainer?.(id)}
                    {...(props.onPromoteSystemApp
                      ? { onPromoteSystemApp: props.onPromoteSystemApp }
                      : {})}
                    onDelete={(target) => props.onDeleteContainer?.(target)}
                  />
                )}
              </Show>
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
          <div
            id="logs-panel"
            class={styles.logsTabPanel}
            role="tabpanel"
            aria-labelledby="logs-tab"
            hidden={activeTab() !== 'logs'}
          >
            <Show when={activeTab() === 'logs'}>
              <Show
                when={props.container?.()}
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
                {(container) => <AppLogsPanel fixedContainerID={container().id} />}
              </Show>
            </Show>
          </div>
        </div>
      </section>
    </div>
  );
}
