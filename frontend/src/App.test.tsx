// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  checkAppUpdates: vi.fn(),
  checkContainerUpdates: vi.fn(),
  deleteApp: vi.fn(),
  deployApp: vi.fn(),
  detachApp: vi.fn(),
  getApps: vi.fn(),
  getAppCompose: vi.fn(),
  getAppLogs: vi.fn(),
  getContainerCompose: vi.fn(),
  getContainerDetails: vi.fn(),
  getContainerLogs: vi.fn(),
  getContainers: vi.fn(),
  getImportCompose: vi.fn(),
  getImportPreview: vi.fn(),
  getImportedApps: vi.fn(),
  getMarketplace: vi.fn(),
  getSettings: vi.fn(),
  getSystem: vi.fn(),
  getUpdateStatus: vi.fn(),
  importContainer: vi.fn(),
  installMarketplaceApp: vi.fn(),
  promoteSystemApp: vi.fn(),
  restartApp: vi.fn(),
  restartContainer: vi.fn(),
  startApp: vi.fn(),
  startContainer: vi.fn(),
  stopApp: vi.fn(),
  stopContainer: vi.fn(),
  updateApp: vi.fn(),
  updateAppCompose: vi.fn(),
  updateContainer: vi.fn(),
  updateDomain: vi.fn(),
  updateSettings: vi.fn(),
  upgradeMarketplaceApp: vi.fn(),
}));

const authApi = vi.hoisted(() => ({
  getAuthStatus: vi.fn(),
  logoutSession: vi.fn(),
  getCoreStatus: vi.fn(),
  listSessions: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);
vi.mock('@/services/authClient', () => authApi);

import { App } from './App';

describe('application lifecycle controls', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', '/');
    authApi.getAuthStatus.mockResolvedValue({
      initialized: true,
      authenticated: true,
      require_auth: false,
    });
    authApi.logoutSession.mockResolvedValue(undefined);
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: true,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getImportPreview.mockResolvedValue({
      container_id: 'a1b2c3d4e5f6',
      project_name: 'outside',
      suggested_app_name: 'outside',
      source_files: ['/srv/outside/docker-compose.yml'],
      resolved_mounts: ['/srv/outside/data'],
      env_files: [],
      host_features: [],
      can_import: true,
    });
    api.promoteSystemApp.mockResolvedValue(undefined);
    authApi.listSessions.mockResolvedValue([]);
    api.getSystem.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      hostnames: ['home.local'],
      docker_reachable: true,
    });
    api.getUpdateStatus.mockResolvedValue(undefined);
    api.getSettings.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      update_channel: 'stable',
      settings: {
        manager_update_check_interval: '6h',
        container_update_check_interval: '24h',
        show_update_banners: true,
        default_theme: 'dark',
      },
      runtime: {
        version: '0.2.0',
        commit: 'abc1234',
        build_time: '2026-12-28T00:00:00Z',
        hostnames: ['home.local'],
        api_addr: '127.0.0.1:8080',
        proxy_addr: '0.0.0.0:80',
        admin_interfaces: [],
        admin_subnets: [],
        log_level: 'info',
        updates_enabled: true,
        updater_available: true,
        docker_reachable: true,
      },
    });
    api.updateSettings.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      update_channel: 'stable',
      settings: {
        manager_update_check_interval: '6h',
        container_update_check_interval: '24h',
        show_update_banners: true,
        default_theme: 'dark',
      },
      runtime: {
        version: '0.2.0',
        commit: 'abc1234',
        build_time: '2026-12-28T00:00:00Z',
        hostnames: ['home.local'],
        api_addr: '127.0.0.1:8080',
        proxy_addr: '0.0.0.0:80',
        admin_interfaces: [],
        admin_subnets: [],
        log_level: 'info',
        updates_enabled: true,
        updater_available: true,
        docker_reachable: true,
      },
    });
    api.getContainers.mockResolvedValue([]);
    api.getApps.mockResolvedValue([
      {
        app_name: 'media',
        domain: 'media',
        port: 8096,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
      },
    ]);
    api.getMarketplace.mockResolvedValue([]);
    api.getImportedApps.mockResolvedValue([]);
    api.getAppLogs.mockResolvedValue({ logs: 'sample app logs', truncated: false });
    api.getContainerLogs.mockResolvedValue({ logs: 'single container logs', truncated: false });
    api.getContainerDetails.mockResolvedValue({
      id: '999999999999',
      name: 'foreign-db',
      image: 'postgres:16',
      status: 'running',
      origin: 'foreign',
      project_name: 'pantry',
      service_name: 'db',
      working_dir: '/srv/pantry',
      compose_files: ['/srv/pantry/docker-compose.yml'],
      ports: ['127.0.0.1:5432 -> 5432/tcp'],
      restart_policy: 'unless-stopped',
      can_import: true,
      can_delete: true,
      delete_disabled_reason: '',
    });
    api.getContainerCompose.mockResolvedValue({
      compose: 'services:\n  db:\n    image: postgres:16\n',
      source: 'foreign',
      writable: false,
      read_only_reason: 'External container — edit the original file on disk',
    });
    api.getAppCompose.mockResolvedValue({
      compose: 'services:\n  web:\n    image: nginx:alpine\n',
      source: 'custom',
      writable: true,
    });
    api.getImportCompose.mockResolvedValue({
      compose: 'services:\n  db:\n    image: postgres:16\n',
      source: 'imported',
      writable: false,
      read_only_reason: 'Imported project — edit the original file on disk',
    });
    api.stopApp.mockResolvedValue(undefined);
    api.restartApp.mockResolvedValue(undefined);
    api.restartContainer.mockResolvedValue(undefined);
    api.checkContainerUpdates.mockResolvedValue([]);
    api.checkAppUpdates.mockResolvedValue([]);
    api.updateApp.mockResolvedValue(undefined);
    api.updateContainer.mockResolvedValue(undefined);
    api.updateAppCompose.mockResolvedValue(undefined);
    api.installMarketplaceApp.mockResolvedValue(undefined);
    api.updateDomain.mockResolvedValue(undefined);
    api.upgradeMarketplaceApp.mockResolvedValue(undefined);
    api.detachApp.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('immediately shows a pending stop and disables conflicting actions', async () => {
    render(() => <App />);
    await screen.findByText('running');

    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    await fireEvent.click(screen.getByRole('button', { name: 'Stop' }));

    await waitFor(() => {
      expect(screen.getAllByText('stopping').length).toBeGreaterThan(0);
      expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(
        true,
      );
    });
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(true);
    await fireEvent.click(screen.getByRole('tab', { name: 'Configuration' }));
    expect(
      (screen.getByRole('textbox', { name: 'Local address' }) as HTMLInputElement).disabled,
    ).toBe(true);
  });

  it('disables actions while the server still holds the app operation lock', async () => {
    api.getApps.mockResolvedValue([
      {
        app_name: 'media',
        domain: 'media',
        port: 8096,
        status: 'running',
        last_error: '',
        operation_in_progress: true,
      },
    ]);

    render(() => <App />);
    await screen.findByText('running');

    expect((screen.getByRole('article') as HTMLElement).getAttribute('aria-busy')).toBe('true');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    await fireEvent.click(screen.getByRole('tab', { name: 'Configuration' }));
    expect(
      (screen.getByRole('textbox', { name: 'Local address' }) as HTMLInputElement).disabled,
    ).toBe(true);
  });

  it('opens app configuration and saves the local route settings', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');

    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(
      false,
    );
    expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(
      false,
    );
    await fireEvent.click(screen.getByRole('tab', { name: 'Configuration' }));
    expect(screen.queryByRole('button', { name: 'Save configuration' })).toBeNull();
    await fireEvent.input(screen.getByRole('textbox', { name: 'Local address' }), {
      target: { value: 'media-library' },
    });
    await fireEvent.input(screen.getByRole('spinbutton', { name: 'Published port' }), {
      target: { value: '8787' },
    });
    expect(screen.getByRole('button', { name: 'Save configuration' })).toBeTruthy();
    api.getApps.mockResolvedValue([
      {
        app_name: 'media',
        domain: 'media-library',
        port: 8787,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
      },
    ]);
    await fireEvent.click(screen.getByRole('button', { name: 'Save configuration' }));

    await waitFor(() => {
      expect(api.updateDomain).toHaveBeenCalledWith('media', 'media-library', 8787);
      expect(screen.getByRole('status').textContent).toBe('Configuration saved.');
      expect(screen.queryByRole('button', { name: 'Save configuration' })).toBeNull();
    });
  });

  it('opens app details from anywhere on the card and shares its running badge style', async () => {
    render(() => <App />);
    await screen.findByText('running');
    const cardStatus = screen.getByText('running');

    await fireEvent.click(screen.getByRole('article'));

    expect(await screen.findByRole('dialog')).toBeTruthy();
    const statusBadges = screen.getAllByText('running');
    expect(statusBadges).toHaveLength(2);
    expect(statusBadges[0]?.className).toBe(statusBadges[1]?.className);
  });

  it('starts a stopped app from its details popup', async () => {
    api.getApps.mockResolvedValue([
      {
        app_name: 'media',
        domain: 'media',
        port: 8096,
        status: 'stopped',
        last_error: '',
        operation_in_progress: false,
      },
    ]);
    api.startApp.mockResolvedValue(undefined);

    render(() => <App />);
    await screen.findByText('stopped');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    await fireEvent.click(screen.getByRole('button', { name: 'Start' }));

    await waitFor(() => {
      expect(api.startApp).toHaveBeenCalledWith('media');
      expect(screen.getAllByText('starting').length).toBeGreaterThan(0);
    });
  });

  it('requests app deletion from its details popup', async () => {
    api.deleteApp.mockResolvedValue(undefined);

    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    await screen.findByText('Delete app media?');
    await fireEvent.click(screen.getByRole('button', { name: 'Delete app' }));

    await waitFor(() => expect(api.deleteApp).toHaveBeenCalledWith('media'));
  });

  it('loads app logs in the second details tab', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');

    await fireEvent.click(screen.getByRole('tab', { name: 'Logs' }));

    expect(await screen.findByText('sample app logs')).toBeTruthy();
    expect(api.getAppLogs).toHaveBeenCalledWith('media', expect.any(AbortSignal), false);
  });

  it('dismisses app details with Escape and restores focus', async () => {
    const addEventListener = vi.spyOn(window, 'addEventListener');
    const removeEventListener = vi.spyOn(window, 'removeEventListener');
    render(() => <App />);
    await screen.findByText('running');
    const appButton = screen.getByRole('button', { name: 'View media details' });
    appButton.focus();
    await fireEvent.click(appButton);
    await screen.findByRole('dialog');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Close' }));

    await fireEvent.keyDown(window, { key: 'Tab', shiftKey: true });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Delete' }));
    await fireEvent.keyDown(window, { key: 'Escape' });

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(appButton);
    const keydownListener = addEventListener.mock.calls.find(
      ([eventName]) => eventName === 'keydown',
    )?.[1];
    expect(keydownListener).toBeDefined();
    expect(removeEventListener).toHaveBeenCalledWith('keydown', keydownListener);
  });

  it('dismisses app details with the close button', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');

    await fireEvent.click(screen.getByRole('button', { name: 'Close' }));

    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes app details when the backdrop is clicked', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    const dialog = await screen.findByRole('dialog');
    const backdrop = dialog.parentElement;
    expect(backdrop).toBeTruthy();
    if (backdrop) await fireEvent.click(backdrop);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('installs an approved marketplace app with one click', async () => {
    const installedApp = {
      app_name: 'nginx-demo',
      domain: 'nginx-demo',
      port: 8082,
      status: 'running' as const,
      last_error: '',
      operation_in_progress: false,
    };
    let installed = false;
    api.installMarketplaceApp.mockImplementation(async () => {
      installed = true;
    });
    api.getApps.mockImplementation(async () => (installed ? [installedApp] : []));
    api.getMarketplace.mockResolvedValue([
      {
        id: 'nginx-demo',
        name: 'Nginx',
        description: 'A lightweight web server.',
        category: 'Web',
        app_name: 'nginx-demo',
        domain: 'nginx-demo',
        port: 8082,
      },
    ]);

    render(() => <App />);
    await fireEvent.click(await screen.findByRole('button', { name: 'Marketplace' }));
    await screen.findByText('A lightweight web server.');
    await fireEvent.click(screen.getByRole('button', { name: 'Install' }));

    await waitFor(() => {
      expect(api.installMarketplaceApp).toHaveBeenCalledWith('nginx-demo');
      expect(
        (screen.getByRole('button', { name: 'Installed' }) as HTMLButtonElement).disabled,
      ).toBe(true);
    });
  });

  it('does not show container state in the marketplace', async () => {
    api.getApps.mockResolvedValue([
      {
        app_name: 'nginx-demo',
        domain: 'nginx-demo',
        port: 8082,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
      },
    ]);
    api.getMarketplace.mockResolvedValue([
      {
        id: 'nginx-demo',
        name: 'Nginx',
        description: 'A lightweight web server.',
        category: 'Web',
        app_name: 'nginx-demo',
        domain: 'nginx-demo',
        port: 8082,
      },
    ]);

    render(() => <App />);
    await fireEvent.click(await screen.findByRole('button', { name: 'Marketplace' }));

    expect(await screen.findByText('A lightweight web server.')).toBeTruthy();
    expect(screen.queryByText('running')).toBeNull();
    expect((screen.getByRole('button', { name: 'Installed' }) as HTMLButtonElement).disabled).toBe(
      true,
    );

    api.getApps.mockResolvedValue([]);
    await fireEvent.click(screen.getByRole('button', { name: 'Dashboard' }));
    await fireEvent.click(screen.getByRole('button', { name: 'Marketplace' }));

    expect(await screen.findByRole('button', { name: 'Install' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Installed' })).toBeNull();
  });

  it('shows containers from any origin and can stop then restart a foreign container', async () => {
    const foreignRunningContainer = {
      id: 'a1b2c3d4e5f6',
      name: 'outside-web',
      app_name: '',
      project_name: '',
      origin: 'foreign' as const,
      status: 'running' as const,
      can_import: false,
      cpu_percent: 0,
      memory_bytes: 0,
      network_rx_bytes: 0,
      network_tx_bytes: 0,
    };
    const foreignStoppedContainer = { ...foreignRunningContainer, status: 'exited' as const };
    api.getContainers
      .mockResolvedValueOnce([foreignRunningContainer])
      .mockResolvedValueOnce([foreignStoppedContainer]);
    api.stopContainer.mockResolvedValue(undefined);

    render(() => <App />);
    expect(await screen.findByText('outside-web')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Foreign' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Stop outside-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Restart outside-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Logs for outside-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete outside-web' })).toBeNull();

    await fireEvent.click(screen.getByRole('button', { name: 'View outside-web details' }));
    const modal = await screen.findByRole('dialog', { name: 'outside-web' });
    await fireEvent.click(within(modal).getByRole('button', { name: 'Stop outside-web' }));

    await waitFor(() => {
      expect(api.stopContainer).toHaveBeenCalledWith(foreignRunningContainer.id);
      expect(within(modal).getByRole('button', { name: 'Start outside-web' })).toBeTruthy();
    });
  });

  it('offers import only for foreign containers with a Compose source', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: 'a1b2c3d4e5f6',
        name: 'importable-web',
        app_name: '',
        project_name: 'outside',
        origin: 'foreign',
        status: 'running',
        can_import: true,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: 'b1c2d3e4f5a6',
        name: 'plain-container',
        app_name: '',
        project_name: '',
        origin: 'foreign',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);
    api.importContainer.mockResolvedValue({
      status: 'imported',
      project_name: 'outside',
      app_name: '',
    });

    render(() => <App />);
    await screen.findByText('importable-web');
    expect(screen.queryByRole('button', { name: 'Import importable-web' })).toBeNull();

    await fireEvent.click(screen.getByRole('button', { name: 'View importable-web details' }));
    const importModal = await screen.findByRole('dialog', { name: 'importable-web' });
    expect(
      within(importModal).getAllByRole('button', { name: 'Import importable-web' }),
    ).toHaveLength(1);
    await fireEvent.click(
      within(importModal).getByRole('button', { name: 'Import importable-web' }),
    );
    const confirmDialog = await screen.findByRole('dialog', { name: 'Import importable-web?' });
    await waitFor(() =>
      expect(
        (within(confirmDialog).getByRole('button', { name: 'Confirm import' }) as HTMLButtonElement)
          .disabled,
      ).toBe(false),
    );
    await fireEvent.click(within(confirmDialog).getByRole('button', { name: 'Confirm import' }));

    await waitFor(() => expect(api.importContainer).toHaveBeenCalledWith('a1b2c3d4e5f6'));
    if (screen.queryByRole('dialog', { name: 'importable-web' })) {
      await fireEvent.click(within(importModal).getByRole('button', { name: 'Close' }));
    }

    api.getContainerDetails.mockResolvedValueOnce({
      id: 'b1c2d3e4f5a6',
      name: 'plain-container',
      image: 'alpine:latest',
      status: 'running',
      origin: 'foreign',
      project_name: '',
      service_name: '',
      working_dir: '',
      compose_files: [],
      ports: [],
      restart_policy: '',
      can_import: false,
      can_delete: true,
      delete_disabled_reason: '',
    });
    await fireEvent.click(screen.getByRole('button', { name: 'View plain-container details' }));
    const plainModal = await screen.findByRole('dialog', { name: 'plain-container' });
    await waitFor(() => {
      expect(
        within(plainModal).queryByRole('button', { name: 'Import plain-container' }),
      ).toBeNull();
    });
  });

  it('shows Importing on the import confirmation modal while importing', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: 'a1b2c3d4e5f6',
        name: 'importable-web',
        app_name: '',
        project_name: 'outside',
        origin: 'foreign',
        status: 'running',
        can_import: true,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);
    api.importContainer.mockReturnValue(new Promise<void>(() => {}));

    render(() => <App />);
    await screen.findByText('importable-web');
    await fireEvent.click(screen.getByRole('button', { name: 'View importable-web details' }));
    const modal = await screen.findByRole('dialog', { name: 'importable-web' });
    await fireEvent.click(within(modal).getByRole('button', { name: 'Import importable-web' }));
    const confirmDialog = await screen.findByRole('dialog', { name: 'Import importable-web?' });
    const confirmBtn = await within(confirmDialog).findByRole('button', { name: 'Confirm import' });
    await waitFor(() => expect((confirmBtn as HTMLButtonElement).disabled).toBe(false));
    await fireEvent.click(confirmBtn);

    const importingBtn = await within(confirmDialog).findByRole('button', { name: 'Importing...' });
    expect((importingBtn as HTMLButtonElement).disabled).toBe(true);
  });

  it('disables Stop for Homestead infrastructure containers', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: 'a1b2c3d4e5f6',
        name: 'homestead-docker-socket-proxy',
        app_name: '',
        project_name: 'homestead',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    await screen.findByText('homestead-docker-socket-proxy');
    await fireEvent.click(
      screen.getByRole('button', { name: 'View homestead-docker-socket-proxy details' }),
    );
    const modal = await screen.findByRole('dialog', { name: 'homestead-docker-socket-proxy' });

    const stopButton = within(modal).getByRole('button', {
      name: 'Stop homestead-docker-socket-proxy',
    });
    expect((stopButton as HTMLButtonElement).disabled).toBe(true);
    expect(stopButton.getAttribute('title')).toBe(
      'Homestead infrastructure containers cannot be stopped',
    );
  });

  it('hides the container heading and inventory when there are no containers', async () => {
    render(() => <App />);
    await screen.findByText('No applications deployed yet.');

    expect(
      screen.queryByRole('heading', {
        name: 'Foreign',
      }),
    ).toBeNull();
    expect(screen.queryByText('No Docker containers found.')).toBeNull();
  });

  it('keeps application and container cards in a stable alphabetical order', async () => {
    api.getApps.mockResolvedValue([
      {
        app_name: 'zeta',
        domain: 'zeta',
        port: 8082,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
      },
      {
        app_name: 'alpha',
        domain: 'alpha',
        port: 8083,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
      },
    ]);
    api.getContainers.mockResolvedValue([
      {
        id: 'b1b2c3d4e5f6',
        name: 'zeta-container',
        app_name: '',
        project_name: '',
        origin: 'foreign',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: 'a1b2c3d4e5f6',
        name: 'alpha-container',
        app_name: '',
        project_name: '',
        origin: 'foreign',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    expect(await screen.findByRole('button', { name: 'View alpha details' })).toBeTruthy();

    const inventory = screen.getByRole('region', {
      name: 'Foreign',
    });
    const appNames = screen
      .getAllByRole('button', { name: /^View .* details$/ })
      .filter((button) => !inventory.contains(button))
      .map((button) => button.textContent);
    const containerNames = within(inventory)
      .getAllByRole('button', { name: /^View .* details$/ })
      .map((button) => button.textContent);

    expect(appNames).toEqual(['alpha', 'zeta']);
    expect(containerNames).toEqual(['alpha-container', 'zeta-container']);
  });

  it('clears a container API error after the inventory request recovers', async () => {
    api.getContainers
      .mockRejectedValueOnce(
        new Error(
          'The running Homestead backend does not support container discovery (HTTP 404). Restart or update the backend.',
        ),
      )
      .mockResolvedValue([]);

    render(() => <App />);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain(
      'The running Homestead backend does not support container discovery (HTTP 404).',
    );

    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull(), { timeout: 4000 });
  });

  it('opens Disable Safe Mode warning popup when clicking + Deploy Custom App with Safe Mode on', async () => {
    authApi.getCoreStatus
      .mockResolvedValueOnce({
        safe_mode: true,
        core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
        auth: { initialized: true, require_auth: false },
        drift_detected: false,
      })
      .mockResolvedValueOnce({
        safe_mode: false,
        core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
        auth: { initialized: true, require_auth: false },
        drift_detected: false,
      });
    api.updateSettings.mockResolvedValueOnce({ server_name: 'home' });

    render(() => <App />);
    const deployBtn = await screen.findByRole('button', { name: '+ Deploy Custom App' });
    fireEvent.click(deployBtn);

    const warning = await screen.findByRole('dialog', { name: 'Disable Safe Mode?' });
    expect(warning.textContent).toContain('deploy a custom app');
    fireEvent.click(within(warning).getByRole('button', { name: 'Turn off Safe Mode' }));
    await waitFor(() => expect(api.updateSettings).toHaveBeenCalledWith({ safe_mode: false }));
    expect(await screen.findByRole('dialog', { name: 'Deploy Compose Stack' })).toBeTruthy();
  });

  it('shows inline validation errors inside the deploy modal without a page-level banner', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    render(() => <App />);
    const deployBtn = await screen.findByRole('button', { name: '+ Deploy Custom App' });
    fireEvent.click(deployBtn);

    const dialog = await screen.findByRole('dialog', { name: 'Deploy Compose Stack' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Deploy' }));

    expect(
      within(dialog).getAllByText('Use a lowercase DNS label with 1-32 characters'),
    ).toHaveLength(2);
    expect(within(dialog).getByText('Compose YAML is required')).toBeTruthy();
    expect(api.deployApp).not.toHaveBeenCalled();

    fireEvent.input(within(dialog).getByPlaceholderText('nginx'), { target: { value: 'myapp' } });
    expect(
      within(dialog).getAllByText('Use a lowercase DNS label with 1-32 characters'),
    ).toHaveLength(1);
  });

  it('lists app containers in Details tab, restarts app, and edits Compose', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: '111111111111',
        name: 'homestead-media-web-1',
        image: 'jellyfin/jellyfin:latest',
        app_name: 'media',
        project_name: 'homestead-media',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    fireEvent.click(await screen.findByRole('button', { name: 'View media details' }));
    const dialog = await screen.findByRole('dialog');

    expect(within(dialog).getByText('Containers (1)')).toBeTruthy();
    expect(within(dialog).getByText('homestead-media-web-1')).toBeTruthy();
    expect(within(dialog).getByText('jellyfin/jellyfin:latest')).toBeTruthy();

    fireEvent.click(within(dialog).getByRole('tab', { name: 'Compose' }));
    const editor = (await within(dialog).findByRole('textbox', {
      name: 'docker-compose.yml',
    })) as HTMLTextAreaElement;
    expect(editor.readOnly).toBe(false);
    fireEvent.input(editor, { target: { value: 'services:\n  web:\n    image: nginx:latest\n' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save & Apply' }));
    await waitFor(() =>
      expect(api.updateAppCompose).toHaveBeenCalledWith(
        'media',
        'services:\n  web:\n    image: nginx:latest\n',
      ),
    );

    fireEvent.click(within(dialog).getByRole('tab', { name: 'Details' }));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Restart' }));
    await waitFor(() => expect(api.restartApp).toHaveBeenCalledWith('media'));
  });

  it('disables Restart on Homestead infrastructure containers', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: '444444444444',
        name: 'homestead-docker-socket-proxy-1',
        app_name: '',
        project_name: 'homestead',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    await screen.findByText('homestead-docker-socket-proxy-1');
    await fireEvent.click(
      screen.getByRole('button', { name: 'View homestead-docker-socket-proxy-1 details' }),
    );
    const modal = await screen.findByRole('dialog', { name: 'homestead-docker-socket-proxy-1' });
    const restartButton = within(modal).getByRole('button', {
      name: 'Restart homestead-docker-socket-proxy-1',
    }) as HTMLButtonElement;
    expect(restartButton.disabled).toBe(true);
    expect(restartButton.getAttribute('title')).toBe(
      'Homestead infrastructure containers cannot be restarted',
    );
  });

  it('layers delete confirmation above app details and closes only the top dialog on Escape', async () => {
    render(() => <App />);
    fireEvent.click(await screen.findByRole('button', { name: 'View media details' }));
    const detailsDialog = await screen.findByRole('dialog', { name: 'media' });

    fireEvent.click(within(detailsDialog).getByRole('button', { name: 'Delete' }));
    const confirmDialog = await screen.findByRole('dialog', { name: 'Delete app media?' });
    const dialogs = screen.getAllByRole('dialog');
    expect(dialogs[dialogs.length - 1]).toBe(confirmDialog);

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Delete app media?' })).toBeNull(),
    );
    expect(screen.getByRole('dialog', { name: 'media' })).toBeTruthy();
  });

  it('supports roving tabIndex and arrow/home/end keyboard navigation in AppDetailsModal', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    render(() => <App />);
    fireEvent.click(await screen.findByRole('button', { name: 'View media details' }));
    const dialog = await screen.findByRole('dialog', { name: 'media' });
    const detailsTab = within(dialog).getByRole('tab', { name: 'Details' });
    const configTab = within(dialog).getByRole('tab', { name: 'Configuration' });
    const composeTab = within(dialog).getByRole('tab', { name: 'Compose' });
    const logsTab = within(dialog).getByRole('tab', { name: 'Logs' });

    expect(detailsTab.tabIndex).toBe(0);
    expect(configTab.tabIndex).toBe(-1);
    expect(composeTab.tabIndex).toBe(-1);
    expect(logsTab.tabIndex).toBe(-1);

    fireEvent.keyDown(detailsTab, { key: 'ArrowRight' });
    expect(configTab.getAttribute('aria-selected')).toBe('true');
    expect(configTab.tabIndex).toBe(0);
    expect(document.activeElement).toBe(configTab);

    fireEvent.keyDown(configTab, { key: 'ArrowRight' });
    expect(composeTab.getAttribute('aria-selected')).toBe('true');
    expect(composeTab.tabIndex).toBe(0);
    expect(document.activeElement).toBe(composeTab);

    fireEvent.keyDown(composeTab, { key: 'End' });
    expect(logsTab.getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(logsTab);

    fireEvent.keyDown(logsTab, { key: 'Home' });
    expect(detailsTab.getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(detailsTab);
  });

  it('uses the unified modal for unmanaged containers (Details, Compose, Logs) and jumps from app container row', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getContainers.mockResolvedValue([
      {
        id: '111111111111',
        name: 'homestead-media-web-1',
        app_name: 'media',
        project_name: 'homestead-media',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: '999999999999',
        name: 'foreign-db',
        image: 'postgres:16',
        app_name: '',
        project_name: 'pantry',
        origin: 'foreign',
        status: 'running',
        can_import: true,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    fireEvent.click(await screen.findByRole('button', { name: 'View foreign-db details' }));
    const modal = await screen.findByRole('dialog', { name: 'foreign-db' });
    expect(within(modal).getByRole('tab', { name: 'Details' })).toBeTruthy();
    expect(await within(modal).findByText('/srv/pantry/docker-compose.yml')).toBeTruthy();
    expect(within(modal).getByText('127.0.0.1:5432 -> 5432/tcp')).toBeTruthy();
    expect(within(modal).getByRole('button', { name: 'Import foreign-db' })).toBeTruthy();

    fireEvent.click(within(modal).getByRole('tab', { name: 'Compose' }));
    expect(
      await within(modal).findByText('External container — edit the original file on disk'),
    ).toBeTruthy();
    const composeBox = within(modal).getByRole('textbox', {
      name: 'docker-compose.yml',
    }) as HTMLTextAreaElement;
    expect(composeBox.readOnly).toBe(true);

    fireEvent.click(within(modal).getByRole('tab', { name: 'Logs' }));
    expect(await within(modal).findByText('single container logs')).toBeTruthy();
    expect(api.getContainerLogs).toHaveBeenCalledWith(
      '999999999999',
      expect.any(AbortSignal),
      false,
    );
    fireEvent.click(within(modal).getByRole('button', { name: 'Close' }));

    fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    const detailsDialog = await screen.findByRole('dialog', { name: 'media' });
    fireEvent.click(
      within(detailsDialog).getByRole('button', { name: 'Logs for homestead-media-web-1' }),
    );

    const select = (await within(detailsDialog).findByRole('combobox', {
      name: 'Log source',
    })) as HTMLSelectElement;
    expect(select.value).toBe('111111111111');
    await waitFor(() =>
      expect(api.getContainerLogs).toHaveBeenCalledWith(
        '111111111111',
        expect.any(AbortSignal),
        false,
      ),
    );
  });

  it('checks for container updates and confirms single-container update with sibling warning', async () => {
    const stackContainers = [
      {
        id: '111111111111',
        name: 'pantry-web',
        image: 'busybox:latest',
        app_name: '',
        project_name: 'pantry',
        origin: 'foreign' as const,
        status: 'running' as const,
        can_import: true,
        can_update: true,
        update_scope: 'service' as const,
        update_status: 'available' as const,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: '222222222222',
        name: 'pantry-db',
        image: 'postgres:16',
        app_name: '',
        project_name: 'pantry',
        origin: 'foreign' as const,
        status: 'running' as const,
        can_import: true,
        can_update: false,
        update_disabled_reason: 'Image is pinned by SHA-256 digest',
        update_scope: 'none' as const,
        update_status: 'unavailable' as const,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ];
    api.getContainers.mockResolvedValue(stackContainers);
    api.checkContainerUpdates.mockResolvedValue(stackContainers);

    render(() => <App />);
    const checkBtn = await screen.findByRole('button', { name: 'Check for updates' });
    fireEvent.click(checkBtn);
    await waitFor(() => expect(api.checkContainerUpdates).toHaveBeenCalledTimes(1));

    expect(screen.getByText('Update available')).toBeTruthy();
    // Action buttons are kept inside the modal, not directly on the list cards.
    expect(screen.queryByRole('button', { name: 'Update pantry-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Stop pantry-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Restart pantry-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Logs for pantry-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Import pantry-web' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete pantry-web' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'View pantry details' }));
    const pantryModal = await screen.findByRole('dialog', { name: 'pantry' });
    const disabledBtn = within(pantryModal).getByRole('button', {
      name: 'Update pantry-db',
    }) as HTMLButtonElement;
    expect(disabledBtn.disabled).toBe(true);
    expect(disabledBtn.getAttribute('title')).toBe('Image is pinned by SHA-256 digest');

    fireEvent.click(within(pantryModal).getByRole('button', { name: 'Update pantry-web' }));
    const confirmModal = await screen.findByRole('dialog', {
      name: 'Update container pantry-web?',
    });
    expect(within(confirmModal).getByText('Single-container stack update warning')).toBeTruthy();
    fireEvent.click(within(confirmModal).getByRole('button', { name: 'Pull & update container' }));
    await waitFor(() => expect(api.updateContainer).toHaveBeenCalledWith('111111111111'));
  });

  it('styles updating status badges differently from exited badges', async () => {
    api.getContainers.mockResolvedValue([
      {
        id: '111111111111',
        name: 'updating-web',
        image: 'busybox:latest',
        app_name: '',
        project_name: 'pantry-updating',
        origin: 'foreign' as const,
        status: 'running' as const,
        update_in_progress: true,
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: '222222222222',
        name: 'stopped-web',
        image: 'busybox:latest',
        app_name: '',
        project_name: 'pantry-stopped',
        origin: 'foreign' as const,
        status: 'exited' as const,
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    const updatingBadge = await screen.findByText('updating');
    const exitedBadge = screen.getByText('exited');
    expect(updatingBadge.className).toContain('statusUpdating');
    expect(updatingBadge.className).not.toBe(exitedBadge.className);

    fireEvent.click(screen.getByRole('button', { name: 'View updating-web details' }));
    const modal = await screen.findByRole('dialog', { name: 'updating-web' });
    const updatingPills = within(modal).getAllByText('updating');
    expect(updatingPills.length).toBeGreaterThanOrEqual(1);
    expect(updatingPills.every((pill) => pill.className.includes('statusPillUpdating'))).toBe(true);
  });

  it('shows Marketplace upgrade badge, confirms upgrade, and migrates to Managed inline', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getApps.mockResolvedValue([
      {
        app_name: 'nginx-demo',
        domain: 'nginx-demo',
        port: 8082,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
        source: 'marketplace',
        marketplace_id: 'nginx-demo',
        marketplace_version: '1.0.0',
        marketplace_latest_version: '1.1.0',
        marketplace_upgrade_available: true,
      },
    ]);

    render(() => <App />);
    expect(await screen.findByText('Upgrade available (v1.0.0 → v1.1.0)')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'View nginx-demo details' }));
    const modal = await screen.findByRole('dialog', { name: 'nginx-demo' });
    expect(
      (within(modal).getByRole('button', { name: 'Update app' }) as HTMLButtonElement).disabled,
    ).toBe(true);

    // Inline Migrate to Managed confirmation (cancel, then confirm)
    fireEvent.click(within(modal).getByRole('button', { name: 'Migrate to Managed' }));
    expect(within(modal).getByRole('button', { name: 'Confirm migration' })).toBeTruthy();
    fireEvent.click(within(modal).getByRole('button', { name: 'Cancel' }));
    expect(api.detachApp).not.toHaveBeenCalled();

    fireEvent.click(within(modal).getByRole('button', { name: 'Migrate to Managed' }));
    fireEvent.click(within(modal).getByRole('button', { name: 'Confirm migration' }));
    await waitFor(() => expect(api.detachApp).toHaveBeenCalledWith('nginx-demo'));

    // Marketplace upgrade confirmation modal
    fireEvent.click(within(modal).getByRole('button', { name: 'Upgrade to v1.1.0' }));
    const upgradeDialog = await screen.findByRole('dialog', {
      name: 'Upgrade nginx-demo to v1.1.0?',
    });
    expect(within(upgradeDialog).getByText('Scope: Full Marketplace Compose upgrade')).toBeTruthy();
    fireEvent.click(within(upgradeDialog).getByRole('button', { name: 'Upgrade to v1.1.0' }));
    await waitFor(() => expect(api.upgradeMarketplaceApp).toHaveBeenCalledWith('nginx-demo'));
  });

  it('shows Update failed badge on card without dumping raw error, and displays error inside modal', async () => {
    api.getApps.mockResolvedValue([
      {
        app_name: 'uat-market-rollback',
        domain: 'uat-market-rollback',
        port: 19086,
        status: 'running',
        last_error: '',
        update_error:
          'Could not pull image "alpine:does-not-exist-uat" because that tag was not found. Your previous version is still running.',
        operation_in_progress: false,
        source: 'marketplace',
        marketplace_id: 'uat-market-rollback',
        marketplace_version: '1.0.0',
        marketplace_latest_version: '1.1.0',
        marketplace_upgrade_available: true,
      },
    ]);

    render(() => <App />);
    const cardBadge = await screen.findByText('Update failed');
    expect(cardBadge.className).toContain('statusFailed');
    expect(screen.getByText('running')).toBeTruthy();
    expect(screen.queryByText(/Could not pull image/)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'View uat-market-rollback details' }));
    const modal = await screen.findByRole('dialog', { name: 'uat-market-rollback' });
    expect(within(modal).getByRole('alert').textContent).toContain(
      'Could not pull image "alpine:does-not-exist-uat"',
    );
    expect(within(modal).getByText('Update failed', { selector: 'span' }).className).toContain(
      'statusPillFailed',
    );
    expect(
      (within(modal).getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled,
    ).toBe(false);
    expect(
      (within(modal).getByRole('button', { name: 'Restart' }) as HTMLButtonElement).disabled,
    ).toBe(false);
  });

  it('confirms import via modal, hides managed containers by default, and supports Safe Mode gating', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    const importedContainer = {
      id: '1111222233334444',
      name: 'pantry-web',
      image: 'nginx:alpine',
      app_name: '',
      project_name: 'pantry',
      origin: 'foreign' as const,
      status: 'running' as const,
      can_import: true,
      cpu_percent: 0,
      memory_bytes: 0,
      network_rx_bytes: 0,
      network_tx_bytes: 0,
    };
    const standaloneContainer = {
      id: '9999888877776666',
      name: 'loose-alpine',
      image: 'alpine:3.20',
      app_name: '',
      project_name: '',
      origin: 'foreign' as const,
      status: 'running' as const,
      can_import: false,
      cpu_percent: 0,
      memory_bytes: 0,
      network_rx_bytes: 0,
      network_tx_bytes: 0,
    };
    api.getImportPreview.mockResolvedValueOnce({
      container_id: '1111222233334444',
      project_name: 'pantry',
      suggested_app_name: 'pantry',
      source_files: ['/srv/pantry/docker-compose.yml'],
      resolved_mounts: ['/srv/pantry/data'],
      env_files: ['/srv/pantry/.env'],
      host_features: ['shm_size'],
      can_import: true,
    });
    api.getApps.mockResolvedValueOnce([]).mockResolvedValue([
      {
        app_name: 'pantry',
        domain: 'pantry',
        port: 0,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
        source: 'custom',
        origin: 'import',
        compose_project: 'pantry',
        original_compose_file: '/srv/pantry/docker-compose.yml',
      },
    ]);
    api.getContainers
      .mockResolvedValueOnce([importedContainer, standaloneContainer])
      .mockResolvedValue([
        {
          ...importedContainer,
          origin: 'homestead' as const,
          app_name: 'pantry',
          can_import: false,
        },
        standaloneContainer,
      ]);
    api.getImportedApps.mockResolvedValue([]);
    api.importContainer.mockResolvedValue({
      status: 'imported',
      project_name: 'pantry',
      app_name: 'pantry',
    });

    render(() => <App />);
    fireEvent.click(await screen.findByRole('button', { name: 'View pantry-web details' }));
    const containerModal = await screen.findByRole('dialog', { name: 'pantry-web' });
    fireEvent.click(within(containerModal).getByRole('button', { name: 'Import pantry-web' }));

    const confirmModal = await screen.findByRole('dialog', { name: 'Import pantry-web?' });
    expect(await within(confirmModal).findByText(/shm_size/)).toBeTruthy();
    expect(within(confirmModal).getByText(/left untouched and no longer read/)).toBeTruthy();
    fireEvent.click(within(confirmModal).getByRole('button', { name: 'Confirm import' }));
    await waitFor(() => expect(api.importContainer).toHaveBeenCalledWith('1111222233334444'));

    await waitFor(() => expect(screen.getByText('Managed (Imported)')).toBeTruthy());
    const inventory = screen.getByRole('region', {
      name: 'Foreign',
    });
    expect(within(inventory).queryByRole('button', { name: 'View pantry-web details' })).toBeNull();
    expect(
      within(inventory).getByRole('button', { name: 'View loose-alpine details' }),
    ).toBeTruthy();
    expect(within(inventory).queryByRole('checkbox', { name: /Show managed/ })).toBeNull();
  });

  it('supports direct URL deep links for Settings categories and app tabs', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: false, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    window.history.replaceState(null, '', '/settings/updates');
    render(() => <App />);
    expect(await screen.findByRole('heading', { name: 'Updates' })).toBeTruthy();
    expect(screen.getByRole('switch', { name: 'Show update notification banners' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Theme' }));
    expect(window.location.pathname).toBe('/settings/theme');
    cleanup();

    window.history.replaceState(null, '', '/apps/media/compose');
    render(() => <App />);
    const dialog = await screen.findByRole('dialog', { name: 'media' });
    expect(within(dialog).getByRole('tab', { name: 'Compose' }).getAttribute('aria-selected')).toBe(
      'true',
    );
  });

  it('highlights deep-linked marketplace apps and shows a dismissible notice when missing', async () => {
    api.getMarketplace.mockResolvedValue([
      {
        id: 'nginx-demo',
        name: 'Nginx',
        description: 'A lightweight web server.',
        category: 'Web',
        app_name: 'nginx-demo',
        domain: 'nginx-demo',
        port: 8082,
      },
    ]);

    window.history.replaceState(null, '', '/marketplace/nginx-demo');
    render(() => <App />);
    const selectedBadge = await screen.findByText('Selected');
    const card = selectedBadge.closest('article');
    expect(card?.getAttribute('data-highlighted')).toBe('true');

    fireEvent.click(screen.getByRole('button', { name: 'Marketplace' }));
    expect(window.location.pathname).toBe('/marketplace');
    expect(screen.queryByText('Selected')).toBeNull();
    cleanup();

    window.history.replaceState(null, '', '/marketplace/missing-app');
    render(() => <App />);
    const notice = await screen.findByRole('status');
    expect(notice.textContent).toContain('missing-app');
    expect(notice.textContent).toContain('was not found');

    fireEvent.click(within(notice).getByRole('button', { name: 'Dismiss' }));
    expect(window.location.pathname).toBe('/marketplace');
    expect(screen.queryByText(/was not found/)).toBeNull();
  });

  it('navigates to Settings from HeaderMenu and hides update banner when disabled while keeping rollback alerts', async () => {
    const statusWithUpdate = {
      current_version: '0.2.0',
      update_channel: 'stable',
      updater_available: true,
      available_update: {
        version: '0.3.0',
        release_notes: 'Settings release',
      },
      active_operations: [],
    };
    api.getUpdateStatus.mockResolvedValue(statusWithUpdate);
    api.updateSettings.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      update_channel: 'stable',
      settings: {
        manager_update_check_interval: '6h',
        container_update_check_interval: '24h',
        show_update_banners: false,
        default_theme: 'dark',
      },
      runtime: {
        version: '0.2.0',
        commit: 'abc1234',
        build_time: '2026-12-28T00:00:00Z',
        hostnames: ['home.local'],
        api_addr: '127.0.0.1:8080',
        proxy_addr: '0.0.0.0:80',
        admin_interfaces: [],
        admin_subnets: [],
        log_level: 'info',
        updates_enabled: true,
        updater_available: true,
        docker_reachable: true,
      },
    });

    render(() => <App />);
    expect(await screen.findByText(/Homestead Manager v0\.3\.0 is available/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Menu (update available)' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Settings' }));
    expect(window.location.pathname).toBe('/settings/theme');

    fireEvent.click(await screen.findByRole('button', { name: 'Updates' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Show update notification banners' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));

    await waitFor(() => {
      expect(api.updateSettings).toHaveBeenCalledWith({ show_update_banners: false });
      expect(screen.queryByText(/Homestead Manager v0\.3\.0 is available/)).toBeNull();
    });
    cleanup();

    api.getSettings.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      update_channel: 'stable',
      settings: {
        manager_update_check_interval: '6h',
        container_update_check_interval: '24h',
        show_update_banners: false,
        default_theme: 'dark',
      },
      runtime: {
        version: '0.2.0',
        commit: 'abc1234',
        build_time: '2026-12-28T00:00:00Z',
        hostnames: ['home.local'],
        api_addr: '127.0.0.1:8080',
        proxy_addr: '0.0.0.0:80',
        admin_interfaces: [],
        admin_subnets: [],
        log_level: 'info',
        updates_enabled: true,
        updater_available: true,
        docker_reachable: true,
      },
    });
    api.getUpdateStatus.mockResolvedValue({
      ...statusWithUpdate,
      last_result: {
        state: 'rolled_back',
        target_version: '0.3.0',
        message: 'Health check failed',
      },
    });
    render(() => <App />);
    expect(await screen.findByText(/rolled back/i)).toBeTruthy();
  });

  it('shows individual System cards for socket proxy, caddy, and rauthy regardless of Safe Mode', async () => {
    api.getContainers.mockResolvedValue([
      {
        id: '111111111111',
        name: 'homestead-docker-socket-proxy-1',
        image: 'tecnativa/docker-socket-proxy:v0.4.1',
        app_name: '',
        project_name: 'homestead',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: '222222222222',
        name: 'homestead-caddy',
        image: 'caddy:2.10-alpine',
        app_name: '',
        project_name: 'homestead-caddy',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: '333333333333',
        name: 'homestead-rauthy',
        image: 'ghcr.io/sebadob/rauthy:0.38.5',
        app_name: '',
        project_name: 'homestead-rauthy',
        origin: 'homestead',
        status: 'exited',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    await screen.findByRole('button', { name: 'View homestead-caddy details' });
    const systemSection = screen.getByRole('region', { name: 'System' });
    expect(
      within(systemSection).getByRole('button', {
        name: 'View homestead-docker-socket-proxy-1 details',
      }),
    ).toBeTruthy();
    expect(
      within(systemSection).getByRole('button', { name: 'View homestead-caddy details' }),
    ).toBeTruthy();
    expect(within(systemSection).getByRole('button', { name: 'View rauthy details' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'View Core Services details' })).toBeNull();
    expect(
      screen.getByRole('link', { name: /rauthy\.local\/auth\/v1\/admin/ }).getAttribute('href'),
    ).toBe('https://rauthy.local/auth/v1/admin');
  });

  it('does not hide System caddy or rauthy containers when custom apps share those names', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: { enabled: true, sso_enabled: true, decoupled: false },
      auth: { initialized: true, require_auth: false },
      drift_detected: false,
    });
    api.getApps.mockResolvedValue([
      {
        app_name: 'caddy',
        domain: 'caddy-custom',
        port: 9001,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
        source: 'custom',
        origin: 'deploy',
        compose_project: 'homestead-caddy',
      },
      {
        app_name: 'rauthy',
        domain: 'rauthy-custom',
        port: 9002,
        status: 'running',
        last_error: '',
        operation_in_progress: false,
        source: 'custom',
        origin: 'import',
        compose_project: 'rauthy-ext',
      },
    ]);
    api.getContainers.mockResolvedValue([
      {
        id: 'sys-caddy',
        name: 'homestead-caddy',
        app_name: '',
        project_name: 'core',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
      {
        id: 'sys-rauthy',
        name: 'homestead-rauthy',
        app_name: '',
        project_name: 'rauthy',
        origin: 'homestead',
        status: 'running',
        can_import: false,
        cpu_percent: 0,
        memory_bytes: 0,
        network_rx_bytes: 0,
        network_tx_bytes: 0,
      },
    ]);

    render(() => <App />);
    await screen.findByRole('button', { name: 'View homestead-caddy details' });
    const systemSection = screen.getByRole('region', { name: 'System' });
    expect(
      within(systemSection).getByRole('button', { name: 'View homestead-caddy details' }),
    ).toBeTruthy();
    expect(within(systemSection).getByRole('button', { name: 'View rauthy details' })).toBeTruthy();
  });
});
