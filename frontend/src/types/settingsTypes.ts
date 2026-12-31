import type { UpdateChannel } from '@/types/updateTypes';

/** Supported UI color theme modes. */
export const THEME_MODES = ['dark', 'light'] as const;
/** Union of supported UI color theme modes. */
export type ThemeMode = (typeof THEME_MODES)[number];

/** Preset polling intervals for Homestead Manager self-update checks. */
export const MANAGER_INTERVAL_PRESETS = ['1h', '6h', '12h', '24h'] as const;

/** Preset polling intervals for container image digest checks. */
export const CONTAINER_INTERVAL_PRESETS = ['off', '6h', '12h', '24h', '7d'] as const;

/** Persisted user-configurable manager preferences returned by /api/settings. */
export interface PersistedSettings {
  readonly manager_update_check_interval: string;
  readonly container_update_check_interval: string;
  readonly show_update_banners: boolean;
  readonly default_theme: ThemeMode;
  readonly safe_mode?: boolean;
}

/** Read-only host configuration and scheduler metadata returned by /api/settings. */
export interface SettingsRuntime {
  readonly version: string;
  readonly commit: string;
  readonly build_time: string;
  readonly hostnames: readonly string[];
  readonly local_suffix?: string;
  readonly api_addr: string;
  readonly proxy_addr: string;
  readonly admin_interfaces: readonly string[];
  readonly admin_subnets: readonly string[];
  readonly log_level: string;
  readonly updates_enabled: boolean;
  readonly updater_available: boolean;
  readonly docker_reachable: boolean;
  readonly manager_last_checked_at?: string;
  readonly manager_next_check_at?: string;
  readonly container_last_checked_at?: string;
  readonly container_next_check_at?: string;
}

/** Full response payload returned by GET and PATCH /api/settings. */
export interface SettingsResponse {
  readonly server_name: string;
  readonly is_configured: boolean;
  readonly update_channel: UpdateChannel;
  readonly settings: PersistedSettings;
  readonly runtime: SettingsRuntime;
}

/** Partial update payload accepted by PATCH /api/settings. */
export interface SettingsPatchRequest {
  readonly server_name?: string;
  readonly update_channel?: UpdateChannel;
  readonly manager_update_check_interval?: string;
  readonly container_update_check_interval?: string;
  readonly show_update_banners?: boolean;
  readonly default_theme?: ThemeMode;
  readonly safe_mode?: boolean;
}

const CUSTOM_DURATION_PATTERN = /^(\d+(?:h|m|s))+$/;
const DAY_DURATION_PATTERN = /^(\d+)d$/;

/**
 * Type guard verifying a candidate string is a supported theme mode.
 * @param value - Unknown candidate value.
 * @returns True if the value is 'dark' or 'light'.
 */
export function isThemeMode(value: unknown): value is ThemeMode {
  return typeof value === 'string' && (THEME_MODES as readonly string[]).includes(value);
}

/**
 * Validates a custom update check interval string on the client (mirrors backend 15m-30d bounds).
 * @param raw - User-entered interval such as '30m', '6h', '2d', or 'off'.
 * @param allowOff - Whether 'off' is accepted (true for container checks).
 * @returns Validation error message, or null when valid.
 */
export function validateCheckInterval(raw: string, allowOff: boolean): string | null {
  const value = raw.trim();
  if (!value) return 'Interval is required';
  if (allowOff && value === 'off') return null;
  const dayMatch = DAY_DURATION_PATTERN.exec(value);
  if (dayMatch) {
    const days = Number(dayMatch[1]);
    if (!Number.isInteger(days) || days < 1 || days > 30) {
      return 'Day interval must be between 1d and 30d';
    }
    return null;
  }
  if (!CUSTOM_DURATION_PATTERN.test(value)) {
    return 'Use formats like 30m, 6h, 12h, or 7d';
  }
  const minutes = parseDurationMinutes(value);
  if (minutes === null || minutes < 15 || minutes > 30 * 24 * 60) {
    return 'Interval must be between 15m and 30d';
  }
  return null;
}

/** Parses simple Go duration strings (h/m/s segments) into minutes for range checking. */
function parseDurationMinutes(value: string): number | null {
  const tokenPattern = /(\d+)(h|m|s)/g;
  let totalSeconds = 0;
  let match: RegExpExecArray | null = tokenPattern.exec(value);
  while (match !== null) {
    const amount = Number(match[1]);
    const unit = match[2];
    if (!Number.isFinite(amount)) return null;
    if (unit === 'h') totalSeconds += amount * 3600;
    else if (unit === 'm') totalSeconds += amount * 60;
    else totalSeconds += amount;
    match = tokenPattern.exec(value);
  }
  return totalSeconds / 60;
}
