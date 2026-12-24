import { isRecord } from '@/utils/typeGuards';

/** Docker container states included in telemetry snapshots. */
export const CONTAINER_STATUSES = ['created', 'running', 'paused', 'restarting', 'removing', 'exited', 'dead'] as const;
/** Union of container states exposed by the telemetry API. */
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];
/** In-flight action shown for a discovered Docker container. */
export type ContainerOperation = 'starting' | 'stopping' | 'restarting' | 'importing' | 'deleting';

/** Wire representation of a Docker container discovered by Homestead. */
export interface ContainerTelemetry {
  readonly id: string;
  readonly name: string;
  readonly image?: string;
  readonly app_name: string;
  readonly project_name: string;
  readonly origin: 'homestead' | 'foreign';
  readonly status: ContainerStatus;
  readonly can_import: boolean;
  readonly can_delete?: boolean;
  readonly delete_disabled_reason?: string;
  readonly cpu_percent: number;
  readonly memory_bytes: number;
  readonly network_rx_bytes: number;
  readonly network_tx_bytes: number;
}

/** Inspection metadata displayed in the container Details tab. */
export interface ContainerDetails {
  readonly id: string;
  readonly name: string;
  readonly image: string;
  readonly status: string;
  readonly origin: 'homestead' | 'foreign';
  readonly project_name: string;
  readonly service_name: string;
  readonly working_dir: string;
  readonly compose_files: readonly string[];
  readonly ports: readonly string[];
  readonly restart_policy: string;
  readonly can_import: boolean;
  readonly can_delete: boolean;
  readonly delete_disabled_reason: string;
}

/**
 * Checks whether an unknown value matches the complete container telemetry contract.
 * @param value - Value returned by an API or other untrusted source.
 * @returns Whether every container telemetry field has a valid runtime type.
 */
export function isContainerTelemetry(value: unknown): value is ContainerTelemetry {
  return isRecord(value) &&
    typeof value.id === 'string' &&
    typeof value.name === 'string' &&
    (value.image === undefined || typeof value.image === 'string') &&
    typeof value.app_name === 'string' &&
    typeof value.project_name === 'string' &&
    (value.origin === 'homestead' || value.origin === 'foreign') &&
    CONTAINER_STATUSES.some((status) => status === value.status) &&
    typeof value.can_import === 'boolean' &&
    (value.can_delete === undefined || typeof value.can_delete === 'boolean') &&
    (value.delete_disabled_reason === undefined || typeof value.delete_disabled_reason === 'string') &&
    typeof value.cpu_percent === 'number' &&
    Number.isFinite(value.cpu_percent) &&
    typeof value.memory_bytes === 'number' &&
    Number.isFinite(value.memory_bytes) &&
    typeof value.network_rx_bytes === 'number' &&
    Number.isFinite(value.network_rx_bytes) &&
    typeof value.network_tx_bytes === 'number' &&
    Number.isFinite(value.network_tx_bytes);
}
