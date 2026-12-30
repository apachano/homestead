import { createSignal, For, Show, type Accessor, type JSX } from 'solid-js';

import appStyles from '@/App.module.css';
import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';

import styles from './ContainerInventory.module.css';

/** Container discovery results and actions used by the dashboard inventory. */
interface ContainerInventoryProps {
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly managedProjectNames?: Accessor<ReadonlySet<string>>;
  readonly managedContainerIDs?: Accessor<ReadonlySet<string>>;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly dockerReachable: Accessor<boolean>;
  readonly isCheckingUpdates?: Accessor<boolean>;
  readonly onCheckUpdates?: () => void;
  readonly onSelect?: (container: ContainerTelemetry) => void;
}

/**
 * Shows discovered Docker containers as clickable cards. Containers already represented
 * by a managed or imported app card in the top grid are hidden by default with a toggle.
 * @param props - Container data, operation state, and selection/update-check handlers.
 * @returns The container inventory section, or nothing when there are no containers.
 */
export function ContainerInventory(props: ContainerInventoryProps): JSX.Element {
  const [showManaged, setShowManaged] = createSignal(false);

  const isManagedByTopCard = (container: ContainerTelemetry): boolean => {
    if (props.managedContainerIDs?.().has(container.id)) return true;
    const projects = props.managedProjectNames?.();
    if (!projects || !container.project_name) return false;
    return projects.has(container.project_name);
  };

  const managedCount = (): number => props.containers().filter(isManagedByTopCard).length;

  const visibleContainers = (): ContainerTelemetry[] => {
    const source = showManaged()
      ? props.containers()
      : props.containers().filter((container) => !isManagedByTopCard(container));
    return [...source].sort(
      (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
    );
  };

  return (
    <Show when={props.containers().length > 0}>
      <section class={styles.section} aria-labelledby="container-inventory-title">
        <header class={styles.header}>
          <h2 id="container-inventory-title">
            Containers from Homestead and other Docker projects
          </h2>
          <div class={styles.headerControls}>
            <Show when={managedCount() > 0}>
              <label class={styles.toggleLabel}>
                <input
                  type="checkbox"
                  checked={showManaged()}
                  onChange={(event) => setShowManaged(event.currentTarget.checked)}
                />
                Show managed ({managedCount()})
              </label>
            </Show>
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
          </div>
        </header>
        <Show
          when={visibleContainers().length > 0}
          fallback={
            <p class={styles.emptyFiltered}>
              All discovered containers belong to apps shown above. Enable &ldquo;Show
              managed&rdquo; to list them here.
            </p>
          }
        >
          <div class={appStyles.grid}>
            <For each={visibleContainers()}>
              {(container) => {
                const operation = (): ContainerOperation | undefined =>
                  props.pending()[container.id];
                const isUpdating = (): boolean =>
                  operation() === 'updating' || container.update_in_progress === true;
                const isBusy = (): boolean =>
                  operation() !== undefined || container.update_in_progress === true;
                const statusClass = (): string | undefined => {
                  if (isUpdating()) return appStyles.statusUpdating;
                  if (container.status === 'running') return appStyles.statusRunning;
                  return appStyles.status;
                };
                const handleCardClick = (): void => {
                  props.onSelect?.(container);
                };
                const handleTitleClick = (event: MouseEvent): void => {
                  event.stopPropagation();
                  handleCardClick();
                };
                return (
                  <article
                    class={`${appStyles.card} ${styles.containerCard} ${props.onSelect ? appStyles.clickableCard : ''}`}
                    aria-busy={isBusy()}
                    onClick={handleCardClick}
                  >
                    <div class={`${appStyles.cardHeader} ${styles.containerCardHeader}`}>
                      <Show when={props.onSelect} fallback={<h3>{container.name}</h3>}>
                        <button
                          type="button"
                          class={appStyles.appTitleButton}
                          aria-label={`View ${container.name} details`}
                          onClick={handleTitleClick}
                        >
                          {container.name}
                        </button>
                      </Show>
                      <span class={statusClass()}>
                        {isUpdating() ? 'updating' : container.status}
                      </span>
                    </div>
                    <p>
                      Origin:{' '}
                      <strong>
                        {container.origin === 'foreign' ? 'Foreign' : 'Homestead managed'}
                      </strong>
                    </p>
                    <Show when={container.image}>
                      <p>Image: {container.image}</p>
                    </Show>
                    <Show when={container.project_name}>
                      <p>Compose project: {container.project_name}</p>
                    </Show>
                    <UpdateStatusPill
                      status={container.update_status}
                      message={container.update_message}
                    />
                  </article>
                );
              }}
            </For>
          </div>
        </Show>
      </section>
    </Show>
  );
}
