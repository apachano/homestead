// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  deleteApp: vi.fn(),
  deployApp: vi.fn(),
  getApps: vi.fn(),
  getAppLogs: vi.fn(),
  getMarketplace: vi.fn(),
  getSystem: vi.fn(),
  installMarketplaceApp: vi.fn(),
  renameServer: vi.fn(),
  startApp: vi.fn(),
  stopApp: vi.fn(),
  updateDomain: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);

import { App } from './App';

describe('application lifecycle controls', () => {
  beforeEach(() => {
    api.getSystem.mockResolvedValue({
      server_name: 'home',
      is_configured: true,
      hostnames: ['home.local'],
      docker_reachable: true,
    });
    api.getApps.mockResolvedValue([{
      app_name: 'media',
      domain: 'media',
      port: 8096,
      status: 'running',
      last_error: '',
      operation_in_progress: false,
    }]);
    api.getMarketplace.mockResolvedValue([]);
    api.getAppLogs.mockResolvedValue({ logs: 'sample app logs', truncated: false });
    api.stopApp.mockResolvedValue(undefined);
    api.installMarketplaceApp.mockResolvedValue(undefined);
    api.updateDomain.mockResolvedValue(undefined);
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
      expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true);
    });
    expect((screen.getByRole('button', { name: 'Start' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('textbox', { name: 'Local address' }) as HTMLInputElement).disabled).toBe(true);
  });

  it('disables actions while the server still holds the app operation lock', async () => {
    api.getApps.mockResolvedValue([{
      app_name: 'media',
      domain: 'media',
      port: 8096,
      status: 'running',
      last_error: '',
      operation_in_progress: true,
    }]);

    render(() => <App />);
    await screen.findByText('running');

    expect((screen.getByRole('article') as HTMLElement).getAttribute('aria-busy')).toBe('true');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('textbox', { name: 'Local address' }) as HTMLInputElement).disabled).toBe(true);
  });

  it('opens app configuration and saves the local route settings', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');

    expect((screen.getByRole('button', { name: 'Start' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.queryByRole('button', { name: 'Save configuration' })).toBeNull();
    await fireEvent.input(screen.getByRole('textbox', { name: 'Local address' }), {
      target: { value: 'media-library' },
    });
    await fireEvent.input(screen.getByRole('spinbutton', { name: 'Published port' }), {
      target: { value: '8787' },
    });
    expect(screen.getByRole('button', { name: 'Save configuration' })).toBeTruthy();
    api.getApps.mockResolvedValue([{
      app_name: 'media',
      domain: 'media-library',
      port: 8787,
      status: 'running',
      last_error: '',
      operation_in_progress: false,
    }]);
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
    api.getApps.mockResolvedValue([{
      app_name: 'media',
      domain: 'media',
      port: 8096,
      status: 'stopped',
      last_error: '',
      operation_in_progress: false,
    }]);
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
    vi.stubGlobal('confirm', vi.fn(() => true));

    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');
    await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    await waitFor(() => expect(api.deleteApp).toHaveBeenCalledWith('media'));
  });

  it('loads app logs in the second details tab', async () => {
    render(() => <App />);
    await screen.findByText('running');
    await fireEvent.click(screen.getByRole('button', { name: 'View media details' }));
    await screen.findByRole('dialog');

    await fireEvent.click(screen.getByRole('tab', { name: 'Logs' }));

    expect(await screen.findByText('sample app logs')).toBeTruthy();
    expect(api.getAppLogs).toHaveBeenCalledWith('media', expect.any(AbortSignal));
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
    const keydownListener = addEventListener.mock.calls.find(([eventName]) => eventName === 'keydown')?.[1];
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
    api.getApps
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([installedApp]);
    api.getMarketplace.mockResolvedValue([{
      id: 'nginx-demo',
      name: 'Nginx',
      description: 'A lightweight web server.',
      category: 'Web',
      app_name: 'nginx-demo',
      domain: 'nginx-demo',
      port: 8082,
    }]);

    render(() => <App />);
    await fireEvent.click(await screen.findByRole('button', { name: 'Marketplace' }));
    await screen.findByText('A lightweight web server.');
    await fireEvent.click(screen.getByRole('button', { name: 'Install' }));

    await waitFor(() => {
      expect(api.installMarketplaceApp).toHaveBeenCalledWith('nginx-demo');
      expect((screen.getByRole('button', { name: 'Installed' }) as HTMLButtonElement).disabled).toBe(true);
    });
  });

  it('does not show container state in the marketplace', async () => {
    api.getApps.mockResolvedValue([{
      app_name: 'nginx-demo',
      domain: 'nginx-demo',
      port: 8082,
      status: 'running',
      last_error: '',
      operation_in_progress: false,
    }]);
    api.getMarketplace.mockResolvedValue([{
      id: 'nginx-demo',
      name: 'Nginx',
      description: 'A lightweight web server.',
      category: 'Web',
      app_name: 'nginx-demo',
      domain: 'nginx-demo',
      port: 8082,
    }]);

    render(() => <App />);
    await fireEvent.click(await screen.findByRole('button', { name: 'Marketplace' }));

    expect(await screen.findByText('A lightweight web server.')).toBeTruthy();
    expect(screen.queryByText('running')).toBeNull();
    expect((screen.getByRole('button', { name: 'Installed' }) as HTMLButtonElement).disabled).toBe(true);

    api.getApps.mockResolvedValue([]);
    await fireEvent.click(screen.getByRole('button', { name: 'Dashboard' }));
    await fireEvent.click(screen.getByRole('button', { name: 'Marketplace' }));

    expect(await screen.findByRole('button', { name: 'Install' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Installed' })).toBeNull();
  });
});
