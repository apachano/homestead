import { isRecord } from '@/utils/typeGuards';

/** Supported release channels for Homestead Manager updates. */
export const UPDATE_CHANNELS = ['stable', 'beta'] as const;

/** Union of supported release channels. */
export type UpdateChannel = (typeof UPDATE_CHANNELS)[number];

/**
 * Narrows an unknown string to a valid UpdateChannel.
 * @param value - Candidate channel value.
 * @returns True when value is one of UPDATE_CHANNELS.
 */
export function isUpdateChannel(value: unknown): value is UpdateChannel {
  return typeof value === 'string' && (UPDATE_CHANNELS as readonly string[]).includes(value);
}

/** Lifecycle stages emitted by homestead-updater during updates and rollbacks. */
export const UPDATE_STAGES = [
  'checking',
  'backing_up',
  'downloading',
  'installing',
  'restarting',
  'verifying',
  'rolling_back',
  'succeeded',
  'rolled_back',
  'failed',
] as const;

/** Union of supported updater progress stages. */
export type UpdateStage = (typeof UPDATE_STAGES)[number];

/** Terminal result states persisted after an update or rollback completes. */
export const UPDATE_RESULT_STATES = ['succeeded', 'rolled_back', 'failed'] as const;

/** Union of persisted update result states. */
export type UpdateResultState = (typeof UPDATE_RESULT_STATES)[number];

/** Wire representation of a verified release available for installation. */
export interface AvailableUpdate {
  readonly version: string;
  readonly release_notes: string;
  readonly released_at: string;
  readonly download_size: number;
  readonly channel: string;
}

/** Wire representation of the most recent update or rollback result. */
export interface LastUpdateResult {
  readonly state: UpdateResultState;
  readonly target_version: string;
  readonly active_version: string;
  readonly reason?: string;
  readonly finished_at: string;
}

/** Wire representation returned by GET /api/updates/status. */
export interface UpdateStatus {
  readonly current_version: string;
  readonly previous_version: string;
  readonly update_channel: string;
  readonly updates_enabled: boolean;
  readonly updater_available: boolean;
  readonly in_progress: boolean;
  readonly active_operations: readonly string[];
  readonly available_update?: AvailableUpdate;
  readonly last_result?: LastUpdateResult;
  readonly last_checked_at?: string;
  readonly check_error?: string;
}

/** Wire representation of one SSE progress frame from GET /api/updates/events. */
export interface UpdateProgressEvent {
  readonly stage: UpdateStage;
  readonly message: string;
  readonly version?: string;
  readonly timestamp: string;
}

/**
 * Narrows an unknown value to a valid UpdateStage.
 * @param value - Candidate stage string.
 * @returns True when value is one of UPDATE_STAGES.
 */
function isUpdateStage(value: unknown): value is UpdateStage {
  return typeof value === 'string' && (UPDATE_STAGES as readonly string[]).includes(value);
}

/**
 * Runtime type guard for incoming update progress SSE payloads.
 * @param value - Parsed JSON frame from EventSource.
 * @returns True if the value conforms to UpdateProgressEvent.
 */
export function isUpdateProgressEvent(value: unknown): value is UpdateProgressEvent {
  return (
    isRecord(value) &&
    isUpdateStage(value.stage) &&
    typeof value.message === 'string' &&
    (value.version === undefined || typeof value.version === 'string') &&
    typeof value.timestamp === 'string'
  );
}
