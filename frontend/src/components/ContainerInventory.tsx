import { For, Show, type Accessor, type JSX } from 'solid-js';

import appStyles from '@/App.module.css';
import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';

import styles from './ContainerInventory.module.css';

/** Container discovery results and actions used by the Foreign section. */
interface ContainerInventoryProps {
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly managedProjectNames?: Accessor<ReadonlySet<string>>;
  readonly managedContainerIDs?: Accessor<ReadonlySet<string>>;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly onSelect?: (container: ContainerTelemetry) => void;
}

/**
 * Shows discovered Foreign Docker containers (not belonging to Marketplace, Managed, or System
 * sections) as clickable cards.
 */
export function ContainerInventory(props: ContainerInventoryProps): JSX.Element {
  const isManagedByTopCard = (container: ContainerTelemetry): boolean => {
    if (props.managedContainerIDs?.().has(container.id)) return true;
    const projects = props.managedProjectNames?.();
    if (!projects || !container.project_name) return false;
    return projects.has(container.project_name);
  };

  const visibleContainers = (): ContainerTelemetry[] =>
    props
      .containers()
      .filter((container) => !isManagedByTopCard(container))
      .sort(
        (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
      );

  return (
    <Show when={visibleContainers().length > 0}>
      <section class={styles.section} aria-labelledby="container-inventory-title">
        <header class={sharedStyles.sectionHeader}>
          <h2 id="container-inventory-title" class={sharedStyles.sectionTitle}>
            Foreign
          </h2>
          <span class={sharedStyles.sectionHint}>
            Existing Docker containers not managed by Homestead
          </span>
        </header>
        <div class={appStyles.grid}>
          <For each={visibleContainers()}>
            {(container) => {
              const operation = (): ContainerOperation | undefined => props.pending()[container.id];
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
      </section>
    </Show>
  );
}
