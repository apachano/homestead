import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { UpdateStatus } from '@/types/updateTypes';
import { UpdateModal } from './UpdateModal';

const readyStatus: UpdateStatus = {
  current_version: '0.1.0',
  previous_version: '0.0.9',
  update_channel: 'stable',
  updates_enabled: true,
  updater_available: true,
  in_progress: false,
  active_operations: [],
  available_update: {
    version: '0.2.0',
    release_notes: 'Safer updates',
    released_at: '2026-12-23T21:00:00Z',
    download_size: 4096,
    channel: 'stable',
  },
};

describe('UpdateModal', () => {
  afterEach(() => cleanup());
  it('shows release notes and disables apply while apps are busy', () => {
    const busyStatus: UpdateStatus = { ...readyStatus, active_operations: ['media'] };
    render(() => (
      <UpdateModal
        status={() => busyStatus}
        onStatusChange={vi.fn()}
        onUpdated={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText(/Safer updates/)).toBeTruthy();
    expect(screen.getByText(/Waiting for active app operations/)).toBeTruthy();
    const applyButton = screen.getByRole('button', {
      name: 'Update to v0.2.0',
    }) as HTMLButtonElement;
    expect(applyButton.disabled).toBe(true);
    const rollbackButton = screen.getByRole('button', {
      name: 'Roll back to v0.0.9',
    }) as HTMLButtonElement;
    expect(rollbackButton.disabled).toBe(true);
  });

  it('enables update and rollback actions when idle and updater is installed', () => {
    render(() => (
      <UpdateModal
        status={() => readyStatus}
        onStatusChange={vi.fn()}
        onUpdated={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    const applyButton = screen.getByRole('button', {
      name: 'Update to v0.2.0',
    }) as HTMLButtonElement;
    const rollbackButton = screen.getByRole('button', {
      name: 'Roll back to v0.0.9',
    }) as HTMLButtonElement;
    expect(applyButton.disabled).toBe(false);
    expect(rollbackButton.disabled).toBe(false);
  });

  it('switches release channel via the dropdown and notifies parent', async () => {
    const betaStatus: UpdateStatus = {
      ...readyStatus,
      update_channel: 'beta',
      available_update: {
        version: '0.1.0-beta.1',
        release_notes: 'Safer updates',
        released_at: '2026-12-23T21:00:00Z',
        download_size: 4096,
        channel: 'beta',
      },
    };
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify(betaStatus), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    const onStatusChange = vi.fn();
    render(() => (
      <UpdateModal
        status={() => readyStatus}
        onStatusChange={onStatusChange}
        onUpdated={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    const select = screen.getByLabelText('Update channel') as HTMLSelectElement;
    expect(select.value).toBe('stable');
    await fireEvent.change(select, { target: { value: 'beta' } });

    await waitFor(() => {
      expect(onStatusChange).toHaveBeenCalledWith(betaStatus);
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/updates/channel',
      expect.objectContaining({
        method: 'PATCH',
        body: JSON.stringify({ channel: 'beta' }),
      }),
    );
    fetchMock.mockRestore();
  });

  it('uses an inline rollback confirmation instead of window.confirm', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm');
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify({ status: 'rolling_back' }), {
        status: 202,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    render(() => (
      <UpdateModal
        status={() => readyStatus}
        onStatusChange={vi.fn()}
        onUpdated={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    await fireEvent.click(screen.getByRole('button', { name: 'Roll back to v0.0.9' }));
    expect(confirmSpy).not.toHaveBeenCalled();
    expect(screen.getByText(/Running containers will not restart/)).toBeTruthy();

    await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('button', { name: 'Confirm rollback' })).toBeNull();

    await fireEvent.click(screen.getByRole('button', { name: 'Roll back to v0.0.9' }));
    await fireEvent.click(screen.getByRole('button', { name: 'Confirm rollback' }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/updates/rollback',
        expect.objectContaining({ method: 'POST' }),
      );
    });
    confirmSpy.mockRestore();
    fetchMock.mockRestore();
  });
});
