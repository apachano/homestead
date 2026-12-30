import { createMemo, createSignal, For, Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { deleteAutheliaUser, saveAutheliaUser } from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AutheliaUser } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './UserModal.module.css';

const MANAGER_GROUP = 'homestead-managers';
// Matches autheliaGroupPattern in backend/internal/core/authelia_users.go.
const GROUP_NAME_PATTERN = /^[a-z0-9][a-z0-9._-]{0,31}$/;

interface UserModalProps {
  readonly user?: AutheliaUser | undefined;
  readonly knownGroups?: readonly string[] | undefined;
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
    .sort((left, right) => left.localeCompare(right));

  const [username, setUsername] = createSignal(props.user?.username ?? '');
  const [displayName, setDisplayName] = createSignal(props.user?.display_name ?? '');
  const [email, setEmail] = createSignal(props.user?.email ?? '');
  const [password, setPassword] = createSignal('');
  const [isManager, setIsManager] = createSignal(initialIsManager);
  const [selectedGroups, setSelectedGroups] = createSignal<string[]>(initialExtraGroups);
  const [groupInput, setGroupInput] = createSignal('');
  const [groupError, setGroupError] = createSignal('');
  const [disabled, setDisabled] = createSignal(props.user?.disabled ?? false);
  const [confirmRemove, setConfirmRemove] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');

  const availableSuggestions = createMemo<string[]>(() => {
    const chosen = new Set(selectedGroups());
    return (props.knownGroups ?? []).filter(
      (group) => group !== MANAGER_GROUP && group !== 'admins' && !chosen.has(group),
    );
  });

  const addGroup = (raw: string): void => {
    const normalized = raw.trim().toLowerCase();
    if (!normalized) {
      setGroupError('');
      return;
    }
    if (normalized === MANAGER_GROUP || normalized === 'admins') {
      setIsManager(true);
      setGroupInput('');
      setGroupError('');
      return;
    }
    if (!GROUP_NAME_PATTERN.test(normalized)) {
      setGroupError('Use 1-32 lowercase letters, numbers, dots, underscores, or hyphens.');
      return;
    }
    if (selectedGroups().includes(normalized)) {
      setGroupError(`"${normalized}" is already added.`);
      return;
    }
    setSelectedGroups((current) =>
      [...current, normalized].sort((left, right) => left.localeCompare(right)),
    );
    setGroupInput('');
    setGroupError('');
  };

  const removeGroup = (group: string): void => {
    setSelectedGroups((current) => current.filter((item) => item !== group));
  };

  const handleGroupKeyDown = (event: KeyboardEvent): void => {
    if (event.key === 'Enter') {
      event.preventDefault();
      addGroup(groupInput());
      return;
    }
    if (event.key === 'Backspace' && groupInput() === '' && selectedGroups().length > 0) {
      setSelectedGroups((current) => current.slice(0, -1));
    }
  };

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
    // Intentional UX contract: only confirmed group chips are saved. Any unsubmitted draft text
    // left in groupInput without pressing Enter/Add is deliberately discarded (also stated inline
    // in the field hint below) so saving never silently commits an unintended or half-typed group.
    const groups = [...selectedGroups()];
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
            <Show when={selectedGroups().length > 0}>
              <div class={styles.chipList} aria-label="Selected groups">
                <For each={selectedGroups()}>
                  {(group) => (
                    <span class={styles.chip}>
                      {group}
                      <button
                        type="button"
                        class={styles.chipRemove}
                        aria-label={`Remove group ${group}`}
                        disabled={busy()}
                        onClick={() => removeGroup(group)}
                      >
                        ×
                      </button>
                    </span>
                  )}
                </For>
              </div>
            </Show>
            <div class={styles.groupInputRow}>
              <input
                id="user-groups"
                placeholder="Type a group and press Enter"
                value={groupInput()}
                disabled={busy()}
                aria-invalid={groupError() ? 'true' : undefined}
                onInput={(event) => {
                  setGroupInput(event.currentTarget.value);
                  if (groupError()) setGroupError('');
                }}
                onKeyDown={handleGroupKeyDown}
              />
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                disabled={busy() || groupInput().trim().length === 0}
                onClick={() => addGroup(groupInput())}
              >
                Add
              </button>
            </div>
            <Show when={groupError()}>
              <span class={styles.groupError} role="alert">
                {groupError()}
              </span>
            </Show>
            <Show when={availableSuggestions().length > 0}>
              <div class={styles.suggestions} aria-label="Existing groups">
                <span class={styles.hint}>Existing:</span>
                <For each={availableSuggestions()}>
                  {(group) => (
                    <button
                      type="button"
                      class={styles.suggestionButton}
                      disabled={busy()}
                      onClick={() => addGroup(group)}
                    >
                      + {group}
                    </button>
                  )}
                </For>
              </div>
            </Show>
            <span class={styles.hint}>
              Press Enter or click Add to confirm a group. Unconfirmed text is ignored on save.
            </span>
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
