import { createSignal, Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { sharedStyles } from '@/styles/sharedStyles';
import styles from './RecoveryCodeModal.module.css';

interface RecoveryCodeModalProps {
  readonly code: string;
  readonly confirmLabel: string;
  readonly showInvalidatedNotice?: boolean;
  readonly standalone?: boolean;
  readonly onConfirm: () => void;
}

/** Copies text via Clipboard API when available, falling back to execCommand on HTTP LAN origins. */
async function copyText(value: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value);
      return true;
    } catch {
      // Fall through to legacy selection copy for insecure HTTP LAN origins.
    }
  }
  const textarea = document.createElement('textarea');
  textarea.value = value;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  try {
    return typeof document.execCommand === 'function' && document.execCommand('copy');
  } catch {
    return false;
  } finally {
    document.body.removeChild(textarea);
  }
}

/**
 * Shared one-time break-glass recovery code disclosure dialog used by both
 * first-run setup (standalone) and Security & Core regeneration (modal).
 */
export function RecoveryCodeModal(props: RecoveryCodeModalProps): JSX.Element {
  const [copied, setCopied] = createSignal(false);
  const [copyError, setCopyError] = createSignal('');
  const [savedConfirmed, setSavedConfirmed] = createSignal(false);

  const handleCopy = async (): Promise<void> => {
    const ok = await copyText(props.code);
    setCopied(ok);
    setCopyError(ok ? '' : 'Copy failed — select and copy the code manually.');
  };

  const handleDismiss = (): void => {
    if (savedConfirmed()) props.onConfirm();
  };

  const content = (
    <>
      <div class={styles.header}>
        <p class={sharedStyles.eyebrow}>Recovery</p>
        <h2 id="recovery-code-title">
          {props.showInvalidatedNotice ? 'New recovery code' : 'Save your recovery code'}
        </h2>
      </div>

      <p class={styles.copy}>
        This code is displayed <b>once</b> — store it somewhere safe now. It lets you sign in even
        if Docker, Caddy, or Rauthy are down.
      </p>

      <Show when={props.showInvalidatedNotice}>
        <p class={styles.copy}>
          Your previous recovery code has been <b>invalidated</b>, and other active sessions were
          signed out.
        </p>
      </Show>

      <div class={styles.codeRow} role="status">
        <code class={styles.code} aria-label="Break-glass recovery code">
          {props.code}
        </code>
        <button type="button" class={styles.copyButton} onClick={() => void handleCopy()}>
          {copied() ? 'Copied' : 'Copy'}
        </button>
      </div>
      <Show when={copyError()}>
        <p class={sharedStyles.calloutDanger} role="alert">
          {copyError()}
        </p>
      </Show>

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
        onClick={props.onConfirm}
      >
        {props.confirmLabel}
      </button>
    </>
  );

  if (props.standalone) {
    return (
      <section class={styles.card} aria-label="Save recovery code">
        {content}
      </section>
    );
  }

  const dialogRef = useFocusTrap(handleDismiss);
  return (
    <div class={sharedStyles.modalBackdrop} role="presentation">
      <div
        ref={dialogRef}
        class={sharedStyles.modalDialog}
        role="dialog"
        aria-modal="true"
        aria-labelledby="recovery-code-title"
        tabindex="-1"
      >
        {content}
      </div>
    </div>
  );
}
