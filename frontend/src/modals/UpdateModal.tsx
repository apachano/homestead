import { createSignal, For, onCleanup, Show, type Accessor, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { useUpdateStream } from '@/hooks/useUpdateStream';
import {
  applyUpdate,
  checkForUpdates,
  getSystem,
  getUpdateStatus,
  rollbackUpdate,
  setUpdateChannel,
} from '@/services/apiClient';
import { isUpdateChannel, UPDATE_CHANNELS, type UpdateStatus } from '@/types/updateTypes';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './UpdateModal.module.css';

const RECONNECT_POLL_MS = 1000;
const RECONNECT_MAX_ATTEMPTS = 60;

/** Props for the Homestead Manager updates and rollback dialog. */
interface UpdateModalProps {
  readonly status: Accessor<UpdateStatus | undefined>;
  readonly onStatusChange: (status: UpdateStatus) => void;
  readonly onUpdated: () => void;
  readonly onClose: () => void;
}

/**
 * Displays version details, release notes, live update progress, and rollback controls.
 * @param props - Reactive update status and lifecycle callbacks.
 * @returns Modal dialog element.
 */
export function UpdateModal(props: UpdateModalProps): JSX.Element {
  const [isWorking, setIsWorking] = createSignal(false);
  const [isChecking, setIsChecking] = createSignal(false);
  const [isChangingChannel, setIsChangingChannel] = createSignal(false);
  const [isConfirmingRollback, setIsConfirmingRollback] = createSignal(false);
  const [localMessage, setLocalMessage] = createSignal('');
  const [errorMessage, setErrorMessage] = createSignal('');
  const streamEvent = useUpdateStream();
  let isDisposed = false;
  let pollTimer: number | undefined;

  const handleClose = (): void => {
    if (isWorking()) return;
    props.onClose();
  };

  const setDialogElement = useFocusTrap(handleClose);

  onCleanup((): void => {
    isDisposed = true;
    if (pollTimer !== undefined) {
      window.clearTimeout(pollTimer);
      pollTimer = undefined;
    }
  });

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) handleClose();
  };

  const pollUntilVersion = (
    targetVersion: string,
    previousFinishedAt: string,
    attempt = 0,
  ): void => {
    if (isDisposed) return;
    if (attempt >= RECONNECT_MAX_ATTEMPTS) {
      setIsWorking(false);
      setErrorMessage('Timed out waiting for Homestead Manager to restart.');
      return;
    }
    pollTimer = window.setTimeout((): void => {
      if (isDisposed) return;
      void (async (): Promise<void> => {
        try {
          const systemState = await getSystem();
          if (isDisposed) return;
          const latest = await getUpdateStatus();
          if (isDisposed) return;
          props.onStatusChange(latest);
          if (systemState.version === targetVersion || latest.current_version === targetVersion) {
            setIsWorking(false);
            setLocalMessage(`Updated to v${targetVersion}.`);
            props.onUpdated();
            return;
          }
          const result = latest.last_result;
          const isNewResult = result !== undefined && result.finished_at !== previousFinishedAt;
          if (
            isNewResult &&
            result.state === 'rolled_back' &&
            result.target_version === targetVersion
          ) {
            setIsWorking(false);
            setLocalMessage('');
            setErrorMessage(`Update failed and rolled back to v${latest.current_version}.`);
            return;
          }
          if (
            isNewResult &&
            result.state === 'failed' &&
            result.target_version === targetVersion &&
            !latest.in_progress
          ) {
            setIsWorking(false);
            setLocalMessage('');
            setErrorMessage(result.reason ?? `Update to v${targetVersion} failed.`);
            return;
          }
        } catch {
          // Expected briefly while homestead-manager restarts.
        }
        if (!isDisposed) {
          pollUntilVersion(targetVersion, previousFinishedAt, attempt + 1);
        }
      })();
    }, RECONNECT_POLL_MS);
  };

  const handleChannelChange = async (
    event: Event & { currentTarget: HTMLSelectElement },
  ): Promise<void> => {
    const selected = event.currentTarget.value;
    if (!isUpdateChannel(selected)) return;
    if (selected === props.status()?.update_channel) return;
    setIsChangingChannel(true);
    setErrorMessage('');
    try {
      props.onStatusChange(await setUpdateChannel(selected));
      setLocalMessage(`Switched to ${selected} channel.`);
    } catch (channelError) {
      setErrorMessage(
        channelError instanceof Error ? channelError.message : 'Could not switch update channel',
      );
    } finally {
      setIsChangingChannel(false);
    }
  };

  const handleCheck = async (): Promise<void> => {
    setIsChecking(true);
    setErrorMessage('');
    try {
      props.onStatusChange(await checkForUpdates());
    } catch (checkError) {
      setErrorMessage(
        checkError instanceof Error ? checkError.message : 'Could not check for updates',
      );
    } finally {
      setIsChecking(false);
    }
  };

  const handleApply = async (): Promise<void> => {
    const candidate = props.status()?.available_update;
    if (!candidate) return;
    const previousFinishedAt = props.status()?.last_result?.finished_at ?? '';
    setIsWorking(true);
    setErrorMessage('');
    setLocalMessage(`Starting update to v${candidate.version}...`);
    try {
      await applyUpdate(candidate.version);
      pollUntilVersion(candidate.version, previousFinishedAt);
    } catch (applyError) {
      setIsWorking(false);
      setErrorMessage(applyError instanceof Error ? applyError.message : 'Could not start update');
    }
  };

  const handleRollback = async (): Promise<void> => {
    const previousVersion = props.status()?.previous_version;
    if (!previousVersion) return;
    setIsConfirmingRollback(false);
    const previousFinishedAt = props.status()?.last_result?.finished_at ?? '';
    setIsWorking(true);
    setErrorMessage('');
    setLocalMessage(`Rolling back to v${previousVersion}...`);
    try {
      await rollbackUpdate();
      pollUntilVersion(previousVersion, previousFinishedAt);
    } catch (rollbackError) {
      setIsWorking(false);
      setErrorMessage(
        rollbackError instanceof Error ? rollbackError.message : 'Could not start rollback',
      );
    }
  };

  const hasActiveOps = (): boolean => (props.status()?.active_operations.length ?? 0) > 0;
  const canApply = (): boolean =>
    Boolean(
      props.status()?.available_update &&
      props.status()?.updater_available &&
      !hasActiveOps() &&
      !isWorking(),
    );
  const canRollback = (): boolean =>
    Boolean(
      props.status()?.previous_version &&
      props.status()?.updater_available &&
      !hasActiveOps() &&
      !isWorking(),
    );
  const progressText = (): string => {
    if (isWorking()) {
      const event = streamEvent();
      if (event && event.stage !== 'failed') return event.message;
    }
    return localMessage();
  };

  return (
    <div class={sharedStyles.modalBackdrop} onClick={handleBackdropClick}>
      <section
        class={sharedStyles.modalDialog}
        ref={setDialogElement}
        role="dialog"
        aria-modal="true"
        aria-labelledby="update-modal-title"
        tabindex="-1"
      >
        <header class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Homestead Manager Updates</p>
            <h2 id="update-modal-title">v{props.status()?.current_version || 'dev'}</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={isWorking()}
            onClick={handleClose}
          >
            ×
          </button>
        </header>

        <div class={styles.meta}>
          <label for="update-channel-select">Channel:</label>
          <select
            id="update-channel-select"
            aria-label="Update channel"
            class={styles.channelSelect}
            value={props.status()?.update_channel ?? 'stable'}
            disabled={
              isWorking() ||
              isChecking() ||
              isChangingChannel() ||
              props.status()?.updates_enabled === false
            }
            onChange={(event) => void handleChannelChange(event)}
          >
            <For each={UPDATE_CHANNELS}>
              {(channel) => <option value={channel}>{channel}</option>}
            </For>
          </select>
          <Show when={props.status()?.previous_version}>
            {(prev) => (
              <span>
                • Previous release: <b>v{prev()}</b>
              </span>
            )}
          </Show>
        </div>

        <Show when={props.status()?.available_update}>
          {(update) => (
            <div class={styles.notes}>
              <strong>Available: v{update().version}</strong>
              {'\n'}
              {update().release_notes || 'No release notes provided.'}
            </div>
          )}
        </Show>

        <Show when={!props.status()?.updater_available}>
          <div class={sharedStyles.calloutNotice}>
            Automated updater service is not installed on this host yet.
          </div>
        </Show>
        <Show when={hasActiveOps()}>
          <div class={sharedStyles.calloutNotice}>
            Waiting for active app operations ({props.status()?.active_operations.join(', ')}) to
            finish before updating.
          </div>
        </Show>
        <Show when={props.status()?.check_error}>
          <div class={sharedStyles.calloutNotice}>{props.status()?.check_error}</div>
        </Show>
        <Show when={progressText()}>
          <div class={sharedStyles.calloutInfo} role="status">
            {progressText()}
          </div>
        </Show>
        <Show when={errorMessage()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {errorMessage()}
          </div>
        </Show>

        <Show when={isConfirmingRollback() && props.status()?.previous_version}>
          {(prev) => (
            <div class={sharedStyles.calloutNotice} role="alert">
              <p>
                Roll back to <b>v{prev()}</b>? Running containers will not restart.
              </p>
              <div class={sharedStyles.modalActions}>
                <button
                  type="button"
                  class={sharedStyles.secondaryAction}
                  disabled={isWorking()}
                  onClick={() => setIsConfirmingRollback(false)}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  class={sharedStyles.primaryAction}
                  disabled={isWorking()}
                  onClick={() => void handleRollback()}
                >
                  Confirm rollback
                </button>
              </div>
            </div>
          )}
        </Show>

        <div class={sharedStyles.modalActions}>
          <button
            type="button"
            class={sharedStyles.secondaryAction}
            disabled={isChecking() || isWorking()}
            onClick={() => void handleCheck()}
          >
            {isChecking() ? 'Checking...' : 'Check now'}
          </button>
          <Show when={props.status()?.previous_version && !isConfirmingRollback()}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={!canRollback()}
              onClick={() => setIsConfirmingRollback(true)}
            >
              Roll back to v{props.status()?.previous_version}
            </button>
          </Show>
          <Show when={props.status()?.available_update}>
            <button
              type="button"
              class={sharedStyles.primaryAction}
              disabled={!canApply()}
              onClick={() => void handleApply()}
            >
              {isWorking()
                ? 'Updating...'
                : `Update to v${props.status()?.available_update?.version}`}
            </button>
          </Show>
        </div>
      </section>
    </div>
  );
}
