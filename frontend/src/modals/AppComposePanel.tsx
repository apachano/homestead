import {
  createEffect,
  createSignal,
  onCleanup,
  onMount,
  Show,
  type Accessor,
  type JSX,
} from 'solid-js';

import {
  getAppCompose,
  getContainerCompose,
  getImportCompose,
  updateAppCompose,
} from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AppComposeFile } from '@/types/appTypes';
import styles from './AppDetailsModal.module.css';

/** Inputs needed to display and optionally edit an application's Compose file. */
interface AppComposePanelProps {
  readonly kind: 'managed' | 'imported' | 'container';
  readonly identifier: string;
  readonly busy: Accessor<boolean>;
  readonly onApplied: () => void;
  readonly onRequestDisableSafeMode?:
    ((actionLabel: string, onDisabled?: () => void) => void) | undefined;
}

const APPLY_SETTLE_FALLBACK_MS = 5000;

/**
 * Displays an app's Compose file: editable with policy validation and Save & Apply for Custom apps,
 * and read-only with an explanation for Marketplace and Imported apps.
 * @param props - Ownership kind, app/project identifier, busy flag, and refresh callback.
 * @returns The Compose tab panel element.
 */
export function AppComposePanel(props: AppComposePanelProps): JSX.Element {
  const [loaded, setLoaded] = createSignal<AppComposeFile | undefined>(undefined);
  const [draft, setDraft] = createSignal('');
  const [isLoading, setIsLoading] = createSignal(true);
  const [isSaving, setIsSaving] = createSignal(false);
  const [awaitingApply, setAwaitingApply] = createSignal(false);
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  let activeRequest: AbortController | undefined;
  let applyFallbackTimer: number | undefined;
  let sawBusyDuringApply = false;

  const clearApplyFallback = (): void => {
    if (applyFallbackTimer !== undefined) {
      window.clearTimeout(applyFallbackTimer);
      applyFallbackTimer = undefined;
    }
  };

  /** Loads the stored Compose document for the selected app or imported project. */
  const loadCompose = async (): Promise<void> => {
    activeRequest?.abort();
    const request = new AbortController();
    activeRequest = request;
    setIsLoading(true);
    setError('');
    try {
      const result =
        props.kind === 'managed'
          ? await getAppCompose(props.identifier, request.signal)
          : props.kind === 'imported'
            ? await getImportCompose(props.identifier, request.signal)
            : await getContainerCompose(props.identifier, request.signal);
      if (request.signal.aborted) return;
      setLoaded(result);
      setDraft(result.compose);
    } catch (loadError) {
      if (
        !request.signal.aborted &&
        !(loadError instanceof Error && loadError.name === 'AbortError')
      ) {
        setError(loadError instanceof Error ? loadError.message : 'Could not load Compose file');
      }
    } finally {
      if (!request.signal.aborted) setIsLoading(false);
    }
  };

  /** Copies the currently displayed Compose text to the clipboard. */
  const handleCopy = async (): Promise<void> => {
    setError('');
    setNotice('');
    try {
      await navigator.clipboard.writeText(draft());
      setNotice('Copied Compose YAML to clipboard.');
    } catch {
      setError('Could not copy to clipboard.');
    }
  };

  /** Restores the editor text to the last loaded Compose content. */
  const handleReset = (): void => {
    const file = loaded();
    if (!file) return;
    setDraft(file.compose);
    setError('');
    setNotice('');
  };

  /** Validates and applies the updated Compose YAML for a custom managed app. */
  const handleSave = async (): Promise<void> => {
    if (!draft().trim()) {
      setError('Compose YAML cannot be empty.');
      return;
    }
    setError('');
    setNotice('');
    setIsSaving(true);
    try {
      await updateAppCompose(props.identifier, draft());
      sawBusyDuringApply = props.busy();
      setAwaitingApply(true);
      clearApplyFallback();
      applyFallbackTimer = window.setTimeout((): void => {
        if (!awaitingApply() || sawBusyDuringApply || props.busy()) return;
        setAwaitingApply(false);
        setNotice('Apply finished. Reloaded active Compose file.');
        void loadCompose();
      }, APPLY_SETTLE_FALLBACK_MS);
      setNotice('Compose update accepted. Applying changes...');
      props.onApplied();
    } catch (saveError) {
      setError(saveError instanceof Error ? saveError.message : 'Could not update Compose file');
    } finally {
      setIsSaving(false);
    }
  };

  createEffect((): void => {
    if (!awaitingApply()) return;
    if (props.busy()) {
      sawBusyDuringApply = true;
      clearApplyFallback();
      return;
    }
    if (sawBusyDuringApply) {
      clearApplyFallback();
      sawBusyDuringApply = false;
      setAwaitingApply(false);
      setNotice('Apply finished. Reloaded active Compose file.');
      void loadCompose();
    }
  });

  const isWritable = (): boolean => loaded()?.writable === true;
  const isDirty = (): boolean => loaded() !== undefined && draft() !== loaded()?.compose;

  onMount((): void => {
    void loadCompose();
  });
  onCleanup((): void => {
    clearApplyFallback();
    activeRequest?.abort();
  });

  return (
    <section class={styles.composePanel} aria-label="Compose file">
      <div class={styles.composeToolbar}>
        <p>
          {isWritable()
            ? 'Changes are policy-checked and applied with docker compose up -d --remove-orphans.'
            : 'Read-only view of the stored docker-compose.yml.'}
        </p>
        <div class={styles.actions}>
          <Show when={loaded() && draft().length > 0}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              onClick={() => void handleCopy()}
            >
              Copy
            </button>
          </Show>
          <Show when={isWritable()}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={!isDirty() || isSaving() || awaitingApply() || props.busy()}
              onClick={handleReset}
            >
              Reset
            </button>
            <button
              type="button"
              class={sharedStyles.primaryAction}
              disabled={!isDirty() || isSaving() || awaitingApply() || props.busy()}
              onClick={() => void handleSave()}
            >
              {isSaving() || awaitingApply() ? 'Applying...' : 'Save & Apply'}
            </button>
          </Show>
        </div>
      </div>

      <Show when={loaded()?.read_only_reason}>
        {(reason) => (
          <div class={sharedStyles.calloutNotice}>
            <span>{reason()}</span>
            <Show when={reason().includes('Safe Mode') && props.onRequestDisableSafeMode}>
              {' '}
              <button
                type="button"
                class={sharedStyles.dangerAction}
                onClick={() =>
                  props.onRequestDisableSafeMode?.('edit Compose files', () => void loadCompose())
                }
              >
                Disable Safe Mode
              </button>
            </Show>
          </div>
        )}
      </Show>
      <Show when={error()}>
        <div class={sharedStyles.calloutDanger} role="alert">
          {error()}
        </div>
      </Show>
      <Show when={notice()}>
        <div class={sharedStyles.calloutInfo} role="status">
          {notice()}
        </div>
      </Show>
      <Show
        when={!isLoading() || loaded() !== undefined}
        fallback={
          <p class={styles.mutedMessage} role="status">
            Loading Compose file...
          </p>
        }
      >
        <textarea
          class={styles.composeEditor}
          aria-label="docker-compose.yml"
          value={draft()}
          placeholder={!isWritable() && !draft() ? 'No Compose file available.' : undefined}
          readOnly={!isWritable() || isSaving() || awaitingApply() || props.busy()}
          spellcheck={false}
          onInput={(event) => {
            setDraft(event.currentTarget.value);
            setNotice('');
          }}
        />
      </Show>
    </section>
  );
}
