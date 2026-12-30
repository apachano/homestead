import { HomesteadApiError } from '@/services/apiClient';
import type {
  AuthSession,
  AuthStatus,
  AutheliaUser,
  CoreStatusResponse,
  SetupAdminRequest,
  UpdateCoreModesRequest,
  UpsertAutheliaUserRequest,
} from '@/types/authTypes';
import { isRecord } from '@/utils/typeGuards';

/** Sends a JSON request and parses errors into HomesteadApiError. */
async function sendAuthJSON(method: string, path: string, body?: unknown): Promise<Response> {
  const init: RequestInit = {
    method,
    headers: { 'Content-Type': 'application/json' },
    credentials: 'same-origin',
  };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
  }
  const response = await fetch(path, init);
  if (!response.ok) {
    const text = await response.text();
    let payload: unknown;
    try {
      payload = JSON.parse(text);
    } catch {
      payload = undefined;
    }
    const details = isRecord(payload) && isRecord(payload.error) ? payload.error : undefined;
    const code = typeof details?.code === 'string' ? details.code : 'HTTP_ERROR';
    const message =
      typeof details?.message === 'string'
        ? details.message
        : response.statusText || `HTTP ${response.status}`;
    throw new HomesteadApiError(code, message);
  }
  return response;
}

/** Fetches whether local admin auth is initialized and the caller is signed in. */
export async function getAuthStatus(): Promise<AuthStatus> {
  const response = await fetch('/api/auth/status', { credentials: 'same-origin' });
  if (!response.ok) throw new Error('Could not load authentication status');
  return (await response.json()) as AuthStatus;
}

/** Sets the initial local admin password (and optional Safe Mode / Authelia manager account) once. */
export async function setupAdminPassword(
  passwordOrRequest: string | SetupAdminRequest,
): Promise<AuthSession> {
  const body =
    typeof passwordOrRequest === 'string' ? { password: passwordOrRequest } : passwordOrRequest;
  const response = await sendAuthJSON('POST', '/api/auth/setup', body);
  const data = (await response.json()) as { readonly session: AuthSession };
  return data.session;
}

/** Signs in with the local admin password. */
export async function loginWithPassword(password: string): Promise<AuthSession> {
  const response = await sendAuthJSON('POST', '/api/auth/login', { password });
  const data = (await response.json()) as { readonly session: AuthSession };
  return data.session;
}

/** Signs out the current session server-side and clears the session cookie. */
export async function logoutSession(): Promise<void> {
  await sendAuthJSON('POST', '/api/auth/logout');
}

/** Lists active non-expired local admin sessions. */
export async function listSessions(): Promise<AuthSession[]> {
  const response = await fetch('/api/auth/sessions', { credentials: 'same-origin' });
  if (!response.ok) throw new Error('Could not load active sessions');
  const data = (await response.json()) as { readonly sessions: AuthSession[] };
  return data.sessions;
}

/** Revokes a single session by ID. */
export async function revokeSession(sessionID: string): Promise<void> {
  await sendAuthJSON('DELETE', `/api/auth/sessions/${encodeURIComponent(sessionID)}`);
}

/** Revokes all sessions except the caller's current session. */
export async function revokeOtherSessions(): Promise<void> {
  await sendAuthJSON('POST', '/api/auth/sessions/revoke-all');
}

/** Changes the local admin password and revokes all other sessions. */
export async function changeAdminPassword(
  currentPassword: string,
  newPassword: string,
): Promise<void> {
  await sendAuthJSON('POST', '/api/auth/password', {
    current_password: currentPassword,
    new_password: newPassword,
  });
}

/** Fetches Safe Mode, Caddy, Authelia, and config drift status. */
export async function getCoreStatus(): Promise<CoreStatusResponse> {
  const response = await fetch('/api/core/status', { credentials: 'same-origin' });
  if (!response.ok) throw new Error('Could not load core service status');
  return (await response.json()) as CoreStatusResponse;
}

/** Enables the managed Caddy reverse proxy. */
export async function enableCoreProxy(): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/enable');
  return (await response.json()) as CoreStatusResponse;
}

/** Disables the managed Caddy reverse proxy without deleting data volumes. */
export async function disableCoreProxy(): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/disable');
  return (await response.json()) as CoreStatusResponse;
}

/** Decouples the managed Caddy reverse proxy for manual editing with zero data loss. */
export async function decoupleCoreProxy(reason = 'manual'): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/decouple', { reason });
  return (await response.json()) as CoreStatusResponse;
}

/** Enables the managed Authelia SSO, Passkey, and 2FA container. */
export async function enableAuthelia(): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/authelia/enable');
  return (await response.json()) as CoreStatusResponse;
}

/** Disables the managed Authelia container while preserving users and secrets. */
export async function disableAuthelia(): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/authelia/disable');
  return (await response.json()) as CoreStatusResponse;
}

/** Lists configured Authelia household users without password hashes. */
export async function listAutheliaUsers(): Promise<AutheliaUser[]> {
  const response = await fetch('/api/core/authelia/users', { credentials: 'same-origin' });
  if (!response.ok) throw new Error('Could not load Authelia users');
  const data = (await response.json()) as { readonly users: AutheliaUser[] };
  return data.users;
}

/** Creates or updates an Authelia household user account. */
export async function saveAutheliaUser(request: UpsertAutheliaUserRequest): Promise<AutheliaUser> {
  const response = await sendAuthJSON('POST', '/api/core/authelia/users', request);
  const data = (await response.json()) as { readonly user: AutheliaUser };
  return data.user;
}

/** Removes an Authelia household user account by username. */
export async function deleteAutheliaUser(username: string): Promise<void> {
  await sendAuthJSON('DELETE', `/api/core/authelia/users/${encodeURIComponent(username)}`);
}

/** Atomically enables managed Caddy + Authelia (when needed) and turns Safe Mode ON. */
export async function enableSafeMode(confirmReplaceExternal = false): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/safe-mode/enable', {
    confirm_replace_external: confirmReplaceExternal,
  });
  return (await response.json()) as CoreStatusResponse;
}

/** Updates proxy_mode, auth_provider, and external SSO settings while Safe Mode is off. */
export async function updateCoreModes(
  request: UpdateCoreModesRequest,
): Promise<CoreStatusResponse> {
  const response = await sendAuthJSON('POST', '/api/core/modes', request);
  return (await response.json()) as CoreStatusResponse;
}
