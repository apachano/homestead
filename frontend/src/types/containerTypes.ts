import { isRecord } from '@/utils/typeGuards';

/** Docker container states included in telemetry snapshots. */
export const CONTAINER_STATUSES = [
  'created',
  'running',
  'paused',
  'restarting',
  'removing',
  'exited',
  'dead',
] as const;
/** Union of container states exposed by the telemetry API. */
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];
/** In-flight action shown for a discovered Docker container. */
export type ContainerOperation =
  'starting' | 'stopping' | 'restarting' | 'updating' | 'importing' | 'deleting';

/** Registry image update statuses returned by the container update checker. */
export const CONTAINER_UPDATE_STATUSES = [
  'unknown',
  'up_to_date',
  'available',
  'unavailable',
] as const;
/** Union of image update check statuses. */
export type ContainerUpdateStatus = (typeof CONTAINER_UPDATE_STATUSES)[number];

/** Scope applied when updating a container or Compose project. */
export const CONTAINER_UPDATE_SCOPES = ['service', 'project', 'none'] as const;
/** Union of image update scopes. */
export type ContainerUpdateScope = (typeof CONTAINER_UPDATE_SCOPES)[number];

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
  readonly can_update?: boolean;
  readonly update_disabled_reason?: string;
  readonly update_scope?: ContainerUpdateScope;
  readonly update_status?: ContainerUpdateStatus;
  readonly update_checked_at?: string;
  readonly update_message?: string;
  readonly update_in_progress?: boolean;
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
  return (
    isRecord(value) &&
    typeof value.id === 'string' &&
    typeof value.name === 'string' &&
    (value.image === undefined || typeof value.image === 'string') &&
    typeof value.app_name === 'string' &&
    typeof value.project_name === 'string' &&
    (value.origin === 'homestead' || value.origin === 'foreign') &&
    CONTAINER_STATUSES.some((status) => status === value.status) &&
    typeof value.can_import === 'boolean' &&
    (value.can_delete === undefined || typeof value.can_delete === 'boolean') &&
    (value.delete_disabled_reason === undefined ||
      typeof value.delete_disabled_reason === 'string') &&
    (value.can_update === undefined || typeof value.can_update === 'boolean') &&
    (value.update_disabled_reason === undefined ||
      typeof value.update_disabled_reason === 'string') &&
    (value.update_scope === undefined ||
      CONTAINER_UPDATE_SCOPES.some((scope) => scope === value.update_scope)) &&
    (value.update_status === undefined ||
      CONTAINER_UPDATE_STATUSES.some((status) => status === value.update_status)) &&
    (value.update_checked_at === undefined || typeof value.update_checked_at === 'string') &&
    (value.update_message === undefined || typeof value.update_message === 'string') &&
    (value.update_in_progress === undefined || typeof value.update_in_progress === 'boolean') &&
    typeof value.cpu_percent === 'number' &&
    Number.isFinite(value.cpu_percent) &&
    typeof value.memory_bytes === 'number' &&
    Number.isFinite(value.memory_bytes) &&
    typeof value.network_rx_bytes === 'number' &&
    Number.isFinite(value.network_rx_bytes) &&
    typeof value.network_tx_bytes === 'number' &&
    Number.isFinite(value.network_tx_bytes)
  );
}
