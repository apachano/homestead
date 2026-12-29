import { Show, type Accessor, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import type { UpdateStatus } from '@/types/updateTypes';
import styles from './UpdateBanner.module.css';

/** Inputs and actions for the in-app manager update notification banner. */
interface UpdateBannerProps {
  readonly status: Accessor<UpdateStatus | undefined>;
  readonly dismissedVersion: Accessor<string>;
  readonly showAvailable?: Accessor<boolean>;
  readonly onOpenModal: () => void;
  readonly onDismiss: (version: string) => void;
}

/**
 * Displays a non-intrusive notice for available manager updates or automatic rollbacks.
 * @param props - Reactive update status and action callbacks.
 * @returns Banner element or empty fragment when no notice applies.
 */
export function UpdateBanner(props: UpdateBannerProps): JSX.Element {
  const available = (): UpdateStatus['available_update'] => props.status()?.available_update;
  const shouldShowAvailable = (): boolean => {
    if (props.showAvailable && !props.showAvailable()) return false;
    const candidate = available();
    return candidate !== undefined && candidate.version !== props.dismissedVersion();
  };
  const rolledBackResult = (): UpdateStatus['last_result'] => {
    const result = props.status()?.last_result;
    return result?.state === 'rolled_back' ? result : undefined;
  };

  const handleDismiss = (): void => {
    const candidate = available();
    if (candidate) props.onDismiss(candidate.version);
  };

  return (
    <>
      <Show when={rolledBackResult()}>
        {(result) => (
          <section class={styles.warningBanner} role="alert">
            <div class={styles.copy}>
              <h2>Update to v{result().target_version} was rolled back</h2>
              <p>
                Running apps stayed up on v{result().active_version}.
                {result().reason ? ` Reason: ${result().reason}` : ''}
              </p>
            </div>
            <div class={styles.actions}>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                onClick={props.onOpenModal}
              >
                View details
              </button>
            </div>
          </section>
        )}
      </Show>
      <Show when={shouldShowAvailable() ? available() : undefined}>
        {(update) => (
          <section class={styles.banner} aria-label="Update available">
            <div class={styles.copy}>
              <h2>Homestead Manager v{update().version} is available</h2>
              <p>No reboot required. Running containers will not restart.</p>
            </div>
            <div class={styles.actions}>
              <button type="button" class={sharedStyles.secondaryAction} onClick={handleDismiss}>
                Remind me later
              </button>
              <button type="button" class={sharedStyles.primaryAction} onClick={props.onOpenModal}>
                View update
              </button>
            </div>
          </section>
        )}
      </Show>
    </>
  );
}
