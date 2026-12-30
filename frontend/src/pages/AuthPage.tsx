import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { loginWithPassword, setupAdminPassword } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import { getErrorMessage } from '@/utils/errors';
import styles from './AuthPage.module.css';

/** Props controlling whether AuthPage renders first-run setup or password sign-in. */
interface AuthPageProps {
  readonly initialized: Accessor<boolean>;
  readonly onAuthenticated: (sessionID: string) => void;
  readonly onOpenCA: () => void;
}

/**
 * Renders the self-contained local admin setup or login screen.
 * Works independently of Docker or Authelia so the operator can always recover the host.
 * @param props - Initialization flag and navigation callbacks.
 * @returns The authentication page element.
 */
export function AuthPage(props: AuthPageProps): JSX.Element {
  const [password, setPassword] = createSignal('');
  const [confirmPassword, setConfirmPassword] = createSignal('');
  const [error, setError] = createSignal('');
  const [submitting, setSubmitting] = createSignal(false);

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
        : await setupAdminPassword(pwd);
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
          <h1>{props.initialized() ? 'Sign in' : 'Create Admin Password'}</h1>
          <p class={styles.subtitle}>
            {props.initialized()
              ? 'Enter your local admin password to manage Homestead. This login works even if Docker or Authelia is stopped.'
              : 'Set a single local admin password for Homestead Manager. There is no default password, and you can enable Authelia for Passkeys and 2FA after signing in.'}
          </p>
        </header>

        <Show when={error()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {error()}
          </div>
        </Show>

        <form class={styles.form} onSubmit={(event) => void handleSubmit(event)}>
          <div class={styles.field}>
            <label for="auth-password">Admin password</label>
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
                : 'Set password & continue'}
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
