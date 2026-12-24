import { describe, expect, it } from 'vitest';

import { isContainerTelemetry } from './containerTypes';

const validContainer = {
  id: 'a1b2c3d4e5f6',
  name: 'outside-web',
  app_name: '',
  project_name: 'outside',
  origin: 'foreign',
  status: 'running',
  can_import: true,
  cpu_percent: 0,
  memory_bytes: 0,
  network_rx_bytes: 0,
  network_tx_bytes: 0,
};

describe('isContainerTelemetry', () => {
  it('accepts a valid container payload', () => {
    expect(isContainerTelemetry(validContainer)).toBe(true);
  });

  it.each([
    ['id', 12],
    ['name', null],
    ['image', 42],
    ['app_name', false],
    ['project_name', 10],
    ['origin', 'unknown'],
    ['status', 'healthy'],
    ['can_import', 'true'],
    ['can_delete', 'yes'],
    ['delete_disabled_reason', 99],
    ['cpu_percent', Number.NaN],
    ['memory_bytes', '1024'],
    ['network_rx_bytes', Number.POSITIVE_INFINITY],
    ['network_tx_bytes', null],
  ])('rejects an invalid %s field', (field, value) => {
    expect(isContainerTelemetry({ ...validContainer, [field]: value })).toBe(false);
  });
});
