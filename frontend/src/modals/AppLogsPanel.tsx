import { createSignal, onCleanup, onMount, Show, type JSX } from 'solid-js';

import { getAppLogs } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './AppDetailsModal.module.css';

/** Identity needed to request an app's recent logs. */
interface AppLogsPanelProps {
  readonly appName: string;
}

/** Loads and displays a bounded recent log tail for an app. */
export function AppLogsPanel(props: AppLogsPanelProps): JSX.Element {
  const [logs, setLogs] = createSignal('');
  const [isLoading, setIsLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const [truncated, setTruncated] = createSignal(false);
  let activeRequest: AbortController | undefined;

  /** Fetches a fresh log tail and cancels any older in-flight request. */
  const loadLogs = async (): Promise<void> => {
    activeRequest?.abort();
    const request = new AbortController();
    activeRequest = request;
    setIsLoading(true);
    setError('');
    try {
      const result = await getAppLogs(props.appName, request.signal);
      setLogs(result.logs);
      setTruncated(result.truncated);
    } catch (loadError) {
      if (!(loadError instanceof Error && loadError.name === 'AbortError')) {
        setError(loadError instanceof Error ? loadError.message : 'Could not load application logs');
      }
    } finally {
      if (!request.signal.aborted) setIsLoading(false);
    }
  };

  onMount((): void => {
    void loadLogs();
  });
  onCleanup((): void => activeRequest?.abort());

  return (
    <section class={styles.logsPanel} aria-label="Application logs">
      <div class={styles.logToolbar}>
        <p>Up to 200 lines per service, capped at 1 MiB.</p>
        <button type="button" class={sharedStyles.secondaryAction} disabled={isLoading()} onClick={() => void loadLogs()}>
          {isLoading() ? 'Refreshing...' : 'Refresh logs'}
        </button>
      </div>
      <Show when={error()}><p class={styles.errorMessage} role="alert">{error()}</p></Show>
      <Show when={truncated()}><p class={styles.mutedMessage}>Output reached the 1 MiB limit and was truncated.</p></Show>
      <Show when={!isLoading()} fallback={<p class={styles.mutedMessage} role="status">Loading logs...</p>}>
        <pre class={styles.logOutput} aria-live="polite">{logs() || 'No logs available.'}</pre>
      </Show>
    </section>
  );
}
