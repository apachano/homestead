import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const authApi = vi.hoisted(() => ({
  getCoreStatus: vi.fn(),
  listAutheliaUsers: vi.fn(),
  saveAutheliaUser: vi.fn(),
  deleteAutheliaUser: vi.fn(),
}));

vi.mock('@/services/authClient', () => authApi);

import { UsersPage } from './UsersPage';

describe('UsersPage', () => {
  beforeEach(() => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: true,
      core_proxy: {
        enabled: true,
        authelia_enabled: true,
        proxy_mode: 'caddy',
        auth_provider: 'authelia',
        decoupled: false,
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });
    authApi.listAutheliaUsers.mockResolvedValue([
      {
        username: 'alice',
        display_name: 'Alice',
        email: 'alice@homestead.local',
        groups: ['homestead-managers', 'family'],
        disabled: false,
      },
    ]);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('lists Authelia users with manager badge and opens modal to add a user', async () => {
    authApi.saveAutheliaUser.mockResolvedValue({
      username: 'bob',
      display_name: 'Bob',
      email: 'bob@homestead.local',
      groups: ['family'],
      disabled: false,
    });

    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);

    expect(await screen.findByText('Alice')).toBeTruthy();
    expect(screen.getByText('Homestead Manager')).toBeTruthy();
    expect(screen.getByText('family')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '+ Add user' }));
    fireEvent.input(screen.getByLabelText('Username'), { target: { value: 'bob' } });
    fireEvent.input(screen.getByLabelText('Display name'), { target: { value: 'Bob' } });
    fireEvent.input(screen.getByLabelText('Email'), { target: { value: 'bob@homestead.local' } });
    fireEvent.input(screen.getByLabelText('Password (10+ characters)'), {
      target: { value: 'super-secure-password' },
    });

    // Click an existing group suggestion from Alice.
    fireEvent.click(screen.getByRole('button', { name: '+ family' }));
    // Add a new group via Enter.
    const groupInput = screen.getByLabelText('Additional groups (optional)');
    fireEvent.input(groupInput, { target: { value: 'media' } });
    fireEvent.keyDown(groupInput, { key: 'Enter' });
    // Reject invalid group names inline.
    fireEvent.input(groupInput, { target: { value: 'bad group!' } });
    fireEvent.keyDown(groupInput, { key: 'Enter' });
    expect(screen.getByRole('alert').textContent).toContain('lowercase letters');
    // Unconverted text left in the input is dropped when Save/Add user is clicked.
    fireEvent.input(groupInput, { target: { value: 'unconfirmed' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add user' }));

    await waitFor(() => {
      expect(authApi.saveAutheliaUser).toHaveBeenCalledWith({
        username: 'bob',
        display_name: 'Bob',
        email: 'bob@homestead.local',
        password: 'super-secure-password',
        groups: ['family', 'media'],
        disabled: false,
      });
    });
  });

  it('removes group chips and toggles manager access when adding homestead-managers', async () => {
    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Edit Alice' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove group family' }));
    expect(screen.queryByRole('button', { name: 'Remove group family' })).toBeNull();

    const managerToggle = screen.getByRole('checkbox', {
      name: 'Homestead Manager access',
    }) as HTMLInputElement;
    fireEvent.click(managerToggle);
    expect(managerToggle.checked).toBe(false);

    const groupInput = screen.getByLabelText('Additional groups (optional)');
    fireEvent.input(groupInput, { target: { value: 'homestead-managers' } });
    fireEvent.keyDown(groupInput, { key: 'Enter' });
    expect(managerToggle.checked).toBe(true);
    expect(screen.queryByRole('button', { name: 'Remove group homestead-managers' })).toBeNull();
  });

  it('shows external admin portal link when auth_provider is external', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: {
        enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        external_sso: { admin_portal_url: 'https://auth.example.com/if/admin/' },
        decoupled: false,
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });

    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);

    const link = await screen.findByRole('link', { name: 'Open external admin portal ↗' });
    expect(link.getAttribute('href')).toBe('https://auth.example.com/if/admin/');
  });

  it('omits non-HTTP(S) external admin portal URLs', async () => {
    authApi.getCoreStatus.mockResolvedValue({
      safe_mode: false,
      core_proxy: {
        enabled: false,
        proxy_mode: 'external',
        auth_provider: 'external',
        external_sso: { admin_portal_url: 'javascript:alert(1)' },
        decoupled: false,
      },
      auth: { initialized: true, require_auth: true },
      drift_detected: false,
    });

    render(() => <UsersPage serverName={() => 'cosmos'} onOpenSecurity={vi.fn()} />);

    await screen.findByText('Users are managed externally');
    expect(screen.queryByRole('link', { name: 'Open external admin portal ↗' })).toBeNull();
  });
});
