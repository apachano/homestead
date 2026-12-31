import type {
  AppComposeFile,
  AppLogs,
  AppStack,
  ImportPreview,
  ImportedApp,
  MarketplaceApp,
  SystemState,
} from '@/types/appTypes';
import {
  isContainerTelemetry,
  type ContainerDetails,
  type ContainerTelemetry,
} from '@/types/containerTypes';
import type { SettingsPatchRequest, SettingsResponse } from '@/types/settingsTypes';
import type { UpdateChannel, UpdateStatus } from '@/types/updateTypes';
import { isRecord } from '@/utils/typeGuards';

/** Error raised when a mutating API request receives an error response. */
export class HomesteadApiError extends Error {
  constructor(
    public readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

/**
 * Sends a JSON API request and raises HomesteadApiError on non-2xx responses.
 * @param method - HTTP method.
 * @param path - API endpoint path.
 * @param body - Optional JSON request payload.
 * @returns The fetch Response when the request succeeds.
 * @throws HomesteadApiError when the response is not successful.
 */
async function sendJSON(method: string, path: string, body?: unknown): Promise<Response> {
  const init: RequestInit = {
    method,
    headers: { 'Content-Type': 'application/json' },
  };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
  }
  const response = await fetch(path, init);
  if (!response.ok) {
    const responseBody = await response.text();
    let payload: unknown;
    try {
      payload = JSON.parse(responseBody);
    } catch (parseError) {
      if (!(parseError instanceof SyntaxError)) throw parseError;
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

/**
 * Sends a JSON mutation and discards the accepted response body.
 * @param method - HTTP mutation method.
 * @param path - API endpoint path.
 * @param body - Optional JSON request payload.
 * @returns A promise that resolves when the server accepts the request.
 * @throws HomesteadApiError when the response is not successful.
 */
async function mutate(method: string, path: string, body?: unknown): Promise<void> {
  await sendJSON(method, path, body);
}

/**
 * Sends a JSON request and parses its JSON response body.
 * @param method - HTTP method.
 * @param path - API endpoint path.
 * @param body - Optional JSON request payload.
 * @returns Parsed JSON payload typed as T.
 * @throws HomesteadApiError when the response is not successful.
 */
async function requestJSON<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await sendJSON(method, path, body);
  return (await response.json()) as T;
}

/**
 * Fetches system configuration and Docker reachability.
 * @returns The current system state.
 * @throws If the API request fails.
 */
export async function getSystem(): Promise<SystemState> {
  const response = await fetch('/api/system');
  if (!response.ok) throw new Error('Could not load system state');
  return (await response.json()) as SystemState;
}

/**
 * Fetches the currently managed application stacks.
 * @returns Application summaries.
 * @throws If the API request fails.
 */
export async function getApps(): Promise<AppStack[]> {
  const response = await fetch('/api/apps');
  if (!response.ok) throw new Error('Could not load applications');
  return (await response.json()) as AppStack[];
}

/**
 * Fetches running and stopped Docker containers from every origin.
 * @returns Discovered container summaries.
 * @throws If the API request fails.
 */
export async function getContainers(): Promise<ContainerTelemetry[]> {
  const response = await fetch('/api/containers');
  if (response.status === 404) {
    throw new Error(
      'The running Homestead backend does not support container discovery (HTTP 404). Restart or update the backend.',
    );
  }
  if (response.status === 503) {
    throw new Error(
      'Docker container listing is unavailable. Check that the Docker socket proxy is running and allows container listing.',
    );
  }
  if (!response.ok) throw new Error(`Could not load Docker containers (HTTP ${response.status})`);
  let payload: unknown;
  try {
    payload = await response.json();
  } catch (parseError) {
    if (!(parseError instanceof SyntaxError)) throw parseError;
    throw new Error('Container API returned invalid JSON');
  }
  if (!Array.isArray(payload) || !payload.every(isContainerTelemetry)) {
    throw new Error('Container API returned invalid container telemetry');
  }
  return payload;
}

/**
 * Fetches a bounded recent log tail for one application stack.
 * @param appName - Application identifier.
 * @param signal - Optional request cancellation signal.
 * @param timestamps - When true, requests RFC3339 timestamps from Docker.
 * @returns The log text and whether the server truncated the output.
 * @throws If the API request fails.
 */
export async function getAppLogs(
  appName: string,
  signal?: AbortSignal,
  timestamps = false,
): Promise<AppLogs> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const query = timestamps ? '?timestamps=true' : '';
  const response = await fetch(`/api/apps/${encodeURIComponent(appName)}/logs${query}`, request);
  if (!response.ok) throw new Error('Could not load application logs');
  return (await response.json()) as AppLogs;
}

/**
 * Fetches a bounded recent log tail for a single Docker container by ID.
 * @param containerID - Docker container ID.
 * @param signal - Optional request cancellation signal.
 * @param timestamps - When true, requests RFC3339 timestamps from Docker.
 * @returns The combined stdout/stderr log text and whether output was truncated.
 * @throws If the API request fails.
 */
export async function getContainerLogs(
  containerID: string,
  signal?: AbortSignal,
  timestamps = false,
): Promise<AppLogs> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const query = timestamps ? '?timestamps=true' : '';
  const response = await fetch(
    `/api/containers/${encodeURIComponent(containerID)}/logs${query}`,
    request,
  );
  if (!response.ok) throw new Error('Could not load container logs');
  return (await response.json()) as AppLogs;
}

/**
 * Fetches non-secret inspection details for one Docker container.
 * @param containerID - Docker container ID.
 * @param signal - Optional request cancellation signal.
 * @returns Container inspection metadata for the Details tab.
 * @throws If the API request fails.
 */
export async function getContainerDetails(
  containerID: string,
  signal?: AbortSignal,
): Promise<ContainerDetails> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const response = await fetch(
    `/api/containers/${encodeURIComponent(containerID)}/details`,
    request,
  );
  if (!response.ok) throw new Error('Could not load container details');
  return (await response.json()) as ContainerDetails;
}

/**
 * Fetches the read-only external Compose source for an unmanaged container (or empty when unavailable).
 * @param containerID - Docker container ID.
 * @param signal - Optional request cancellation signal.
 * @returns Read-only Compose document and explanation.
 * @throws If the API request fails.
 */
export async function getContainerCompose(
  containerID: string,
  signal?: AbortSignal,
): Promise<AppComposeFile> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const response = await fetch(
    `/api/containers/${encodeURIComponent(containerID)}/compose`,
    request,
  );
  if (!response.ok) throw new Error('Could not load container Compose file');
  return (await response.json()) as AppComposeFile;
}

/**
 * Fetches the stored docker-compose.yml and editability metadata for a managed app.
 * @param appName - Application identifier.
 * @param signal - Optional request cancellation signal.
 * @returns The stored Compose file and editability details.
 * @throws If the API request fails.
 */
export async function getAppCompose(
  appName: string,
  signal?: AbortSignal,
): Promise<AppComposeFile> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const response = await fetch(`/api/apps/${encodeURIComponent(appName)}/compose`, request);
  if (!response.ok) throw new Error('Could not load application Compose file');
  return (await response.json()) as AppComposeFile;
}

/**
 * Validates and asynchronously applies an updated docker-compose.yml for a custom app.
 * @param appName - Application identifier.
 * @param compose - Replacement Compose YAML document.
 * @returns A promise that resolves when the update is accepted.
 * @throws HomesteadApiError if policy validation fails or the app is read-only/busy.
 */
export async function updateAppCompose(appName: string, compose: string): Promise<void> {
  await mutate('PUT', `/api/apps/${encodeURIComponent(appName)}/compose`, { compose });
}

export async function getImportPreview(
  containerID: string,
  signal?: AbortSignal,
): Promise<ImportPreview> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const response = await fetch(
    `/api/containers/${encodeURIComponent(containerID)}/import-preview`,
    request,
  );
  if (!response.ok) {
    const responseBody = await response.text();
    let payload: unknown;
    try {
      payload = JSON.parse(responseBody);
    } catch {
      payload = undefined;
    }
    const details = isRecord(payload) && isRecord(payload.error) ? payload.error : undefined;
    throw new Error(
      typeof details?.message === 'string' ? details.message : 'Could not inspect import',
    );
  }
  return (await response.json()) as ImportPreview;
}

/** Migrates a System container (caddy or rauthy) to Marketplace mode after explicit confirmation. */
export async function promoteSystemApp(id: 'caddy' | 'rauthy'): Promise<void> {
  await mutate('POST', `/api/core/system/${encodeURIComponent(id)}/promote`, { confirm: true });
}

/**
 * Fetches the stored normalized Compose copy for an imported project (read-only).
 * @param projectName - Docker Compose project name.
 * @param signal - Optional request cancellation signal.
 * @returns The read-only imported Compose document.
 * @throws If the API request fails.
 */
export async function getImportCompose(
  projectName: string,
  signal?: AbortSignal,
): Promise<AppComposeFile> {
  const request: RequestInit = {};
  if (signal) request.signal = signal;
  const response = await fetch(`/api/imports/${encodeURIComponent(projectName)}/compose`, request);
  if (!response.ok) throw new Error('Could not load imported Compose file');
  return (await response.json()) as AppComposeFile;
}

/**
 * Fetches the approved apps from the local marketplace catalog.
 * @returns Public catalog entries without deployment templates.
 * @throws If the API request fails.
 */
export async function getMarketplace(): Promise<MarketplaceApp[]> {
  const response = await fetch('/api/marketplace');
  if (!response.ok) throw new Error('Could not load marketplace');
  return (await response.json()) as MarketplaceApp[];
}

/**
 * Requests installation of an approved marketplace entry.
 * @param id - Stable ID from the local marketplace catalog.
 * @returns A promise that resolves when installation is accepted.
 */
export async function installMarketplaceApp(id: string): Promise<void> {
  await mutate('POST', `/api/marketplace/${encodeURIComponent(id)}/install`);
}

/**
 * Submits a Compose project for deployment.
 * @param appName - Unique application identifier.
 * @param domain - Local hostname label for the application.
 * @param port - Loopback port used by the application route.
 * @param compose - Compose YAML document.
 * @returns A promise that resolves when deployment is accepted.
 */
export async function deployApp(
  appName: string,
  domain: string,
  port: number,
  compose: string,
): Promise<void> {
  await mutate('POST', '/api/apps', { app_name: appName, domain, port, compose });
}

/**
 * Starts a stopped application stack.
 * @param appName - Application identifier.
 * @returns A promise that resolves when the operation is accepted.
 */
export async function startApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/start`);
}

/**
 * Stops a running application stack.
 * @param appName - Application identifier.
 * @returns A promise that resolves when the operation is accepted.
 */
export async function stopApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/stop`);
}

/**
 * Restarts a running application stack.
 * @param appName - Application identifier.
 * @returns A promise that resolves when the restart is accepted.
 */
export async function restartApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/restart`);
}

/**
 * Starts a Docker container by ID.
 * @param containerID - Docker container ID.
 * @returns A promise that resolves when the start is accepted.
 */
export async function startContainer(containerID: string): Promise<void> {
  await mutate('POST', `/api/containers/${encodeURIComponent(containerID)}/start`);
}

/**
 * Stops a Docker container by ID.
 * @param containerID - Docker container ID.
 * @returns A promise that resolves when the stop is accepted.
 */
export async function stopContainer(containerID: string): Promise<void> {
  await mutate('POST', `/api/containers/${encodeURIComponent(containerID)}/stop`);
}

/**
 * Restarts a non-infrastructure Docker container by ID.
 * @param containerID - Docker container ID.
 * @returns A promise that resolves when the restart is accepted.
 */
export async function restartContainer(containerID: string): Promise<void> {
  await mutate('POST', `/api/containers/${encodeURIComponent(containerID)}/restart`);
}

/**
 * Triggers a lightweight registry digest check across all updatable containers.
 * @returns Updated container inventory containing cached check results.
 * @throws HomesteadApiError if the check fails.
 */
export async function checkContainerUpdates(): Promise<ContainerTelemetry[]> {
  return await requestJSON<ContainerTelemetry[]>('POST', '/api/containers/check-updates');
}

/**
 * Triggers a lightweight registry digest check for containers in one app stack.
 * @param appName - Managed application identifier.
 * @returns Updated container inventory containing cached check results.
 * @throws HomesteadApiError if the check fails.
 */
export async function checkAppUpdates(appName: string): Promise<ContainerTelemetry[]> {
  return await requestJSON<ContainerTelemetry[]>(
    'POST',
    `/api/apps/${encodeURIComponent(appName)}/check-updates`,
  );
}

/**
 * Asynchronously pulls a newer image and recreates a single Compose service (--no-deps).
 * @param containerID - Docker container ID.
 * @returns A promise that resolves when the update is accepted.
 */
export async function updateContainer(containerID: string): Promise<void> {
  await mutate('POST', `/api/containers/${encodeURIComponent(containerID)}/update`);
}

/**
 * Asynchronously pulls newer images and recreates all services in a custom app stack.
 * @param appName - Managed application identifier.
 * @returns A promise that resolves when the update is accepted.
 */
export async function updateApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/update`);
}

/**
 * Asynchronously upgrades a Marketplace-managed app using the latest catalog Compose template.
 * @param appName - Managed application identifier.
 * @returns A promise that resolves when the upgrade is accepted.
 */
export async function upgradeMarketplaceApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/upgrade-marketplace`);
}

/**
 * Converts a Marketplace-managed app into a custom app so Compose can be edited freely.
 * @param appName - Managed application identifier.
 * @returns A promise that resolves when detachment completes.
 */
export async function detachApp(appName: string): Promise<void> {
  await mutate('POST', `/api/apps/${encodeURIComponent(appName)}/detach`);
}

/** Response returned after importing an existing Compose project into Homestead. */
export interface ImportContainerResult {
  readonly status: string;
  readonly project_name: string;
  readonly app_name: string;
}

/**
 * Imports an existing Compose project into Homestead's local state.
 * @param containerID - Docker container ID identifying the Compose project.
 * @returns Metadata identifying the newly imported Compose project.
 */
export async function importContainer(containerID: string): Promise<ImportContainerResult> {
  return await requestJSON<ImportContainerResult>(
    'POST',
    `/api/containers/${encodeURIComponent(containerID)}/import`,
  );
}

/**
 * Deletes an unmanaged or single-container imported container (or delegates a single-container app).
 * @param containerID - Docker container ID.
 * @returns A promise that resolves when deletion is accepted.
 */
export async function deleteContainer(containerID: string): Promise<void> {
  await mutate('DELETE', `/api/containers/${encodeURIComponent(containerID)}`);
}

/**
 * Fetches imported Compose projects with their discovered container counts.
 * @returns Imported project summaries.
 * @throws If the API request fails.
 */
export async function getImportedApps(): Promise<ImportedApp[]> {
  const response = await fetch('/api/imports');
  if (!response.ok) throw new Error('Could not load imported apps');
  return (await response.json()) as ImportedApp[];
}

/**
 * Deletes all containers belonging to an imported Compose project and removes its Homestead record.
 * External Compose files and Docker volumes are preserved.
 * @param projectName - Docker Compose project name.
 * @returns A promise that resolves when deletion is accepted.
 */
export async function deleteImportedProject(projectName: string): Promise<void> {
  await mutate('DELETE', `/api/imports/${encodeURIComponent(projectName)}`);
}

/**
 * Deletes an application stack and its associated volumes.
 * @param appName - Application identifier.
 * @returns A promise that resolves when deletion is accepted.
 */
export async function deleteApp(appName: string): Promise<void> {
  await mutate('DELETE', `/api/apps/${encodeURIComponent(appName)}`);
}

/**
 * Updates an application's local hostname, proxy port, and optional SSO requirement.
 * @param appName - Application identifier.
 * @param domain - New local hostname label.
 * @param port - New loopback port.
 * @param requireSSO - Optional opt-in forward_auth SSO toggle.
 * @returns A promise that resolves when the update completes.
 */
export async function updateDomain(
  appName: string,
  domain: string,
  port: number,
  requireSSO?: boolean,
): Promise<void> {
  const body: { domain: string; port: number; require_sso?: boolean } = { domain, port };
  if (requireSSO !== undefined) {
    body.require_sso = requireSSO;
  }
  await mutate('PATCH', `/api/apps/${encodeURIComponent(appName)}/mdns`, body);
}

/**
 * Fetches current version, available release, and updater status.
 * @returns The latest update status snapshot.
 * @throws If the API request fails.
 */
export async function getUpdateStatus(): Promise<UpdateStatus> {
  const response = await fetch('/api/updates/status');
  if (!response.ok) throw new Error('Could not load update status');
  return (await response.json()) as UpdateStatus;
}

/**
 * Fetches persisted manager preferences and read-only host runtime metadata.
 * @returns Settings response payload.
 * @throws If the API request fails.
 */
export async function getSettings(): Promise<SettingsResponse> {
  const response = await fetch('/api/settings');
  if (!response.ok) throw new Error('Could not load settings');
  return (await response.json()) as SettingsResponse;
}

/**
 * Applies a partial update to persisted manager settings.
 * @param patch - Fields to update.
 * @returns Updated settings response payload.
 * @throws HomesteadApiError if validation fails or a conflicting update is running.
 */
export async function updateSettings(patch: SettingsPatchRequest): Promise<SettingsResponse> {
  return await requestJSON<SettingsResponse>('PATCH', '/api/settings', patch);
}

/**
 * Requests an immediate signed release manifest check.
 * @returns Updated status snapshot after checking.
 * @throws If the check request fails.
 */
export async function checkForUpdates(): Promise<UpdateStatus> {
  return await requestJSON<UpdateStatus>('POST', '/api/updates/check');
}

/**
 * Switches the server's active release channel and returns the refreshed update status.
 * @param channel - Target release channel ('stable' or 'beta').
 * @returns Updated status snapshot after checking the selected channel.
 * @throws HomesteadApiError if the server rejects the change.
 */
export async function setUpdateChannel(channel: UpdateChannel): Promise<UpdateStatus> {
  return await requestJSON<UpdateStatus>('PATCH', '/api/updates/channel', { channel });
}

/**
 * Triggers a signed manager update to the specified version.
 * @param version - Target semantic version matching the verified manifest.
 * @returns A promise that resolves when the update is accepted.
 */
export async function applyUpdate(version: string): Promise<void> {
  await mutate('POST', '/api/updates/apply', { version });
}

/**
 * Triggers a rollback to the previously installed release.
 * @returns A promise that resolves when the rollback is accepted.
 */
export async function rollbackUpdate(): Promise<void> {
  await mutate('POST', '/api/updates/rollback');
}
