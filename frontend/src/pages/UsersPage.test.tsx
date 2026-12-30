import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const authApi = vi.hoisted(() => ({
  getCoreStatus: vi.fn(),
}));

vi.mock('@/services/authClient', () => authApi);

import { UsersPage } from './UsersPage';

describe('UsersPage', () => {
  beforeEach(() => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: true,
      core_proxy: {
        enabled: true,
        sso_enabled: true,
        proxy_mode: 'caddy',
        auth_provider: 'rauthy',
        decoupled: false,
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('renders Rauthy Admin and Account launcher links when Rauthy is active', async () => {
    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);
    const adminLink = await screen.findByRole('link', { name: /Open Rauthy Admin UI/ });
    const accountLink = screen.getByRole('link', { name: /Account & Passkeys/ });
    expect(adminLink.getAttribute('href')).toBe('https://cosmos.local/auth/v1/admin');
    expect(accountLink.getAttribute('href')).toBe('https://cosmos.local/auth/v1/account');
  });

  it('omits javascript: portal URLs in external SSO mode', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: {
        enabled: false,
        sso_enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        decoupled: false,
        external_sso: { admin_portal_url: 'javascript:alert(1)' },
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });

    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);
    await screen.findByText('Users are managed externally');
    expect(screen.queryByRole('link', { name: /Open external admin portal/ })).toBeNull();
  });

  it('renders safe https portal URL in external SSO mode', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: {
        enabled: false,
        sso_enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        decoupled: false,
        external_sso: { admin_portal_url: 'https://sso.example.com/admin' },
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });

    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);
    const link = await screen.findByRole('link', { name: /Open external admin portal/ });
    expect(link.getAttribute('href')).toBe('https://sso.example.com/admin');
  });
});
