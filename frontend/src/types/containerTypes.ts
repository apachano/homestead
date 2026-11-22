/** Docker container states included in telemetry snapshots. */
export const CONTAINER_STATUSES = ['created', 'running', 'paused', 'restarting', 'removing', 'exited', 'dead'] as const;
/** Union of container states exposed by the telemetry API. */
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];

/** Wire representation of a Homestead-managed container telemetry sample. */
export interface ContainerTelemetry {
  readonly id: string;
  readonly name: string;
  readonly app_name: string;
  readonly status: ContainerStatus;
  readonly cpu_percent: number;
  readonly memory_bytes: number;
  readonly network_rx_bytes: number;
  readonly network_tx_bytes: number;
}
