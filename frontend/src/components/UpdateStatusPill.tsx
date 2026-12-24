import { Show, type JSX } from 'solid-js';

import styles from '@/components/ContainerInventory.module.css';
import type { ContainerUpdateStatus } from '@/types/containerTypes';

/** Props for the compact image update status pill. */
interface UpdateStatusPillProps {
  readonly status?: ContainerUpdateStatus | undefined;
  readonly message?: string | undefined;
}

/**
 * Displays a container's latest registry image update check status consistently across cards and modals.
 * @param props - Latest cached update status and optional diagnostic message tooltip.
 * @returns Styled status pill or nothing when unchecked.
 */
export function UpdateStatusPill(props: UpdateStatusPillProps): JSX.Element {
  return (
    <>
      <Show when={props.status === 'available'}>
        <span class={styles.updatePillAvailable} title={props.message}>Update available</span>
      </Show>
      <Show when={props.status === 'up_to_date'}>
        <span class={styles.updatePillCurrent} title={props.message}>Up to date</span>
      </Show>
      <Show when={props.status === 'unavailable'}>
        <span class={styles.updatePillUnavailable} title={props.message}>Check unavailable</span>
      </Show>
    </>
  );
}
