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
  readonly origin?: 'deploy' | 'import' | 'marketplace' | 'system';
  readonly compose_project?: string;
  readonly original_compose_file?: string;
  readonly restart_policy?: string;
  readonly marketplace_id?: string;
  readonly marketplace_version?: string;
  readonly marketplace_latest_version?: string;
  readonly marketplace_upgrade_available?: boolean;
  readonly require_sso?: boolean;
}

/** Dry-run preview shown in the Import confirmation modal before adopting a Foreign Compose stack. */
export interface ImportPreview {
  readonly container_id: string;
  readonly project_name: string;
  readonly suggested_app_name: string;
  readonly source_files?: readonly string[];
  readonly project_dir?: string;
  readonly resolved_mounts?: readonly string[];
  readonly env_files?: readonly string[];
  readonly host_features?: readonly string[];
  readonly restart_policy?: string;
  readonly can_import: boolean;
  readonly blocked_reason?: string;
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
  readonly local_suffix?: string;
  readonly docker_reachable: boolean;
  readonly version?: string;
  readonly commit?: string;
  readonly build_time?: string;
  readonly update_channel?: string;
}
