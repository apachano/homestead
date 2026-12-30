import { createSignal, onMount, Show, type Accessor, type JSX } from 'solid-js';

import { getCoreStatus } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { CoreStatusResponse } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './UsersPage.module.css';

/** Returns a sanitized http/https URL string, omitting executable schemes like javascript:. */
function safeExternalPortalURL(raw?: string): string | undefined {
  if (!raw) return undefined;
  try {
    const parsed = new URL(raw);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? parsed.toString()
      : undefined;
  } catch {
    return undefined;
  }
}

interface UsersPageProps {
  readonly serverName: Accessor<string>;
  readonly onOpenSecurity: () => void;
}

/**
 * Thin launcher page for Household Users.
 * Delegates user, group, avatar, password, and Passkey management to Rauthy's built-in UIs
 * (or the configured external SSO portal) instead of maintaining a custom IAM frontend.
 */
export function UsersPage(props: UsersPageProps): JSX.Element {
  const [coreStatus, setCoreStatus] = createSignal<CoreStatusResponse | undefined>(undefined);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');

  const loadStatus = async (): Promise<void> => {
    setError('');
    try {
      setCoreStatus(await getCoreStatus());
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not load household SSO status'));
    } finally {
      setLoading(false);
    }
  };

  onMount((): void => {
    void loadStatus();
  });

  const authProvider = (): string => coreStatus()?.core_proxy.auth_provider ?? 'none';
  const baseAuthURL = (): string => `https://${props.serverName() || 'homestead'}.local/auth`;

  return (
    <section class={styles.page} aria-label="Household users">
      <Show when={error()}>
        <div class={sharedStyles.calloutDanger} role="alert">
          {error()}
        </div>
      </Show>

      <Show
        when={!loading()}
        fallback={
          <div class={styles.card} role="status">
            Loading SSO portals...
          </div>
        }
      >
        <Show when={authProvider() === 'rauthy'}>
          <div class={styles.card}>
            <p class={sharedStyles.eyebrow}>Managed Rauthy SSO</p>
            <h2>Manage household users in Rauthy</h2>
            <p class={styles.hint}>
              Create users, manage groups, upload avatars, and configure Passkeys or OIDC apps
              directly inside Rauthy. Accounts with the <code>rauthy_admin</code> role or{' '}
              <code>homestead-managers</code> group can sign into Homestead Manager.
            </p>
            <div class={styles.actions}>
              <a
                class={sharedStyles.primaryAction}
                href={`${baseAuthURL()}/v1/admin`}
                target="_blank"
                rel="noreferrer"
              >
                Open Rauthy Admin UI ↗
              </a>
              <a
                class={sharedStyles.secondaryAction}
                href={`${baseAuthURL()}/v1/account`}
                target="_blank"
                rel="noreferrer"
              >
                Account &amp; Passkeys ↗
              </a>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                onClick={props.onOpenSecurity}
              >
                Security &amp; Core settings
              </button>
            </div>
          </div>
        </Show>

        <Show when={authProvider() === 'external'}>
          <div class={styles.card}>
            <p class={sharedStyles.eyebrow}>External SSO</p>
            <h2>Users are managed externally</h2>
            <p class={styles.hint}>
              Homestead is configured to use an external SSO provider for household accounts. Manage
              users, groups, and Passkeys directly in your provider&apos;s admin console.
            </p>
            <div class={styles.actions}>
              <Show
                when={safeExternalPortalURL(
                  coreStatus()?.core_proxy.external_sso?.admin_portal_url,
                )}
              >
                {(url) => (
                  <a
                    class={sharedStyles.primaryAction}
                    href={url()}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Open external admin portal ↗
                  </a>
                )}
              </Show>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                onClick={props.onOpenSecurity}
              >
                Security &amp; Core settings
              </button>
            </div>
          </div>
        </Show>

        <Show when={authProvider() === 'none'}>
          <div class={styles.card}>
            <p class={sharedStyles.eyebrow}>SSO Disabled</p>
            <h2>Household SSO is turned off</h2>
            <p class={styles.hint}>
              Enable Rauthy (or configure an external SSO provider) in Security &amp; Core to manage
              household user accounts, Passkeys, and OIDC apps.
            </p>
            <div class={styles.actions}>
              <button
                type="button"
                class={sharedStyles.primaryAction}
                onClick={props.onOpenSecurity}
              >
                Open Security &amp; Core
              </button>
            </div>
          </div>
        </Show>
      </Show>
    </section>
  );
}
