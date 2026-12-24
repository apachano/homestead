import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { UpdateStatus } from '@/types/updateTypes';
import { UpdateBanner } from './UpdateBanner';

const baseStatus: UpdateStatus = {
  current_version: '0.1.0',
  previous_version: '0.0.9',
  update_channel: 'stable',
  updates_enabled: true,
  updater_available: true,
  in_progress: false,
  active_operations: [],
  available_update: {
    version: '0.2.0',
    release_notes: 'Bug fixes',
    released_at: '2026-12-23T21:00:00Z',
    download_size: 123456,
    channel: 'stable',
  },
};

describe('UpdateBanner', () => {
  afterEach(() => cleanup());
  it('renders available update banner and triggers actions', () => {
    const onOpenModal = vi.fn();
    const onDismiss = vi.fn();
    render(() => (
      <UpdateBanner
        status={() => baseStatus}
        dismissedVersion={() => ''}
        onOpenModal={onOpenModal}
        onDismiss={onDismiss}
      />
    ));

    expect(screen.getByText('Homestead Manager v0.2.0 is available')).toBeTruthy();
    screen.getByText('View update').click();
    expect(onOpenModal).toHaveBeenCalledTimes(1);
    screen.getByText('Remind me later').click();
    expect(onDismiss).toHaveBeenCalledWith('0.2.0');
  });

  it('hides dismissed version but still shows automatic rollback alert', () => {
    const rolledBack: UpdateStatus = {
      ...baseStatus,
      last_result: {
        state: 'rolled_back',
        target_version: '0.2.0',
        active_version: '0.1.0',
        reason: 'health check timed out',
        finished_at: '2026-12-23T21:05:00Z',
      },
    };
    render(() => (
      <UpdateBanner
        status={() => rolledBack}
        dismissedVersion={() => '0.2.0'}
        onOpenModal={vi.fn()}
        onDismiss={vi.fn()}
      />
    ));

    expect(screen.queryByText('Homestead Manager v0.2.0 is available')).toBeNull();
    expect(screen.getByText('Update to v0.2.0 was rolled back')).toBeTruthy();
  });
});
