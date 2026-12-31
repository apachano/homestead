import { createEffect, createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, ImportedApp } from '@/types/appTypes';
import { validateDomain, validatePort } from '@/utils/formValidators';
import styles from './AppDetailsModal.module.css';

/** Inputs and callbacks for rendering the Configuration tab of an eligible app. */
interface AppConfigurationPanelProps {
  readonly app?: Accessor<AppStack>;
  readonly importedApp?: Accessor<ImportedApp>;
  readonly busy: Accessor<boolean>;
  readonly onSaveConfiguration?: (
    domain: string,
    port: number,
    requireSSO?: boolean,
  ) => Promise<void>;
}

/**
 * Displays app configuration fields only (local address, published port, SSO requirement,
 * and read-only metadata such as restart policy and original import source).
 * @param props - App/import state, busy flag, and save callback.
 * @returns The Configuration tab panel element.
 */
export function AppConfigurationPanel(props: AppConfigurationPanelProps): JSX.Element {
  const [domain, setDomain] = createSignal(props.app?.().domain ?? '');
  const [port, setPort] = createSignal(props.app?.().port ?? 8080);
  const [requireSSO, setRequireSSO] = createSignal(props.app?.().require_sso === true);
  const [isSaving, setIsSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal(false);
  let lastAppName = props.app?.().app_name ?? '';

  createEffect((): void => {
    const app = props.app?.();
    if (!app) return;
    if (app.app_name !== lastAppName) {
      lastAppName = app.app_name;
      setDomain(app.domain);
      setPort(app.port);
      setRequireSSO(app.require_sso === true);
      setError('');
      setSaved(false);
    }
  });

  /** Checks whether the editable route differs from the saved app settings. */
  const hasUnsavedChanges = (): boolean => {
    const app = props.app?.();
    if (!app) return false;
    return (
      domain() !== app.domain || port() !== app.port || requireSSO() !== (app.require_sso === true)
    );
  };

  /** Validates route settings before saving them through the parent. */
  const handleSave = async (): Promise<void> => {
    if (!props.onSaveConfiguration) return;
    const validation = validateDomain(domain()) ?? validatePort(port());
    if (validation) {
      setError(validation);
      setSaved(false);
      return;
    }
    setError('');
    setSaved(false);
    setIsSaving(true);
    try {
      const app = props.app?.();
      const ssoChanged = app !== undefined && requireSSO() !== (app.require_sso === true);
      if (ssoChanged) {
        await props.onSaveConfiguration(domain(), port(), requireSSO());
      } else {
        await props.onSaveConfiguration(domain(), port());
      }
      setSaved(true);
    } catch (saveError) {
      setError(saveError instanceof Error ? saveError.message : 'Could not save app configuration');
    } finally {
      setIsSaving(false);
    }
  };

  return (
    <div class={styles.overview}>
      <Show
        when={props.app?.()}
        fallback={
          <div class={styles.configuration}>
            <h3>Imported Compose Project</h3>
            <p>
              Project <b>{props.importedApp?.().project_name}</b> is tracked as a read-only import.
              Manage routing and Compose edits in the original file on disk.
            </p>
          </div>
        }
      >
        {(app) => (
          <div class={styles.configuration}>
            <h3>Configuration</h3>
            <p>
              Set the local address and the port already published to 127.0.0.1 by the app&apos;s
              Compose file.
            </p>
            <p class={styles.currentAddress}>
              <span class={styles.currentAddressLabel}>Current address</span>
              <Show
                when={validateDomain(app().domain) === null}
                fallback={<span>{app().domain}.local</span>}
              >
                <a
                  class={styles.currentAddressLink}
                  href={`${window.location.protocol}//${app().domain}.local`}
                >
                  {app().domain}.local
                </a>
              </Show>
            </p>
            <div class={styles.configurationFields}>
              <label>
                Local address
                <div class={styles.domainInput}>
                  <input
                    aria-label="Local address"
                    value={domain()}
                    disabled={props.busy() || isSaving()}
                    onInput={(event) => {
                      setSaved(false);
                      setDomain(event.currentTarget.value);
                    }}
                  />
                  <span>.local</span>
                </div>
              </label>
              <label>
                Published port
                <input
                  aria-label="Published port"
                  type="number"
                  value={port()}
                  disabled={props.busy() || isSaving()}
                  onInput={(event) => {
                    setSaved(false);
                    setPort(Number(event.currentTarget.value));
                  }}
                />
              </label>
            </div>
            <label class={sharedStyles.checkboxRow}>
              <input
                type="checkbox"
                checked={requireSSO()}
                disabled={props.busy() || isSaving()}
                onChange={(event) => {
                  setSaved(false);
                  setRequireSSO(event.currentTarget.checked);
                }}
              />
              <span>
                Require SSO (opt-in; leave unchecked for mobile apps like Jellyfin or Home
                Assistant)
              </span>
            </label>
            <Show when={app().restart_policy}>
              <p class={styles.mutedMessage}>
                Restart policy: <code>{app().restart_policy}</code> (read-only)
              </p>
            </Show>
            <Show when={app().original_compose_file}>
              <p class={styles.mutedMessage}>
                Imported from <code>{app().original_compose_file}</code> (original file is no longer
                read by Homestead).
              </p>
            </Show>
            <Show when={hasUnsavedChanges() || isSaving()}>
              <div class={styles.actions}>
                <button
                  type="button"
                  class={sharedStyles.primaryAction}
                  disabled={props.busy() || isSaving()}
                  onClick={() => void handleSave()}
                >
                  {isSaving() ? 'Saving...' : 'Save configuration'}
                </button>
              </div>
            </Show>
            <Show when={error()}>
              <p class={styles.errorMessage} role="alert">
                {error()}
              </p>
            </Show>
            <Show when={saved()}>
              <p class={styles.successMessage} role="status">
                Configuration saved.
              </p>
            </Show>
          </div>
        )}
      </Show>
    </div>
  );
}
