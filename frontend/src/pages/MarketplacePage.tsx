import { createEffect, For, Show, type Accessor, type JSX } from 'solid-js';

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
  readonly highlightedID?: Accessor<string>;
  readonly onClearHighlight?: () => void;
  readonly onInstall: (id: string) => void;
}

/**
 * Renders approved catalog apps, optional deep-link highlight/notice, and one-click install controls.
 * @param props - Catalog data, installed app state, optional deep-link ID, and install callback.
 * @returns The marketplace section element.
 */
export function MarketplacePage(props: MarketplacePageProps): JSX.Element {
  const cardRefs = new Map<string, HTMLElement>();

  const targetID = (): string => props.highlightedID?.() ?? '';
  const hasMatch = (): boolean => {
    const id = targetID();
    return id !== '' && props.catalog().some((entry) => entry.id === id);
  };
  const missingTarget = (): string => {
    const id = targetID();
    if (!id || !props.loaded() || hasMatch()) return '';
    return id;
  };

  createEffect((): void => {
    const id = targetID();
    if (!id || !props.loaded()) return;
    const card = cardRefs.get(id);
    if (!card) return;
    card.focus({ preventScroll: false });
    if (typeof card.scrollIntoView === 'function') {
      card.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  });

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
      <Show when={missingTarget()}>
        {(missingID) => (
          <div class={`${sharedStyles.calloutInfo} ${styles.marketplaceNotice}`} role="status">
            <span>
              App <b>{missingID()}</b> was not found in this server&apos;s local catalog.
            </span>
            <Show when={props.onClearHighlight}>
              <button
                type="button"
                class={sharedStyles.secondaryAction}
                onClick={() => props.onClearHighlight?.()}
              >
                Dismiss
              </button>
            </Show>
          </div>
        )}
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
                const isHighlighted = (): boolean => targetID() !== '' && entry.id === targetID();
                return (
                  <article
                    ref={(el) => {
                      cardRefs.set(entry.id, el);
                    }}
                    class={
                      isHighlighted() ? styles.marketplaceCardHighlighted : styles.marketplaceCard
                    }
                    data-highlighted={isHighlighted() ? 'true' : undefined}
                    tabIndex={isHighlighted() ? -1 : undefined}
                    aria-busy={isInstalling()}
                  >
                    <div class={styles.cardHeader}>
                      <span class={styles.category}>{entry.category}</span>
                      <Show when={isHighlighted()}>
                        <span class={styles.category}>Selected</span>
                      </Show>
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
