import { For, Show, type Accessor, type JSX } from 'solid-js';

import { sharedStyles } from '@/styles/sharedStyles';
import type { AppStack, MarketplaceApp } from '@/types/appTypes';
import styles from '@/App.module.css';

/** Inputs required to render the approved app marketplace catalog. */
interface MarketplacePageProps {
  readonly catalog: Accessor<MarketplaceApp[]>;
  readonly loaded: Accessor<boolean>;
  readonly apps: Accessor<AppStack[]>;
  readonly dockerReachable: Accessor<boolean>;
  readonly pending: Accessor<Record<string, boolean>>;
  readonly onInstall: (id: string) => void;
}

/**
 * Renders approved catalog apps and one-click install controls.
 * @param props - Catalog data, installed app state, and install callback.
 * @returns The marketplace section element.
 */
export function MarketplacePage(props: MarketplacePageProps): JSX.Element {
  return (
    <section>
      <div class={styles.marketplaceIntro}>
        <p class={sharedStyles.eyebrow}>Curated for Homestead</p>
        <h2>Approved apps</h2>
        <p>
          Install an app with one click. The available list is managed by this server's local
          catalog.
        </p>
      </div>
      <Show when={!props.dockerReachable()}>
        <section class={styles.bannerDanger} role="alert">
          Docker is unavailable. Marketplace installs are disabled.
        </section>
      </Show>
      <Show
        when={props.loaded()}
        fallback={<section class={styles.empty}>Loading approved apps...</section>}
      >
        <Show
          when={props.catalog().length > 0}
          fallback={
            <section class={styles.empty}>
              No approved apps are configured in the local catalog.
            </section>
          }
        >
          <div class={styles.marketplaceGrid}>
            <For each={props.catalog()}>
              {(entry) => {
                const isInstalling = (): boolean => props.pending()[entry.id] === true;
                const isInstalled = (): boolean =>
                  props.apps().some((app) => app.app_name === entry.app_name);
                return (
                  <article class={styles.marketplaceCard} aria-busy={isInstalling()}>
                    <div class={styles.cardHeader}>
                      <span class={styles.category}>{entry.category}</span>
                    </div>
                    <h3>{entry.name}</h3>
                    <p>{entry.description}</p>
                    <p class={styles.marketplaceMeta}>
                      Installs as <b>{entry.app_name}</b> at <b>{entry.domain}.local</b>
                    </p>
                    <button
                      type="button"
                      class={sharedStyles.primaryAction}
                      disabled={isInstalling() || isInstalled() || !props.dockerReachable()}
                      onClick={() => props.onInstall(entry.id)}
                    >
                      {isInstalling() ? 'Installing...' : isInstalled() ? 'Installed' : 'Install'}
                    </button>
                  </article>
                );
              }}
            </For>
          </div>
        </Show>
      </Show>
    </section>
  );
}
