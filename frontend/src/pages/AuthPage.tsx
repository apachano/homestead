import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { loginWithPassword, setupAdminPassword } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AuthProvider, ProxyMode } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './AuthPage.module.css';

/** Props controlling whether AuthPage renders first-run setup or password/SSO sign-in. */
interface AuthPageProps {
  readonly initialized: Accessor<boolean>;
  readonly authProvider?: Accessor<AuthProvider | undefined>;
  readonly onAuthenticated: (sessionID: string) => void;
  readonly onOpenCA: () => void;
}

/**
 * Renders the self-contained local admin setup or login screen.
 * Works independently of Docker or Authelia so the operator can always recover the host.
 */
export function AuthPage(props: AuthPageProps): JSX.Element {
  const [safeMode, setSafeMode] = createSignal(true);
  const [proxyMode, setProxyMode] = createSignal<ProxyMode>('builtin');
  const [authProviderChoice, setAuthProviderChoice] = createSignal<AuthProvider>('none');
  const [username, setUsername] = createSignal('admin');
  const [displayName, setDisplayName] = createSignal('');
  const [email, setEmail] = createSignal('');
  const [password, setPassword] = createSignal('');
  const [confirmPassword, setConfirmPassword] = createSignal('');
  const [error, setError] = createSignal('');
  const [submitting, setSubmitting] = createSignal(false);

  const showSSOButton = (): boolean => {
    const provider = props.authProvider?.();
    return props.initialized() && (provider === 'authelia' || provider === 'external');
  };

  const handleSubmit = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');
    const pwd = password();
    if (!props.initialized()) {
      if (pwd.length < 10) {
        setError('Password must be at least 10 characters.');
        return;
      }
      if (pwd !== confirmPassword()) {
        setError('Passwords do not match.');
        return;
      }
    } else if (!pwd) {
      setError('Password is required.');
      return;
    }

    setSubmitting(true);
    try {
      const session = props.initialized()
        ? await loginWithPassword(pwd)
        : await setupAdminPassword(
            safeMode()
              ? {
                  password: pwd,
                  safe_mode: true,
                  username: username().trim().toLowerCase(),
                  display_name: displayName().trim(),
                  email: email().trim(),
                }
              : {
                  password: pwd,
                  safe_mode: false,
                  proxy_mode: proxyMode(),
                  auth_provider: authProviderChoice(),
                },
          );
      setPassword('');
      setConfirmPassword('');
      props.onAuthenticated(session.id);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Authentication failed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <main class={styles.wrapper}>
      <section class={styles.card} aria-label={props.initialized() ? 'Sign in' : 'Initial setup'}>
        <header class={styles.header}>
          <p class={sharedStyles.eyebrow}>Homestead Manager</p>
          <h1>{props.initialized() ? 'Sign in' : 'Set Up Homestead'}</h1>
          <p class={styles.subtitle}>
            {props.initialized()
              ? 'Sign in with your SSO account or use the local break-glass password (works even if Docker or Authelia is stopped).'
              : 'Choose whether to keep Safe Mode enabled (recommended), and create your first admin login. There is no default password.'}
          </p>
        </header>

        <Show when={error()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {error()}
          </div>
        </Show>

        <Show when={showSSOButton()}>
          <a class={sharedStyles.primaryAction} href="/api/auth/sso/login">
            Sign in with {props.authProvider?.() === 'authelia' ? 'Authelia' : 'SSO'}
          </a>
        </Show>

        <form class={styles.form} onSubmit={(event) => void handleSubmit(event)}>
          <Show when={!props.initialized()}>
            <label class={styles.field}>
              <span>
                <input
                  type="checkbox"
                  checked={safeMode()}
                  disabled={submitting()}
                  onChange={(event) => setSafeMode(event.currentTarget.checked)}
                />{' '}
                Keep <b>Safe Mode</b> on (Recommended)
              </span>
              <span class={styles.subtitle}>
                Runs managed Caddy HTTPS and Authelia (Passkeys, 2FA, SSO) and locks them against
                accidental deletion.
              </span>
            </label>

            <Show when={safeMode()}>
              <div class={styles.field}>
                <label for="auth-username">Username</label>
                <input
                  id="auth-username"
                  value={username()}
                  disabled={submitting()}
                  onInput={(event) => setUsername(event.currentTarget.value)}
                />
              </div>
              <div class={styles.field}>
                <label for="auth-display-name">Display name (optional)</label>
                <input
                  id="auth-display-name"
                  placeholder="Home Admin"
                  value={displayName()}
                  disabled={submitting()}
                  onInput={(event) => setDisplayName(event.currentTarget.value)}
                />
              </div>
              <div class={styles.field}>
                <label for="auth-email">Email (optional)</label>
                <input
                  id="auth-email"
                  type="email"
                  placeholder="admin@homestead.local"
                  value={email()}
                  disabled={submitting()}
                  onInput={(event) => setEmail(event.currentTarget.value)}
                />
              </div>
            </Show>

            <Show when={!safeMode()}>
              <div class={styles.field}>
                <label for="auth-proxy-mode">Reverse proxy mode</label>
                <select
                  id="auth-proxy-mode"
                  value={proxyMode()}
                  disabled={submitting()}
                  onChange={(event) => setProxyMode(event.currentTarget.value as ProxyMode)}
                >
                  <option value="caddy">Managed Caddy (HTTPS)</option>
                  <option value="builtin">Built-in HTTP proxy (:80)</option>
                  <option value="external">External proxy (none managed)</option>
                </select>
              </div>
              <div class={styles.field}>
                <label for="auth-provider">Household SSO provider</label>
                <select
                  id="auth-provider"
                  value={authProviderChoice()}
                  disabled={submitting()}
                  onChange={(event) =>
                    setAuthProviderChoice(event.currentTarget.value as AuthProvider)
                  }
                >
                  <option value="authelia">Managed Authelia</option>
                  <option value="external">External SSO (forward_auth)</option>
                  <option value="none">None (local admin only)</option>
                </select>
              </div>
            </Show>
          </Show>

          <div class={styles.field}>
            <label for="auth-password">
              {props.initialized()
                ? showSSOButton()
                  ? 'Local fallback password'
                  : 'Admin password'
                : safeMode()
                  ? 'Password (also used as local fallback)'
                  : 'Local admin password'}
            </label>
            <input
              id="auth-password"
              type="password"
              autocomplete={props.initialized() ? 'current-password' : 'new-password'}
              value={password()}
              disabled={submitting()}
              onInput={(event) => setPassword(event.currentTarget.value)}
            />
          </div>

          <Show when={!props.initialized()}>
            <div class={styles.field}>
              <label for="auth-confirm-password">Confirm password</label>
              <input
                id="auth-confirm-password"
                type="password"
                autocomplete="new-password"
                value={confirmPassword()}
                disabled={submitting()}
                onInput={(event) => setConfirmPassword(event.currentTarget.value)}
              />
            </div>
          </Show>

          <button type="submit" class={sharedStyles.primaryAction} disabled={submitting()}>
            {submitting()
              ? 'Please wait...'
              : props.initialized()
                ? 'Sign in'
                : 'Finish setup & continue'}
          </button>
        </form>

        <footer class={styles.footer}>
          <Show when={props.initialized()}>
            <span>
              Locked out? Run <code>homestead-manager -reset-auth</code> over SSH.
            </span>
          </Show>
          <a
            class={styles.footerLink}
            href="/ca"
            onClick={(event) => {
              event.preventDefault();
              props.onOpenCA();
            }}
          >
            Download local HTTPS certificate (/ca)
          </a>
        </footer>
      </section>
    </main>
  );
}
