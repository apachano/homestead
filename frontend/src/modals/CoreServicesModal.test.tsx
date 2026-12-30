import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { CoreServicesModal } from './CoreServicesModal';

describe('CoreServicesModal', () => {
  afterEach(() => {
    cleanup();
  });

  it('lists isolated core containers with role labels and navigates to Security & Core', () => {
    const onOpenSecurity = vi.fn();
    const onClose = vi.fn();
    render(() => (
      <CoreServicesModal
        containers={() => [
          {
            id: 'aaa111bbb222ccc333',
            name: 'homestead-docker-socket-proxy-1',
            image: 'tecnativa/docker-socket-proxy:v0.4.1',
            status: 'running',
            origin: 'homestead',
            project_name: 'homestead',
            app_name: '',
            can_import: false,
            cpu_percent: 0,
            memory_bytes: 0,
            network_rx_bytes: 0,
            network_tx_bytes: 0,
          },
          {
            id: 'ddd444eee555fff666',
            name: 'homestead-caddy',
            image: 'caddy:2.10-alpine',
            status: 'running',
            origin: 'homestead',
            project_name: 'core',
            app_name: '',
            can_import: false,
            cpu_percent: 0,
            memory_bytes: 0,
            network_rx_bytes: 0,
            network_tx_bytes: 0,
          },
        ]}
        onOpenSecurity={onOpenSecurity}
        onClose={onClose}
      />
    ));

    expect(screen.getByText('Core Services')).toBeTruthy();
    expect(screen.getByText('System · Docker API proxy')).toBeTruthy();
    expect(screen.getByText('Core Proxy · Local HTTPS')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Security & Core settings →' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onOpenSecurity).toHaveBeenCalledTimes(1);
  });
});
