// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  deleteApp: vi.fn(),
  deployApp: vi.fn(),
  getApps: vi.fn(),
  getSystem: vi.fn(),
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
    api.stopApp.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('immediately shows a pending stop and disables conflicting actions', async () => {
    render(() => <App />);
    await screen.findByText('running');

    await fireEvent.click(screen.getByRole('button', { name: 'Stop' }));

    await waitFor(() => {
      expect(screen.getByText('stopping')).toBeTruthy();
      expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true);
    });
    expect((screen.getByRole('button', { name: 'Start' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'mDNS settings' }) as HTMLButtonElement).disabled).toBe(true);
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
    expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'mDNS settings' }) as HTMLButtonElement).disabled).toBe(true);
  });
});
