import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import {
  loginWithPassword,
  loginWithRecoveryCode,
  setupAdminPassword,
} from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AuthProvider, ProxyMode } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './AuthPage.module.css';

/** Props controlling whether AuthPage renders first-run setup or SSO/recovery-code sign-in. */
interface AuthPageProps {
  readonly initialized: Accessor<boolean>;
  readonly authProvider?: Accessor<AuthProvider | undefined>;
  readonly onAuthenticated: (sessionID: string) => void;
  readonly onOpenCA: () => void;
}

/**
 * Renders the first-run setup wizard (with one-time recovery code display for SSO installs)
 * or the login screen (primary SSO button + collapsible break-glass recovery code, or local
 * admin password when SSO is off). Works even when Docker, Caddy, or Rauthy are stopped.
 */
export function AuthPage(props: AuthPageProps): JSX.Element {
  const [safeMode, setSafeMode] = createSignal(true);
  const [proxyMode, setProxyMode] = createSignal<ProxyMode>('builtin');
  const [authProviderChoice, setAuthProviderChoice] = createSignal<AuthProvider>('none');
  const [email, setEmail] = createSignal('admin@localhost');
  const [password, setPassword] = createSignal('');
  const [confirmPassword, setConfirmPassword] = createSignal('');
  const [recoveryCodeInput, setRecoveryCodeInput] = createSignal('');
  const [issuedRecoveryCode, setIssuedRecoveryCode] = createSignal('');
  const [pendingSessionID, setPendingSessionID] = createSignal('');
  const [savedConfirmed, setSavedConfirmed] = createSignal(false);
  const [copied, setCopied] = createSignal(false);
  const [error, setError] = createSignal('');
  const [submitting, setSubmitting] = createSignal(false);

  const showSSOButton = (): boolean => {
    const provider = props.authProvider?.();
    return props.initialized() && (provider === 'rauthy' || provider === 'external');
  };

  const handleCopyRecovery = async (): Promise<void> => {
    try {
      await navigator.clipboard.writeText(issuedRecoveryCode());
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };

  const handleSubmit = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');

    if (props.initialized() && showSSOButton()) {
      const code = recoveryCodeInput().trim();
      if (!code) {
        setError('Recovery code is required.');
        return;
      }
      setSubmitting(true);
      try {
        const session = await loginWithRecoveryCode(code);
        setRecoveryCodeInput('');
        props.onAuthenticated(session.id);
      } catch (caughtError) {
        setError(getErrorMessage(caughtError, 'Invalid recovery code'));
      } finally {
        setSubmitting(false);
      }
      return;
    }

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
      if (props.initialized()) {
        const session = await loginWithPassword(pwd);
        setPassword('');
        props.onAuthenticated(session.id);
        return;
      }
      const resp = await setupAdminPassword(
        safeMode()
          ? {
              password: pwd,
              safe_mode: true,
              email: email().trim() || 'admin@localhost',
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
      if (resp.recovery_code) {
        setIssuedRecoveryCode(resp.recovery_code);
        setPendingSessionID(resp.session.id);
        return;
      }
      props.onAuthenticated(resp.session.id);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Authentication failed'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <main class={styles.wrapper}>
      <Show
        when={!issuedRecoveryCode()}
        fallback={
          <section class={styles.card} aria-label="Save recovery code">
            <header class={styles.header}>
              <p class={sharedStyles.eyebrow}>Homestead Manager</p>
              <h1>Save your recovery code</h1>
              <p class={styles.subtitle}>
                Your normal login uses Rauthy SSO. Save this break-glass recovery code somewhere
                safe — it is shown <b>once</b> and lets you sign in even if Docker, Caddy, or Rauthy
                are down.
              </p>
            </header>
            <div class={`${sharedStyles.calloutNotice} ${styles.recoveryCodeBox}`} role="status">
              <code aria-label="Break-glass recovery code">{issuedRecoveryCode()}</code>
            </div>
            <div class={styles.form}>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                onClick={() => void handleCopyRecovery()}
              >
                {copied() ? 'Copied' : 'Copy recovery code'}
              </button>
              <label class={styles.checkboxRow}>
                <input
                  type="checkbox"
                  checked={savedConfirmed()}
                  onChange={(event) => setSavedConfirmed(event.currentTarget.checked)}
                />
                <span>I have saved this recovery code</span>
              </label>
              <button
                type="button"
                class={sharedStyles.primaryAction}
                disabled={!savedConfirmed()}
                onClick={() => props.onAuthenticated(pendingSessionID())}
              >
                Continue to dashboard
              </button>
            </div>
          </section>
        }
      >
        <section class={styles.card} aria-label={props.initialized() ? 'Sign in' : 'Initial setup'}>
          <header class={styles.header}>
            <p class={sharedStyles.eyebrow}>Homestead Manager</p>
            <h1>{props.initialized() ? 'Sign in' : 'Set Up Homestead'}</h1>
            <p class={styles.subtitle}>
              {props.initialized()
                ? showSSOButton()
                  ? `Sign in with ${props.authProvider?.() === 'rauthy' ? 'Rauthy' : 'SSO'} to manage your server.`
                  : 'Enter your local admin password.'
                : 'Choose whether to keep Safe Mode enabled (recommended), and create your first admin login. There is no default password.'}
            </p>
          </header>

          <Show when={error()}>
            <div class={sharedStyles.calloutDanger} role="alert">
              {error()}
            </div>
          </Show>

          <Show when={showSSOButton()}>
            <a class={sharedStyles.primaryAction} href="/api/auth/oidc/login">
              Sign in with {props.authProvider?.() === 'rauthy' ? 'Rauthy' : 'SSO'}
            </a>
            <details>
              <summary class={styles.footerLink}>
                Can&apos;t reach {props.authProvider?.() === 'rauthy' ? 'Rauthy' : 'SSO'}? Use
                recovery code
              </summary>
              <form class={styles.form} onSubmit={(event) => void handleSubmit(event)}>
                <div class={styles.field}>
                  <label for="auth-recovery-code">Recovery code</label>
                  <input
                    id="auth-recovery-code"
                    placeholder="XXXX-XXXX-XXXX-XXXX"
                    autocomplete="off"
                    value={recoveryCodeInput()}
                    disabled={submitting()}
                    onInput={(event) => setRecoveryCodeInput(event.currentTarget.value)}
                  />
                </div>
                <button type="submit" class={sharedStyles.secondaryAction} disabled={submitting()}>
                  {submitting() ? 'Verifying...' : 'Sign in with recovery code'}
                </button>
              </form>
            </details>
          </Show>

          <Show when={!showSSOButton()}>
            <form class={styles.form} onSubmit={(event) => void handleSubmit(event)}>
              <Show when={!props.initialized()}>
                <label class={styles.safeModeCard}>
                  <div class={styles.safeModeText}>
                    <span class={styles.safeModeTitleRow}>
                      <span>Safe Mode</span>
                      <span class={styles.recommendedPill}>Recommended</span>
                    </span>
                    <span class={styles.subtitle}>
                      Runs managed Caddy HTTPS and Rauthy SSO (OIDC, Passkeys, Avatars) and locks
                      them against accidental deletion.
                    </span>
                  </div>
                  <span class={styles.switchControl}>
                    <input
                      type="checkbox"
                      role="switch"
                      aria-label="Safe Mode"
                      class={styles.switchInput}
                      checked={safeMode()}
                      disabled={submitting()}
                      onChange={(event) => setSafeMode(event.currentTarget.checked)}
                    />
                    <span class={styles.switchTrack} aria-hidden="true">
                      <span class={styles.switchThumb} />
                    </span>
                  </span>
                </label>

                <Show when={safeMode()}>
                  <div class={styles.field}>
                    <label for="auth-email">Admin email</label>
                    <input
                      id="auth-email"
                      type="email"
                      placeholder="admin@localhost"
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
                      <option value="caddy">Default (Caddy HTTPS)</option>
                      <option value="builtin">Fallback (HTTP only)</option>
                      <option value="external">Self-Managed</option>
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
                      <option value="rauthy">Default (Rauthy)</option>
                      <option value="external">Self-Managed</option>
                      <option value="none">Off (local admin only)</option>
                    </select>
                  </div>
                </Show>
              </Show>

              <div class={styles.field}>
                <label for="auth-password">
                  {props.initialized()
                    ? 'Admin password'
                    : safeMode()
                      ? 'Rauthy admin password'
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
          </Show>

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
      </Show>
    </main>
  );
}
