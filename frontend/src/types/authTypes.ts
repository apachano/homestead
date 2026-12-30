/** Auth bootstrap and caller session state returned by GET /api/auth/status. */
export interface AuthStatus {
  readonly initialized: boolean;
  readonly authenticated: boolean;
  readonly require_auth: boolean;
  readonly session_id?: string;
}

/** Non-secret metadata describing an active local admin session. */
export interface AuthSession {
  readonly id: string;
  readonly created_at: string;
  readonly last_seen_at: string;
  readonly expires_at: string;
  readonly client_ip?: string;
  readonly user_agent?: string;
  readonly current: boolean;
}

/** Managed core proxy (Caddy + optional Authelia) ownership and drift state. */
export interface CoreProxyStatus {
  readonly enabled: boolean;
  readonly authelia_enabled?: boolean;
  readonly decoupled: boolean;
  readonly decoupled_reason?: string;
  readonly managed_hash?: string;
}

/** Combined Safe Mode, core proxy, auth bootstrap, and drift payload from /api/core/*. */
export interface CoreStatusResponse {
  readonly safe_mode: boolean;
  readonly core_proxy: CoreProxyStatus;
  readonly auth: {
    readonly initialized: boolean;
    readonly require_auth: boolean;
  };
  readonly drift_detected: boolean;
}

/** Non-secret Authelia household user account managed via users_database.yml. */
export interface AutheliaUser {
  readonly username: string;
  readonly display_name: string;
  readonly email: string;
  readonly groups: readonly string[];
  readonly disabled: boolean;
}

/** Request payload to create or update an Authelia user account. */
export interface UpsertAutheliaUserRequest {
  readonly username: string;
  readonly display_name: string;
  readonly email: string;
  readonly password?: string;
  readonly groups: readonly string[];
  readonly disabled?: boolean;
}
