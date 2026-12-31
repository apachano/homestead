import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);

import { ThemeProvider } from '@/context/ThemeContext';
import type { SettingsResponse } from '@/types/settingsTypes';
import { SettingsPage } from './SettingsPage';

const baseSettings: SettingsResponse = {
  server_name: 'homestead',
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
    hostnames: ['homestead.local'],
    api_addr: '127.0.0.1:8080',
    proxy_addr: ':80',
    admin_interfaces: [],
    admin_subnets: ['192.168.1.0/24'],
    log_level: 'info',
    updates_enabled: true,
    updater_available: true,
    docker_reachable: true,
  },
};

describe('SettingsPage', () => {
  beforeEach(() => {
    window.localStorage.clear();
    api.getSettings.mockResolvedValue(baseSettings);
    api.updateSettings.mockResolvedValue(baseSettings);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('loads categorized settings and shows hostname inside Network & Access', async () => {
    render(() => (
      <ThemeProvider>
        <SettingsPage
          onSaved={vi.fn()}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => false}
        />
      </ThemeProvider>
    ));

    // Defaults to Theme rather than putting Server Name at the top.
    expect(await screen.findByRole('radio', { name: /Dark/ })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Server Name' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Network & Access' }));
    expect(screen.getByText('192.168.1.0/24')).toBeTruthy();
    expect(screen.getByText('127.0.0.1:8080')).toBeTruthy();
    expect(screen.getByDisplayValue('homestead')).toBeTruthy();
    expect(screen.getAllByText('homestead.local').length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole('button', { name: 'System Info' }));
    expect(screen.getByText('v0.2.0')).toBeTruthy();
    expect(screen.getByText('abc1234')).toBeTruthy();
  });

  it('locks server hostname while Safe Mode is enabled', async () => {
    render(() => (
      <ThemeProvider>
        <SettingsPage
          safeMode={() => true}
          onSaved={vi.fn()}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => false}
        />
      </ThemeProvider>
    ));

    await screen.findByRole('radio', { name: /Dark/ });
    fireEvent.click(screen.getByRole('button', { name: 'Network & Access' }));
    const input = screen.getByLabelText('Server hostname') as HTMLInputElement;
    expect(input.disabled).toBe(true);
    expect(screen.getByText(/Turn off Safe Mode in Security & Core/)).toBeTruthy();
  });

  it('requires confirmation with SSO callback URLs (including local_suffix) when renaming server with SSO active', async () => {
    const suffixed: SettingsResponse = {
      ...baseSettings,
      runtime: { ...baseSettings.runtime, local_suffix: '-dev' },
    };
    api.getSettings.mockResolvedValue(suffixed);
    const renamed: SettingsResponse = { ...suffixed, server_name: 'cosmos' };
    api.updateSettings.mockResolvedValue(renamed);
    const onSaved = vi.fn();

    render(() => (
      <ThemeProvider>
        <SettingsPage
          safeMode={() => false}
          authProvider={() => 'rauthy'}
          ssoAdminURL={() => 'https://rauthy-dev.local/auth/v1/admin'}
          onSaved={onSaved}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => false}
        />
      </ThemeProvider>
    ));

    await screen.findByRole('radio', { name: /Dark/ });
    fireEvent.click(screen.getByRole('button', { name: 'Network & Access' }));
    const input = screen.getByLabelText('Server hostname');
    fireEvent.input(input, { target: { value: 'cosmos' } });
    expect(screen.getByText('Careful — you have unsaved changes!')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));

    expect(api.updateSettings).not.toHaveBeenCalled();
    expect(screen.getByText(/Renaming this server changes its URL/)).toBeTruthy();
    expect(screen.getByText(/SSO is active/)).toBeTruthy();
    expect(screen.getByText('https://cosmos-dev.local/api/auth/oidc/callback')).toBeTruthy();
    expect(screen.getByText('https://cosmos-dev.local/')).toBeTruthy();
    expect(screen.getByText('https://cosmos-dev.local')).toBeTruthy();
    expect(screen.getByRole('link', { name: /Open SSO admin UI/ }).getAttribute('href')).toBe(
      'https://rauthy-dev.local/auth/v1/admin',
    );
    expect(screen.getAllByText('cosmos-dev.local').length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole('button', { name: 'Confirm rename & save' }));
    await waitFor(() => {
      expect(api.updateSettings).toHaveBeenCalledWith({ server_name: 'cosmos' });
      expect(onSaved).toHaveBeenCalledWith(renamed);
    });
  });

  it('separates Theme and Updates categories and keeps unsaved changes across tabs', async () => {
    const updated: SettingsResponse = {
      ...baseSettings,
      settings: {
        manager_update_check_interval: '2d',
        container_update_check_interval: 'off',
        show_update_banners: false,
        default_theme: 'light',
      },
    };
    api.updateSettings.mockResolvedValue(updated);

    render(() => (
      <ThemeProvider>
        <SettingsPage
          onSaved={vi.fn()}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => true}
        />
      </ThemeProvider>
    ));

    await screen.findByRole('radio', { name: /Light/ });
    fireEvent.click(screen.getByRole('radio', { name: /Light/ }));
    expect(screen.getByText('Careful — you have unsaved changes!')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Updates' }));
    expect(screen.getByRole('switch', { name: 'Show update notification banners' })).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Manager update check interval'), {
      target: { value: 'custom' },
    });
    fireEvent.input(screen.getByLabelText('Custom manager update check interval'), {
      target: { value: '2d' },
    });
    fireEvent.change(screen.getByLabelText('Container image check interval'), {
      target: { value: 'off' },
    });
    fireEvent.click(screen.getByRole('switch', { name: 'Show update notification banners' }));

    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));
    await waitFor(() => {
      expect(api.updateSettings).toHaveBeenCalledWith({
        manager_update_check_interval: '2d',
        container_update_check_interval: 'off',
        show_update_banners: false,
        default_theme: 'light',
      });
    });
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(window.localStorage.getItem('homestead.theme')).toBe('light');
  });

  it('surfaces inline validation errors for out-of-range custom intervals', async () => {
    render(() => (
      <ThemeProvider>
        <SettingsPage
          onSaved={vi.fn()}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => false}
        />
      </ThemeProvider>
    ));

    await screen.findByRole('radio', { name: /Dark/ });
    fireEvent.click(screen.getByRole('button', { name: 'Updates' }));
    fireEvent.change(screen.getByLabelText('Manager update check interval'), {
      target: { value: 'custom' },
    });
    fireEvent.input(screen.getByLabelText('Custom manager update check interval'), {
      target: { value: '5m' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));

    expect(api.updateSettings).not.toHaveBeenCalled();
    expect(screen.getAllByRole('alert').some((el) => el.textContent?.includes('15m and 30d'))).toBe(
      true,
    );
  });
});
