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

/** Inputs and callbacks for a single expandable container row inside the Details tab. */
interface ContainerAccordionRowProps {
  readonly container: ContainerTelemetry;
  readonly defaultExpanded: boolean;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly safeModeOn: Accessor<boolean>;
  readonly showDeleteAction: boolean;
  readonly onStart: (containerID: string) => void;
  readonly onStop: (containerID: string) => void;
  readonly onRestart: (containerID: string) => void;
  readonly onUpdate?: ((container: ContainerTelemetry) => void) | undefined;
  readonly onViewLogs?: ((containerID: string) => void) | undefined;
  readonly onDelete?: ((container: ContainerTelemetry) => void) | undefined;
}

/**
 * Renders a collapsible container row showing status and per-container controls in the header,
 * and lazy-loading full Docker inspection metadata when expanded.
 * @param props - Container summary, expansion default, state accessors, and action callbacks.
 * @returns The expandable container row element.
 */
export function ContainerAccordionRow(props: ContainerAccordionRowProps): JSX.Element {
  const [isExpanded, setIsExpanded] = createSignal(props.defaultExpanded);
  const [details, setDetails] = createSignal<ContainerDetails | undefined>(undefined);
  const [isLoading, setIsLoading] = createSignal(false);
  const [loadError, setLoadError] = createSignal('');
  let loadedForID = '';
  let activeRequest: AbortController | undefined;

  const loadDetails = async (containerID: string): Promise<void> => {
    if (loadedForID === containerID) return;
    activeRequest?.abort();
    const request = new AbortController();
    activeRequest = request;
    setIsLoading(true);
    setLoadError('');
    try {
      const nextDetails = await getContainerDetails(containerID, request.signal);
      if (!request.signal.aborted && props.container.id === containerID) {
        loadedForID = containerID;
        setDetails(nextDetails);
      }
    } catch (err) {
      if (
        !(err instanceof Error && err.name === 'AbortError') &&
        !request.signal.aborted &&
        props.container.id === containerID
      ) {
        setLoadError(err instanceof Error ? err.message : 'Could not load container details');
      }
    } finally {
      if (!request.signal.aborted && props.container.id === containerID) {
        setIsLoading(false);
      }
    }
  };

  createEffect((): void => {
    if (isExpanded()) {
      void loadDetails(props.container.id);
    }
  });

  onCleanup((): void => activeRequest?.abort());

  const operation = (): ContainerOperation | undefined => props.pending()[props.container.id];
  const isUpdating = (): boolean =>
    operation() === 'updating' || props.container.update_in_progress === true;
  const isBusy = (): boolean =>
    operation() !== undefined || props.container.update_in_progress === true;
  const isActive = (): boolean =>
    props.container.status === 'running' || props.container.status === 'paused';
  const isProtected = (): boolean =>
    props.container.origin === 'homestead' &&
    !props.container.app_name &&
    props.container.project_name === 'homestead';
  const isSafeModeManaged = (): boolean => {
    const cleanName = props.container.name.replace(/^\//, '');
    if (
      props.safeModeOn() &&
      props.container.origin === 'homestead' &&
      !props.container.app_name &&
      (cleanName === 'homestead-caddy' || cleanName === 'homestead-rauthy')
    ) {
      return true;
    }
    return (
      props.container.origin === 'homestead' &&
      !props.container.app_name &&
      props.safeModeOn() &&
      (details()?.delete_disabled_reason || props.container.delete_disabled_reason || '').includes(
        'Safe Mode',
      )
    );
  };
  const stopIsProtected = (): boolean => isActive() && isProtected();
  const restartIsProtected = (): boolean => isProtected() || isSafeModeManaged();
  const canToggle = (): boolean =>
    props.container.status !== 'restarting' && props.container.status !== 'removing';
  const canDelete = (): boolean => {
    if (details() !== undefined) return details()?.can_delete === true;
    if (props.container.can_delete !== undefined) return props.container.can_delete === true;
    return !isProtected() && props.container.status !== 'removing';
  };
  const deleteDisabledReason = (): string | undefined =>
    details()?.delete_disabled_reason ||
    props.container.delete_disabled_reason ||
    (isProtected() ? 'Homestead infrastructure containers cannot be deleted' : undefined);
  const toggleLabel = (): string => {
    if (operation() === 'starting') return 'Starting...';
    if (operation() === 'stopping') return 'Stopping...';
    return isActive() ? 'Stop' : 'Start';
  };
  const statusPillClass = (): string | undefined => {
    if (isUpdating()) return styles.statusPillUpdating;
    if (props.container.status === 'running') return styles.statusPillRunning;
    return styles.statusPill;
  };
  const originLabel = (): string => {
    if (props.container.origin === 'foreign') return 'Foreign';
    if (!props.container.app_name) return 'System';
    return 'Homestead';
  };
  const panelId = (): string => `container-details-${props.container.id}`;

  const handleToggleRun = (): void => {
    if (isActive()) props.onStop(props.container.id);
    else props.onStart(props.container.id);
  };

  return (
    <div class={styles.containerAccordion} aria-busy={isBusy()}>
      <div class={styles.containerAccordionHeader}>
        <button
          type="button"
          class={styles.containerExpandButton}
          aria-expanded={isExpanded()}
          aria-controls={panelId()}
          onClick={() => setIsExpanded(!isExpanded())}
        >
          <span class={styles.containerChevron} aria-hidden="true">
            {isExpanded() ? '▾' : '▸'}
          </span>
          <div class={styles.containerRowMeta}>
            <div class={styles.containerRowTitle}>
              <strong>{props.container.name}</strong>
              <span class={statusPillClass()}>
                {isUpdating() ? 'updating' : props.container.status}
              </span>
              <UpdateStatusPill
                status={props.container.update_status}
                message={props.container.update_message}
              />
            </div>
            <p class={styles.containerRowMetaLine}>
              <Show when={props.container.image}>
                <span class={styles.containerRowImage}>{props.container.image}</span>
                <span aria-hidden="true">·</span>
              </Show>
              <span class={styles.containerRowId}>ID: {props.container.id.slice(0, 12)}</span>
            </p>
          </div>
        </button>

        <div class={styles.actions}>
          <Show when={!(isActive() && isSafeModeManaged())}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              aria-label={`${isActive() ? 'Stop' : 'Start'} ${props.container.name}`}
              title={
                stopIsProtected()
                  ? 'Homestead infrastructure containers cannot be stopped'
                  : undefined
              }
              disabled={isBusy() || !props.dockerReachable() || !canToggle() || stopIsProtected()}
              onClick={handleToggleRun}
            >
              {toggleLabel()}
            </button>
          </Show>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            aria-label={`${operation() === 'restarting' ? 'Restarting' : 'Restart'} ${props.container.name}`}
            title={
              isProtected()
                ? 'Homestead infrastructure containers cannot be restarted'
                : isSafeModeManaged()
                  ? 'Protected by Safe Mode; turn off Safe Mode in Settings -> Security & Core to restart it'
                  : undefined
            }
            disabled={isBusy() || !props.dockerReachable() || !isActive() || restartIsProtected()}
            onClick={() => props.onRestart(props.container.id)}
          >
            {operation() === 'restarting' ? 'Restarting...' : 'Restart'}
          </button>
          <Show when={props.onUpdate && !isSafeModeManaged()}>
            <button
              type="button"
              class={
                props.container.update_status === 'available'
                  ? sharedStyles.primaryAction
                  : sharedStyles.secondaryAction
              }
              aria-label={`${isUpdating() ? 'Updating' : 'Update'} ${props.container.name}`}
              title={
                props.container.can_update === false
                  ? props.container.update_disabled_reason
                  : undefined
              }
              disabled={
                isBusy() || !props.dockerReachable() || props.container.can_update === false
              }
              onClick={() => props.onUpdate?.(props.container)}
            >
              {isUpdating() ? 'Updating...' : 'Update'}
            </button>
          </Show>
          <Show when={props.onViewLogs}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              aria-label={`Logs for ${props.container.name}`}
              disabled={!props.dockerReachable()}
              onClick={() => props.onViewLogs?.(props.container.id)}
            >
              Logs
            </button>
          </Show>
          <Show when={props.showDeleteAction && props.onDelete}>
            <button
              type="button"
              class={sharedStyles.dangerAction}
              aria-label={`${operation() === 'deleting' ? 'Deleting' : 'Delete'} ${props.container.name}`}
              title={deleteDisabledReason()}
              disabled={isBusy() || !props.dockerReachable() || !canDelete()}
              onClick={() => props.onDelete?.(props.container)}
            >
              {operation() === 'deleting' ? 'Deleting...' : 'Delete'}
            </button>
          </Show>
        </div>
      </div>

      <Show when={isExpanded()}>
        <div id={panelId()} class={styles.containerAccordionBody}>
          <Show when={loadError()}>
            <div class={sharedStyles.calloutDanger} role="alert">
              {loadError()}
            </div>
          </Show>
          <dl class={styles.containerDetailGrid}>
            <dt class={styles.detailLabel}>Container ID</dt>
            <dd class={styles.detailValue}>{details()?.id ?? props.container.id}</dd>

            <dt class={styles.detailLabel}>Origin</dt>
            <dd class={styles.detailValue}>{originLabel()}</dd>

            <dt class={styles.detailLabel}>Image</dt>
            <dd class={styles.detailValue}>
              {details()?.image || props.container.image || 'Unknown'}
            </dd>

            <Show when={details()?.project_name || props.container.project_name}>
              <dt class={styles.detailLabel}>Compose project</dt>
              <dd class={styles.detailValue}>
                {details()?.project_name || props.container.project_name}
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
              when={props.container.update_status && props.container.update_status !== 'unknown'}
            >
              <dt class={styles.detailLabel}>Image update</dt>
              <dd class={styles.detailValue}>
                <UpdateStatusPill
                  status={props.container.update_status}
                  message={props.container.update_message}
                />
              </dd>
            </Show>
          </dl>
        </div>
      </Show>
    </div>
  );
}
