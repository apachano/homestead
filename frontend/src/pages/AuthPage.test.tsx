import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const authApi = vi.hoisted(() => ({
  setupAdminPassword: vi.fn(),
  loginWithPassword: vi.fn(),
}));

vi.mock('@/services/authClient', () => authApi);

import { AuthPage } from './AuthPage';

describe('AuthPage', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('validates password length and match during first-run setup', async () => {
    const onAuthenticated = vi.fn();
    authApi.setupAdminPassword.mockResolvedValue({
      id: 'sess-1',
      created_at: '2026-12-29T00:00:00Z',
      last_seen_at: '2026-12-29T00:00:00Z',
      expires_at: '2027-01-28T00:00:00Z',
      current: true,
    });

    render(() => (
      <AuthPage initialized={() => false} onAuthenticated={onAuthenticated} onOpenCA={vi.fn()} />
    ));

    fireEvent.input(screen.getByLabelText('Password (also used as local fallback)'), {
      target: { value: 'short' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Finish setup & continue' }));
    expect(screen.getByRole('alert').textContent).toContain('10 characters');

    fireEvent.input(screen.getByLabelText('Password (also used as local fallback)'), {
      target: { value: 'correct horse battery' },
    });
    fireEvent.input(screen.getByLabelText('Confirm password'), { target: { value: 'mismatch' } });
    fireEvent.click(screen.getByRole('button', { name: 'Finish setup & continue' }));
    expect(screen.getByRole('alert').textContent).toContain('do not match');

    fireEvent.input(screen.getByLabelText('Confirm password'), {
      target: { value: 'correct horse battery' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Finish setup & continue' }));
    await waitFor(() => {
      expect(authApi.setupAdminPassword).toHaveBeenCalledWith({
        password: 'correct horse battery',
        safe_mode: true,
        username: 'admin',
        display_name: '',
        email: '',
      });
      expect(onAuthenticated).toHaveBeenCalledWith('sess-1');
    });
  });

  it('logs in with an existing password and shows SSH recovery hint', async () => {
    const onAuthenticated = vi.fn();
    authApi.loginWithPassword.mockResolvedValue({
      id: 'sess-2',
      created_at: '2026-12-29T00:00:00Z',
      last_seen_at: '2026-12-29T00:00:00Z',
      expires_at: '2027-01-28T00:00:00Z',
      current: true,
    });

    render(() => (
      <AuthPage initialized={() => true} onAuthenticated={onAuthenticated} onOpenCA={vi.fn()} />
    ));

    expect(screen.getByText(/homestead-manager -reset-auth/)).toBeTruthy();
    fireEvent.input(screen.getByLabelText('Admin password'), {
      target: { value: 'correct horse battery' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    await waitFor(() => {
      expect(authApi.loginWithPassword).toHaveBeenCalledWith('correct horse battery');
      expect(onAuthenticated).toHaveBeenCalledWith('sess-2');
    });
  });
});
