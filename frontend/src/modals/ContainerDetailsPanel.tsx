import {
  createEffect,
  createSignal,
  For,
  onCleanup,
  Show,
  type Accessor,
  type JSX,
} from 'solid-js';

import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { getContainerDetails } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type {
  ContainerDetails,
  ContainerOperation,
  ContainerTelemetry,
} from '@/types/containerTypes';
import styles from './AppDetailsModal.module.css';

/** Inputs and callbacks for displaying an unmanaged container's metadata and controls. */
interface ContainerDetailsPanelProps {
  readonly container: Accessor<ContainerTelemetry>;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly safeMode?: Accessor<boolean>;
  readonly onRequestDisableSafeMode?:
    ((actionLabel: string, onDisabled?: () => void) => void) | undefined;
  readonly actionError?: Accessor<string> | undefined;
  readonly onStart: (containerID: string) => void;
  readonly onStop: (containerID: string) => void;
  readonly onRestart: (containerID: string) => void;
  readonly onUpdate?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onImport: (containerID: string) => void;
  readonly onPromoteSystemApp?: ((id: 'caddy' | 'rauthy') => Promise<void>) | undefined;
  readonly onDelete: (container: ContainerTelemetry) => void;
}

/**
 * Shows inspection metadata (including Compose file path, working dir, ports, and restart policy)
 * and lifecycle/import/delete actions for an unmanaged or standalone Docker container.
 * @param props - Live container summary, operation state, and action callbacks.
 * @returns The container Details tab panel element.
 */
export function ContainerDetailsPanel(props: ContainerDetailsPanelProps): JSX.Element {
  const [details, setDetails] = createSignal<ContainerDetails | undefined>(undefined);
  const [isLoading, setIsLoading] = createSignal(true);
  const [loadError, setLoadError] = createSignal('');
  const [confirmingPromote, setConfirmingPromote] = createSignal(false);
  const [isPromoting, setIsPromoting] = createSignal(false);
  let activeRequest: AbortController | undefined;

  const loadDetails = async (containerID: string): Promise<void> => {
    activeRequest?.abort();
    const request = new AbortController();
    activeRequest = request;
    setDetails(undefined);
    setIsLoading(true);
    setLoadError('');
    try {
      const nextDetails = await getContainerDetails(containerID, request.signal);
      if (!request.signal.aborted && props.container().id === containerID) {
        setDetails(nextDetails);
      }
    } catch (err) {
      if (
        !(err instanceof Error && err.name === 'AbortError') &&
        !request.signal.aborted &&
        props.container().id === containerID
      ) {
        setLoadError(err instanceof Error ? err.message : 'Could not load container details');
      }
    } finally {
      if (!request.signal.aborted && props.container().id === containerID) {
        setIsLoading(false);
      }
    }
  };

  createEffect((): void => {
    void loadDetails(props.container().id);
  });

  onCleanup((): void => activeRequest?.abort());

  const operation = (): ContainerOperation | undefined => props.pending()[props.container().id];
  const isUpdating = (): boolean =>
    operation() === 'updating' || props.container().update_in_progress === true;
  const isBusy = (): boolean =>
    operation() !== undefined || props.container().update_in_progress === true;
  const isActive = (): boolean =>
    props.container().status === 'running' || props.container().status === 'paused';
  const isProtected = (): boolean =>
    props.container().origin === 'homestead' &&
    !props.container().app_name &&
    props.container().project_name === 'homestead';
  const isSafeModeOn = (): boolean => props.safeMode?.() === true;
  const cleanName = (): string => props.container().name.replace(/^\//, '');
  const isSocketProxy = (): boolean => cleanName().startsWith('homestead-docker-socket-proxy');
  const systemAppID = (): 'caddy' | 'rauthy' | undefined => {
    if (cleanName() === 'homestead-caddy') return 'caddy';
    if (cleanName() === 'homestead-rauthy') return 'rauthy';
    return undefined;
  };
  const isSafeModeManaged = (): boolean =>
    props.container().origin === 'homestead' &&
    !props.container().app_name &&
    (details()?.delete_disabled_reason || props.container().delete_disabled_reason || '').includes(
      'Safe Mode',
    );
  const handleConfirmPromote = async (): Promise<void> => {
    const id = systemAppID();
    if (!id || !props.onPromoteSystemApp) return;
    setIsPromoting(true);
    try {
      await props.onPromoteSystemApp(id);
      setConfirmingPromote(false);
    } finally {
      setIsPromoting(false);
    }
  };
  const stopIsProtected = (): boolean => isActive() && isProtected();
  const canToggle = (): boolean =>
    props.container().status !== 'restarting' && props.container().status !== 'removing';
  const canImport = (): boolean =>
    details()?.can_import ??
    (props.container().origin === 'foreign' && props.container().can_import);
  const canDelete = (): boolean => {
    if (details() !== undefined) return details()?.can_delete === true;
    if (props.container().can_delete !== undefined) return props.container().can_delete === true;
    return !isProtected() && props.container().status !== 'removing';
  };
  const deleteDisabledReason = (): string | undefined =>
    details()?.delete_disabled_reason ||
    props.container().delete_disabled_reason ||
    (isProtected() ? 'Homestead infrastructure containers cannot be deleted' : undefined);

  const toggleLabel = (): string => {
    if (operation() === 'starting') return 'Starting...';
    if (operation() === 'stopping') return 'Stopping...';
    return isActive() ? 'Stop' : 'Start';
  };

  const handleToggle = (): void => {
    if (isActive()) props.onStop(props.container().id);
    else props.onStart(props.container().id);
  };

  return (
    <div class={styles.overview}>
      <div class={styles.configuration}>
        <h3>Details</h3>
        <Show when={loadError()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {loadError()}
          </div>
        </Show>
        <dl class={styles.detailGrid}>
          <dt class={styles.detailLabel}>Container ID</dt>
          <dd class={styles.detailValue}>{details()?.id ?? props.container().id}</dd>

          <dt class={styles.detailLabel}>Origin</dt>
          <dd class={styles.detailValue}>
            {props.container().origin === 'foreign' ? 'Foreign' : 'System'}
          </dd>

          <dt class={styles.detailLabel}>Image</dt>
          <dd class={styles.detailValue}>
            {details()?.image || props.container().image || 'Unknown'}
          </dd>

          <Show when={details()?.project_name || props.container().project_name}>
            <dt class={styles.detailLabel}>Compose project</dt>
            <dd class={styles.detailValue}>
              {details()?.project_name || props.container().project_name}
            </dd>
          </Show>

          <Show when={details()?.service_name}>
            <dt class={styles.detailLabel}>Service</dt>
            <dd class={styles.detailValue}>{details()?.service_name}</dd>
          </Show>

          <Show when={details()?.working_dir}>
            <dt class={styles.detailLabel}>Working dir</dt>
            <dd class={styles.detailValue}>{details()?.working_dir}</dd>
          </Show>

          <dt class={styles.detailLabel}>Compose file(s)</dt>
          <dd class={styles.detailValue}>
            <Show when={!isLoading() || details() !== undefined} fallback="Loading...">
              <Show when={(details()?.compose_files.length ?? 0) > 0} fallback="None detected">
                <ul class={styles.detailList}>
                  <For each={details()?.compose_files ?? []}>{(file) => <li>{file}</li>}</For>
                </ul>
              </Show>
            </Show>
          </dd>

          <Show when={(details()?.ports.length ?? 0) > 0}>
            <dt class={styles.detailLabel}>Published ports</dt>
            <dd class={styles.detailValue}>
              <ul class={styles.detailList}>
                <For each={details()?.ports ?? []}>{(port) => <li>{port}</li>}</For>
              </ul>
            </dd>
          </Show>

          <Show when={details()?.restart_policy}>
            <dt class={styles.detailLabel}>Restart policy</dt>
            <dd class={styles.detailValue}>{details()?.restart_policy}</dd>
          </Show>

          <Show
            when={props.container().update_status && props.container().update_status !== 'unknown'}
          >
            <dt class={styles.detailLabel}>Image update</dt>
            <dd class={styles.detailValue}>
              <UpdateStatusPill
                status={props.container().update_status}
                message={props.container().update_message}
              />
            </dd>
          </Show>
        </dl>
      </div>

      <div class={styles.lifecycle}>
        <h3>Container actions</h3>
        <div class={styles.actions}>
          <Show when={!(isActive() && isSafeModeManaged())}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              aria-label={`${isActive() ? 'Stop' : 'Start'} ${props.container().name}`}
              title={
                stopIsProtected()
                  ? 'Homestead infrastructure containers cannot be stopped'
                  : undefined
              }
              disabled={isBusy() || !props.dockerReachable() || !canToggle() || stopIsProtected()}
              onClick={handleToggle}
            >
              {toggleLabel()}
            </button>
          </Show>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            aria-label={`${operation() === 'restarting' ? 'Restarting' : 'Restart'} ${props.container().name}`}
            title={
              isProtected() ? 'Homestead infrastructure containers cannot be restarted' : undefined
            }
            disabled={isBusy() || !props.dockerReachable() || !isActive() || isProtected()}
            onClick={() => props.onRestart(props.container().id)}
          >
            {operation() === 'restarting' ? 'Restarting...' : 'Restart'}
          </button>
          <Show when={props.onUpdate && !isSafeModeManaged()}>
            <button
              type="button"
              class={
                props.container().update_status === 'available'
                  ? sharedStyles.primaryAction
                  : sharedStyles.secondaryAction
              }
              aria-label={`${isUpdating() ? 'Updating' : 'Update'} ${props.container().name}`}
              title={
                props.container().can_update === false
                  ? props.container().update_disabled_reason
                  : undefined
              }
              disabled={
                isBusy() || !props.dockerReachable() || props.container().can_update === false
              }
              onClick={() => props.onUpdate?.(props.container())}
            >
              {isUpdating() ? 'Updating...' : 'Update'}
            </button>
          </Show>
          <Show when={canImport()}>
            <button
              type="button"
              class={sharedStyles.primaryAction}
              aria-label={`${operation() === 'importing' ? 'Importing' : 'Import'} ${props.container().name}`}
              title={isSafeModeOn() ? 'Requires turning off Safe Mode' : undefined}
              disabled={isBusy() || !props.dockerReachable()}
              onClick={() => {
                if (isSafeModeOn()) {
                  props.onRequestDisableSafeMode?.(`import ${props.container().name}`, () =>
                    props.onImport(props.container().id),
                  );
                  return;
                }
                props.onImport(props.container().id);
              }}
            >
              {operation() === 'importing' ? 'Importing...' : 'Import'}
            </button>
          </Show>
          <Show
            when={
              systemAppID() !== undefined &&
              !props.container().app_name &&
              !isSafeModeOn() &&
              props.onPromoteSystemApp &&
              !confirmingPromote()
            }
          >
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={isBusy() || !props.dockerReachable()}
              onClick={() => setConfirmingPromote(true)}
            >
              Migrate to Marketplace
            </button>
          </Show>
          <button
            type="button"
            class={sharedStyles.dangerAction}
            aria-label={`${operation() === 'deleting' ? 'Deleting' : 'Delete'} ${props.container().name}`}
            title={deleteDisabledReason()}
            disabled={isBusy() || !props.dockerReachable() || !canDelete()}
            onClick={() => props.onDelete(props.container())}
          >
            {operation() === 'deleting' ? 'Deleting...' : 'Delete'}
          </button>
        </div>
        <Show when={confirmingPromote() && systemAppID()}>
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
                  onClick={() => setConfirmingPromote(false)}
                >
                  Cancel
                </button>
              </div>
            </div>
          )}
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
          <Show when={props.onRequestDisableSafeMode}>
            <div class={styles.actions}>
              <button
                type="button"
                class={sharedStyles.dangerAction}
                onClick={() =>
                  props.onRequestDisableSafeMode?.(
                    `manage ${systemAppID() ?? props.container().name}`,
                  )
                }
              >
                Disable Safe Mode
              </button>
            </div>
          </Show>
        </Show>
        <Show when={canImport() && isSafeModeOn()}>
          <p class={styles.mutedMessage}>
            Importing foreign containers requires disabling Safe Mode.
          </p>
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
