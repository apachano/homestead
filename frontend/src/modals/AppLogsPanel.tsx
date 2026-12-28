import {
  createEffect,
  createSignal,
  For,
  onCleanup,
  Show,
  type Accessor,
  type JSX,
} from 'solid-js';

import { getAppLogs, getContainerLogs } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ContainerTelemetry } from '@/types/containerTypes';
import styles from './AppDetailsModal.module.css';

/** Inputs controlling which app stack or single container logs are fetched. */
interface AppLogsPanelProps {
  readonly appName?: string | undefined;
  readonly fixedContainerID?: string | undefined;
  readonly containers?: Accessor<ContainerTelemetry[]> | undefined;
  readonly selectedContainerID?: Accessor<string> | undefined;
  readonly onSelectContainerID?: ((id: string) => void) | undefined;
}

/**
 * Loads and displays a bounded recent log tail for an app stack (with per-container filter)
 * or a single container, supporting timestamps and auto-scrolling to the most recent lines.
 * @param props - App/container identity, optional container list, and filter selection callbacks.
 * @returns The logs panel element.
 */
export function AppLogsPanel(props: AppLogsPanelProps): JSX.Element {
  const [logs, setLogs] = createSignal('');
  const [isLoading, setIsLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const [truncated, setTruncated] = createSignal(false);
  const [showTimestamps, setShowTimestamps] = createSignal(false);
  const [localContainerID, setLocalContainerID] = createSignal('');
  let activeRequest: AbortController | undefined;
  let outputElement: HTMLPreElement | undefined;

  const sortedContainers = (): ContainerTelemetry[] =>
    [...(props.containers?.() ?? [])].sort(
      (left, right) => left.name.localeCompare(right.name) || left.id.localeCompare(right.id),
    );

  const activeSourceID = (): string => {
    if (props.fixedContainerID) return props.fixedContainerID;
    const controlled = props.selectedContainerID?.();
    if (controlled !== undefined) return controlled;
    const local = localContainerID();
    if (local) return local;
    if (!props.appName) {
      return sortedContainers()[0]?.id ?? '';
    }
    return '';
  };

  const setSourceID = (id: string): void => {
    if (props.onSelectContainerID) props.onSelectContainerID(id);
    else setLocalContainerID(id);
  };

  /** Fetches the latest log tail for the active source and cancels any older request. */
  const loadLogs = async (sourceID: string, timestamps: boolean): Promise<void> => {
    activeRequest?.abort();
    if (!props.appName && !sourceID) {
      setLogs('');
      setTruncated(false);
      setError('');
      setIsLoading(false);
      return;
    }
    const request = new AbortController();
    activeRequest = request;
    setIsLoading(true);
    setError('');
    try {
      const result = sourceID
        ? await getContainerLogs(sourceID, request.signal, timestamps)
        : await getAppLogs(props.appName ?? '', request.signal, timestamps);
      if (request.signal.aborted) return;
      setLogs(result.logs);
      setTruncated(result.truncated);
      queueMicrotask((): void => {
        if (!request.signal.aborted && outputElement) {
          outputElement.scrollTop = outputElement.scrollHeight;
        }
      });
    } catch (loadError) {
      if (
        !request.signal.aborted &&
        !(loadError instanceof Error && loadError.name === 'AbortError')
      ) {
        setError(loadError instanceof Error ? loadError.message : 'Could not load logs');
      }
    } finally {
      if (!request.signal.aborted) setIsLoading(false);
    }
  };

  createEffect((): void => {
    void loadLogs(activeSourceID(), showTimestamps());
  });

  onCleanup((): void => activeRequest?.abort());

  const showSelector = (): boolean =>
    !props.fixedContainerID && (props.appName !== undefined || sortedContainers().length > 0);

  return (
    <section class={styles.logsPanel} aria-label="Application logs">
      <div class={styles.logToolbar}>
        <div class={styles.logControls}>
          <Show when={showSelector()}>
            <select
              class={styles.logSelect}
              aria-label="Log source"
              value={activeSourceID()}
              onChange={(event) => setSourceID(event.currentTarget.value)}
            >
              <Show when={props.appName}>
                <option value="">All containers</option>
              </Show>
              <For each={sortedContainers()}>
                {(container) => <option value={container.id}>{container.name}</option>}
              </For>
            </select>
          </Show>
          <label class={styles.logToggle}>
            <input
              type="checkbox"
              aria-label="Show timestamps"
              checked={showTimestamps()}
              onChange={(event) => setShowTimestamps(event.currentTarget.checked)}
            />
            Timestamps
          </label>
        </div>
        <button
          type="button"
          class={sharedStyles.secondaryAction}
          disabled={isLoading()}
          onClick={() => void loadLogs(activeSourceID(), showTimestamps())}
        >
          {isLoading() ? 'Refreshing...' : 'Refresh logs'}
        </button>
      </div>
      <Show when={error()}>
        <div class={sharedStyles.calloutDanger} role="alert">
          {error()}
        </div>
      </Show>
      <Show when={truncated()}>
        <p class={styles.mutedMessage}>Output reached the 1 MiB limit and was truncated.</p>
      </Show>
      <Show
        when={!isLoading()}
        fallback={
          <p class={styles.mutedMessage} role="status">
            Loading logs...
          </p>
        }
      >
        <pre ref={outputElement} class={styles.logOutput} aria-live="polite">
          {logs() ||
            (props.appName || activeSourceID()
              ? 'No logs available.'
              : 'No containers found for this app.')}
        </pre>
      </Show>
    </section>
  );
}
