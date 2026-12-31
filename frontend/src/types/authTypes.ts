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

/** Explicit reverse proxy mode values controlling :80/:443 ownership. */
export const PROXY_MODES = ['caddy', 'builtin', 'external'] as const;
/** Explicit reverse proxy mode controlling :80/:443 ownership. */
export type ProxyMode = (typeof PROXY_MODES)[number];

/** Narrows an unknown string to a valid ProxyMode. */
export function isProxyMode(value: unknown): value is ProxyMode {
  return typeof value === 'string' && (PROXY_MODES as readonly string[]).includes(value);
}

/** Explicit household SSO provider mode values. */
export const AUTH_PROVIDERS = ['rauthy', 'external', 'none'] as const;
/** Explicit household SSO provider mode. */
export type AuthProvider = (typeof AUTH_PROVIDERS)[number];

/** Narrows an unknown string to a valid AuthProvider. */
export function isAuthProvider(value: unknown): value is AuthProvider {
  return typeof value === 'string' && (AUTH_PROVIDERS as readonly string[]).includes(value);
}

/** Optional standard OIDC (and legacy forward_auth) configuration for external SSO providers. */
export interface ExternalSSOConfig {
  readonly issuer_url?: string;
  readonly client_id?: string;
  readonly client_secret?: string;
  readonly has_client_secret?: boolean;
  readonly allow_insecure?: boolean;
  readonly forward_auth_addr?: string;
  readonly forward_auth_uri?: string;
  readonly copy_headers?: readonly string[];
  readonly manager_group?: string;
  readonly admin_portal_url?: string;
}

/** Managed core proxy (Caddy + optional Rauthy SSO) ownership, provider modes, and drift state. */
export interface CoreProxyStatus {
  readonly enabled: boolean;
  readonly sso_enabled?: boolean;
  readonly proxy_mode?: ProxyMode;
  readonly auth_provider?: AuthProvider;
  readonly app_id?: string;
  readonly adapter?: string;
  readonly admin_url?: string;
  readonly sso_app_id?: string;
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
  readonly previous_auth_action?: 'stop' | 'remove';
}

/** Payload accepted by POST /api/auth/setup (supports Safe Mode ON/OFF first-run choices). */
export interface SetupAdminRequest {
  readonly password: string;
  readonly email?: string;
  readonly safe_mode?: boolean;
  readonly proxy_mode?: ProxyMode;
  readonly auth_provider?: AuthProvider;
}

/** Response returned by POST /api/auth/setup including one-time break-glass recovery code for SSO mode. */
export interface SetupAdminResponse {
  readonly session: AuthSession;
  readonly recovery_code?: string;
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
  readonly sso_admin_url?: string;
  readonly sso_account_url?: string;
}
