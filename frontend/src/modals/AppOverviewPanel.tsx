import { createEffect, createSignal, For, Show, type Accessor, type JSX } from 'solid-js';

import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, ImportedApp } from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import { validateDomain, validatePort } from '@/utils/formValidators';
import styles from './AppDetailsModal.module.css';

/** Inputs and callbacks needed to render app settings, container list, and lifecycle actions. */
interface AppOverviewPanelProps {
  readonly app?: Accessor<AppStack>;
  readonly importedApp?: Accessor<ImportedApp>;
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
  readonly onSaveConfiguration?: (
    domain: string,
    port: number,
    requireSSO?: boolean,
  ) => Promise<void>;
  readonly onStartContainer: (containerID: string) => void;
  readonly onStopContainer: (containerID: string) => void;
  readonly onRestartContainer: (containerID: string) => void;
  readonly onUpdateContainer?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onViewContainerLogs?: ((containerID: string) => void) | undefined;
}

/**
 * Displays app routing settings (editable for managed apps, informational for imported apps),
 * the list of containers in the stack with per-container controls, and app-level lifecycle actions.
 * @param props - App/import state, matched containers, and lifecycle callbacks.
 * @returns The Configuration tab panel element.
 */
export function AppOverviewPanel(props: AppOverviewPanelProps): JSX.Element {
  const [domain, setDomain] = createSignal(props.app?.().domain ?? '');
  const [port, setPort] = createSignal(props.app?.().port ?? 8080);
  const [requireSSO, setRequireSSO] = createSignal(props.app?.().require_sso === true);
  const [isSaving, setIsSaving] = createSignal(false);
  const [isConfirmingDetach, setIsConfirmingDetach] = createSignal(false);
  const [isDetaching, setIsDetaching] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal(false);
  let lastAppName = props.app?.().app_name ?? '';

  createEffect((): void => {
    const app = props.app?.();
    if (!app) return;
    if (app.app_name !== lastAppName) {
      lastAppName = app.app_name;
      setDomain(app.domain);
      setPort(app.port);
      setRequireSSO(app.require_sso === true);
      setError('');
      setSaved(false);
      setIsConfirmingDetach(false);
    }
  });

  /** Converts a Marketplace-managed app to a Custom app after inline confirmation. */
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

  /** Checks whether the editable route differs from the saved app settings. */
  const hasUnsavedChanges = (): boolean => {
    const app = props.app?.();
    if (!app) return false;
    return (
      domain() !== app.domain || port() !== app.port || requireSSO() !== (app.require_sso === true)
    );
  };

  /** Validates route settings before saving them through the parent. */
  const handleSave = async (): Promise<void> => {
    if (!props.onSaveConfiguration) return;
    const validation = validateDomain(domain()) ?? validatePort(port());
    if (validation) {
      setError(validation);
      setSaved(false);
      return;
    }
    setError('');
    setSaved(false);
    setIsSaving(true);
    try {
      const app = props.app?.();
      const ssoChanged = app !== undefined && requireSSO() !== (app.require_sso === true);
      if (ssoChanged) {
        await props.onSaveConfiguration(domain(), port(), requireSSO());
      } else {
        await props.onSaveConfiguration(domain(), port());
      }
      setSaved(true);
    } catch (saveError) {
      setError(saveError instanceof Error ? saveError.message : 'Could not save app configuration');
    } finally {
      setIsSaving(false);
    }
  };

  const isSafeModeOn = (): boolean => props.safeMode?.() === true;

  const sortedContainers = (): ContainerTelemetry[] =>
    [...props.containers()].sort(
      (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
    );

  return (
    <div class={styles.overview}>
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
      <Show
        when={props.app?.()}
        fallback={
          <div class={styles.configuration}>
            <h3>Imported Compose Project</h3>
            <p>
              Project <b>{props.importedApp?.().project_name}</b> is tracked as a read-only import.
              Manage routing and Compose edits in the original file on disk.
            </p>
          </div>
        }
      >
        {(app) => (
          <div class={styles.configuration}>
            <h3>Configuration</h3>
            <p>
              Set the local address and the port already published to 127.0.0.1 by the app's Compose
              file.
            </p>
            <p class={styles.currentAddress}>
              <span class={styles.currentAddressLabel}>Current address</span>
              <Show
                when={validateDomain(app().domain) === null}
                fallback={<span>{app().domain}.local</span>}
              >
                <a
                  class={styles.currentAddressLink}
                  href={`${window.location.protocol}//${app().domain}.local`}
                >
                  {app().domain}.local
                </a>
              </Show>
            </p>
            <div class={styles.configurationFields}>
              <label>
                Local address
                <div class={styles.domainInput}>
                  <input
                    aria-label="Local address"
                    value={domain()}
                    disabled={props.busy() || isSaving()}
                    onInput={(event) => {
                      setSaved(false);
                      setDomain(event.currentTarget.value);
                    }}
                  />
                  <span>.local</span>
                </div>
              </label>
              <label>
                Published port
                <input
                  aria-label="Published port"
                  type="number"
                  value={port()}
                  disabled={props.busy() || isSaving()}
                  onInput={(event) => {
                    setSaved(false);
                    setPort(Number(event.currentTarget.value));
                  }}
                />
              </label>
            </div>
            <label class={styles.checkboxLabel}>
              <input
                type="checkbox"
                checked={requireSSO()}
                disabled={props.busy() || isSaving()}
                onChange={(event) => {
                  setSaved(false);
                  setRequireSSO(event.currentTarget.checked);
                }}
              />{' '}
              Require SSO (opt-in; leave unchecked for mobile apps like Jellyfin or Home Assistant)
            </label>
            <Show when={app().restart_policy}>
              <p class={styles.mutedMessage}>
                Restart policy: <code>{app().restart_policy}</code> (read-only)
              </p>
            </Show>
            <Show when={app().original_compose_file}>
              <p class={styles.mutedMessage}>
                Imported from <code>{app().original_compose_file}</code> (original file is no longer
                read by Homestead).
              </p>
            </Show>
            <Show when={hasUnsavedChanges() || isSaving()}>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                disabled={props.busy() || isSaving()}
                onClick={() => void handleSave()}
              >
                {isSaving() ? 'Saving...' : 'Save configuration'}
              </button>
            </Show>
            <Show when={error()}>
              <p class={styles.errorMessage} role="alert">
                {error()}
              </p>
            </Show>
            <Show when={saved()}>
              <p class={styles.successMessage} role="status">
                Configuration saved.
              </p>
            </Show>
          </div>
        )}
      </Show>

      <div class={styles.lifecycle}>
        <h3>Containers ({sortedContainers().length})</h3>
        <Show
          when={sortedContainers().length > 0}
          fallback={<p class={styles.mutedMessage}>No containers found for this app.</p>}
        >
          <div class={styles.containerList}>
            <For each={sortedContainers()}>
              {(container) => {
                const operation = (): ContainerOperation | undefined =>
                  props.pendingContainers()[container.id];
                const isUpdating = (): boolean =>
                  operation() === 'updating' || container.update_in_progress === true;
                const isContainerBusy = (): boolean =>
                  operation() !== undefined || container.update_in_progress === true;
                const isActive = (): boolean =>
                  container.status === 'running' || container.status === 'paused';
                const canToggle = (): boolean =>
                  container.status !== 'restarting' && container.status !== 'removing';
                const toggleLabel = (): string => {
                  if (operation() === 'starting') return 'Starting...';
                  if (operation() === 'stopping') return 'Stopping...';
                  return isActive() ? 'Stop' : 'Start';
                };
                const statusPillClass = (): string | undefined => {
                  if (isUpdating()) return styles.statusPillUpdating;
                  if (container.status === 'running') return styles.statusPillRunning;
                  return styles.statusPill;
                };
                const handleToggle = (): void => {
                  if (isActive()) props.onStopContainer(container.id);
                  else props.onStartContainer(container.id);
                };
                return (
                  <div class={styles.containerRow} aria-busy={isContainerBusy()}>
                    <div class={styles.containerRowMeta}>
                      <div class={styles.containerRowTitle}>
                        <strong>{container.name}</strong>
                        <span class={statusPillClass()}>
                          {isUpdating() ? 'updating' : container.status}
                        </span>
                        <UpdateStatusPill
                          status={container.update_status}
                          message={container.update_message}
                        />
                      </div>
                      <p class={styles.containerRowMetaLine}>
                        <Show when={container.image}>
                          <span class={styles.containerRowImage}>{container.image}</span>
                          <span aria-hidden="true">·</span>
                        </Show>
                        <span class={styles.containerRowId}>ID: {container.id.slice(0, 12)}</span>
                      </p>
                    </div>
                    <div class={styles.actions}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`${isActive() ? 'Stop' : 'Start'} ${container.name}`}
                        disabled={isContainerBusy() || !props.dockerReachable() || !canToggle()}
                        onClick={handleToggle}
                      >
                        {toggleLabel()}
                      </button>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`Restart ${container.name}`}
                        disabled={isContainerBusy() || !props.dockerReachable() || !isActive()}
                        onClick={() => props.onRestartContainer(container.id)}
                      >
                        {operation() === 'restarting' ? 'Restarting...' : 'Restart'}
                      </button>
                      <Show when={props.onUpdateContainer}>
                        <button
                          type="button"
                          class={
                            container.update_status === 'available'
                              ? sharedStyles.primaryAction
                              : sharedStyles.secondaryAction
                          }
                          aria-label={`${isUpdating() ? 'Updating' : 'Update'} ${container.name}`}
                          title={
                            container.can_update === false
                              ? container.update_disabled_reason
                              : undefined
                          }
                          disabled={
                            isContainerBusy() ||
                            !props.dockerReachable() ||
                            container.can_update === false
                          }
                          onClick={() => props.onUpdateContainer?.(container)}
                        >
                          {isUpdating() ? 'Updating...' : 'Update'}
                        </button>
                      </Show>
                      <Show when={props.onViewContainerLogs}>
                        <button
                          type="button"
                          class={sharedStyles.secondaryAction}
                          aria-label={`Logs for ${container.name}`}
                          disabled={!props.dockerReachable()}
                          onClick={() => props.onViewContainerLogs?.(container.id)}
                        >
                          Logs
                        </button>
                      </Show>
                    </div>
                  </div>
                );
              }}
            </For>
          </div>
        </Show>
      </div>

      <div class={styles.lifecycle}>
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
        <div class={styles.actions}>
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
                    when={app().source === 'marketplace' && props.onDetach && !isConfirmingDetach()}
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
          <button
            type="button"
            class={sharedStyles.dangerAction}
            disabled={props.busy()}
            onClick={props.onDelete}
          >
            Delete
          </button>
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
        <Show when={props.actionError?.()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {props.actionError?.()}
          </div>
        </Show>
      </div>
    </div>
  );
}
