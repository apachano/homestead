/** Application lifecycle values returned by the API. */
export const APP_STATUSES = [
  'deploying',
  'running',
  'starting',
  'stopping',
  'restarting',
  'updating',
  'stopped',
  'deleting',
  'failed',
] as const;
/** Union of supported application lifecycle values. */
export type AppStatus = (typeof APP_STATUSES)[number];

/** Request body for deploying a Compose application. */
export interface DeployAppRequest {
  readonly app_name: string;
  readonly compose: string;
  readonly domain: string;
  readonly port: number;
}

/** Persisted application summary returned by the applications API. */
export interface AppStack {
  readonly app_name: string;
  readonly domain: string;
  readonly port: number;
  readonly status: AppStatus;
  readonly last_error: string;
  readonly update_error?: string;
  readonly operation_in_progress: boolean;
  readonly source?: 'marketplace' | 'custom';
  readonly marketplace_id?: string;
  readonly marketplace_version?: string;
  readonly marketplace_latest_version?: string;
  readonly marketplace_upgrade_available?: boolean;
  readonly require_sso?: boolean;
}

/** Imported external Compose project surfaced alongside Homestead apps. */
export interface ImportedApp {
  readonly project_name: string;
  readonly app_name: string;
  readonly container_count: number;
}

/** Bounded application log output returned by the logs endpoint. */
export interface AppLogs {
  readonly logs: string;
  readonly truncated: boolean;
}

/** Stored Compose document and editability metadata returned by the compose endpoints. */
export interface AppComposeFile {
  readonly compose: string;
  readonly source: 'custom' | 'marketplace' | 'imported' | 'foreign';
  readonly writable: boolean;
  readonly read_only_reason?: string;
}

/** Approved application available from the local marketplace catalog. */
export interface MarketplaceApp {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly category: string;
  readonly version?: string;
  readonly app_name: string;
  readonly domain: string;
  readonly port: number;
}

/** System configuration and reachability state returned by the API. */
export interface SystemState {
  readonly server_name: string;
  readonly is_configured: boolean;
  readonly hostnames: readonly string[];
  readonly docker_reachable: boolean;
  readonly version?: string;
  readonly commit?: string;
  readonly build_time?: string;
  readonly update_channel?: string;
}
