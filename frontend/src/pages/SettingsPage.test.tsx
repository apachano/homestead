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

  it('loads categorized settings and shows read-only host details in their own categories', async () => {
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

    expect(await screen.findByDisplayValue('homestead')).toBeTruthy();
    expect(screen.getByText('homestead.local')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Network & Access' }));
    expect(screen.getByText('192.168.1.0/24')).toBeTruthy();
    expect(screen.getByText('127.0.0.1:8080')).toBeTruthy();
    expect(screen.getByText('homestead.local')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Download Root CA Certificate' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'System Info' }));
    expect(screen.getByText('v0.2.0')).toBeTruthy();
    expect(screen.getByText('abc1234')).toBeTruthy();
  });

  it('requires inline confirmation showing old -> new URL when renaming server', async () => {
    const renamed: SettingsResponse = { ...baseSettings, server_name: 'cosmos' };
    api.updateSettings.mockResolvedValue(renamed);
    const onSaved = vi.fn();

    render(() => (
      <ThemeProvider>
        <SettingsPage
          onSaved={onSaved}
          onResetDismissedBanner={vi.fn()}
          onOpenUpdates={vi.fn()}
          hasDismissedBanner={() => false}
        />
      </ThemeProvider>
    ));

    const input = await screen.findByLabelText('Server name');
    fireEvent.input(input, { target: { value: 'cosmos' } });
    expect(screen.getByText('Careful — you have unsaved changes!')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }));

    expect(api.updateSettings).not.toHaveBeenCalled();
    expect(screen.getByText(/Renaming this server changes its URL/)).toBeTruthy();
    expect(screen.getAllByText('cosmos.local').length).toBeGreaterThanOrEqual(1);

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

    await screen.findByDisplayValue('homestead');

    fireEvent.click(screen.getByRole('button', { name: 'Theme' }));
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

    await screen.findByDisplayValue('homestead');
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
