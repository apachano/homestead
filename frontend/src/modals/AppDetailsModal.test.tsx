import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { AppStack } from '@/types/appTypes';
import type { ContainerTelemetry } from '@/types/containerTypes';
import { AppDetailsModal, type DetailsTab } from './AppDetailsModal';

vi.mock('@/services/apiClient', () => ({
  getAppCompose: vi.fn().mockResolvedValue({
    compose: 'services:\n  web:\n    image: nginx:alpine\n',
    source: 'custom',
    writable: true,
    read_only_reason: '',
  }),
  getImportCompose: vi.fn().mockResolvedValue({
    compose: 'services:\n  web:\n    image: nginx:alpine\n',
    source: 'import',
    writable: false,
    read_only_reason: 'Read-only import',
  }),
  getContainerCompose: vi.fn().mockResolvedValue({
    compose: 'services:\n  caddy:\n    image: caddy:2.10-alpine\n',
    source: 'system',
    writable: false,
    read_only_reason: 'System container — read-only view of the managed docker-compose.yml.',
  }),
  getContainerDetails: vi.fn().mockResolvedValue({
    id: 'sys-caddy-1234',
    name: 'homestead-caddy',
    image: 'caddy:2.10-alpine',
    status: 'running',
    project_name: 'core',
    service_name: 'caddy',
    working_dir: '/data/core',
    compose_files: ['/data/core/docker-compose.yml'],
    ports: [],
    restart_policy: 'unless-stopped',
    can_import: false,
    can_delete: false,
    delete_disabled_reason: 'Protected by Safe Mode',
  }),
  getAppLogs: vi.fn().mockResolvedValue({ logs: '', truncated: false }),
  getContainerLogs: vi.fn().mockResolvedValue({ logs: '', truncated: false }),
  updateAppCompose: vi.fn().mockResolvedValue(undefined),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const baseApp: AppStack = {
  app_name: 'nginx-demo',
  domain: 'nginx-demo',
  port: 8082,
  status: 'running',
  last_error: '',
  operation_in_progress: false,
  source: 'marketplace',
  origin: 'marketplace',
  restart_policy: 'unless-stopped',
};

const baseContainer: ContainerTelemetry = {
  id: 'ea11d32494af',
  name: 'homestead-nginx-demo-web-1',
  image: 'nginx:alpine',
  app_name: 'nginx-demo',
  project_name: 'homestead-nginx-demo',
  origin: 'homestead',
  status: 'running',
  can_import: false,
  cpu_percent: 0,
  memory_bytes: 0,
  network_rx_bytes: 0,
  network_tx_bytes: 0,
};

const systemContainer: ContainerTelemetry = {
  id: 'sys-caddy-1234',
  name: 'homestead-caddy',
  image: 'caddy:2.10-alpine',
  app_name: '',
  project_name: 'core',
  origin: 'homestead',
  status: 'running',
  can_import: false,
  cpu_percent: 0,
  memory_bytes: 0,
  network_rx_bytes: 0,
  network_tx_bytes: 0,
};

const foreignContainer: ContainerTelemetry = {
  id: 'for-12345678',
  name: 'frigate',
  image: 'ghcr.io/blakeblackshear/frigate:stable',
  app_name: '',
  project_name: 'frigate',
  origin: 'foreign',
  status: 'running',
  can_import: true,
  cpu_percent: 0,
  memory_bytes: 0,
  network_rx_bytes: 0,
  network_tx_bytes: 0,
};

function noop(): void {
  // intentional no-op for test callbacks
}

describe('AppDetailsModal', () => {
  it('separates Details (containers + actions) from Configuration for Marketplace apps', () => {
    render(() => (
      <AppDetailsModal
        app={() => baseApp}
        status={() => 'running'}
        containers={() => [baseContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => false}
        onClose={noop}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'nginx-demo' });
    expect(within(dialog).getByRole('tab', { name: 'Details' })).toBeTruthy();
    expect(within(dialog).getByRole('tab', { name: 'Configuration' })).toBeTruthy();
    expect(within(dialog).getByRole('tab', { name: 'Compose' })).toBeTruthy();
    expect(within(dialog).getByRole('tab', { name: 'Logs' })).toBeTruthy();

    // Details tab shows containers & actions only (not config fields)
    expect(within(dialog).getByText('Containers (1)')).toBeTruthy();
    expect(within(dialog).getByText('App actions')).toBeTruthy();
    expect(within(dialog).queryByRole('textbox', { name: 'Local address' })).toBeNull();

    // Configuration tab shows configuration fields only (not containers or app actions)
    fireEvent.click(within(dialog).getByRole('tab', { name: 'Configuration' }));
    expect(within(dialog).getByRole('textbox', { name: 'Local address' })).toBeTruthy();
    expect(within(dialog).getByText(/Restart policy:/)).toBeTruthy();
    expect(within(dialog).queryByText('Containers (1)')).toBeNull();
    expect(within(dialog).queryByText('App actions')).toBeNull();
  });

  it('hides Compose tab when Safe Mode is on and falls back to Details if deep-linked', () => {
    const onTabChange = vi.fn();
    render(() => (
      <AppDetailsModal
        app={() => ({ ...baseApp, source: 'custom', origin: 'deploy' })}
        initialTab="compose"
        onTabChange={onTabChange}
        status={() => 'running'}
        containers={() => [baseContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => true}
        onClose={noop}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'nginx-demo' });
    expect(within(dialog).queryByRole('tab', { name: 'Compose' })).toBeNull();
    expect(within(dialog).getByRole('tab', { name: 'Details' }).getAttribute('aria-selected')).toBe(
      'true',
    );
    expect(onTabChange).toHaveBeenCalledWith('details');
  });

  it('shows Details, read-only Compose, and Logs for System apps when Safe Mode is off (no Configuration)', async () => {
    render(() => (
      <AppDetailsModal
        container={() => systemContainer}
        containers={() => [systemContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => false}
        onClose={noop}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'homestead-caddy' });
    expect(within(dialog).getByRole('tab', { name: 'Details' })).toBeTruthy();
    expect(within(dialog).queryByRole('tab', { name: 'Configuration' })).toBeNull();
    expect(within(dialog).getByRole('tab', { name: 'Compose' })).toBeTruthy();
    expect(within(dialog).getByRole('tab', { name: 'Logs' })).toBeTruthy();

    fireEvent.click(within(dialog).getByRole('tab', { name: 'Compose' }));
    const editor = (await within(dialog).findByRole('textbox', {
      name: 'docker-compose.yml',
    })) as HTMLTextAreaElement;
    expect(editor.readOnly).toBe(true);
    expect(editor.value).toContain('caddy:2.10-alpine');
  });

  it('hides Configuration for Foreign containers and supports Escape, close button, and backdrop dismissal', () => {
    const onClose = vi.fn();
    render(() => (
      <AppDetailsModal
        container={() => foreignContainer}
        containers={() => [foreignContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => false}
        onClose={onClose}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'frigate' });
    expect(within(dialog).getAllByText('Foreign').length).toBeGreaterThanOrEqual(1);
    expect(within(dialog).queryByRole('tab', { name: 'Configuration' })).toBeNull();
    expect(within(dialog).getByRole('tab', { name: 'Compose' })).toBeTruthy();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(2);

    const backdrop = dialog.parentElement;
    if (backdrop) fireEvent.click(backdrop);
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it('shows multi-container Foreign compose groups as collapsed expandable rows with pinned App actions', async () => {
    const trio: ContainerTelemetry[] = [
      { ...foreignContainer, id: 'trio-1', name: 'trio-web', project_name: 'uat-trio' },
      { ...foreignContainer, id: 'trio-2', name: 'trio-worker', project_name: 'uat-trio' },
      { ...foreignContainer, id: 'trio-3', name: 'trio-cache', project_name: 'uat-trio' },
    ];
    render(() => (
      <AppDetailsModal
        container={() => trio[0] as ContainerTelemetry}
        containers={() => trio}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => false}
        onClose={noop}
        onDelete={noop}
        onDeleteContainer={noop}
        onImportContainer={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'uat-trio' });
    expect(within(dialog).getByText('Containers (3)')).toBeTruthy();
    const webToggle = within(dialog).getByRole('button', { name: /trio-web/, expanded: false });
    expect(webToggle.getAttribute('aria-expanded')).toBe('false');
    expect(within(dialog).queryByText('Compose file(s)')).toBeNull();

    // Expand one row to reveal its inspection details
    fireEvent.click(webToggle);
    expect(webToggle.getAttribute('aria-expanded')).toBe('true');
    expect(await within(dialog).findByText('/data/core/docker-compose.yml')).toBeTruthy();

    // Glued App actions footer shows Import + per-container Delete buttons
    const footer = within(dialog).getByRole('contentinfo', { name: 'App actions' });
    expect(within(footer).getByRole('button', { name: 'Import trio-web' })).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Delete trio-worker' })).toBeTruthy();
  });

  it('disables Restart on core caddy/rauthy containers while Safe Mode is on', () => {
    render(() => (
      <AppDetailsModal
        container={() => systemContainer}
        containers={() => [systemContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => true}
        onClose={noop}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'homestead-caddy' });
    const restartBtn = within(dialog).getByRole('button', {
      name: 'Restart homestead-caddy',
    }) as HTMLButtonElement;
    expect(restartBtn.disabled).toBe(true);
    expect(restartBtn.getAttribute('title')).toContain('Safe Mode');
  });

  it('switches the visible tab when initialTab changes for the same open modal', async () => {
    const [tab, setTab] = createSignal<DetailsTab>('details');
    render(() => (
      <AppDetailsModal
        app={() => baseApp}
        initialTab={tab()}
        status={() => 'running'}
        containers={() => [baseContainer]}
        pendingContainers={() => ({})}
        dockerReachable={() => true}
        busy={() => false}
        safeMode={() => false}
        onClose={noop}
        onDelete={noop}
        onComposeApplied={noop}
        onStartContainer={noop}
        onStopContainer={noop}
        onRestartContainer={noop}
      />
    ));

    const dialog = screen.getByRole('dialog', { name: 'nginx-demo' });
    expect(within(dialog).getByRole('tab', { name: 'Details' }).getAttribute('aria-selected')).toBe(
      'true',
    );
    setTab('configuration');
    expect(
      (await within(dialog).findByRole('tab', { name: 'Configuration' })).getAttribute(
        'aria-selected',
      ),
    ).toBe('true');
    expect(within(dialog).getByRole('textbox', { name: 'Local address' })).toBeTruthy();
  });
});
