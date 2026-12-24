import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { UpdateContainerModal } from './UpdateContainerModal';

describe('UpdateContainerModal', () => {
  afterEach(() => cleanup());

  it('shows sibling compatibility warning for single-container updates inside a stack', () => {
    const onConfirm = vi.fn();
    render(() => (
      <UpdateContainerModal
        target={{
          kind: 'container',
          name: 'pantry-web',
          id: '111111111111',
          image: 'nginx:alpine',
          projectName: 'pantry',
          isMultiContainerStack: true,
        }}
        onConfirm={onConfirm}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText('Single-container stack update warning')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Pull & update container' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('renders whole-stack scope without sibling warning and shows inline errors', () => {
    render(() => (
      <UpdateContainerModal
        target={{ kind: 'app', name: 'uat-stack', projectName: 'homestead-uat-stack' }}
        error="update already in progress"
        onConfirm={vi.fn()}
        onClose={vi.fn()}
      />
    ));

    expect(screen.queryByText('Single-container stack update warning')).toBeNull();
    expect(screen.getByText(/Whole app stack/)).toBeTruthy();
    expect(screen.getByRole('alert').textContent).toContain('update already in progress');
  });

  it('renders Marketplace upgrade copy and version transition', () => {
    const onConfirm = vi.fn();
    render(() => (
      <UpdateContainerModal
        target={{
          kind: 'marketplace-app',
          name: 'nginx-demo',
          projectName: 'homestead-nginx-demo',
          currentVersion: '1.0.0',
          targetVersion: '1.1.0',
        }}
        onConfirm={onConfirm}
        onClose={vi.fn()}
      />
    ));

    expect(screen.getByText('Confirm Marketplace upgrade')).toBeTruthy();
    expect(screen.getByText('Upgrade nginx-demo to v1.1.0?')).toBeTruthy();
    expect(screen.getByText('Scope: Full Marketplace Compose upgrade')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade to v1.1.0' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});
