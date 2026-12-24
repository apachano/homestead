import { createSignal, Show, type Accessor, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack } from '@/types/appTypes';
import { validateDomain, validatePort } from '@/utils/formValidators';
import styles from './AppDetailsModal.module.css';

/** Inputs and callbacks needed to render app settings and controls. */
interface AppOverviewPanelProps {
  readonly app: Accessor<AppStack>;
  readonly busy: Accessor<boolean>;
  readonly actionError?: Accessor<string> | undefined;
  readonly onStart: () => void;
  readonly onStop: () => void;
  readonly onDelete: () => void;
  readonly onSaveConfiguration: (domain: string, port: number) => Promise<void>;
}

/** Displays app routing settings and lifecycle actions. */
export function AppOverviewPanel(props: AppOverviewPanelProps): JSX.Element {
  const [domain, setDomain] = createSignal(props.app().domain);
  const [port, setPort] = createSignal(props.app().port);
  const [isSaving, setIsSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal(false);

  /** Checks whether the editable route differs from the saved app settings. */
  const hasUnsavedChanges = (): boolean =>
    domain() !== props.app().domain || port() !== props.app().port;

  /** Validates route settings before saving them through the parent. */
  const handleSave = async (): Promise<void> => {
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
      await props.onSaveConfiguration(domain(), port());
      setSaved(true);
    } catch (saveError) {
      setError(saveError instanceof Error ? saveError.message : 'Could not save app configuration');
    } finally {
      setIsSaving(false);
    }
  };

  return (
    <div class={styles.overview}>
      <div class={styles.configuration}>
        <h3>Configuration</h3>
        <p>Set the local address and the port already published to 127.0.0.1 by the app's Compose file.</p>
        <p class={styles.currentAddress}>
          <span class={styles.currentAddressLabel}>Current address</span>
          <a class={styles.currentAddressLink} href={`http://${props.app().domain}.local`}>
            {props.app().domain}.local
          </a>
        </p>
        <div class={styles.configurationFields}>
          <label>
            Local address
            <div class={styles.domainInput}>
              <input
                aria-label="Local address"
                value={domain()}
                disabled={props.busy() || isSaving()}
                onInput={(event) => setDomain(event.currentTarget.value)}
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
              onInput={(event) => setPort(Number(event.currentTarget.value))}
            />
          </label>
        </div>
        <Show when={hasUnsavedChanges() || isSaving()}>
          <button type="button" class={sharedStyles.secondaryAction} disabled={props.busy() || isSaving()}
            onClick={() => void handleSave()}>
            {isSaving() ? 'Saving...' : 'Save configuration'}
          </button>
        </Show>
        <Show when={error()}><p class={styles.errorMessage} role="alert">{error()}</p></Show>
        <Show when={saved()}><p class={styles.successMessage} role="status">Configuration saved.</p></Show>
      </div>
      <div class={styles.lifecycle}>
        <h3>App actions</h3>
        <div class={styles.actions}>
          <button type="button" class={sharedStyles.secondaryAction}
            disabled={props.busy() || props.app().status !== 'stopped'} onClick={props.onStart}>Start</button>
          <button type="button" class={sharedStyles.secondaryAction}
            disabled={props.busy() || props.app().status !== 'running'} onClick={props.onStop}>Stop</button>
          <button type="button" class={sharedStyles.dangerAction}
            disabled={props.busy()} onClick={props.onDelete}>Delete</button>
        </div>
        <Show when={props.actionError?.()}>
          <div class={sharedStyles.calloutDanger} role="alert">{props.actionError?.()}</div>
        </Show>
      </div>
    </div>
  );
}
