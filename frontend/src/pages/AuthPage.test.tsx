import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const authApi = vi.hoisted(() => ({
  setupAdminPassword: vi.fn(),
  loginWithPassword: vi.fn(),
  loginWithRecoveryCode: vi.fn(),
}));

vi.mock('@/services/authClient', () => authApi);

import { AuthPage } from './AuthPage';

describe('AuthPage', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('validates password length/match during Safe Mode setup and shows recovery code once', async () => {
    const onAuthenticated = vi.fn();
    authApi.setupAdminPassword.mockResolvedValue({
      session: {
        id: 'sess-1',
        created_at: '2026-12-29T00:00:00Z',
        last_seen_at: '2026-12-29T00:00:00Z',
        expires_at: '2027-01-28T00:00:00Z',
        current: true,
      },
      recovery_code: 'ABCD-EFGH-JKLM-NPQR',
    });

    render(() => (
      <AuthPage initialized={() => false} onAuthenticated={onAuthenticated} onOpenCA={vi.fn()} />
    ));

    fireEvent.input(screen.getByLabelText('Rauthy admin password'), {
      target: { value: 'short' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Finish setup & continue' }));
    expect(screen.getByRole('alert').textContent).toContain('10 characters');

    fireEvent.input(screen.getByLabelText('Rauthy admin password'), {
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
        email: 'admin@localhost',
      });
    });

    expect(screen.getByLabelText('Break-glass recovery code').textContent).toBe(
      'ABCD-EFGH-JKLM-NPQR',
    );
    const continueBtn = screen.getByRole('button', {
      name: 'Continue to dashboard',
    }) as HTMLButtonElement;
    expect(continueBtn.disabled).toBe(true);
    expect(onAuthenticated).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('checkbox', { name: /I have saved this recovery code/ }));
    expect(continueBtn.disabled).toBe(false);
    fireEvent.click(continueBtn);
    expect(onAuthenticated).toHaveBeenCalledWith('sess-1');
  });

  it('shows Rauthy SSO button and break-glass recovery code login when Rauthy is active', async () => {
    const onAuthenticated = vi.fn();
    authApi.loginWithRecoveryCode.mockResolvedValue({
      id: 'sess-rc',
      created_at: '2026-12-29T00:00:00Z',
      last_seen_at: '2026-12-29T00:00:00Z',
      expires_at: '2027-01-28T00:00:00Z',
      current: true,
    });

    render(() => (
      <AuthPage
        initialized={() => true}
        authProvider={() => 'rauthy'}
        onAuthenticated={onAuthenticated}
        onOpenCA={vi.fn()}
      />
    ));

    expect(screen.getByRole('link', { name: 'Sign in with Rauthy' }).getAttribute('href')).toBe(
      '/api/auth/oidc/login',
    );
    expect(screen.getByText(/Rauthy enforces HSTS/)).toBeTruthy();
    fireEvent.input(screen.getByLabelText('Recovery code'), {
      target: { value: 'ABCD-EFGH-JKLM-NPQR' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with recovery code' }));
    await waitFor(() => {
      expect(authApi.loginWithRecoveryCode).toHaveBeenCalledWith('ABCD-EFGH-JKLM-NPQR');
      expect(onAuthenticated).toHaveBeenCalledWith('sess-rc');
    });
  });

  it('logs in with an existing local password when SSO is off and shows SSH recovery hint', async () => {
    const onAuthenticated = vi.fn();
    authApi.loginWithPassword.mockResolvedValue({
      id: 'sess-2',
      created_at: '2026-12-29T00:00:00Z',
      last_seen_at: '2026-12-29T00:00:00Z',
      expires_at: '2027-01-28T00:00:00Z',
      current: true,
    });

    render(() => (
      <AuthPage
        initialized={() => true}
        authProvider={() => 'none'}
        onAuthenticated={onAuthenticated}
        onOpenCA={vi.fn()}
      />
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
