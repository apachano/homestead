import { For, Show, type Accessor, type JSX } from 'solid-js';

import appStyles from '@/App.module.css';
import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';

import styles from './ContainerInventory.module.css';

/** Container discovery results and actions used by the dashboard inventory. */
interface ContainerInventoryProps {
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly isCheckingUpdates?: Accessor<boolean>;
  readonly onCheckUpdates?: () => void;
  readonly onStart: (containerID: string) => void;
  readonly onStop: (containerID: string) => void;
  readonly onRestart?: (containerID: string) => void;
  readonly onUpdate?: (container: ContainerTelemetry) => void;
  readonly onImport: (containerID: string) => void;
  readonly onSelect?: (container: ContainerTelemetry) => void;
  readonly onLogs?: (container: ContainerTelemetry) => void;
  readonly onDelete?: (container: ContainerTelemetry) => void;
}

/**
 * Shows all Docker containers and exposes direct lifecycle, import, and delete actions.
 * @param props - Container data, operation state, and action handlers.
 * @returns The container inventory section, or nothing when there are no containers.
 */
export function ContainerInventory(props: ContainerInventoryProps): JSX.Element {
  return (
    <Show when={props.containers().length > 0}>
      <section class={styles.section} aria-labelledby="container-inventory-title">
        <header class={styles.header}>
          <h2 id="container-inventory-title">Containers from Homestead and other Docker projects</h2>
          <Show when={props.onCheckUpdates}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={!props.dockerReachable() || props.isCheckingUpdates?.() === true}
              onClick={() => props.onCheckUpdates?.()}
            >
              {props.isCheckingUpdates?.() ? 'Checking...' : 'Check for updates'}
            </button>
          </Show>
        </header>
        <div class={appStyles.grid}>
          <For each={[...props.containers()].sort((left, right) =>
            left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
          )}>
            {(container) => {
              const operation = (): ContainerOperation | undefined => props.pending()[container.id];
              const isBusy = (): boolean => operation() !== undefined;
              const isActive = (): boolean => container.status === 'running' || container.status === 'paused';
              const isProtectedInfrastructure = (): boolean =>
                container.origin === 'homestead' && !container.app_name && container.project_name === 'homestead';
              const stopIsProtected = (): boolean => isActive() && isProtectedInfrastructure();
              const canStartOrStop = (): boolean =>
                container.status !== 'restarting' && container.status !== 'removing';
              const canDelete = (): boolean => {
                if (container.can_delete !== undefined) return container.can_delete;
                return !isProtectedInfrastructure() && container.status !== 'removing';
              };
              const deleteDisabledReason = (): string | undefined => {
                if (container.delete_disabled_reason) return container.delete_disabled_reason;
                if (isProtectedInfrastructure()) return 'Homestead infrastructure containers cannot be deleted';
                return undefined;
              };
              const statusText = (): string => {
                if (operation() === 'starting') return 'Starting...';
                if (operation() === 'stopping') return 'Stopping...';
                return isActive() ? 'Stop' : 'Start';
              };
              const handleLifecycle = (): void => {
                if (isActive()) props.onStop(container.id);
                else props.onStart(container.id);
              };
              const handleCardClick = (): void => {
                props.onSelect?.(container);
              };
              const stopAndRun = (event: MouseEvent, action: () => void): void => {
                event.stopPropagation();
                action();
              };
              return (
                <article
                  class={`${appStyles.card} ${styles.containerCard} ${props.onSelect ? appStyles.clickableCard : ''}`}
                  aria-busy={isBusy()}
                  onClick={handleCardClick}
                >
                  <div class={`${appStyles.cardHeader} ${styles.containerCardHeader}`}>
                    <Show
                      when={props.onSelect}
                      fallback={<h3>{container.name}</h3>}
                    >
                      <button
                        type="button"
                        class={appStyles.appTitleButton}
                        aria-label={`View ${container.name} details`}
                        onClick={(event) => stopAndRun(event, handleCardClick)}
                      >
                        {container.name}
                      </button>
                    </Show>
                    <span class={container.status === 'running' ? appStyles.statusRunning : appStyles.status}>
                      {container.status}
                    </span>
                  </div>
                  <p>
                    Origin: <strong>{container.origin === 'foreign' ? 'Foreign' : 'Homestead managed'}</strong>
                  </p>
                  <Show when={container.image}>
                    <p>Image: {container.image}</p>
                  </Show>
                  <Show when={container.project_name}>
                    <p>Compose project: {container.project_name}</p>
                  </Show>
                  <UpdateStatusPill status={container.update_status} message={container.update_message} />
                  <div class={styles.actions}>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      aria-label={`${isActive() ? 'Stop' : 'Start'} ${container.name}`}
                      title={stopIsProtected() ? 'Homestead infrastructure containers cannot be stopped' : undefined}
                      disabled={isBusy() || !props.dockerReachable() || !canStartOrStop() || stopIsProtected()}
                      onClick={(event) => stopAndRun(event, handleLifecycle)}
                    >
                      {statusText()}
                    </button>
                    <Show when={props.onRestart}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`${operation() === 'restarting' ? 'Restarting' : 'Restart'} ${container.name}`}
                        title={isProtectedInfrastructure()
                          ? 'Homestead infrastructure containers cannot be restarted'
                          : undefined}
                        disabled={isBusy() || !props.dockerReachable() || !isActive() || isProtectedInfrastructure()}
                        onClick={(event) => stopAndRun(event, () => props.onRestart?.(container.id))}
                      >
                        {operation() === 'restarting' ? 'Restarting...' : 'Restart'}
                      </button>
                    </Show>
                    <Show when={props.onUpdate}>
                      <button
                        type="button"
                        class={container.update_status === 'available' ? sharedStyles.primaryAction : sharedStyles.secondaryAction}
                        aria-label={`${operation() === 'updating' ? 'Updating' : 'Update'} ${container.name}`}
                        title={container.can_update === false ? container.update_disabled_reason : undefined}
                        disabled={isBusy() || !props.dockerReachable() || container.can_update === false}
                        onClick={(event) => stopAndRun(event, () => props.onUpdate?.(container))}
                      >
                        {operation() === 'updating' ? 'Updating...' : 'Update'}
                      </button>
                    </Show>
                    <Show when={props.onLogs}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`Logs for ${container.name}`}
                        disabled={!props.dockerReachable()}
                        onClick={(event) => stopAndRun(event, () => props.onLogs?.(container))}
                      >
                        Logs
                      </button>
                    </Show>
                    <Show when={container.origin === 'foreign' && container.can_import}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`${operation() === 'importing' ? 'Importing' : 'Import'} ${container.name}`}
                        disabled={isBusy() || !props.dockerReachable()}
                        onClick={(event) => stopAndRun(event, () => props.onImport(container.id))}
                      >
                        {operation() === 'importing' ? 'Importing...' : 'Import'}
                      </button>
                    </Show>
                    <Show when={props.onDelete}>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        aria-label={`${operation() === 'deleting' ? 'Deleting' : 'Delete'} ${container.name}`}
                        title={deleteDisabledReason()}
                        disabled={isBusy() || !props.dockerReachable() || !canDelete()}
                        onClick={(event) => stopAndRun(event, () => props.onDelete?.(container))}
                      >
                        {operation() === 'deleting' ? 'Deleting...' : 'Delete'}
                      </button>
                    </Show>
                  </div>
                </article>
              );
            }}
          </For>
        </div>
      </section>
    </Show>
  );
}
