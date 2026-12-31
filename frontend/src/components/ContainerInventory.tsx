import { For, Show, type Accessor, type JSX } from 'solid-js';

import appStyles from '@/App.module.css';
import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import { deriveImportedStatus, type ImportedStackStatus } from '@/utils/containerStatus';

import styles from './ContainerInventory.module.css';

/** A single Foreign card entry representing either a standalone container or a Compose group. */
interface ForeignEntry {
  readonly key: string;
  readonly isGroup: boolean;
  readonly title: string;
  readonly projectName: string;
  readonly containers: readonly ContainerTelemetry[];
  readonly primary: ContainerTelemetry;
}

/** Container discovery results and actions used by the Foreign section. */
interface ContainerInventoryProps {
  readonly containers: Accessor<ContainerTelemetry[]>;
  readonly managedProjectNames?: Accessor<ReadonlySet<string>>;
  readonly managedContainerIDs?: Accessor<ReadonlySet<string>>;
  readonly pending: Accessor<Record<string, ContainerOperation>>;
  readonly onSelect?: (container: ContainerTelemetry) => void;
}

/** Groups Foreign containers sharing a Compose project into one entry (2+ containers). */
function groupForeignEntries(containers: readonly ContainerTelemetry[]): ForeignEntry[] {
  const byProject = new Map<string, ContainerTelemetry[]>();
  const standalone: ContainerTelemetry[] = [];

  for (const container of containers) {
    if (container.origin === 'foreign' && container.project_name) {
      const existing = byProject.get(container.project_name) ?? [];
      existing.push(container);
      byProject.set(container.project_name, existing);
    } else {
      standalone.push(container);
    }
  }

  const entries: ForeignEntry[] = [];
  for (const [projectName, members] of byProject.entries()) {
    const sorted = [...members].sort(
      (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
    );
    const primary = sorted[0];
    if (!primary) continue;
    if (sorted.length > 1) {
      entries.push({
        key: `project:${projectName}`,
        isGroup: true,
        title: projectName,
        projectName,
        containers: sorted,
        primary,
      });
    } else {
      entries.push({
        key: `container:${primary.id}`,
        isGroup: false,
        title: primary.name,
        projectName,
        containers: sorted,
        primary,
      });
    }
  }

  for (const container of standalone) {
    entries.push({
      key: `container:${container.id}`,
      isGroup: false,
      title: container.name,
      projectName: container.project_name,
      containers: [container],
      primary: container,
    });
  }

  return entries.sort(
    (left, right) => left.title.localeCompare(right.title) || left.key.localeCompare(right.key),
  );
}

/**
 * Shows discovered Foreign Docker containers (not belonging to Marketplace, Managed, or System
 * sections) as clickable cards, grouping containers that share a Compose project.
 */
export function ContainerInventory(props: ContainerInventoryProps): JSX.Element {
  const isManagedByTopCard = (container: ContainerTelemetry): boolean => {
    if (props.managedContainerIDs?.().has(container.id)) return true;
    const projects = props.managedProjectNames?.();
    if (!projects || !container.project_name) return false;
    return projects.has(container.project_name);
  };

  const entries = (): ForeignEntry[] =>
    groupForeignEntries(props.containers().filter((container) => !isManagedByTopCard(container)));

  return (
    <Show when={entries().length > 0}>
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
          <For each={entries()}>
            {(entry) => {
              const stackStatus = (): ImportedStackStatus =>
                deriveImportedStatus(entry.containers, props.pending());
              const isUpdating = (): boolean =>
                entry.isGroup
                  ? stackStatus() === 'updating'
                  : props.pending()[entry.primary.id] === 'updating' ||
                    entry.primary.update_in_progress === true;
              const isBusy = (): boolean =>
                entry.containers.some(
                  (container) =>
                    props.pending()[container.id] !== undefined ||
                    container.update_in_progress === true,
                );
              const statusText = (): string => {
                if (isUpdating()) return 'updating';
                if (entry.isGroup) return stackStatus();
                return entry.primary.status;
              };
              const statusClass = (): string | undefined => {
                if (isUpdating()) return appStyles.statusUpdating;
                if (statusText() === 'running') return appStyles.statusRunning;
                return appStyles.status;
              };
              const runningCount = (): number =>
                entry.containers.filter((container) => container.status === 'running').length;
              const hasUpdateAvailable = (): boolean =>
                entry.containers.some((container) => container.update_status === 'available');
              const handleCardClick = (): void => {
                props.onSelect?.(entry.primary);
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
                    <Show when={props.onSelect} fallback={<h3>{entry.title}</h3>}>
                      <button
                        type="button"
                        class={appStyles.appTitleButton}
                        aria-label={`View ${entry.title} details`}
                        onClick={handleTitleClick}
                      >
                        {entry.title}
                      </button>
                    </Show>
                    <span class={statusClass()}>{statusText()}</span>
                  </div>
                  <p>
                    Origin:{' '}
                    <strong>
                      {entry.primary.origin === 'foreign' ? 'Foreign' : 'Homestead managed'}
                    </strong>
                  </p>
                  <Show
                    when={entry.isGroup}
                    fallback={
                      <Show when={entry.primary.image}>
                        <p>Image: {entry.primary.image}</p>
                      </Show>
                    }
                  >
                    <p>
                      Containers: {runningCount()}/{entry.containers.length} running
                    </p>
                  </Show>
                  <Show when={entry.projectName}>
                    <p>Compose project: {entry.projectName}</p>
                  </Show>
                  <Show
                    when={entry.isGroup}
                    fallback={
                      <UpdateStatusPill
                        status={entry.primary.update_status}
                        message={entry.primary.update_message}
                      />
                    }
                  >
                    <Show when={hasUpdateAvailable()}>
                      <UpdateStatusPill status="available" />
                    </Show>
                  </Show>
                </article>
              );
            }}
          </For>
        </div>
      </section>
    </Show>
  );
}
