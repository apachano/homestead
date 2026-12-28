import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  getAppCompose: vi.fn(),
  getContainerCompose: vi.fn(),
  getImportCompose: vi.fn(),
  updateAppCompose: vi.fn(),
}));

vi.mock('@/services/apiClient', () => api);

import { AppComposePanel } from './AppComposePanel';

describe('AppComposePanel', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('renders Marketplace Compose read-only with explanation and hides Save & Apply', async () => {
    api.getAppCompose.mockResolvedValue({
      compose: 'services:\n  web:\n    image: nginx:alpine\n',
      source: 'marketplace',
      writable: false,
      read_only_reason: 'Managed by Marketplace — detach to customize',
    });

    render(() => (
      <AppComposePanel
        kind="managed"
        identifier="nginx-demo"
        busy={() => false}
        onApplied={vi.fn()}
      />
    ));

    expect(await screen.findByText('Managed by Marketplace — detach to customize')).toBeTruthy();
    const editor = screen.getByRole('textbox', {
      name: 'docker-compose.yml',
    }) as HTMLTextAreaElement;
    expect(editor.readOnly).toBe(true);
    expect(screen.queryByRole('button', { name: 'Save & Apply' })).toBeNull();
  });

  it('shows policy validation errors inline when Save & Apply fails', async () => {
    api.getAppCompose.mockResolvedValue({
      compose: 'services:\n  web:\n    image: nginx:alpine\n',
      source: 'custom',
      writable: true,
    });
    api.updateAppCompose.mockRejectedValue(new Error('service "web" key "privileged" is denied'));

    render(() => (
      <AppComposePanel kind="managed" identifier="custom" busy={() => false} onApplied={vi.fn()} />
    ));

    const editor = await screen.findByRole('textbox', { name: 'docker-compose.yml' });
    fireEvent.input(editor, { target: { value: 'services:\n  web:\n    privileged: true\n' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Apply' }));

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain(
        'service "web" key "privileged" is denied',
      );
    });
  });

  it('loads stored Compose copy read-only for imported apps', async () => {
    api.getImportCompose.mockResolvedValue({
      compose: 'services:\n  db:\n    image: postgres:16\n',
      source: 'imported',
      writable: false,
      read_only_reason: 'Imported project — edit the original file on disk',
    });

    render(() => (
      <AppComposePanel kind="imported" identifier="pantry" busy={() => false} onApplied={vi.fn()} />
    ));

    expect(
      await screen.findByText('Imported project — edit the original file on disk'),
    ).toBeTruthy();
    expect(api.getImportCompose).toHaveBeenCalledWith('pantry', expect.any(AbortSignal));
  });

  it('keeps draft separate from loaded compose and reloads after async apply completes', async () => {
    const [busy, setBusy] = createSignal(false);
    api.getAppCompose
      .mockResolvedValueOnce({
        compose: 'services:\n  web:\n    image: nginx:1.25\n',
        source: 'custom',
        writable: true,
      })
      .mockResolvedValueOnce({
        compose: 'services:\n  web:\n    image: nginx:1.25\n',
        source: 'custom',
        writable: true,
      });
    api.updateAppCompose.mockResolvedValue(undefined);

    render(() => (
      <AppComposePanel kind="managed" identifier="custom" busy={busy} onApplied={vi.fn()} />
    ));

    const editor = (await screen.findByRole('textbox', {
      name: 'docker-compose.yml',
    })) as HTMLTextAreaElement;
    fireEvent.input(editor, { target: { value: 'services:\n  web:\n    image: nginx:1.27\n' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Apply' }));

    await waitFor(() => expect(api.updateAppCompose).toHaveBeenCalledTimes(1));
    expect(screen.getByRole('status').textContent).toContain('Applying changes');
    expect(
      (screen.getByRole('button', { name: 'Applying...' }) as HTMLButtonElement).disabled,
    ).toBe(true);
    expect(
      (screen.getByRole('textbox', { name: 'docker-compose.yml' }) as HTMLTextAreaElement).readOnly,
    ).toBe(true);

    setBusy(true);
    setBusy(false);

    await waitFor(() => expect(api.getAppCompose).toHaveBeenCalledTimes(2));
    await waitFor(() => {
      const currentEditor = screen.getByRole('textbox', {
        name: 'docker-compose.yml',
      }) as HTMLTextAreaElement;
      expect(currentEditor.value).toBe('services:\n  web:\n    image: nginx:1.25\n');
    });
  });

  it('shows blank read-only state and hides Copy when an unmanaged container has no Compose file', async () => {
    api.getContainerCompose.mockResolvedValue({
      compose: '',
      source: 'foreign',
      writable: false,
      read_only_reason: 'No accessible Compose file found for this container.',
    });

    render(() => (
      <AppComposePanel
        kind="container"
        identifier="a1b2c3d4e5f6"
        busy={() => false}
        onApplied={vi.fn()}
      />
    ));

    expect(
      await screen.findByText('No accessible Compose file found for this container.'),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull();
    const editor = screen.getByRole('textbox', {
      name: 'docker-compose.yml',
    }) as HTMLTextAreaElement;
    expect(editor.readOnly).toBe(true);
    expect(editor.value).toBe('');
  });
});
