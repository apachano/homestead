import { createMemo, createSignal, For, onMount, Show, type Accessor, type JSX } from 'solid-js';

import { UserModal } from '@/modals/UserModal';
import { getCoreStatus, listAutheliaUsers } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AutheliaUser, CoreStatusResponse } from '@/types/authTypes';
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
 * Top-level Household Users page.
 * Lists/edits Authelia users via UserModal, or points to the external SSO admin portal when external mode is active.
 */
export function UsersPage(props: UsersPageProps): JSX.Element {
  const [coreStatus, setCoreStatus] = createSignal<CoreStatusResponse | undefined>(undefined);
  const [users, setUsers] = createSignal<AutheliaUser[]>([]);
  const [query, setQuery] = createSignal('');
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  const [modalOpen, setModalOpen] = createSignal(false);
  const [editingUser, setEditingUser] = createSignal<AutheliaUser | undefined>(undefined);

  const loadAll = async (): Promise<void> => {
    setError('');
    try {
      const status = await getCoreStatus();
      setCoreStatus(status);
      if ((status.core_proxy.auth_provider ?? 'none') === 'authelia') {
        setUsers(await listAutheliaUsers());
      }
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not load household users'));
    } finally {
      setLoading(false);
    }
  };

  onMount((): void => {
    void loadAll();
  });

  const filteredUsers = createMemo<AutheliaUser[]>(() => {
    const term = query().trim().toLowerCase();
    if (!term) return users();
    return users().filter(
      (user) =>
        user.username.toLowerCase().includes(term) ||
        user.display_name.toLowerCase().includes(term) ||
        user.email.toLowerCase().includes(term) ||
        user.groups.some((group) => group.toLowerCase().includes(term)),
    );
  });

  const knownGroups = createMemo<string[]>(() => {
    const seen = new Set<string>();
    for (const user of users()) {
      for (const group of user.groups) {
        const normalized = group.trim().toLowerCase();
        if (normalized && normalized !== 'homestead-managers' && normalized !== 'admins') {
          seen.add(normalized);
        }
      }
    }
    return [...seen].sort((left, right) => left.localeCompare(right));
  });

  const openAddModal = (): void => {
    setEditingUser(undefined);
    setNotice('');
    setModalOpen(true);
  };

  const openEditModal = (user: AutheliaUser): void => {
    setEditingUser(user);
    setNotice('');
    setModalOpen(true);
  };

  const handleSaved = (message: string): void => {
    setNotice(message);
    void loadAll();
  };

  const authProvider = (): string => coreStatus()?.core_proxy.auth_provider ?? 'none';
  const authPortalURL = (): string => `https://${props.serverName() || 'homestead'}.local/auth`;

  return (
    <section class={styles.page} aria-label="Household users">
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
        when={!loading()}
        fallback={
          <div class={styles.card} role="status">
            Loading users...
          </div>
        }
      >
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
              Enable Authelia (or configure an external SSO provider) in Security &amp; Core to
              manage household user accounts, Passkeys, and 2FA.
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

        <Show when={authProvider() === 'authelia'}>
          <div class={styles.toolbar}>
            <div class={styles.toolbarLeft}>
              <input
                type="search"
                class={styles.searchInput}
                aria-label="Search users"
                placeholder="Search users or groups..."
                value={query()}
                onInput={(event) => setQuery(event.currentTarget.value)}
              />
              <span class={styles.count}>
                {users().length} {users().length === 1 ? 'user' : 'users'}
              </span>
            </div>
            <div class={styles.actions}>
              <a class={styles.portalLink} href={authPortalURL()} target="_blank" rel="noreferrer">
                Passkey &amp; 2FA portal ↗
              </a>
              <button type="button" class={sharedStyles.primaryAction} onClick={openAddModal}>
                + Add user
              </button>
            </div>
          </div>

          <Show
            when={filteredUsers().length > 0}
            fallback={
              <div class={styles.card}>
                <p class={styles.hint}>
                  {users().length === 0
                    ? 'No household users yet. Add your first user to enable Authelia SSO, Passkeys, and 2FA.'
                    : 'No users match your search.'}
                </p>
              </div>
            }
          >
            <div class={styles.grid}>
              <For each={filteredUsers()}>
                {(user) => {
                  const isManager = (): boolean =>
                    user.groups.includes('homestead-managers') || user.groups.includes('admins');
                  const extraGroups = (): string[] =>
                    user.groups.filter((g) => g !== 'homestead-managers' && g !== 'admins');
                  return (
                    <button
                      type="button"
                      class={styles.userCard}
                      aria-label={`Edit ${user.display_name || user.username}`}
                      onClick={() => openEditModal(user)}
                    >
                      <div class={styles.userHeader}>
                        <span class={styles.userName}>{user.display_name || user.username}</span>
                        <Show when={user.disabled}>
                          <span class={styles.badgeDisabled}>Disabled</span>
                        </Show>
                      </div>
                      <p class={styles.userSub}>@{user.username}</p>
                      <p class={styles.userSub}>{user.email}</p>
                      <div class={styles.badges}>
                        <Show when={isManager()}>
                          <span class={styles.badgeManager}>Homestead Manager</span>
                        </Show>
                        <For each={extraGroups()}>
                          {(group) => <span class={styles.badgeGroup}>{group}</span>}
                        </For>
                      </div>
                    </button>
                  );
                }}
              </For>
            </div>
          </Show>
        </Show>
      </Show>

      <Show when={modalOpen()}>
        <UserModal
          user={editingUser()}
          knownGroups={knownGroups()}
          onSaved={handleSaved}
          onClose={() => setModalOpen(false)}
        />
      </Show>
    </section>
  );
}
