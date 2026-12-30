import { createSignal, Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { deleteAutheliaUser, saveAutheliaUser } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AutheliaUser } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './UserModal.module.css';

const MANAGER_GROUP = 'homestead-managers';

interface UserModalProps {
  readonly user?: AutheliaUser | undefined;
  readonly onSaved: (message: string) => void;
  readonly onClose: () => void;
}

/**
 * Add/Edit modal for Authelia household users with Homestead Manager role toggle,
 * optional custom groups, password reset, disable toggle, and confirmed removal.
 */
export function UserModal(props: UserModalProps): JSX.Element {
  const isEditing = (): boolean => props.user !== undefined;
  const initialGroups = props.user?.groups ?? [];
  const initialIsManager =
    initialGroups.includes(MANAGER_GROUP) || initialGroups.includes('admins');
  const initialExtraGroups = initialGroups
    .filter((group) => group !== MANAGER_GROUP && group !== 'admins')
    .join(', ');

  const [username, setUsername] = createSignal(props.user?.username ?? '');
  const [displayName, setDisplayName] = createSignal(props.user?.display_name ?? '');
  const [email, setEmail] = createSignal(props.user?.email ?? '');
  const [password, setPassword] = createSignal('');
  const [isManager, setIsManager] = createSignal(initialIsManager);
  const [extraGroups, setExtraGroups] = createSignal(initialExtraGroups);
  const [disabled, setDisabled] = createSignal(props.user?.disabled ?? false);
  const [confirmRemove, setConfirmRemove] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');

  const dialogRef = useFocusTrap(() => {
    if (!busy()) props.onClose();
  });

  const handleSave = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');
    if (!isEditing() && password().length < 10) {
      setError('Password must be at least 10 characters.');
      return;
    }
    if (isEditing() && password().length > 0 && password().length < 10) {
      setError('New password must be at least 10 characters.');
      return;
    }
    const groups = extraGroups()
      .split(',')
      .map((item) => item.trim().toLowerCase())
      .filter((item) => item.length > 0 && item !== MANAGER_GROUP && item !== 'admins');
    if (isManager()) {
      groups.unshift(MANAGER_GROUP);
    }

    setBusy(true);
    try {
      const payload = {
        username: username().trim().toLowerCase(),
        display_name: displayName().trim(),
        email: email().trim(),
        groups,
        disabled: disabled(),
        ...(password().length > 0 ? { password: password() } : {}),
      };
      await saveAutheliaUser(payload);
      props.onSaved(
        isEditing()
          ? `Updated ${payload.username}. Authelia reloads changes automatically.`
          : `Added ${payload.username}. They can enroll a Passkey or 2FA after signing in.`,
      );
      props.onClose();
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not save user'));
    } finally {
      setBusy(false);
    }
  };

  const handleRemove = async (): Promise<void> => {
    const target = props.user;
    if (!target) return;
    setBusy(true);
    setError('');
    try {
      await deleteAutheliaUser(target.username);
      props.onSaved(`Removed user ${target.username}.`);
      props.onClose();
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not remove user'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      class={sharedStyles.modalBackdrop}
      role="presentation"
      onClick={(event) => {
        if (event.target === event.currentTarget && !busy()) props.onClose();
      }}
    >
      <div
        ref={dialogRef}
        class={sharedStyles.modalDialog}
        role="dialog"
        aria-modal="true"
        aria-label={isEditing() ? `Edit ${props.user?.username}` : 'Add user'}
      >
        <div class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Household User</p>
            <h2>{isEditing() ? props.user?.display_name || props.user?.username : 'Add User'}</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={busy()}
            onClick={props.onClose}
          >
            ×
          </button>
        </div>

        <Show when={error()}>
          <div class={sharedStyles.calloutDanger} role="alert">
            {error()}
          </div>
        </Show>

        <form class={styles.form} onSubmit={(event) => void handleSave(event)}>
          <div class={styles.field}>
            <label for="user-username">Username</label>
            <input
              id="user-username"
              placeholder="alice"
              value={username()}
              disabled={isEditing() || busy()}
              onInput={(event) => setUsername(event.currentTarget.value)}
            />
          </div>

          <div class={styles.field}>
            <label for="user-display-name">Display name</label>
            <input
              id="user-display-name"
              placeholder="Alice"
              value={displayName()}
              disabled={busy()}
              onInput={(event) => setDisplayName(event.currentTarget.value)}
            />
          </div>

          <div class={styles.field}>
            <label for="user-email">Email</label>
            <input
              id="user-email"
              type="email"
              placeholder="alice@homestead.local"
              value={email()}
              disabled={busy()}
              onInput={(event) => setEmail(event.currentTarget.value)}
            />
          </div>

          <div class={styles.field}>
            <label for="user-password">
              {isEditing() ? 'Reset password (optional)' : 'Password (10+ characters)'}
            </label>
            <input
              id="user-password"
              type="password"
              autocomplete="new-password"
              placeholder={isEditing() ? 'Leave blank to keep current password' : ''}
              value={password()}
              disabled={busy()}
              onInput={(event) => setPassword(event.currentTarget.value)}
            />
          </div>

          <div class={styles.toggleRow}>
            <div class={styles.toggleCopy}>
              <strong>Homestead Manager access</strong>
              <span class={styles.hint}>
                Allows signing into Homestead Manager via Authelia (<code>{MANAGER_GROUP}</code>).
              </span>
            </div>
            <input
              type="checkbox"
              aria-label="Homestead Manager access"
              checked={isManager()}
              disabled={busy()}
              onChange={(event) => setIsManager(event.currentTarget.checked)}
            />
          </div>

          <div class={styles.field}>
            <label for="user-groups">Additional groups (optional)</label>
            <input
              id="user-groups"
              placeholder="e.g. family, media"
              value={extraGroups()}
              disabled={busy()}
              onInput={(event) => setExtraGroups(event.currentTarget.value)}
            />
            <span class={styles.hint}>Comma-separated groups for app-level access rules.</span>
          </div>

          <Show when={isEditing()}>
            <div class={styles.toggleRow}>
              <div class={styles.toggleCopy}>
                <strong>Account disabled</strong>
                <span class={styles.hint}>Blocks new sign-ins without deleting the account.</span>
              </div>
              <input
                type="checkbox"
                aria-label="Account disabled"
                checked={disabled()}
                disabled={busy()}
                onChange={(event) => setDisabled(event.currentTarget.checked)}
              />
            </div>
          </Show>

          <Show when={isEditing() && confirmRemove()}>
            <div class={sharedStyles.calloutNotice} role="alert">
              <p>
                Remove <b>{props.user?.username}</b> from Authelia? They will immediately lose
                access to SSO-protected apps and Homestead Manager.
              </p>
              <div class={styles.rightActions}>
                <button
                  type="button"
                  class={sharedStyles.dangerAction}
                  disabled={busy()}
                  onClick={() => void handleRemove()}
                >
                  Confirm remove
                </button>
                <button
                  type="button"
                  class={sharedStyles.secondaryAction}
                  disabled={busy()}
                  onClick={() => setConfirmRemove(false)}
                >
                  Cancel
                </button>
              </div>
            </div>
          </Show>

          <div class={styles.actions}>
            <Show when={isEditing() && !confirmRemove()} fallback={<span />}>
              <button
                type="button"
                class={sharedStyles.dangerAction}
                disabled={busy()}
                onClick={() => setConfirmRemove(true)}
              >
                Remove user
              </button>
            </Show>
            <div class={styles.rightActions}>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                disabled={busy()}
                onClick={props.onClose}
              >
                Cancel
              </button>
              <button type="submit" class={sharedStyles.primaryAction} disabled={busy()}>
                {busy() ? 'Saving...' : isEditing() ? 'Save changes' : 'Add user'}
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  );
}
