import { describe, expect, it } from 'vitest';

import type { ContainerTelemetry } from '@/types/containerTypes';
import { deriveImportedStatus } from './containerStatus';

function makeContainer(overrides: Partial<ContainerTelemetry>): ContainerTelemetry {
  return {
    id: 'a1b2c3d4e5f6',
    name: 'worker',
    app_name: '',
    project_name: 'pantry',
    origin: 'homestead',
    status: 'running',
    can_import: false,
    cpu_percent: 0,
    memory_bytes: 0,
    network_rx_bytes: 0,
    network_tx_bytes: 0,
    ...overrides,
  };
}

describe('deriveImportedStatus', () => {
  it('returns running when all containers are running', () => {
    expect(deriveImportedStatus([makeContainer({ id: '1' }), makeContainer({ id: '2' })], {})).toBe(
      'running',
    );
  });

  it('returns stopped when no containers are running', () => {
    expect(deriveImportedStatus([makeContainer({ status: 'exited' })], {})).toBe('stopped');
  });

  it('returns partial when containers have mixed states', () => {
    expect(
      deriveImportedStatus(
        [
          makeContainer({ id: '1', status: 'running' }),
          makeContainer({ id: '2', status: 'exited' }),
        ],
        {},
      ),
    ).toBe('partial');
  });

  it('returns updating when any container is updating', () => {
    expect(
      deriveImportedStatus(
        [
          makeContainer({ id: '1', status: 'running', update_in_progress: true }),
          makeContainer({ id: '2', status: 'exited' }),
        ],
        {},
      ),
    ).toBe('updating');
    expect(deriveImportedStatus([makeContainer({ id: '1' })], { '1': 'updating' })).toBe(
      'updating',
    );
  });

  it('returns unknown when project has no containers', () => {
    expect(deriveImportedStatus([], {})).toBe('unknown');
  });
});
