import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  updateSettings: vi.fn(),
}));

const authApi = vi.hoisted(() => ({
  changeAdminPassword: vi.fn(),
  decoupleCoreProxy: vi.fn(),
  disableAuthelia: vi.fn(),
  disableCoreProxy: vi.fn(),
  enableAuthelia: vi.fn(),
  enableCoreProxy: vi.fn(),
  getCoreStatus: vi.fn(),
  listSessions: vi.fn(),
  revokeOtherSessions: vi.fn(),
  revokeSession: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);
vi.mock('@/services/authClient', () => authApi);

import { SecurityCorePanel } from './SecurityCorePanel';

const baseCore = {
  safe_mode: true,
  core_proxy: {
    enabled: true,
    authelia_enabled: false,
    decoupled: false,
  },
  auth: {
    initialized: true,
    require_auth: true,
  },
  drift_detected: false,
};

describe('SecurityCorePanel', () => {
  beforeEach(() => {
    authApi.getCoreStatus.mockResolvedValue(baseCore);
    authApi.listSessions.mockResolvedValue([
      {
        id: 'sess-current',
        created_at: '2026-12-29T00:00:00Z',
        last_seen_at: '2026-12-29T01:00:00Z',
        expires_at: '2027-01-28T00:00:00Z',
        client_ip: '192.168.1.20',
        user_agent: 'Chrome',
        current: true,
      },
      {
        id: 'sess-other',
        created_at: '2026-12-28T00:00:00Z',
        last_seen_at: '2026-12-28T05:00:00Z',
        expires_at: '2027-01-27T00:00:00Z',
        client_ip: '192.168.1.50',
        user_agent: 'Safari',
        current: false,
      },
    ]);
    api.updateSettings.mockResolvedValue({});
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('requires inline confirmation before turning off Safe Mode', async () => {
    render(() => <SecurityCorePanel />);
    const toggle = await screen.findByRole('switch', { name: 'Safe Mode' });
    fireEvent.click(toggle);

    expect(api.updateSettings).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').textContent).toContain('will not be deleted');

    authApi.getCoreStatus.mockResolvedValue({ ...baseCore, safe_mode: false });
    fireEvent.click(screen.getByRole('button', { name: 'Turn off Safe Mode' }));
    await waitFor(() => {
      expect(api.updateSettings).toHaveBeenCalledWith({ safe_mode: false });
    });
  });

  it('renders Caddy/Authelia controls, sessions, and CA download link', async () => {
    authApi.enableAuthelia.mockResolvedValue({
      ...baseCore,
      core_proxy: { ...baseCore.core_proxy, authelia_enabled: true },
    });
    render(() => <SecurityCorePanel />);

    expect(await screen.findByRole('button', { name: 'Disable Caddy' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Download Root CA Certificate' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Enable Authelia' }));
    await waitFor(() => {
      expect(authApi.enableAuthelia).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Revoke' }));
    await waitFor(() => {
      expect(authApi.revokeSession).toHaveBeenCalledWith('sess-other');
    });
  });
});
