import { createSignal, For, Show, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import styles from './CATrustPanel.module.css';

type PlatformId = 'ios' | 'android' | 'macos' | 'windows' | 'linux';

interface PlatformGuide {
  readonly id: PlatformId;
  readonly label: string;
  readonly steps: readonly string[];
  readonly command?: string;
}

const DEFAULT_PLATFORM_GUIDE: PlatformGuide = {
  id: 'ios',
  label: 'iOS',
  steps: [
    'Download the certificate in Safari and tap Allow when prompted for a configuration profile.',
    'Open Settings → Profile Downloaded and tap Install.',
    'Open Settings → General → About → Certificate Trust Settings.',
    'Enable full trust for the Homestead / Caddy Local Authority root certificate.',
  ],
};

const PLATFORM_GUIDES: readonly PlatformGuide[] = [
  DEFAULT_PLATFORM_GUIDE,
  {
    id: 'android',
    label: 'Android',
    steps: [
      'Download homestead-local-ca.crt to your device.',
      'Open Settings → Security & privacy → More security settings → Encryption & credentials.',
      'Tap Install a certificate → CA certificate → Install anyway.',
      'Select the downloaded homestead-local-ca.crt file.',
    ],
  },
  {
    id: 'macos',
    label: 'macOS',
    steps: [
      'Download and double-click homestead-local-ca.crt to add it to Keychain Access.',
      'Add it to the System keychain and open its info window.',
      'Expand Trust and set "When using this certificate" to Always Trust.',
      'Close the window and authenticate to save the trust setting.',
    ],
  },
  {
    id: 'windows',
    label: 'Windows',
    steps: [
      'Download and double-click homestead-local-ca.crt, then choose Install Certificate.',
      'Select Local Machine and pick "Place all certificates in the following store".',
      'Browse to Trusted Root Certification Authorities and finish the wizard.',
      'Restart your browser so the new local root CA is picked up.',
    ],
  },
  {
    id: 'linux',
    label: 'Linux',
    steps: [
      'Copy homestead-local-ca.crt into your distribution CA anchors directory and refresh the system trust store (note: GNOME’s double-click certificate viewer leaves Import greyed out for root CAs).',
      'For Chrome, Chromium, Brave, or Edge on Linux, also import it into your NSS database using the second command below.',
      'For Firefox, import homestead-local-ca.crt under Settings → Privacy & Security → View Certificates → Authorities.',
    ],
    command:
      'sudo cp ~/Downloads/homestead-local-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates\ncertutil -d sql:$HOME/.pki/nssdb -A -t "C,," -n "Homestead Local CA" -i ~/Downloads/homestead-local-ca.crt',
  },
];

/** Optional display flags for the local root CA trust panel. */
interface CATrustPanelProps {
  readonly standalone?: boolean | undefined;
  readonly onOpenStandalone?: (() => void) | undefined;
}

/**
 * Provides the public local root CA certificate download and per-platform trust steps.
 * @param props - Display mode flags and optional navigation callback.
 * @returns The CA trust guide panel element.
 */
export function CATrustPanel(props: CATrustPanelProps): JSX.Element {
  const [platform, setPlatform] = createSignal<PlatformId>('ios');
  const activeGuide = (): PlatformGuide =>
    PLATFORM_GUIDES.find((guide) => guide.id === platform()) ?? DEFAULT_PLATFORM_GUIDE;

  return (
    <section
      class={props.standalone ? styles.standalone : styles.panel}
      aria-label="Local HTTPS certificate"
    >
      <div class={styles.header}>
        <Show when={props.standalone} fallback={<h3>Local HTTPS Certificate (Root CA)</h3>}>
          <>
            <p class={sharedStyles.eyebrow}>Local HTTPS</p>
            <h2>Trust Homestead on This Device</h2>
          </>
        </Show>
        <p class={styles.description}>
          When the managed Caddy reverse proxy is enabled, every <code>.local</code> app is served
          over HTTPS using a private root certificate generated on your server. Install this public
          certificate once per device to remove browser warnings. The private key never leaves the
          server.
        </p>
      </div>

      <div class={styles.actions}>
        <a
          class={`${sharedStyles.primaryAction} ${styles.downloadLink}`}
          href="/api/core/ca.crt"
          download="homestead-local-ca.crt"
        >
          Download Root CA Certificate
        </a>
        <Show when={!props.standalone}>
          <a
            class={styles.directLink}
            href="/ca"
            onClick={(event) => {
              if (!props.onOpenStandalone) return;
              event.preventDefault();
              props.onOpenStandalone();
            }}
          >
            Open standalone setup page (/ca)
          </a>
        </Show>
      </div>

      <div class={styles.tabs} role="tablist" aria-label="Operating system instructions">
        <For each={PLATFORM_GUIDES}>
          {(guide) => (
            <button
              type="button"
              role="tab"
              aria-selected={platform() === guide.id}
              class={platform() === guide.id ? styles.tabActive : styles.tab}
              onClick={() => setPlatform(guide.id)}
            >
              {guide.label}
            </button>
          )}
        </For>
      </div>

      <div role="tabpanel" aria-label={`${activeGuide().label} instructions`}>
        <ol class={styles.steps}>
          <For each={activeGuide().steps}>{(step) => <li>{step}</li>}</For>
        </ol>
        <Show when={activeGuide().command}>
          {(command) => <pre class={styles.codeHint}>{command()}</pre>}
        </Show>
      </div>
    </section>
  );
}
