/** Docker container states included in telemetry snapshots. */
export const CONTAINER_STATUSES = ['created', 'running', 'paused', 'restarting', 'removing', 'exited', 'dead'] as const;
/** Union of container states exposed by the telemetry API. */
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];
/** In-flight action shown for a discovered Docker container. */
export type ContainerOperation = 'starting' | 'stopping' | 'importing';

/** Wire representation of a Docker container discovered by Homestead. */
export interface ContainerTelemetry {
  readonly id: string;
  readonly name: string;
  readonly app_name: string;
  readonly project_name: string;
  readonly origin: 'homestead' | 'foreign';
  readonly status: ContainerStatus;
  readonly can_import: boolean;
  readonly cpu_percent: number;
  readonly memory_bytes: number;
  readonly network_rx_bytes: number;
  readonly network_tx_bytes: number;
}
