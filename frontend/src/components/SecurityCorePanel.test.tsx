import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  HomesteadApiError: class HomesteadApiError extends Error {
    readonly code: string;
    constructor(code: string, message: string) {
      super(message);
      this.name = 'HomesteadApiError';
      this.code = code;
    }
  },
  updateSettings: vi.fn(),
}));

const authApi = vi.hoisted(() => ({
  changeAdminPassword: vi.fn(),
  decoupleCoreProxy: vi.fn(),
  enableCoreProxy: vi.fn(),
  enableSafeMode: vi.fn(),
  getCoreStatus: vi.fn(),
  listSessions: vi.fn(),
  regenerateRecoveryCode: vi.fn(),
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
    sso_enabled: true,
    proxy_mode: 'caddy',
    auth_provider: 'rauthy',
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

  it('hides Reverse Proxy and Household SSO cards while Safe Mode is on and opens Disable modal', async () => {
    render(() => <SecurityCorePanel />);
    const disableBtn = await screen.findByRole('button', { name: 'Disable' });
    expect(screen.queryByRole('region', { name: 'Reverse Proxy' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Household SSO' })).toBeNull();
    expect(screen.getByRole('region', { name: 'Recovery Code' })).toBeTruthy();

    fireEvent.click(disableBtn);
    expect(api.updateSettings).not.toHaveBeenCalled();
    const dialog = await screen.findByRole('dialog', { name: 'Disable Safe Mode?' });
    expect(dialog.textContent).toContain('will not be deleted');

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
        sso_enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        decoupled: false,
      },
    });
    authApi.enableSafeMode.mockResolvedValue(baseCore);

    render(() => <SecurityCorePanel />);
    const enableBtn = await screen.findByRole('button', { name: 'Enable Safe Mode' });
    fireEvent.click(enableBtn);

    expect(screen.getByRole('region', { name: 'Enable Safe Mode' })).toBeTruthy();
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
        sso_enabled: true,
        proxy_mode: 'caddy',
        auth_provider: 'rauthy',
        decoupled: false,
      },
    };
    authApi.getCoreStatus.mockResolvedValue(offState);
    authApi.updateCoreModes.mockResolvedValue({
      ...offState,
      core_proxy: { ...offState.core_proxy, enabled: false, proxy_mode: 'builtin' },
    });

    render(() => <SecurityCorePanel />);
    const proxyRegion = await screen.findByRole('region', { name: 'Reverse Proxy' });
    const caddyRadio = within(proxyRegion).getByRole('radio', { name: /Default/ });
    const fallbackRadio = within(proxyRegion).getByRole('radio', { name: /Fallback/ });
    expect(caddyRadio.getAttribute('aria-checked')).toBe('true');
    expect(fallbackRadio.getAttribute('aria-checked')).toBe('false');
    expect(screen.queryByRole('button', { name: 'Disable Caddy' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Enable Caddy' })).toBeNull();

    fireEvent.click(fallbackRadio);
    expect(screen.getByRole('region', { name: 'Confirm proxy mode change' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Pause Caddy (keep container)' }));
    await waitFor(() => {
      expect(authApi.updateCoreModes).toHaveBeenCalledWith({
        proxy_mode: 'builtin',
        previous_proxy_action: 'stop',
      });
    });
  });

  it('redirects to HTTP when switching to Fallback from HTTPS drops the connection', async () => {
    vi.useFakeTimers();
    const assign = vi.fn();
    vi.stubGlobal('location', {
      protocol: 'https:',
      hostname: 'homestead.local',
      port: '',
      pathname: '/settings/security',
      search: '',
      assign,
    });
    try {
      const offState = {
        ...baseCore,
        safe_mode: false,
        core_proxy: {
          enabled: true,
          sso_enabled: true,
          proxy_mode: 'caddy',
          auth_provider: 'rauthy',
          decoupled: false,
        },
      };
      authApi.getCoreStatus.mockResolvedValue(offState);
      authApi.updateCoreModes.mockRejectedValue(new TypeError('Failed to fetch'));

      render(() => <SecurityCorePanel />);
      const fallbackRadio = await screen.findByRole('radio', { name: /Fallback/ });
      fireEvent.click(fallbackRadio);
      fireEvent.click(screen.getByRole('button', { name: 'Pause Caddy (keep container)' }));

      await vi.advanceTimersByTimeAsync(1500);
      expect(assign).toHaveBeenCalledWith('http://homestead.local/settings/security');
    } finally {
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });

  it('does not redirect when switching to Fallback returns an API error', async () => {
    const assign = vi.fn();
    vi.stubGlobal('location', {
      protocol: 'https:',
      hostname: 'homestead.local',
      port: '',
      pathname: '/settings/security',
      search: '',
      assign,
    });
    try {
      const offState = {
        ...baseCore,
        safe_mode: false,
        core_proxy: {
          enabled: true,
          sso_enabled: true,
          proxy_mode: 'caddy',
          auth_provider: 'rauthy',
          decoupled: false,
        },
      };
      authApi.getCoreStatus.mockResolvedValue(offState);
      authApi.updateCoreModes.mockRejectedValue(
        new api.HomesteadApiError('BadGateway', 'stop failed'),
      );

      render(() => <SecurityCorePanel />);
      const fallbackRadio = await screen.findByRole('radio', { name: /Fallback/ });
      fireEvent.click(fallbackRadio);
      fireEvent.click(screen.getByRole('button', { name: 'Pause Caddy (keep container)' }));

      expect((await screen.findByRole('alert')).textContent).toContain('stop failed');
      expect(assign).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('shows HTTP handoff link when switching to Self-Managed from HTTPS drops the connection', async () => {
    vi.stubGlobal('location', {
      protocol: 'https:',
      hostname: 'homestead.local',
      port: '',
      pathname: '/settings/security',
      search: '',
      assign: vi.fn(),
    });
    try {
      const offState = {
        ...baseCore,
        safe_mode: false,
        core_proxy: {
          enabled: true,
          sso_enabled: true,
          proxy_mode: 'caddy',
          auth_provider: 'rauthy',
          decoupled: false,
        },
      };
      authApi.getCoreStatus.mockResolvedValue(offState);
      authApi.updateCoreModes.mockRejectedValue(new TypeError('Failed to fetch'));

      render(() => <SecurityCorePanel />);
      const proxyRegion = await screen.findByRole('region', { name: 'Reverse Proxy' });
      const externalRadio = within(proxyRegion).getByRole('radio', { name: /Self-Managed/ });
      fireEvent.click(externalRadio);
      fireEvent.click(screen.getByRole('button', { name: 'Pause Caddy (keep container)' }));

      const link = await screen.findByRole('link', {
        name: 'http://homestead.local/settings/security',
      });
      expect(link.getAttribute('href')).toBe('http://homestead.local/settings/security');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('prompts Pause/Delete when switching Household SSO off Rauthy and regenerates recovery code', async () => {
    const offState = {
      ...baseCore,
      safe_mode: false,
      core_proxy: {
        enabled: true,
        sso_enabled: true,
        proxy_mode: 'caddy',
        auth_provider: 'rauthy',
        decoupled: false,
      },
    };
    authApi.getCoreStatus.mockResolvedValue(offState);
    authApi.updateCoreModes.mockResolvedValue({
      ...offState,
      core_proxy: { ...offState.core_proxy, sso_enabled: false, auth_provider: 'none' },
    });
    authApi.regenerateRecoveryCode.mockResolvedValue('ABCD-EFGH-JKLM-NPQR');

    render(() => <SecurityCorePanel />);
    const offRadio = await screen.findByRole('radio', { name: /Off/ });
    fireEvent.click(offRadio);
    expect(screen.getByRole('region', { name: 'Confirm SSO mode change' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Pause Rauthy (keep container)' }));
    await waitFor(() => {
      expect(authApi.updateCoreModes).toHaveBeenCalledWith({
        auth_provider: 'none',
        previous_auth_action: 'stop',
      });
    });

    // Verify recovery modal flow when SSO is active.
    cleanup();
    authApi.getCoreStatus.mockResolvedValue(offState);
    render(() => <SecurityCorePanel />);
    const regenButton = await screen.findByRole('button', { name: 'Regenerate' });
    fireEvent.click(regenButton);
    const modal = await screen.findByRole('dialog', { name: 'New recovery code' });
    expect(modal.textContent).toContain('ABCD-EFGH-JKLM-NPQR');
    expect(modal.textContent).toContain('once');
    expect(modal.textContent).toContain('invalidated');
    const doneBtn = within(modal).getByRole('button', { name: 'Done' }) as HTMLButtonElement;
    expect(doneBtn.disabled).toBe(true);
    fireEvent.click(
      within(modal).getByRole('checkbox', { name: /I have saved this recovery code/ }),
    );
    expect(doneBtn.disabled).toBe(false);
    fireEvent.click(doneBtn);
    expect(screen.queryByRole('dialog', { name: 'New recovery code' })).toBeNull();
  });
});
