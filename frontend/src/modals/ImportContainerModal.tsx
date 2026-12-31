import { createEffect, createSignal, For, onCleanup, Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { getImportPreview } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { ImportPreview } from '@/types/appTypes';
import type { ContainerTelemetry } from '@/types/containerTypes';
import styles from './DeleteContainerModal.module.css';

interface ImportContainerModalProps {
  readonly container: ContainerTelemetry;
  readonly isImporting?: boolean;
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  readonly onClose: () => void;
}

/**
 * Confirms adopting a Compose-backed Foreign container as a Managed app by disclosing
 * copied files, resolved absolute bind mounts, host-level Compose features, and the fact
 * that the original Compose file is left untouched and no longer read by Homestead.
 */
export function ImportContainerModal(props: ImportContainerModalProps): JSX.Element {
  const [preview, setPreview] = createSignal<ImportPreview | undefined>(undefined);
  const [isLoading, setIsLoading] = createSignal(true);
  const [loadError, setLoadError] = createSignal('');
  let activeController: AbortController | undefined;

  const handleClose = (): void => {
    if (props.isImporting) return;
    props.onClose();
  };
  const setDialogElement = useFocusTrap(handleClose);

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) handleClose();
  };

  createEffect((): void => {
    const id = props.container.id;
    activeController?.abort();
    const controller = new AbortController();
    activeController = controller;
    setPreview(undefined);
    setIsLoading(true);
    setLoadError('');
    void (async (): Promise<void> => {
      try {
        const result = await getImportPreview(id, controller.signal);
        if (!controller.signal.aborted) setPreview(result);
      } catch (err) {
        if (!controller.signal.aborted && !(err instanceof Error && err.name === 'AbortError')) {
          setLoadError(err instanceof Error ? err.message : 'Could not inspect container import');
        }
      } finally {
        if (!controller.signal.aborted) setIsLoading(false);
      }
    })();
  });

  onCleanup((): void => activeController?.abort());

  return (
    <div class={sharedStyles.modalBackdropTop} onClick={handleBackdropClick}>
      <section
        class={sharedStyles.modalDialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="import-container-title"
        tabindex="-1"
      >
        <header class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Import to Managed</p>
            <h2 id="import-container-title">Import {props.container.name}?</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={props.isImporting}
            onClick={handleClose}
          >
            ×
          </button>
        </header>

        <Show when={isLoading()}>
          <p role="status">Inspecting Compose source and mounts...</p>
        </Show>

        <Show when={loadError()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {loadError()}
          </div>
        </Show>

        <Show when={preview()}>
          {(info) => (
            <Show
              when={info().can_import}
              fallback={
                <div class={sharedStyles.calloutNotice} role="alert">
                  <strong>Cannot import this container</strong>
                  <p>{info().blocked_reason || 'This container is not eligible for import.'}</p>
                </div>
              }
            >
              <div class={`${sharedStyles.calloutInfo} ${styles.calloutStack}`}>
                <p>
                  Homestead will copy this Compose stack into its managed apps directory as{' '}
                  <b>{info().suggested_app_name}</b> while keeping Compose project{' '}
                  <b>{info().project_name}</b> (zero container recreation or downtime).
                </p>
                <ul class={styles.riskList}>
                  <li>
                    Your original Compose file is <b>left untouched and no longer read</b> by
                    Homestead.
                  </li>
                  <Show when={(info().source_files?.length ?? 0) > 0}>
                    <li>Source: {info().source_files?.join(', ')}</li>
                  </Show>
                  <Show when={(info().resolved_mounts?.length ?? 0) > 0}>
                    <li>
                      Bind mounts kept at absolute paths:{' '}
                      <For each={info().resolved_mounts ?? []}>
                        {(mount, idx) => (
                          <>
                            {idx() > 0 ? ', ' : ''}
                            <code>{mount}</code>
                          </>
                        )}
                      </For>
                    </li>
                  </Show>
                  <Show when={(info().env_files?.length ?? 0) > 0}>
                    <li>Env files copied (0600): {info().env_files?.join(', ')}</li>
                  </Show>
                </ul>
              </div>

              <Show when={(info().host_features?.length ?? 0) > 0}>
                <div class={`${sharedStyles.calloutNotice} ${styles.calloutStack}`} role="status">
                  <strong>Host-level Compose features detected</strong>
                  <p>
                    This stack uses <b>{info().host_features?.join(', ')}</b>. Homestead preserves
                    these settings unchanged so the app keeps working.
                  </p>
                </div>
              </Show>
            </Show>
          )}
        </Show>

        <Show when={props.error}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {props.error}
          </div>
        </Show>

        <div class={sharedStyles.modalActions}>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            disabled={props.isImporting}
            onClick={handleClose}
          >
            Cancel
          </button>
          <button
            type="button"
            class={sharedStyles.primaryAction}
            disabled={
              isLoading() || Boolean(loadError()) || !preview()?.can_import || props.isImporting
            }
            onClick={props.onConfirm}
          >
            {props.isImporting ? 'Importing...' : 'Confirm import'}
          </button>
        </div>
      </section>
    </div>
  );
}
