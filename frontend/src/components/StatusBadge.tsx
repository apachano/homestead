import type { Accessor, JSX } from 'solid-js';

import type { AppStatus } from '@/types/appTypes';
import styles from '@/App.module.css';

/** Reactive status inputs shared by app cards and the details popup. */
export interface StatusBadgeProps {
  readonly status: Accessor<AppStatus>;
  readonly busy: Accessor<boolean>;
}

/**
 * Displays an app status using the same visual treatment wherever it appears.
 * @param props - App status and whether a lifecycle operation is in progress.
 * @returns The appropriately styled status label.
 */
export function StatusBadge(props: StatusBadgeProps): JSX.Element {
  const statusClass = (): string | undefined => {
    if (props.status() === 'failed') return styles.statusFailed;
    if (props.status() === 'updating') return styles.statusUpdating;
    if (props.status() === 'running' && !props.busy()) return styles.statusRunning;
    return styles.status;
  };

  return (
    <span class={statusClass()} aria-live="polite">
      {props.status()}
    </span>
  );
}
