import { createEffect, createSignal, For, onMount, Show, type Accessor, type JSX } from 'solid-js';

import { SecurityCorePanel } from '@/components/SecurityCorePanel';
import { useTheme } from '@/context/ThemeContext';
import { getSettings, updateSettings } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AuthProvider, CoreStatusResponse } from '@/types/authTypes';
import {
  CONTAINER_INTERVAL_PRESETS,
  MANAGER_INTERVAL_PRESETS,
  THEME_MODES,
  validateCheckInterval,
  type SettingsPatchRequest,
  type SettingsResponse,
  type ThemeMode,
} from '@/types/settingsTypes';
import { isUpdateChannel, UPDATE_CHANNELS, type UpdateChannel } from '@/types/updateTypes';
import { copyText } from '@/utils/clipboard';
import { getErrorMessage } from '@/utils/errors';
import { validateServerName } from '@/utils/formValidators';
import type { SettingsCategoryId } from '@/utils/routes';
import styles from './SettingsPage.module.css';

/** Allows only http: and https: external SSO admin links to be rendered as hrefs. */
function safeHTTPURL(raw: string | undefined): string | undefined {
  if (!raw) return undefined;
  try {
    const parsed = new URL(raw);
    return parsed.protocol === 'https:' || parsed.protocol === 'http:' ? parsed.href : undefined;
  } catch {
    return undefined;
  }
}

interface SettingsNavItem {
  readonly id: SettingsCategoryId;
  readonly label: string;
}

interface SettingsNavGroup {
  readonly label: string;
  readonly items: readonly SettingsNavItem[];
}

const SETTINGS_NAV_GROUPS: readonly SettingsNavGroup[] = [
  {
    label: 'Appearance',
    items: [{ id: 'theme', label: 'Theme' }],
  },
  {
    label: 'Maintenance',
    items: [{ id: 'updates', label: 'Updates' }],
  },
  {
    label: 'System',
    items: [
      { id: 'security', label: 'Security & Core' },
      { id: 'network', label: 'Network & Access' },
      { id: 'system', label: 'System Info' },
    ],
  },
];

/** Inputs and callbacks for the centralized Settings page. */
interface SettingsPageProps {
  readonly category?: Accessor<SettingsCategoryId>;
  readonly onCategoryChange?: (category: SettingsCategoryId) => void;
  readonly onSaved: (settings: SettingsResponse) => void;
  readonly onResetDismissedBanner: () => void;
  readonly onOpenUpdates: () => void;
  readonly onOpenCA?: () => void;
  readonly onCoreChanged?: (status: CoreStatusResponse) => void;
  readonly safeMode?: Accessor<boolean>;
  readonly authProvider?: Accessor<AuthProvider>;
  readonly ssoAdminURL?: Accessor<string>;
  readonly hasDismissedBanner: Accessor<boolean>;
}

/** Formats an ISO timestamp for compact display, or returns a fallback label. */
function formatTimestamp(raw: string | undefined, fallback: string): string {
  if (!raw) return fallback;
  const parsed = new Date(raw);
  if (Number.isNaN(parsed.getTime())) return fallback;
  return parsed.toLocaleString();
}

/**
 * Displays Discord-inspired categorized server, appearance, update, and read-only system settings.
 * @param props - Save callback, banner reset handler, and updates modal shortcut.
 * @returns The Settings page element.
 */
export function SettingsPage(props: SettingsPageProps): JSX.Element {
  const { setMode } = useTheme();
  const [internalCategory, setInternalCategory] = createSignal<SettingsCategoryId>('theme');
  const activeCategory = (): SettingsCategoryId => props.category?.() ?? internalCategory();
  const selectCategory = (category: SettingsCategoryId): void => {
    setInternalCategory(category);
    props.onCategoryChange?.(category);
  };
  const [loaded, setLoaded] = createSignal<SettingsResponse | undefined>(undefined);
  const [isLoading, setIsLoading] = createSignal(true);
  const [isSaving, setIsSaving] = createSignal(false);
  const [isConfirmingRename, setIsConfirmingRename] = createSignal(false);
  const [copiedURI, setCopiedURI] = createSignal('');
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');

  const [serverName, setServerName] = createSignal('');
  const [updateChannel, setUpdateChannel] = createSignal<UpdateChannel>('stable');
  const [defaultTheme, setDefaultTheme] = createSignal<ThemeMode>('dark');
  const [showBanners, setShowBanners] = createSignal(true);
  const [managerIntervalMode, setManagerIntervalMode] = createSignal<string>('6h');
  const [managerCustomInterval, setManagerCustomInterval] = createSignal('');
  const [containerIntervalMode, setContainerIntervalMode] = createSignal<string>('24h');
  const [containerCustomInterval, setContainerCustomInterval] = createSignal('');

  /** Hydrates form controls from a server SettingsResponse payload. */
  const applyResponseToForm = (data: SettingsResponse): void => {
    setLoaded(data);
    setServerName(data.server_name);
    setUpdateChannel(data.update_channel);
    setDefaultTheme(data.settings.default_theme);
    setShowBanners(data.settings.show_update_banners);

    const mgr = data.settings.manager_update_check_interval;
    if ((MANAGER_INTERVAL_PRESETS as readonly string[]).includes(mgr)) {
      setManagerIntervalMode(mgr);
      setManagerCustomInterval('');
    } else {
      setManagerIntervalMode('custom');
      setManagerCustomInterval(mgr);
    }

    const ctr = data.settings.container_update_check_interval;
    if ((CONTAINER_INTERVAL_PRESETS as readonly string[]).includes(ctr)) {
      setContainerIntervalMode(ctr);
      setContainerCustomInterval('');
    } else {
      setContainerIntervalMode('custom');
      setContainerCustomInterval(ctr);
    }
  };

  /** Fetches the latest settings from the backend. */
  const loadSettings = async (): Promise<void> => {
    setIsLoading(true);
    setError('');
    try {
      const data = await getSettings();
      applyResponseToForm(data);
    } catch (loadError) {
      setError(getErrorMessage(loadError, 'Could not load settings'));
    } finally {
      setIsLoading(false);
    }
  };

  onMount((): void => {
    void loadSettings();
  });

  const resolvedManagerInterval = (): string =>
    managerIntervalMode() === 'custom' ? managerCustomInterval().trim() : managerIntervalMode();

  const resolvedContainerInterval = (): string =>
    containerIntervalMode() === 'custom'
      ? containerCustomInterval().trim()
      : containerIntervalMode();

  const serverNameError = (): string | null =>
    serverName().trim() ? validateServerName(serverName().trim()) : 'Server name is required';

  const managerIntervalError = (): string | null =>
    validateCheckInterval(resolvedManagerInterval(), false);

  const containerIntervalError = (): string | null =>
    validateCheckInterval(resolvedContainerInterval(), true);

  const isSafeModeLocked = (): boolean =>
    props.safeMode !== undefined ? props.safeMode() : loaded()?.settings.safe_mode === true;

  const isSSOActive = (): boolean => {
    const provider = props.authProvider?.();
    return provider === 'rauthy' || provider === 'external';
  };

  const ssoAdminLink = (): string | undefined => safeHTTPURL(props.ssoAdminURL?.());

  const formatHost = (name: string): string =>
    `${name.trim()}${loaded()?.runtime.local_suffix ?? ''}.local`;

  const isRenaming = (): boolean => {
    const current = loaded();
    return current !== undefined && serverName().trim() !== current.server_name;
  };

  const isThemeDirty = (): boolean => {
    const current = loaded();
    return current !== undefined && defaultTheme() !== current.settings.default_theme;
  };

  const isUpdatesDirty = (): boolean => {
    const current = loaded();
    if (!current) return false;
    return (
      updateChannel() !== current.update_channel ||
      resolvedManagerInterval() !== current.settings.manager_update_check_interval ||
      resolvedContainerInterval() !== current.settings.container_update_check_interval ||
      showBanners() !== current.settings.show_update_banners
    );
  };

  const categoryHasChanges = (id: SettingsCategoryId): boolean => {
    if (id === 'network') return isRenaming();
    if (id === 'theme') return isThemeDirty();
    if (id === 'updates') return isUpdatesDirty();
    return false;
  };

  const handleCopyURI = async (value: string): Promise<void> => {
    const ok = await copyText(value);
    if (ok) {
      setCopiedURI(value);
    } else {
      setCopiedURI('');
    }
  };

  const buildPatch = (): SettingsPatchRequest => {
    const current = loaded();
    if (!current) return {};
    const patch: {
      server_name?: string;
      update_channel?: UpdateChannel;
      manager_update_check_interval?: string;
      container_update_check_interval?: string;
      show_update_banners?: boolean;
      default_theme?: ThemeMode;
    } = {};
    if (serverName().trim() !== current.server_name) patch.server_name = serverName().trim();
    if (updateChannel() !== current.update_channel) patch.update_channel = updateChannel();
    if (resolvedManagerInterval() !== current.settings.manager_update_check_interval) {
      patch.manager_update_check_interval = resolvedManagerInterval();
    }
    if (resolvedContainerInterval() !== current.settings.container_update_check_interval) {
      patch.container_update_check_interval = resolvedContainerInterval();
    }
    if (showBanners() !== current.settings.show_update_banners) {
      patch.show_update_banners = showBanners();
    }
    if (defaultTheme() !== current.settings.default_theme) {
      patch.default_theme = defaultTheme();
    }
    return patch;
  };

  const isDirty = (): boolean => Object.keys(buildPatch()).length > 0;

  createEffect((): void => {
    if (!isRenaming()) setIsConfirmingRename(false);
  });

  const handleReset = (): void => {
    const current = loaded();
    if (!current) return;
    applyResponseToForm(current);
    setError('');
    setNotice('');
    setIsConfirmingRename(false);
  };

  const persistPatch = async (patch: SettingsPatchRequest): Promise<void> => {
    setIsSaving(true);
    setError('');
    setNotice('');
    try {
      const updated = await updateSettings(patch);
      applyResponseToForm(updated);
      setIsConfirmingRename(false);
      if (patch.default_theme !== undefined) {
        setMode(updated.settings.default_theme);
      }
      props.onSaved(updated);
      setNotice('Settings saved.');
    } catch (saveError) {
      setError(getErrorMessage(saveError, 'Could not save settings'));
    } finally {
      setIsSaving(false);
    }
  };

  const handleSaveClick = (): void => {
    const validation = serverNameError() ?? managerIntervalError() ?? containerIntervalError();
    if (validation) {
      setError(validation);
      setNotice('');
      return;
    }
    const patch = buildPatch();
    if (Object.keys(patch).length === 0) return;
    if (patch.server_name !== undefined && !isConfirmingRename()) {
      setIsConfirmingRename(true);
      setError('');
      setNotice('');
      return;
    }
    void persistPatch(patch);
  };

  const handleResetBanner = (): void => {
    props.onResetDismissedBanner();
    setNotice('Dismissed update notifications reset.');
  };

  return (
    <section class={styles.page} aria-label="Settings">
      <div class={styles.layout}>
        <nav class={styles.sidebar} aria-label="Settings categories">
          <For each={SETTINGS_NAV_GROUPS}>
            {(group) => (
              <div class={styles.navGroup}>
                <span class={`${sharedStyles.eyebrow} ${styles.navGroupLabel}`}>{group.label}</span>
                <div class={styles.navList}>
                  <For each={group.items}>
                    {(item) => (
                      <button
                        type="button"
                        class={activeCategory() === item.id ? styles.navItemActive : styles.navItem}
                        aria-current={activeCategory() === item.id ? 'page' : undefined}
                        onClick={() => selectCategory(item.id)}
                      >
                        <span>{item.label}</span>
                        <Show when={categoryHasChanges(item.id)}>
                          <span class={styles.dirtyDot} aria-label="Unsaved changes" />
                        </Show>
                      </button>
                    )}
                  </For>
                </div>
              </div>
            )}
          </For>
        </nav>

        <div class={styles.content}>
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
            when={!isLoading() && loaded()}
            fallback={
              <div class={styles.section} role="status">
                Loading settings...
              </div>
            }
          >
            {(data) => (
              <>
                <Show when={activeCategory() === 'theme'}>
                  <header class={styles.panelHeader}>
                    <p class={sharedStyles.eyebrow}>Appearance</p>
                    <h2>Theme</h2>
                    <p>
                      Choose how Homestead Manager looks. Saved as the default for new browsers and
                      applied immediately when you save.
                    </p>
                  </header>
                  <section class={styles.section} aria-label="Theme settings">
                    <fieldset class={styles.themeFieldset}>
                      <legend class={styles.themeLegend}>Default theme</legend>
                      <div class={styles.themeGrid}>
                        <For each={THEME_MODES}>
                          {(theme) => {
                            const selected = (): boolean => defaultTheme() === theme;
                            const label = theme === 'dark' ? 'Dark' : 'Light';
                            return (
                              <label
                                class={selected() ? styles.themeCardSelected : styles.themeCard}
                              >
                                <input
                                  type="radio"
                                  name="default-theme"
                                  class={styles.themeRadio}
                                  value={theme}
                                  checked={selected()}
                                  disabled={isSaving()}
                                  onChange={() => {
                                    setDefaultTheme(theme);
                                    setNotice('');
                                  }}
                                />
                                <div
                                  class={
                                    theme === 'dark'
                                      ? styles.themeSwatchDark
                                      : styles.themeSwatchLight
                                  }
                                  aria-hidden="true"
                                >
                                  <div class={styles.swatchRail} />
                                  <div class={styles.swatchBody}>
                                    <div class={styles.swatchLineShort} />
                                    <div class={styles.swatchLine} />
                                    <div class={styles.swatchLine} />
                                  </div>
                                </div>
                                <div class={styles.themeMeta}>
                                  <span class={styles.themeName}>{label}</span>
                                  <Show when={selected()}>
                                    <span class={styles.themeBadge}>Selected</span>
                                  </Show>
                                </div>
                              </label>
                            );
                          }}
                        </For>
                      </div>
                    </fieldset>
                  </section>
                </Show>

                <Show when={activeCategory() === 'updates'}>
                  <header class={styles.panelHeader}>
                    <p class={sharedStyles.eyebrow}>Maintenance</p>
                    <h2>Updates</h2>
                    <p>
                      Configure release channels, background update-check schedules, and update
                      notifications.
                    </p>
                  </header>
                  <section class={styles.section} aria-label="Updates settings">
                    <div class={styles.settingRow}>
                      <div class={styles.settingCopy}>
                        <label for="settings-update-channel">Release channel</label>
                        <Show when={!data().runtime.updates_enabled}>
                          <p class={styles.fieldHint}>
                            Manager self-updates are disabled on this host.
                          </p>
                        </Show>
                      </div>
                      <div class={styles.settingControl}>
                        <select
                          id="settings-update-channel"
                          aria-label="Release channel"
                          value={updateChannel()}
                          disabled={isSaving() || !data().runtime.updates_enabled}
                          onChange={(event) => {
                            const next = event.currentTarget.value;
                            if (isUpdateChannel(next)) setUpdateChannel(next);
                            setNotice('');
                          }}
                        >
                          <For each={UPDATE_CHANNELS}>
                            {(channel) => <option value={channel}>{channel}</option>}
                          </For>
                        </select>
                      </div>
                    </div>

                    <div class={styles.settingRow}>
                      <div class={styles.settingCopy}>
                        <label for="settings-manager-interval">Manager update check interval</label>
                        <p class={styles.fieldHint}>
                          Last checked:{' '}
                          {formatTimestamp(data().runtime.manager_last_checked_at, 'Never')}
                          {' · '}Next:{' '}
                          {formatTimestamp(data().runtime.manager_next_check_at, 'Not scheduled')}
                        </p>
                        <Show when={managerIntervalError()}>
                          <span class={sharedStyles.fieldError} role="alert">
                            {managerIntervalError()}
                          </span>
                        </Show>
                      </div>
                      <div class={styles.settingControl}>
                        <select
                          id="settings-manager-interval"
                          aria-label="Manager update check interval"
                          value={managerIntervalMode()}
                          disabled={isSaving() || !data().runtime.updates_enabled}
                          onChange={(event) => {
                            setManagerIntervalMode(event.currentTarget.value);
                            setNotice('');
                          }}
                        >
                          <For each={MANAGER_INTERVAL_PRESETS}>
                            {(preset) => <option value={preset}>{preset}</option>}
                          </For>
                          <option value="custom">Custom...</option>
                        </select>
                        <Show when={managerIntervalMode() === 'custom'}>
                          <input
                            aria-label="Custom manager update check interval"
                            placeholder="e.g. 90m, 2d"
                            value={managerCustomInterval()}
                            disabled={isSaving() || !data().runtime.updates_enabled}
                            onInput={(event) => {
                              setManagerCustomInterval(event.currentTarget.value);
                              setNotice('');
                            }}
                          />
                        </Show>
                      </div>
                    </div>

                    <div class={styles.settingRow}>
                      <div class={styles.settingCopy}>
                        <label for="settings-container-interval">
                          Container image check interval
                        </label>
                        <p class={styles.fieldHint}>
                          Last checked:{' '}
                          {formatTimestamp(data().runtime.container_last_checked_at, 'Never')}
                          {' · '}Next:{' '}
                          {formatTimestamp(data().runtime.container_next_check_at, 'Disabled')}
                        </p>
                        <Show when={containerIntervalError()}>
                          <span class={sharedStyles.fieldError} role="alert">
                            {containerIntervalError()}
                          </span>
                        </Show>
                      </div>
                      <div class={styles.settingControl}>
                        <select
                          id="settings-container-interval"
                          aria-label="Container image check interval"
                          value={containerIntervalMode()}
                          disabled={isSaving()}
                          onChange={(event) => {
                            setContainerIntervalMode(event.currentTarget.value);
                            setNotice('');
                          }}
                        >
                          <For each={CONTAINER_INTERVAL_PRESETS}>
                            {(preset) => (
                              <option value={preset}>{preset === 'off' ? 'Off' : preset}</option>
                            )}
                          </For>
                          <option value="custom">Custom...</option>
                        </select>
                        <Show when={containerIntervalMode() === 'custom'}>
                          <input
                            aria-label="Custom container image check interval"
                            placeholder="e.g. 90m, 3d"
                            value={containerCustomInterval()}
                            disabled={isSaving()}
                            onInput={(event) => {
                              setContainerCustomInterval(event.currentTarget.value);
                              setNotice('');
                            }}
                          />
                        </Show>
                      </div>
                    </div>

                    <div class={styles.settingRow}>
                      <div class={styles.settingCopy}>
                        <label for="settings-show-banners">Show update notification banners</label>
                        <p class={styles.fieldHint}>
                          Display a banner on the dashboard when a newer Homestead Manager release
                          is available. Rollback alerts always stay visible.
                        </p>
                      </div>
                      <label class={styles.switchControl}>
                        <input
                          id="settings-show-banners"
                          type="checkbox"
                          role="switch"
                          aria-label="Show update notification banners"
                          class={styles.switchInput}
                          checked={showBanners()}
                          disabled={isSaving()}
                          onChange={(event) => {
                            setShowBanners(event.currentTarget.checked);
                            setNotice('');
                          }}
                        />
                        <span class={styles.switchTrack} aria-hidden="true">
                          <span class={styles.switchThumb} />
                        </span>
                      </label>
                    </div>

                    <div class={styles.settingBlock}>
                      <div class={styles.actionRow}>
                        <button
                          type="button"
                          class={sharedStyles.secondaryAction}
                          onClick={props.onOpenUpdates}
                        >
                          Open Manager Updates
                        </button>
                        <Show when={props.hasDismissedBanner()}>
                          <button
                            type="button"
                            class={sharedStyles.secondaryAction}
                            onClick={handleResetBanner}
                          >
                            Reset dismissed notifications
                          </button>
                        </Show>
                      </div>
                    </div>
                  </section>
                </Show>

                <Show when={activeCategory() === 'security'}>
                  <header class={styles.panelHeader}>
                    <p class={sharedStyles.eyebrow}>System</p>
                    <h2>Security &amp; Core</h2>
                    <p>
                      Manage Safe Mode, core Caddy/Rauthy services, recovery code, active sessions,
                      and local HTTPS root CA trust.
                    </p>
                  </header>
                  <SecurityCorePanel
                    onOpenCA={props.onOpenCA}
                    onCoreChanged={props.onCoreChanged}
                  />
                </Show>

                <Show when={activeCategory() === 'network'}>
                  <header class={styles.panelHeader}>
                    <p class={sharedStyles.eyebrow}>System</p>
                    <h2>Network &amp; Access</h2>
                    <p>
                      Bind addresses and LAN allowlists are configured on the host to prevent
                      accidental lockout.
                    </p>
                  </header>
                  <section class={styles.section} aria-label="Network and Access details">
                    <dl class={styles.infoGrid}>
                      <div class={styles.infoItem}>
                        <dt>API address</dt>
                        <dd>
                          <code>{data().runtime.api_addr}</code>
                        </dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Proxy address</dt>
                        <dd>
                          <code>{data().runtime.proxy_addr}</code>
                        </dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Admin interfaces</dt>
                        <dd>
                          {data().runtime.admin_interfaces.length > 0
                            ? data().runtime.admin_interfaces.join(', ')
                            : 'Auto-detected private LAN'}
                        </dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Admin subnets</dt>
                        <dd>
                          {data().runtime.admin_subnets.length > 0
                            ? data().runtime.admin_subnets.join(', ')
                            : 'Auto-detected RFC 1918'}
                        </dd>
                      </div>
                    </dl>
                    <div class={styles.settingBlock}>
                      <span class={styles.fieldLabel}>Active hostnames</span>
                      <ul class={styles.hostList}>
                        <For each={data().runtime.hostnames}>
                          {(hostname) => <li class={styles.hostChip}>{hostname}</li>}
                        </For>
                      </ul>
                    </div>
                  </section>
                  <section class={styles.section} aria-label="Server hostname settings">
                    <div class={styles.settingRow}>
                      <div class={styles.settingCopy}>
                        <label for="settings-server-name">Server hostname (Advanced)</label>
                        <p class={styles.fieldHint}>
                          Admin URL: <code>{formatHost(serverName() || data().server_name)}</code>
                        </p>
                        <Show when={isSafeModeLocked()}>
                          <p class={styles.fieldHint}>
                            Changing the hostname updates <code>.local</code> URLs and SSO callback
                            URIs. Turn off Safe Mode in Security &amp; Core to change it.
                          </p>
                        </Show>
                        <Show when={serverNameError()}>
                          <span class={sharedStyles.fieldError} role="alert">
                            {serverNameError()}
                          </span>
                        </Show>
                      </div>
                      <div class={styles.settingControl}>
                        <div class={styles.domainInput}>
                          <input
                            id="settings-server-name"
                            aria-label="Server hostname"
                            value={serverName()}
                            disabled={isSaving() || isSafeModeLocked()}
                            aria-invalid={Boolean(serverNameError())}
                            onInput={(event) => {
                              setServerName(event.currentTarget.value);
                              setNotice('');
                            }}
                          />
                          <span class={styles.domainSuffix}>.local</span>
                        </div>
                      </div>
                    </div>
                  </section>
                </Show>

                <Show when={activeCategory() === 'system'}>
                  <header class={styles.panelHeader}>
                    <p class={sharedStyles.eyebrow}>System</p>
                    <h2>System Info</h2>
                    <p>Read-only runtime metadata reported by Homestead Manager.</p>
                  </header>
                  <section class={styles.section} aria-label="System Info details">
                    <dl class={styles.infoGrid}>
                      <div class={styles.infoItem}>
                        <dt>Version</dt>
                        <dd>v{data().runtime.version || 'dev'}</dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Commit</dt>
                        <dd>
                          <code>{data().runtime.commit || 'unknown'}</code>
                        </dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Build time</dt>
                        <dd>{formatTimestamp(data().runtime.build_time, 'Unknown')}</dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Updater service</dt>
                        <dd>{data().runtime.updater_available ? 'Available' : 'Not installed'}</dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Docker proxy</dt>
                        <dd>{data().runtime.docker_reachable ? 'Reachable' : 'Unavailable'}</dd>
                      </div>
                      <div class={styles.infoItem}>
                        <dt>Log level</dt>
                        <dd>{data().runtime.log_level}</dd>
                      </div>
                    </dl>
                  </section>
                </Show>

                <Show when={isConfirmingRename()}>
                  <div class={sharedStyles.calloutNotice} role="alert">
                    <p>
                      Renaming this server changes its URL from{' '}
                      <b>{formatHost(data().server_name)}</b> to <b>{formatHost(serverName())}</b>.
                      Update any existing bookmarks after saving.
                    </p>
                    <Show when={isSSOActive()}>
                      <p class={styles.fieldHint}>
                        <b>SSO is active:</b> renaming will break SSO login until you update the
                        redirect URIs in your SSO client. Keep your break-glass recovery code handy.
                      </p>
                      <ul class={styles.hostList}>
                        <For
                          each={[
                            {
                              label: 'Redirect URI',
                              value: `https://${formatHost(serverName())}/api/auth/oidc/callback`,
                            },
                            {
                              label: 'Post-logout URI',
                              value: `https://${formatHost(serverName())}/`,
                            },
                            {
                              label: 'Client URI',
                              value: `https://${formatHost(serverName())}`,
                            },
                          ]}
                        >
                          {(item) => (
                            <li class={styles.hostChip}>
                              <span>
                                <b>{item.label}:</b> <code>{item.value}</code>
                              </span>{' '}
                              <button
                                type="button"
                                class={styles.resetLink}
                                onClick={() => void handleCopyURI(item.value)}
                              >
                                {copiedURI() === item.value ? 'Copied' : 'Copy'}
                              </button>
                            </li>
                          )}
                        </For>
                      </ul>
                      <Show when={ssoAdminLink()}>
                        {(adminURL) => (
                          <p class={styles.fieldHint}>
                            <a href={adminURL()} target="_blank" rel="noreferrer">
                              Open SSO admin UI ↗
                            </a>
                          </p>
                        )}
                      </Show>
                    </Show>
                    <div class={styles.actionRow}>
                      <button
                        type="button"
                        class={sharedStyles.primaryAction}
                        disabled={isSaving()}
                        onClick={() => void persistPatch(buildPatch())}
                      >
                        {isSaving() ? 'Saving...' : 'Confirm rename & save'}
                      </button>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        disabled={isSaving()}
                        onClick={() => setIsConfirmingRename(false)}
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                </Show>

                <Show when={!isConfirmingRename() && isDirty()}>
                  <div class={styles.saveBar} role="region" aria-label="Unsaved changes">
                    <p class={styles.saveBarMessage}>Careful — you have unsaved changes!</p>
                    <div class={styles.actionRow}>
                      <button
                        type="button"
                        class={styles.resetLink}
                        disabled={isSaving()}
                        onClick={handleReset}
                      >
                        Reset
                      </button>
                      <button
                        type="button"
                        class={sharedStyles.primaryAction}
                        disabled={isSaving()}
                        onClick={handleSaveClick}
                      >
                        {isSaving() ? 'Saving...' : 'Save changes'}
                      </button>
                    </div>
                  </div>
                </Show>
              </>
            )}
          </Show>
        </div>
      </div>
    </section>
  );
}
