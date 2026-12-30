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
  readonly actionError?: Accessor<string> | undefined;
  readonly onStart: (containerID: string) => void;
  readonly onStop: (containerID: string) => void;
  readonly onRestart: (containerID: string) => void;
  readonly onUpdate?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onImport: (containerID: string) => void;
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
  const isSafeModeManaged = (): boolean =>
    props.container().origin === 'homestead' &&
    !props.container().app_name &&
    (details()?.delete_disabled_reason || props.container().delete_disabled_reason || '').includes(
      'Safe Mode',
    );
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
            {props.container().origin === 'foreign' ? 'Foreign (unmanaged)' : 'Homestead managed'}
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
              disabled={isBusy() || !props.dockerReachable()}
              onClick={() => props.onImport(props.container().id)}
            >
              {operation() === 'importing' ? 'Importing...' : 'Import'}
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
        <Show when={isSafeModeManaged()}>
          <p class={styles.mutedMessage}>
            Managed by Safe Mode — turn off Safe Mode in Settings → Security &amp; Core to stop,
            update, or remove this app.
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
