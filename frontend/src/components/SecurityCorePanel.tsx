import { createSignal, For, onMount, Show, type JSX } from 'solid-js';

import { CATrustPanel } from '@/components/CATrustPanel';
import { updateSettings } from '@/services/apiClient';
import {
  changeAdminPassword,
  decoupleCoreProxy,
  deleteAutheliaUser,
  disableAuthelia,
  disableCoreProxy,
  enableAuthelia,
  enableCoreProxy,
  getCoreStatus,
  listAutheliaUsers,
  listSessions,
  revokeOtherSessions,
  revokeSession,
  saveAutheliaUser,
} from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AuthSession, AutheliaUser, CoreStatusResponse } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './SecurityCorePanel.module.css';

interface SecurityCorePanelProps {
  readonly onOpenCA?: (() => void) | undefined;
}

/**
 * Manages Safe Mode, Caddy/Authelia core services, password rotation, active sessions, and CA trust.
 * @param props - Optional navigation callback to open the standalone /ca page.
 * @returns The Security & Core settings panel element.
 */
export function SecurityCorePanel(props: SecurityCorePanelProps): JSX.Element {
  const [coreStatus, setCoreStatus] = createSignal<CoreStatusResponse | undefined>(undefined);
  const [sessions, setSessions] = createSignal<AuthSession[]>([]);
  const [autheliaUsers, setAutheliaUsers] = createSignal<AutheliaUser[]>([]);
  const [showAddUser, setShowAddUser] = createSignal(false);
  const [newUsername, setNewUsername] = createSignal('');
  const [newDisplayName, setNewDisplayName] = createSignal('');
  const [newEmail, setNewEmail] = createSignal('');
  const [newUserPassword, setNewUserPassword] = createSignal('');
  const [newUserAdmin, setNewUserAdmin] = createSignal(false);
  const [loading, setLoading] = createSignal(true);
  const [busy, setBusy] = createSignal(false);
  const [confirmDisableSafeMode, setConfirmDisableSafeMode] = createSignal(false);
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');

  const [currentPassword, setCurrentPassword] = createSignal('');
  const [newPassword, setNewPassword] = createSignal('');
  const [confirmNewPassword, setConfirmNewPassword] = createSignal('');

  const refreshAll = async (): Promise<void> => {
    setError('');
    try {
      const nextCore = await getCoreStatus();
      setCoreStatus(nextCore);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not load core service status'));
    }
    try {
      const nextSessions = await listSessions();
      setSessions(nextSessions);
    } catch {
      // Sessions endpoint may be unavailable when auth store is unconfigured.
    }
    try {
      setAutheliaUsers(await listAutheliaUsers());
    } catch {
      // Authelia user manager may be unavailable in tests or older backends.
    } finally {
      setLoading(false);
    }
  };

  onMount((): void => {
    void refreshAll();
  });

  const runCoreAction = async (
    action: () => Promise<CoreStatusResponse>,
    successMessage: string,
  ): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      setCoreStatus(await action());
      setNotice(successMessage);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Operation failed'));
    } finally {
      setBusy(false);
    }
  };

  const applySafeMode = async (enabled: boolean): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await updateSettings({ safe_mode: enabled });
      setCoreStatus(await getCoreStatus());
      setConfirmDisableSafeMode(false);
      setNotice(
        enabled
          ? 'Safe Mode enabled. Core proxy and auth containers are protected.'
          : 'Safe Mode turned off. Core containers and manual overrides are unlocked.',
      );
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not update Safe Mode'));
    } finally {
      setBusy(false);
    }
  };

  const handleSafeModeToggle = (nextChecked: boolean): void => {
    if (!nextChecked) {
      setConfirmDisableSafeMode(true);
      setNotice('');
      return;
    }
    setConfirmDisableSafeMode(false);
    void applySafeMode(true);
  };

  const handleChangePassword = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');
    setNotice('');
    if (newPassword().length < 10) {
      setError('New password must be at least 10 characters.');
      return;
    }
    if (newPassword() !== confirmNewPassword()) {
      setError('New passwords do not match.');
      return;
    }
    setBusy(true);
    try {
      await changeAdminPassword(currentPassword(), newPassword());
      setCurrentPassword('');
      setNewPassword('');
      setConfirmNewPassword('');
      setSessions(await listSessions());
      setNotice('Admin password updated and other sessions signed out.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not update password'));
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeSession = async (sessionID: string): Promise<void> => {
    setBusy(true);
    setError('');
    try {
      await revokeSession(sessionID);
      setSessions(await listSessions());
      setNotice('Session revoked.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not revoke session'));
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeOthers = async (): Promise<void> => {
    setBusy(true);
    setError('');
    try {
      await revokeOtherSessions();
      setSessions(await listSessions());
      setNotice('All other sessions signed out.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not sign out other sessions'));
    } finally {
      setBusy(false);
    }
  };

  const handleAddAutheliaUser = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');
    setNotice('');
    setBusy(true);
    try {
      await saveAutheliaUser({
        username: newUsername().trim().toLowerCase(),
        display_name: newDisplayName().trim(),
        email: newEmail().trim(),
        password: newUserPassword(),
        groups: newUserAdmin() ? ['admins'] : [],
      });
      setNewUsername('');
      setNewDisplayName('');
      setNewEmail('');
      setNewUserPassword('');
      setNewUserAdmin(false);
      setShowAddUser(false);
      setAutheliaUsers(await listAutheliaUsers());
      setNotice('Household user saved. Authelia reloads users automatically.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not save Authelia user'));
    } finally {
      setBusy(false);
    }
  };

  const handleRemoveAutheliaUser = async (username: string): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await deleteAutheliaUser(username);
      setAutheliaUsers(await listAutheliaUsers());
      setNotice(`Removed user ${username}.`);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not remove Authelia user'));
    } finally {
      setBusy(false);
    }
  };

  const proxyBadgeClass = (status: CoreStatusResponse): string | undefined => {
    if (status.core_proxy.decoupled || status.drift_detected) return styles.statusWarning;
    if (status.core_proxy.enabled) return styles.statusActive;
    return styles.statusBadge;
  };

  const proxyBadgeLabel = (status: CoreStatusResponse): string => {
    if (status.core_proxy.decoupled) return 'Decoupled';
    if (status.drift_detected) return 'Drift detected';
    if (status.core_proxy.enabled) return 'Enabled';
    return 'Disabled';
  };

  return (
    <div class={styles.stack}>
      <Show when={error()}>
        <div class={sharedStyles.calloutDanger} role="alert">
          {error()}
        </div>
      </Show>
      <Show when={notice()}>
        <div class={sharedStyles.calloutInfo} role="status">
          {notice()}
        </div>
      </Show>

      <Show
        when={!loading() && coreStatus()}
        fallback={
          <div class={styles.card} role="status">
            Loading security settings...
          </div>
        }
      >
        {(status) => (
          <>
            <section class={styles.card} aria-label="Safe Mode">
              <div class={styles.cardHeader}>
                <div>
                  <h3>Safe Mode</h3>
                  <p class={styles.hint}>
                    Protects managed core containers (Caddy and Authelia) from accidental deletion
                    or conflicting overrides.
                  </p>
                </div>
                <label class={styles.switchControl}>
                  <input
                    type="checkbox"
                    role="switch"
                    aria-label="Safe Mode"
                    class={styles.switchInput}
                    checked={status().safe_mode}
                    disabled={busy()}
                    onChange={(event) => handleSafeModeToggle(event.currentTarget.checked)}
                  />
                  <span class={styles.switchTrack} aria-hidden="true">
                    <span class={styles.switchThumb} />
                  </span>
                </label>
              </div>
              <Show when={confirmDisableSafeMode()}>
                <div class={sharedStyles.calloutNotice} role="alert">
                  <p>
                    Turning off <b>Safe Mode</b> allows manual deletion or replacement of managed
                    core containers (Caddy and Authelia). Existing app containers and data volumes
                    will <b>not</b> be deleted.
                  </p>
                  <div class={styles.actions}>
                    <button
                      type="button"
                      class={sharedStyles.dangerAction}
                      disabled={busy()}
                      onClick={() => void applySafeMode(false)}
                    >
                      Turn off Safe Mode
                    </button>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={busy()}
                      onClick={() => setConfirmDisableSafeMode(false)}
                    >
                      Cancel
                    </button>
                  </div>
                </div>
              </Show>
            </section>

            <section class={styles.card} aria-label="Core Proxy (Caddy)">
              <div class={styles.cardHeader}>
                <div>
                  <h3>Core Reverse Proxy (Caddy)</h3>
                  <p class={styles.hint}>
                    Terminates local HTTPS on ports 80/443 for isolated <code>.local</code> app
                    domains using a file-based Caddyfile.
                  </p>
                </div>
                <span class={proxyBadgeClass(status())}>{proxyBadgeLabel(status())}</span>
              </div>
              <Show when={status().drift_detected || status().core_proxy.decoupled}>
                <div class={sharedStyles.calloutNotice} role="status">
                  {status().core_proxy.decoupled
                    ? `Caddy is decoupled (${status().core_proxy.decoupled_reason || 'manual'}). Re-enable to restore automatic management.`
                    : 'Manual edits were detected in Caddyfile. Homestead will not overwrite them.'}
                </div>
              </Show>
              <div class={styles.actions}>
                <Show
                  when={status().core_proxy.enabled && !status().core_proxy.decoupled}
                  fallback={
                    <button
                      type="button"
                      class={sharedStyles.primaryAction}
                      disabled={busy()}
                      onClick={() =>
                        void runCoreAction(enableCoreProxy, 'Managed Caddy proxy enabled.')
                      }
                    >
                      Enable Caddy
                    </button>
                  }
                >
                  <button
                    type="button"
                    class={sharedStyles.secondaryAction}
                    disabled={busy()}
                    onClick={() =>
                      void runCoreAction(
                        disableCoreProxy,
                        'Caddy stopped. Data volumes and CA certificate were preserved.',
                      )
                    }
                  >
                    Disable Caddy
                  </button>
                  <button
                    type="button"
                    class={sharedStyles.secondaryAction}
                    disabled={busy()}
                    onClick={() =>
                      void runCoreAction(
                        () => decoupleCoreProxy('manual'),
                        'Caddy decoupled for manual control with zero data loss.',
                      )
                    }
                  >
                    Decouple
                  </button>
                </Show>
              </div>
            </section>

            <section class={styles.card} aria-label="Authelia SSO">
              <div class={styles.cardHeader}>
                <div>
                  <h3>Authelia (Passkeys, 2FA &amp; SSO)</h3>
                  <p class={styles.hint}>
                    Optional managed container for WebAuthn Passkeys, TOTP/2FA, and multi-user SSO.
                    Applied opt-in per <code>.local</code> app so mobile clients keep working.
                    Manager&apos;s local admin login always remains independent.
                  </p>
                </div>
                <span
                  class={
                    status().core_proxy.authelia_enabled ? styles.statusActive : styles.statusBadge
                  }
                >
                  {status().core_proxy.authelia_enabled ? 'Enabled' : 'Disabled'}
                </span>
              </div>
              <div class={styles.actions}>
                <Show
                  when={status().core_proxy.authelia_enabled}
                  fallback={
                    <button
                      type="button"
                      class={sharedStyles.primaryAction}
                      disabled={busy()}
                      onClick={() =>
                        void runCoreAction(enableAuthelia, 'Authelia container started.')
                      }
                    >
                      Enable Authelia
                    </button>
                  }
                >
                  <button
                    type="button"
                    class={sharedStyles.secondaryAction}
                    disabled={busy()}
                    onClick={() =>
                      void runCoreAction(
                        disableAuthelia,
                        'Authelia stopped. Users and secrets were preserved.',
                      )
                    }
                  >
                    Disable Authelia
                  </button>
                </Show>
                <button
                  type="button"
                  class={sharedStyles.secondaryAction}
                  disabled={busy()}
                  onClick={() => setShowAddUser((open) => !open)}
                >
                  {showAddUser() ? 'Cancel' : '+ Add user'}
                </button>
              </div>
              <p class={styles.hint}>
                Authelia provides an end-user portal (login, Passkeys, TOTP/2FA) rather than an
                admin dashboard. Manage household users here; changes hot-reload automatically.
              </p>
              <Show when={showAddUser()}>
                <form
                  class={styles.formGrid}
                  onSubmit={(event) => void handleAddAutheliaUser(event)}
                >
                  <div class={styles.field}>
                    <label for="authelia-username">Username</label>
                    <input
                      id="authelia-username"
                      placeholder="alice"
                      value={newUsername()}
                      disabled={busy()}
                      onInput={(event) => setNewUsername(event.currentTarget.value)}
                    />
                  </div>
                  <div class={styles.field}>
                    <label for="authelia-display-name">Display name</label>
                    <input
                      id="authelia-display-name"
                      placeholder="Alice"
                      value={newDisplayName()}
                      disabled={busy()}
                      onInput={(event) => setNewDisplayName(event.currentTarget.value)}
                    />
                  </div>
                  <div class={styles.field}>
                    <label for="authelia-email">Email</label>
                    <input
                      id="authelia-email"
                      type="email"
                      placeholder="alice@homestead.local"
                      value={newEmail()}
                      disabled={busy()}
                      onInput={(event) => setNewEmail(event.currentTarget.value)}
                    />
                  </div>
                  <div class={styles.field}>
                    <label for="authelia-password">Password (10+ characters)</label>
                    <input
                      id="authelia-password"
                      type="password"
                      autocomplete="new-password"
                      value={newUserPassword()}
                      disabled={busy()}
                      onInput={(event) => setNewUserPassword(event.currentTarget.value)}
                    />
                  </div>
                  <label>
                    <input
                      type="checkbox"
                      checked={newUserAdmin()}
                      disabled={busy()}
                      onChange={(event) => setNewUserAdmin(event.currentTarget.checked)}
                    />{' '}
                    Add to <code>admins</code> group
                  </label>
                  <div class={styles.actions}>
                    <button type="submit" class={sharedStyles.primaryAction} disabled={busy()}>
                      Save user
                    </button>
                  </div>
                </form>
              </Show>
              <Show
                when={autheliaUsers().length > 0}
                fallback={<p class={styles.hint}>No household users configured yet.</p>}
              >
                <ul class={styles.sessionList}>
                  <For each={autheliaUsers()}>
                    {(user) => (
                      <li class={styles.sessionItem}>
                        <div class={styles.sessionMeta}>
                          <span class={styles.sessionTitle}>
                            {user.display_name || user.username} ({user.username})
                            <Show when={user.groups.includes('admins')}>
                              <span class={styles.statusActive}>Admin</span>
                            </Show>
                          </span>
                          <span class={styles.sessionSub}>{user.email}</span>
                        </div>
                        <button
                          type="button"
                          class={sharedStyles.secondaryAction}
                          disabled={busy()}
                          onClick={() => void handleRemoveAutheliaUser(user.username)}
                        >
                          Remove
                        </button>
                      </li>
                    )}
                  </For>
                </ul>
              </Show>
            </section>
          </>
        )}
      </Show>

      <section class={styles.card} aria-label="Change Admin Password">
        <div class={styles.cardHeader}>
          <div>
            <h3>Change Local Admin Password</h3>
            <p class={styles.hint}>
              Stored as an Argon2id hash in a separate 0600 file. Changing it signs out all other
              devices.
            </p>
          </div>
        </div>
        <form class={styles.formGrid} onSubmit={(event) => void handleChangePassword(event)}>
          <div class={styles.field}>
            <label for="sec-current-password">Current password</label>
            <input
              id="sec-current-password"
              type="password"
              autocomplete="current-password"
              value={currentPassword()}
              disabled={busy()}
              onInput={(event) => setCurrentPassword(event.currentTarget.value)}
            />
          </div>
          <div class={styles.field}>
            <label for="sec-new-password">New password</label>
            <input
              id="sec-new-password"
              type="password"
              autocomplete="new-password"
              value={newPassword()}
              disabled={busy()}
              onInput={(event) => setNewPassword(event.currentTarget.value)}
            />
          </div>
          <div class={styles.field}>
            <label for="sec-confirm-password">Confirm new password</label>
            <input
              id="sec-confirm-password"
              type="password"
              autocomplete="new-password"
              value={confirmNewPassword()}
              disabled={busy()}
              onInput={(event) => setConfirmNewPassword(event.currentTarget.value)}
            />
          </div>
          <div class={styles.actions}>
            <button type="submit" class={sharedStyles.primaryAction} disabled={busy()}>
              Update password
            </button>
          </div>
        </form>
      </section>

      <section class={styles.card} aria-label="Active Sessions">
        <div class={styles.cardHeader}>
          <div>
            <h3>Active Sessions</h3>
            <p class={styles.hint}>Signed-in browsers holding a valid local admin cookie.</p>
          </div>
          <Show when={sessions().some((s) => !s.current)}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={busy()}
              onClick={() => void handleRevokeOthers()}
            >
              Sign out other sessions
            </button>
          </Show>
        </div>
        <Show
          when={sessions().length > 0}
          fallback={<p class={styles.hint}>No active sessions reported.</p>}
        >
          <ul class={styles.sessionList}>
            <For each={sessions()}>
              {(session) => (
                <li class={styles.sessionItem}>
                  <div class={styles.sessionMeta}>
                    <span class={styles.sessionTitle}>
                      {session.client_ip || 'Unknown client'}
                      <Show when={session.current}>
                        <span class={styles.statusActive}>Current</span>
                      </Show>
                    </span>
                    <span class={styles.sessionSub}>
                      {session.user_agent || 'Browser session'} · Last seen{' '}
                      {new Date(session.last_seen_at).toLocaleString()}
                    </span>
                  </div>
                  <Show when={!session.current}>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={busy()}
                      onClick={() => void handleRevokeSession(session.id)}
                    >
                      Revoke
                    </button>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </section>

      <CATrustPanel onOpenStandalone={props.onOpenCA} />
    </div>
  );
}
