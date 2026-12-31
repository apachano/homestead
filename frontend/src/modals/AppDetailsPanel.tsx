import { createEffect, createSignal, For, Show, type Accessor, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, ImportedApp } from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import styles from './AppDetailsModal.module.css';
import { ContainerAccordionRow } from './ContainerAccordionRow';

/** Inputs and callbacks needed to render the unified Details tab across every mode. */
interface AppDetailsPanelProps {
  readonly app?: Accessor<AppStack>;
  readonly importedApp?: Accessor<ImportedApp>;
  readonly container?: Accessor<ContainerTelemetry>;
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly pendingContainers: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly busy: Accessor<boolean>;
  readonly safeMode?: Accessor<boolean>;
  readonly onRequestDisableSafeMode?:
    ((actionLabel: string, onDisabled?: () => void) => void) | undefined;
  readonly actionError?: Accessor<string> | undefined;
  readonly actionNotice?: Accessor<string> | undefined;
  readonly onStart?: () => void;
  readonly onStop?: () => void;
  readonly onRestart?: () => void;
  readonly onUpdate?: () => void;
  readonly onUpgradeMarketplace?: () => void;
  readonly onDetach?: () => Promise<void>;
  readonly onCheckUpdates?: () => void;
  readonly isCheckingUpdates?: Accessor<boolean>;
  readonly onDelete: () => void;
  readonly onDeleteContainer?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onImportContainer?: ((containerID: string) => void) | undefined;
  readonly onPromoteSystemApp?: ((id: 'caddy' | 'rauthy') => Promise<void>) | undefined;
  readonly onStartContainer: (containerID: string) => void;
  readonly onStopContainer: (containerID: string) => void;
  readonly onRestartContainer: (containerID: string) => void;
  readonly onUpdateContainer?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onViewContainerLogs?: ((containerID: string) => void) | undefined;
}

/**
 * Unified Details tab rendered identically across System, Marketplace, Managed, Imported,
 * and Foreign modes: scrollable expandable container rows on top, pinned actions footer below.
 * @param props - Target metadata, matched containers, and lifecycle callbacks.
 * @returns The Details tab panel element.
 */
export function AppDetailsPanel(props: AppDetailsPanelProps): JSX.Element {
  const [isConfirmingDetach, setIsConfirmingDetach] = createSignal(false);
  const [isDetaching, setIsDetaching] = createSignal(false);
  const [isConfirmingPromote, setIsConfirmingPromote] = createSignal(false);
  const [isPromoting, setIsPromoting] = createSignal(false);
  let lastTargetKey = '';

  const isContainerMode = (): boolean => props.container !== undefined;
  const isSafeModeOn = (): boolean => props.safeMode?.() === true;

  const sortedContainers = (): ContainerTelemetry[] =>
    [...props.containers()].sort(
      (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
    );

  const primaryContainer = (): ContainerTelemetry | undefined =>
    props.container?.() ?? sortedContainers()[0];

  const isMultiForeign = (): boolean =>
    isContainerMode() && primaryContainer()?.origin === 'foreign' && sortedContainers().length > 1;

  const cleanPrimaryName = (): string => (primaryContainer()?.name ?? '').replace(/^\//, '');
  const isSocketProxy = (): boolean =>
    isContainerMode() && cleanPrimaryName().startsWith('homestead-docker-socket-proxy');
  const systemAppID = (): 'caddy' | 'rauthy' | undefined => {
    if (!isContainerMode()) return undefined;
    if (cleanPrimaryName() === 'homestead-caddy') return 'caddy';
    if (cleanPrimaryName() === 'homestead-rauthy') return 'rauthy';
    return undefined;
  };
  const isSafeModeManaged = (): boolean => {
    const target = primaryContainer();
    if (!isContainerMode() || !target) return false;
    return (
      target.origin === 'homestead' &&
      !target.app_name &&
      (target.delete_disabled_reason || '').includes('Safe Mode')
    );
  };
  const isProtectedInfra = (): boolean => {
    const target = primaryContainer();
    if (!isContainerMode() || !target) return false;
    return target.origin === 'homestead' && !target.app_name && target.project_name === 'homestead';
  };
  const canImport = (): boolean =>
    isContainerMode() &&
    sortedContainers().some((container) => container.origin === 'foreign' && container.can_import);
  const canDeleteSingleContainer = (): boolean => {
    const target = primaryContainer();
    if (!target) return false;
    if (target.can_delete !== undefined) return target.can_delete === true;
    return !isProtectedInfra() && target.status !== 'removing';
  };
  const deleteDisabledReason = (): string | undefined => {
    const target = primaryContainer();
    if (!target) return undefined;
    return (
      target.delete_disabled_reason ||
      (isProtectedInfra() ? 'Homestead infrastructure containers cannot be deleted' : undefined)
    );
  };

  createEffect((): void => {
    const key =
      props.app?.().app_name ?? props.importedApp?.().project_name ?? props.container?.().id ?? '';
    if (key !== lastTargetKey) {
      lastTargetKey = key;
      setIsConfirmingDetach(false);
      setIsConfirmingPromote(false);
    }
  });

  /** Converts a Marketplace-managed app to a Managed app after inline confirmation. */
  const handleConfirmDetach = async (): Promise<void> => {
    if (!props.onDetach) return;
    setIsDetaching(true);
    try {
      await props.onDetach();
      setIsConfirmingDetach(false);
    } catch {
      // App.tsx sets appActionError; keep inline confirmation open so the user sees the failure.
    } finally {
      setIsDetaching(false);
    }
  };

  /** Promotes caddy or rauthy from System to Marketplace after inline confirmation. */
  const handleConfirmPromote = async (): Promise<void> => {
    const id = systemAppID();
    if (!id || !props.onPromoteSystemApp) return;
    setIsPromoting(true);
    try {
      await props.onPromoteSystemApp(id);
      setIsConfirmingPromote(false);
    } catch {
      // App.tsx sets appActionError; keep inline confirmation open so the user sees the failure.
    } finally {
      setIsPromoting(false);
    }
  };

  const singleContainerDeleteLabel = (): string => {
    const target = primaryContainer();
    if (!target) return 'Delete';
    const op = props.pendingContainers()[target.id];
    return op === 'deleting' ? 'Deleting...' : 'Delete';
  };

  return (
    <div class={styles.detailsTabLayout}>
      <div class={styles.detailsScrollBody}>
        <Show when={props.actionNotice?.()}>
          <div class={sharedStyles.calloutInfo} role="status">
            {props.actionNotice?.()}
          </div>
        </Show>
        <Show when={props.app?.()?.update_error}>
          <div class={sharedStyles.calloutDanger} role="alert">
            <strong>Update failed</strong>
            <p class={styles.errorDetail}>{props.app?.()?.update_error}</p>
          </div>
        </Show>
        <Show when={props.app?.()?.status === 'failed' && props.app?.()?.last_error}>
          <div class={sharedStyles.calloutDanger} role="alert">
            <strong>App failed</strong>
            <p class={styles.errorDetail}>{props.app?.()?.last_error}</p>
          </div>
        </Show>

        <div class={styles.lifecycle}>
          <h3>Containers ({sortedContainers().length})</h3>
          <Show
            when={sortedContainers().length > 0}
            fallback={<p class={styles.mutedMessage}>No containers found for this app.</p>}
          >
            <div class={styles.containerList}>
              <For each={sortedContainers()}>
                {(container) => (
                  <ContainerAccordionRow
                    container={container}
                    defaultExpanded={sortedContainers().length === 1}
                    pending={props.pendingContainers}
                    dockerReachable={props.dockerReachable}
                    safeModeOn={isSafeModeOn}
                    showDeleteAction={isMultiForeign()}
                    onStart={props.onStartContainer}
                    onStop={props.onStopContainer}
                    onRestart={props.onRestartContainer}
                    onUpdate={props.onUpdateContainer}
                    onViewLogs={props.onViewContainerLogs}
                    onDelete={props.onDeleteContainer}
                  />
                )}
              </For>
            </div>
          </Show>
        </div>
      </div>

      <footer class={styles.detailsFooter} aria-label="App actions">
        <h3>App actions</h3>
        <Show
          when={
            props.app?.()?.source === 'marketplace' && props.app?.()?.marketplace_upgrade_available
          }
        >
          <div class={sharedStyles.calloutInfo}>
            Marketplace upgrade available:{' '}
            <b>
              v{props.app?.()?.marketplace_version} → v{props.app?.()?.marketplace_latest_version}
            </b>
            .
          </div>
        </Show>

        <Show when={isSocketProxy()}>
          <p class={styles.mutedMessage}>
            System container — always locked regardless of Safe Mode because Homestead requires it
            to communicate with Docker.
          </p>
        </Show>
        <Show when={isSafeModeManaged() && !isSocketProxy()}>
          <p class={styles.mutedMessage}>
            System container locked by Safe Mode — disable Safe Mode to migrate it to Marketplace.
          </p>
        </Show>
        <Show when={canImport() && isSafeModeOn()}>
          <p class={styles.mutedMessage}>
            Importing foreign containers requires disabling Safe Mode.
          </p>
        </Show>

        <div class={styles.actionBar}>
          <div class={styles.actionGroup}>
            <Show when={props.app?.()}>
              {(app) => {
                const isStopped = (): boolean => app().status === 'stopped';
                const canToggle = (): boolean =>
                  app().status === 'running' || app().status === 'stopped';
                const handleToggleApp = (): void => {
                  if (isStopped()) props.onStart?.();
                  else props.onStop?.();
                };
                return (
                  <>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={props.busy() || !props.dockerReachable() || !canToggle()}
                      onClick={handleToggleApp}
                    >
                      {isStopped() ? 'Start' : 'Stop'}
                    </button>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={
                        props.busy() || !props.dockerReachable() || app().status !== 'running'
                      }
                      onClick={props.onRestart}
                    >
                      Restart
                    </button>
                    <Show
                      when={
                        app().source === 'marketplace' &&
                        app().marketplace_upgrade_available &&
                        props.onUpgradeMarketplace
                      }
                    >
                      <button
                        type="button"
                        class={sharedStyles.primaryAction}
                        disabled={props.busy() || !props.dockerReachable()}
                        onClick={props.onUpgradeMarketplace}
                      >
                        Upgrade to v{app().marketplace_latest_version}
                      </button>
                    </Show>
                    <Show when={props.onCheckUpdates}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        disabled={
                          props.busy() ||
                          !props.dockerReachable() ||
                          props.isCheckingUpdates?.() === true
                        }
                        onClick={props.onCheckUpdates}
                      >
                        {props.isCheckingUpdates?.() ? 'Checking...' : 'Check for updates'}
                      </button>
                    </Show>
                    <Show when={props.onUpdate}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        title={
                          app().source === 'marketplace'
                            ? 'Managed by Marketplace — use app upgrades or migrate to Managed to customize'
                            : isSafeModeOn()
                              ? 'Requires turning off Safe Mode'
                              : undefined
                        }
                        disabled={
                          props.busy() || !props.dockerReachable() || app().source === 'marketplace'
                        }
                        onClick={() => {
                          if (isSafeModeOn()) {
                            props.onRequestDisableSafeMode?.(
                              `update ${app().app_name}`,
                              props.onUpdate,
                            );
                            return;
                          }
                          props.onUpdate?.();
                        }}
                      >
                        Update app
                      </button>
                    </Show>
                    <Show
                      when={
                        app().source === 'marketplace' && props.onDetach && !isConfirmingDetach()
                      }
                    >
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        title={
                          isSafeModeOn()
                            ? 'Requires turning off Safe Mode'
                            : 'Convert to a Managed app so you can edit Compose and refresh images'
                        }
                        disabled={props.busy()}
                        onClick={() => {
                          if (isSafeModeOn()) {
                            props.onRequestDisableSafeMode?.(
                              `migrate ${app().app_name} to Managed`,
                              () => setIsConfirmingDetach(true),
                            );
                            return;
                          }
                          setIsConfirmingDetach(true);
                        }}
                      >
                        Migrate to Managed
                      </button>
                    </Show>
                  </>
                );
              }}
            </Show>

            <Show when={isContainerMode()}>
              <Show when={canImport() && primaryContainer()}>
                {(target) => (
                  <button
                    type="button"
                    class={sharedStyles.primaryAction}
                    aria-label={`${props.pendingContainers()[target().id] === 'importing' ? 'Importing' : 'Import'} ${target().name}`}
                    title={isSafeModeOn() ? 'Requires turning off Safe Mode' : undefined}
                    disabled={props.busy() || !props.dockerReachable()}
                    onClick={() => {
                      if (isSafeModeOn()) {
                        props.onRequestDisableSafeMode?.(`import ${target().name}`, () =>
                          props.onImportContainer?.(target().id),
                        );
                        return;
                      }
                      props.onImportContainer?.(target().id);
                    }}
                  >
                    {props.pendingContainers()[target().id] === 'importing'
                      ? 'Importing...'
                      : 'Import'}
                  </button>
                )}
              </Show>
              <Show
                when={
                  systemAppID() !== undefined &&
                  !primaryContainer()?.app_name &&
                  !isSafeModeOn() &&
                  props.onPromoteSystemApp &&
                  !isConfirmingPromote()
                }
              >
                <button
                  type="button"
                  class={sharedStyles.secondaryAction}
                  disabled={props.busy() || !props.dockerReachable()}
                  onClick={() => setIsConfirmingPromote(true)}
                >
                  Migrate to Marketplace
                </button>
              </Show>
              <Show
                when={isSafeModeManaged() && !isSocketProxy() && props.onRequestDisableSafeMode}
              >
                <button
                  type="button"
                  class={sharedStyles.dangerAction}
                  onClick={() =>
                    props.onRequestDisableSafeMode?.(
                      `manage ${systemAppID() ?? primaryContainer()?.name ?? 'system app'}`,
                    )
                  }
                >
                  Disable Safe Mode
                </button>
              </Show>
            </Show>
          </div>

          <Show when={!isMultiForeign()}>
            <Show
              when={isContainerMode()}
              fallback={
                <button
                  type="button"
                  class={`${sharedStyles.dangerAction} ${styles.dangerZone}`}
                  disabled={props.busy()}
                  onClick={props.onDelete}
                >
                  Delete
                </button>
              }
            >
              <button
                type="button"
                class={`${sharedStyles.dangerAction} ${styles.dangerZone}`}
                aria-label={`${props.pendingContainers()[primaryContainer()?.id ?? ''] === 'deleting' ? 'Deleting' : 'Delete'} ${primaryContainer()?.name ?? 'container'}`}
                title={deleteDisabledReason()}
                disabled={props.busy() || !props.dockerReachable() || !canDeleteSingleContainer()}
                onClick={() => {
                  const target = primaryContainer();
                  if (target) props.onDeleteContainer?.(target);
                }}
              >
                {singleContainerDeleteLabel()}
              </button>
            </Show>
          </Show>
        </div>

        <Show when={props.app?.()?.source === 'marketplace' && isConfirmingDetach()}>
          <div class={sharedStyles.calloutNotice} role="alert">
            <p class={styles.mutedMessage}>
              Migrating converts <b>{props.app?.()?.app_name}</b> into a <b>Managed</b> app
              (one-way). You will be able to edit its Compose file and refresh container images
              directly, and future Marketplace catalog upgrades will no longer overwrite it.
            </p>
            <div class={styles.actions}>
              <button
                type="button"
                class={sharedStyles.primaryAction}
                disabled={isDetaching()}
                onClick={() => void handleConfirmDetach()}
              >
                {isDetaching() ? 'Migrating...' : 'Confirm migration'}
              </button>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                disabled={isDetaching()}
                onClick={() => setIsConfirmingDetach(false)}
              >
                Cancel
              </button>
            </div>
          </div>
        </Show>
        <Show when={isConfirmingPromote() && systemAppID()}>
          {(id) => (
            <div class={sharedStyles.calloutNotice} role="alert">
              <p class={styles.mutedMessage}>
                Migrating <b>{id()}</b> from <b>System</b> to <b>Marketplace</b> unlocks Marketplace
                controls (including migrating to Managed or deleting it). Only do this if you are
                replacing Homestead&apos;s default {id()}.
              </p>
              <div class={styles.actions}>
                <button
                  type="button"
                  class={sharedStyles.primaryAction}
                  disabled={isPromoting()}
                  onClick={() => void handleConfirmPromote()}
                >
                  {isPromoting() ? 'Migrating...' : `Confirm migrate ${id()}`}
                </button>
                <button
                  type="button"
                  class={sharedStyles.secondaryAction}
                  disabled={isPromoting()}
                  onClick={() => setIsConfirmingPromote(false)}
                >
                  Cancel
                </button>
              </div>
            </div>
          )}
        </Show>
        <Show when={props.actionError?.()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {props.actionError?.()}
          </div>
        </Show>
      </footer>
    </div>
  );
}
