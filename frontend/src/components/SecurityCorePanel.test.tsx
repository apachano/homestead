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
  enableSafeMode: vi.fn(),
  getCoreStatus: vi.fn(),
  listSessions: vi.fn(),
  revokeOtherSessions: vi.fn(),
  revokeSession: vi.fn(),
  updateCoreModes: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);
vi.mock('@/services/authClient', () => authApi);

import { SecurityCorePanel } from './SecurityCorePanel';

const baseCore = {
  safe_mode: true,
  core_proxy: {
    enabled: true,
    authelia_enabled: true,
    proxy_mode: 'caddy',
    auth_provider: 'authelia',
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

  it('requires confirmation before turning off Safe Mode and locks core controls while on', async () => {
    render(() => <SecurityCorePanel />);
    const toggle = await screen.findByRole('switch', { name: 'Safe Mode' });
    expect(screen.queryByRole('region', { name: 'Reverse Proxy' })).toBeNull();
    expect(
      (screen.getByRole('button', { name: 'Disable Authelia' }) as HTMLButtonElement).disabled,
    ).toBe(true);

    fireEvent.click(toggle);
    expect(api.updateSettings).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').textContent).toContain('will not be deleted');

    authApi.getCoreStatus.mockResolvedValue({ ...baseCore, safe_mode: false });
    fireEvent.click(screen.getByRole('button', { name: 'Turn off Safe Mode' }));
    await waitFor(() => {
      expect(api.updateSettings).toHaveBeenCalledWith({ safe_mode: false });
    });
  });

  it('shows guided modal when turning Safe Mode ON over external providers', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      ...baseCore,
      safe_mode: false,
      core_proxy: {
        enabled: false,
        authelia_enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        decoupled: false,
      },
    });
    authApi.enableSafeMode.mockResolvedValue(baseCore);

    render(() => <SecurityCorePanel />);
    const toggle = await screen.findByRole('switch', { name: 'Safe Mode' });
    fireEvent.click(toggle);

    expect(screen.getByRole('dialog', { name: 'Enable Safe Mode' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Replace external & enable Safe Mode' }));
    await waitFor(() => {
      expect(authApi.enableSafeMode).toHaveBeenCalledWith(true);
    });
  });

  it('shows proxy mode selector buttons when Safe Mode is off and calls updateCoreModes', async () => {
    const offState = {
      ...baseCore,
      safe_mode: false,
      core_proxy: {
        enabled: true,
        authelia_enabled: true,
        proxy_mode: 'caddy',
        auth_provider: 'authelia',
        decoupled: false,
      },
    };
    authApi.getCoreStatus.mockResolvedValue(offState);
    authApi.updateCoreModes.mockResolvedValue({
      ...offState,
      core_proxy: { ...offState.core_proxy, enabled: false, proxy_mode: 'builtin' },
    });

    render(() => <SecurityCorePanel />);
    const caddyRadio = await screen.findByRole('radio', { name: /Default/ });
    const fallbackRadio = screen.getByRole('radio', { name: /Fallback/ });
    expect(caddyRadio.getAttribute('aria-checked')).toBe('true');
    expect(fallbackRadio.getAttribute('aria-checked')).toBe('false');
    expect(screen.queryByRole('button', { name: 'Disable Caddy' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Enable Caddy' })).toBeNull();

    fireEvent.click(fallbackRadio);
    expect(screen.getByRole('dialog', { name: 'Confirm proxy mode change' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Pause Caddy (keep container)' }));
    await waitFor(() => {
      expect(authApi.updateCoreModes).toHaveBeenCalledWith({
        proxy_mode: 'builtin',
        previous_proxy_action: 'stop',
      });
    });
  });
});
