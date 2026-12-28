import { describe, expect, it } from 'vitest';

import { isUpdateProgressEvent } from './updateTypes';

describe('isUpdateProgressEvent', () => {
  it('accepts valid progress events with and without version', () => {
    expect(
      isUpdateProgressEvent({
        stage: 'backing_up',
        message: 'Backing up state',
        version: '0.2.0',
        timestamp: '2026-12-23T21:00:00Z',
      }),
    ).toBe(true);

    expect(
      isUpdateProgressEvent({
        stage: 'succeeded',
        message: 'Done',
        timestamp: '2026-12-23T21:01:00Z',
      }),
    ).toBe(true);
  });

  it('rejects invalid payloads for each required or optional field', () => {
    expect(isUpdateProgressEvent(null)).toBe(false);
    expect(
      isUpdateProgressEvent({
        stage: 'unknown',
        message: 'msg',
        timestamp: '2026-12-23T21:00:00Z',
      }),
    ).toBe(false);
    expect(
      isUpdateProgressEvent({ stage: 'checking', message: 123, timestamp: '2026-12-23T21:00:00Z' }),
    ).toBe(false);
    expect(
      isUpdateProgressEvent({
        stage: 'checking',
        message: 'msg',
        version: 2,
        timestamp: '2026-12-23T21:00:00Z',
      }),
    ).toBe(false);
    expect(isUpdateProgressEvent({ stage: 'checking', message: 'msg' })).toBe(false);
  });
});
