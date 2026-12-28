import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  getAppLogs: vi.fn(),
  getContainerLogs: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);

import type { ContainerTelemetry } from '@/types/containerTypes';
import { AppLogsPanel } from './AppLogsPanel';

const sampleContainers: ContainerTelemetry[] = [
  {
    id: 'aaa111222333',
    name: 'stack-worker-a-1',
    app_name: 'stack',
    project_name: 'homestead-stack',
    origin: 'homestead',
    status: 'running',
    can_import: false,
    cpu_percent: 0,
    memory_bytes: 0,
    network_rx_bytes: 0,
    network_tx_bytes: 0,
  },
  {
    id: 'bbb444555666',
    name: 'stack-worker-b-1',
    app_name: 'stack',
    project_name: 'homestead-stack',
    origin: 'homestead',
    status: 'running',
    can_import: false,
    cpu_percent: 0,
    memory_bytes: 0,
    network_rx_bytes: 0,
    network_tx_bytes: 0,
  },
];

describe('AppLogsPanel', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('filters between all containers and a single container, and toggles timestamps', async () => {
    api.getAppLogs.mockResolvedValue({ logs: 'combined logs', truncated: false });
    api.getContainerLogs.mockResolvedValue({ logs: 'worker-b logs', truncated: true });

    render(() => <AppLogsPanel appName="stack" containers={() => sampleContainers} />);

    expect(await screen.findByText('combined logs')).toBeTruthy();
    expect(api.getAppLogs).toHaveBeenCalledWith('stack', expect.any(AbortSignal), false);

    fireEvent.change(screen.getByRole('combobox', { name: 'Log source' }), {
      target: { value: 'bbb444555666' },
    });
    expect(await screen.findByText('worker-b logs')).toBeTruthy();
    expect(screen.getByText(/reached the 1 MiB limit/)).toBeTruthy();
    expect(api.getContainerLogs).toHaveBeenCalledWith(
      'bbb444555666',
      expect.any(AbortSignal),
      false,
    );

    fireEvent.click(screen.getByRole('checkbox', { name: 'Show timestamps' }));
    await waitFor(() => {
      expect(api.getContainerLogs).toHaveBeenCalledWith(
        'bbb444555666',
        expect.any(AbortSignal),
        true,
      );
    });
  });

  it('defaults imported apps to the first container when appName is absent', async () => {
    api.getContainerLogs.mockResolvedValue({ logs: 'imported worker logs', truncated: false });

    render(() => <AppLogsPanel containers={() => sampleContainers} />);

    expect(await screen.findByText('imported worker logs')).toBeTruthy();
    expect(api.getAppLogs).not.toHaveBeenCalled();
    expect(api.getContainerLogs).toHaveBeenCalledWith(
      'aaa111222333',
      expect.any(AbortSignal),
      false,
    );
    expect(screen.queryByRole('option', { name: 'All containers' })).toBeNull();
  });
});
