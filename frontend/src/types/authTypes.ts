/** Auth bootstrap and caller session state returned by GET /api/auth/status. */
export interface AuthStatus {
  readonly initialized: boolean;
  readonly authenticated: boolean;
  readonly require_auth: boolean;
  readonly session_id?: string;
  readonly auth_provider?: AuthProvider;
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

/** Explicit reverse proxy mode controlling :80/:443 ownership. */
export type ProxyMode = 'caddy' | 'builtin' | 'external';

/** Explicit household SSO provider mode. */
export type AuthProvider = 'authelia' | 'external' | 'none';

/** Optional minimal forward_auth configuration for external SSO providers (e.g. Authentik). */
export interface ExternalSSOConfig {
  readonly forward_auth_addr?: string;
  readonly forward_auth_uri?: string;
  readonly copy_headers?: readonly string[];
  readonly manager_group?: string;
  readonly admin_portal_url?: string;
}

/** Managed core proxy (Caddy + optional Authelia) ownership, provider modes, and drift state. */
export interface CoreProxyStatus {
  readonly enabled: boolean;
  readonly authelia_enabled?: boolean;
  readonly proxy_mode?: ProxyMode;
  readonly auth_provider?: AuthProvider;
  readonly trust_loopback_proxy?: boolean;
  readonly external_sso?: ExternalSSOConfig;
  readonly decoupled: boolean;
  readonly decoupled_reason?: string;
  readonly managed_hash?: string;
}

/** Payload accepted by POST /api/core/modes when Safe Mode is off. */
export interface UpdateCoreModesRequest {
  readonly proxy_mode?: ProxyMode;
  readonly auth_provider?: AuthProvider;
  readonly trust_loopback_proxy?: boolean;
  readonly external_sso?: ExternalSSOConfig;
  readonly clear_external_sso?: boolean;
  readonly previous_proxy_action?: 'stop' | 'remove';
}

/** Payload accepted by POST /api/auth/setup (supports Safe Mode ON/OFF first-run choices). */
export interface SetupAdminRequest {
  readonly password: string;
  readonly username?: string;
  readonly display_name?: string;
  readonly email?: string;
  readonly safe_mode?: boolean;
  readonly proxy_mode?: ProxyMode;
  readonly auth_provider?: AuthProvider;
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
