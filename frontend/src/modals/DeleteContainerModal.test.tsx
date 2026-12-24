import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { DeleteContainerModal } from './DeleteContainerModal';

describe('DeleteContainerModal', () => {
  afterEach(() => cleanup());

  it('discloses unmanaged risks and lack of cleanup for foreign containers', () => {
    const onConfirm = vi.fn();
    render(() => (
      <DeleteContainerModal
        target={{
          kind: 'foreign-container',
          name: 'pantry-db',
          id: 'a1b2c3d4e5f6',
          projectName: 'pantry',
          image: 'postgres:16-alpine',
        }}
        onConfirm={onConfirm}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText('Delete container pantry-db?')).toBeTruthy();
    expect(screen.getByText(/No cleanup is performed/)).toBeTruthy();
    expect(screen.getByText(/leaves that Compose file out of sync/)).toBeTruthy();
    screen.getByRole('button', { name: 'Delete container only' }).click();
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('clarifies external files and volumes are preserved for imported apps', () => {
    render(() => (
      <DeleteContainerModal
        target={{ kind: 'imported-app', name: 'pantry', projectName: 'pantry', containerCount: 2 }}
        onConfirm={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText('Delete imported app pantry?')).toBeTruthy();
    expect(screen.getByText(/all 2 containers in this stack/)).toBeTruthy();
    expect(screen.getByText(/original external Compose file/)).toBeTruthy();
  });

  it('warns that volumes are permanently deleted for Homestead-managed apps', () => {
    render(() => (
      <DeleteContainerModal
        target={{ kind: 'managed-app', name: 'nginx-demo' }}
        onConfirm={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText('Delete app nginx-demo?')).toBeTruthy();
    expect(screen.getByText(/All app data and volumes will be permanently deleted/)).toBeTruthy();
  });

  it('renders delete errors inline inside the modal', () => {
    render(() => (
      <DeleteContainerModal
        target={{ kind: 'foreign-container', name: 'pantry-db', id: 'a1b2c3d4e5f6' }}
        error="container belongs to a multi-container stack"
        onConfirm={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    const errorAlert = screen.getByText('container belongs to a multi-container stack');
    expect(errorAlert.getAttribute('role')).toBe('alert');
  });
});
