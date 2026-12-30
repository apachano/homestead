import { createSignal, For, onMount, Show, type JSX } from 'solid-js';

import { CATrustPanel } from '@/components/CATrustPanel';
import { useFocusTrap } from '@/hooks/useFocusTrap';
import { HomesteadApiError, updateSettings } from '@/services/apiClient';
import {
  changeAdminPassword,
  decoupleCoreProxy,
  enableCoreProxy,
  enableSafeMode,
  getCoreStatus,
  listSessions,
  regenerateRecoveryCode,
  revokeOtherSessions,
  revokeSession,
  updateCoreModes,
} from '@/services/authClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type { AuthProvider, AuthSession, CoreStatusResponse, ProxyMode } from '@/types/authTypes';
import { getErrorMessage } from '@/utils/errors';
import styles from './SecurityCorePanel.module.css';

interface SecurityCorePanelProps {
  readonly onOpenCA?: (() => void) | undefined;
  readonly onCoreChanged?: ((status: CoreStatusResponse) => void) | undefined;
}

const PROXY_HANDOFF_DELAY_MS = 1500;

/**
 * Computes the destination URL when switching between Caddy (HTTPS) and Fallback (HTTP)
 * on a standard reverse-proxied port (empty `window.location.port`), returning undefined
 * for dev servers or when no scheme change is needed.
 */
function proxyHandoffURL(nextMode: ProxyMode, loc: Location): string | undefined {
  if (loc.port !== '') return undefined;
  const suffix = `${loc.hostname}${loc.pathname}${loc.search}`;
  if (nextMode === 'builtin' && loc.protocol === 'https:') {
    return `http://${suffix}`;
  }
  if (nextMode === 'caddy' && loc.protocol === 'http:') {
    return `https://${suffix}`;
  }
  return undefined;
}

/**
 * Returns the plain-HTTP link to offer after pausing/removing Caddy for Self-Managed mode
 * while the user is viewing Homestead through Caddy's HTTPS origin.
 */
function externalHandoffURL(nextMode: ProxyMode, loc: Location): string | undefined {
  if (nextMode === 'external' && loc.port === '' && loc.protocol === 'https:') {
    return `http://${loc.hostname}${loc.pathname}${loc.search}`;
  }
  return undefined;
}

interface RecoveryCodeModalProps {
  readonly code: string;
  readonly copied: boolean;
  readonly onCopy: () => void;
  readonly onClose: () => void;
}

function RecoveryCodeModal(props: RecoveryCodeModalProps): JSX.Element {
  const dialogRef = useFocusTrap(props.onClose);
  return (
    <div
      class={sharedStyles.modalBackdrop}
      role="presentation"
      onClick={(event) => {
        if (event.target === event.currentTarget) props.onClose();
      }}
    >
      <div
        ref={dialogRef}
        class={sharedStyles.modalDialog}
        role="dialog"
        aria-modal="true"
        aria-label="New recovery code"
      >
        <div class={sharedStyles.modalHeader}>
          <div>
            <p class={sharedStyles.eyebrow}>Recovery</p>
            <h2>New recovery code</h2>
          </div>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            onClick={props.onClose}
          >
            ×
          </button>
        </div>

        <p class={styles.modalCopy}>
          This code is displayed <b>once</b> — store it somewhere safe now.
        </p>
        <p class={styles.modalCopy}>
          Your previous recovery code has been <b>invalidated</b>, and other active sessions were
          signed out.
        </p>

        <div class={`${sharedStyles.calloutNotice} ${styles.recoveryCodeBox}`} role="status">
          <code aria-label="New recovery code">{props.code}</code>
        </div>

        <div class={sharedStyles.modalActions}>
          <button type="button" class={sharedStyles.secondaryAction} onClick={props.onCopy}>
            {props.copied ? 'Copied' : 'Copy code'}
          </button>
          <button type="button" class={sharedStyles.primaryAction} onClick={props.onClose}>
            Done
          </button>
        </div>
      </div>
    </div>
  );
}

/**
 * Manages Safe Mode (with guided enable modal), proxy_mode / auth_provider modes,
 * external proxy/SSO settings, break-glass password rotation, active sessions, and CA trust.
 */
export function SecurityCorePanel(props: SecurityCorePanelProps): JSX.Element {
  const [coreStatus, setCoreStatus] = createSignal<CoreStatusResponse | undefined>(undefined);
  const [sessions, setSessions] = createSignal<AuthSession[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [busy, setBusy] = createSignal(false);
  const [confirmDisableSafeMode, setConfirmDisableSafeMode] = createSignal(false);
  const [showEnableSafeModeModal, setShowEnableSafeModeModal] = createSignal(false);
  const [pendingProxyMode, setPendingProxyMode] = createSignal<'builtin' | 'external' | undefined>(
    undefined,
  );
  const [pendingAuthMode, setPendingAuthMode] = createSignal<'external' | 'none' | undefined>(
    undefined,
  );
  const [newRecoveryCode, setNewRecoveryCode] = createSignal('');
  const [recoveryCopied, setRecoveryCopied] = createSignal(false);
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  const [handoffLink, setHandoffLink] = createSignal('');

  const [extIssuerURL, setExtIssuerURL] = createSignal('');
  const [extClientID, setExtClientID] = createSignal('');
  const [extClientSecret, setExtClientSecret] = createSignal('');
  const [extAddr, setExtAddr] = createSignal('');
  const [extURI, setExtURI] = createSignal('/api/authz/forward-auth');
  const [extPortalURL, setExtPortalURL] = createSignal('');
  const [extManagerGroup, setExtManagerGroup] = createSignal('homestead-managers');

  const [currentPassword, setCurrentPassword] = createSignal('');
  const [newPassword, setNewPassword] = createSignal('');
  const [confirmNewPassword, setConfirmNewPassword] = createSignal('');

  const syncStatus = (next: CoreStatusResponse): void => {
    setCoreStatus(next);
    setExtIssuerURL(next.core_proxy.external_sso?.issuer_url ?? '');
    setExtClientID(next.core_proxy.external_sso?.client_id ?? '');
    setExtClientSecret(next.core_proxy.external_sso?.client_secret ?? '');
    setExtAddr(next.core_proxy.external_sso?.forward_auth_addr ?? '');
    setExtURI(next.core_proxy.external_sso?.forward_auth_uri ?? '/api/authz/forward-auth');
    setExtPortalURL(next.core_proxy.external_sso?.admin_portal_url ?? '');
    setExtManagerGroup(next.core_proxy.external_sso?.manager_group ?? 'homestead-managers');
    props.onCoreChanged?.(next);
  };

  const refreshAll = async (): Promise<void> => {
    setError('');
    try {
      syncStatus(await getCoreStatus());
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not load core service status'));
    }
    try {
      setSessions(await listSessions());
    } catch {
      // Sessions endpoint may be unavailable when auth store is unconfigured.
    } finally {
      setLoading(false);
    }
  };

  onMount((): void => {
    void refreshAll();
  });

  const runCoreAction = async (
    action: () => Promise<CoreStatusResponse>,
    successMessage: string,
  ): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    setHandoffLink('');
    try {
      syncStatus(await action());
      setNotice(successMessage);
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Operation failed'));
    } finally {
      setBusy(false);
    }
  };

  /**
   * Switches proxy_mode and handles browser scheme handoff when stopping or starting Caddy
   * drops the active HTTPS/HTTP connection mid-request.
   */
  const switchProxyMode = async (
    nextMode: ProxyMode,
    previousProxyAction: 'stop' | 'remove' | undefined,
    successMessage: string,
  ): Promise<void> => {
    const redirectURL = proxyHandoffURL(nextMode, window.location);
    const manualHTTPURL = externalHandoffURL(nextMode, window.location);
    setBusy(true);
    setError('');
    setHandoffLink('');
    setNotice(
      redirectURL
        ? `Switching proxy mode… redirecting to ${redirectURL}.`
        : manualHTTPURL
          ? 'Stopping Caddy… this HTTPS address will close once Caddy stops.'
          : '',
    );
    const scheduleRedirect = (url: string, delayMs: number): void => {
      window.setTimeout((): void => {
        window.location.assign(url);
      }, delayMs);
    };
    const showManualHandoff = (url: string): void => {
      setHandoffLink(url);
      setNotice(
        'Caddy has been stopped for Self-Managed mode. This HTTPS address is no longer served by Homestead — configure your own proxy on ports 80/443 or open Homestead over HTTP below.',
      );
    };
    try {
      const next = await updateCoreModes({
        proxy_mode: nextMode,
        ...(previousProxyAction ? { previous_proxy_action: previousProxyAction } : {}),
      });
      syncStatus(next);
      if (redirectURL) {
        setNotice(`Proxy mode updated. Redirecting to ${redirectURL}…`);
        scheduleRedirect(redirectURL, 0);
        return;
      }
      if (manualHTTPURL) {
        showManualHandoff(manualHTTPURL);
        return;
      }
      setNotice(successMessage);
    } catch (caughtError) {
      // HTTP error responses mean the backend rejected or rolled back the switch.
      if (caughtError instanceof HomesteadApiError) {
        setNotice('');
        setError(getErrorMessage(caughtError, 'Could not change proxy mode'));
        return;
      }
      // Network errors during a scheme switch happen when Caddy/Go drops the socket mid-handoff.
      if (redirectURL) {
        setNotice(`Connection closed during proxy handoff. Opening ${redirectURL}…`);
        scheduleRedirect(redirectURL, PROXY_HANDOFF_DELAY_MS);
        return;
      }
      if (manualHTTPURL) {
        showManualHandoff(manualHTTPURL);
        return;
      }
      setNotice('');
      setError(getErrorMessage(caughtError, 'Could not change proxy mode'));
    } finally {
      setBusy(false);
    }
  };

  const disableSafeMode = async (): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await updateSettings({ safe_mode: false });
      syncStatus(await getCoreStatus());
      setConfirmDisableSafeMode(false);
      setNotice('Safe Mode turned off. Core services can now be switched or uninstalled.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not turn off Safe Mode'));
    } finally {
      setBusy(false);
    }
  };

  const confirmEnableSafeMode = async (): Promise<void> => {
    const status = coreStatus();
    if (!status) return;
    const replacingExternal =
      status.core_proxy.proxy_mode === 'external' || status.core_proxy.auth_provider === 'external';
    setBusy(true);
    setError('');
    setNotice('');
    try {
      syncStatus(await enableSafeMode(replacingExternal));
      setShowEnableSafeModeModal(false);
      setNotice('Safe Mode enabled with managed Caddy and Rauthy.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not enable Safe Mode'));
    } finally {
      setBusy(false);
    }
  };

  const handleSafeModeToggle = (nextChecked: boolean): void => {
    if (!nextChecked) {
      setConfirmDisableSafeMode(true);
      setNotice('');
      return;
    }
    const status = coreStatus();
    if (
      status &&
      (status.core_proxy.proxy_mode !== 'caddy' ||
        status.core_proxy.auth_provider !== 'rauthy' ||
        status.core_proxy.decoupled)
    ) {
      setShowEnableSafeModeModal(true);
      setNotice('');
      return;
    }
    void confirmEnableSafeMode();
  };

  const handleSaveExternalSSO = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    await runCoreAction(
      () =>
        updateCoreModes({
          auth_provider: 'external',
          external_sso: {
            issuer_url: extIssuerURL().trim(),
            client_id: extClientID().trim(),
            client_secret: extClientSecret().trim(),
            forward_auth_addr: extAddr().trim(),
            forward_auth_uri: extURI().trim() || '/api/authz/forward-auth',
            admin_portal_url: extPortalURL().trim(),
            manager_group: extManagerGroup().trim() || 'homestead-managers',
          },
        }),
      'External SSO settings saved.',
    );
  };

  const handleChangePassword = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    setError('');
    setNotice('');
    if (newPassword().length < 10) {
      setError('New password must be at least 10 characters.');
      return;
    }
    if (newPassword() !== confirmNewPassword()) {
      setError('New passwords do not match.');
      return;
    }
    setBusy(true);
    try {
      await changeAdminPassword(currentPassword(), newPassword());
      setCurrentPassword('');
      setNewPassword('');
      setConfirmNewPassword('');
      setSessions(await listSessions());
      setNotice('Break-glass password updated and other sessions signed out.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not update password'));
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeSession = async (sessionID: string): Promise<void> => {
    setBusy(true);
    setError('');
    try {
      await revokeSession(sessionID);
      setSessions(await listSessions());
      setNotice('Session revoked.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not revoke session'));
    } finally {
      setBusy(false);
    }
  };

  const handleRevokeOthers = async (): Promise<void> => {
    setBusy(true);
    setError('');
    try {
      await revokeOtherSessions();
      setSessions(await listSessions());
      setNotice('All other sessions signed out.');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not sign out other sessions'));
    } finally {
      setBusy(false);
    }
  };

  const handleRegenerateRecovery = async (): Promise<void> => {
    setBusy(true);
    setError('');
    setNotice('');
    setRecoveryCopied(false);
    try {
      setNewRecoveryCode(await regenerateRecoveryCode());
      setSessions(await listSessions());
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not regenerate recovery code'));
    } finally {
      setBusy(false);
    }
  };

  const closeRecoveryModal = (): void => {
    setNewRecoveryCode('');
    setRecoveryCopied(false);
  };

  const handleCopyRecovery = async (): Promise<void> => {
    try {
      await navigator.clipboard.writeText(newRecoveryCode());
      setRecoveryCopied(true);
    } catch {
      setRecoveryCopied(false);
    }
  };

  return (
    <div class={styles.stack}>
      <Show when={error()}>
        <div class={sharedStyles.calloutDanger} role="alert">
          {error()}
        </div>
      </Show>
      <Show when={notice()}>
        <div class={sharedStyles.calloutInfo} role="status">
          <span>{notice()}</span>
          <Show when={handoffLink()}>
            {(url) => (
              <>
                {' '}
                <a href={url()}>{url()}</a>
              </>
            )}
          </Show>
        </div>
      </Show>

      <Show
        when={!loading() && coreStatus()}
        fallback={
          <div class={styles.card} role="status">
            Loading security settings...
          </div>
        }
      >
        {(status) => {
          const isExternalProxy = (): boolean => status().core_proxy.proxy_mode === 'external';
          const isExternalSSO = (): boolean => status().core_proxy.auth_provider === 'external';
          const isRauthy = (): boolean =>
            (status().core_proxy.auth_provider ??
              (status().core_proxy.sso_enabled ? 'rauthy' : 'none')) === 'rauthy';
          const isSSOActive = (): boolean => isRauthy() || isExternalSSO();
          const replacingExternal = (): boolean => isExternalProxy() || isExternalSSO();

          return (
            <>
              <section class={styles.card} aria-label="Safe Mode">
                <div class={styles.cardHeader}>
                  <div>
                    <h3>Safe Mode</h3>
                    <p class={styles.hint}>
                      Locks managed Caddy HTTPS and Rauthy SSO on and protects both containers from
                      accidental deletion.
                    </p>
                  </div>
                  <label class={styles.switchControl}>
                    <input
                      type="checkbox"
                      role="switch"
                      aria-label="Safe Mode"
                      class={styles.switchInput}
                      checked={status().safe_mode}
                      disabled={busy()}
                      onChange={(event) => handleSafeModeToggle(event.currentTarget.checked)}
                    />
                    <span class={styles.switchTrack} aria-hidden="true">
                      <span class={styles.switchThumb} />
                    </span>
                  </label>
                </div>

                <Show when={confirmDisableSafeMode()}>
                  <div class={sharedStyles.calloutNotice} role="alert">
                    <p>
                      Turning off <b>Safe Mode</b> unlocks switching or uninstalling Caddy and
                      Rauthy. Existing app containers and data volumes will <b>not</b> be deleted.
                    </p>
                    <div class={styles.actions}>
                      <button
                        type="button"
                        class={sharedStyles.dangerAction}
                        disabled={busy()}
                        onClick={() => void disableSafeMode()}
                      >
                        Turn off Safe Mode
                      </button>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        disabled={busy()}
                        onClick={() => setConfirmDisableSafeMode(false)}
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                </Show>

                <Show when={showEnableSafeModeModal()}>
                  <div
                    class={sharedStyles.calloutNotice}
                    role="dialog"
                    aria-label="Enable Safe Mode"
                  >
                    <p>
                      <strong>Enable Safe Mode with managed defaults</strong>
                    </p>
                    <p class={styles.hint}>
                      Homestead will automatically switch reverse proxy to <b>Managed Caddy</b> and
                      SSO to <b>Managed Rauthy</b>, starting any stopped default container.
                    </p>
                    <Show when={replacingExternal()}>
                      <p class={styles.hint}>
                        <b>Warning:</b> You currently have an <b>external</b> provider configured.
                        Continuing will replace those external settings with Homestead-managed
                        Caddy/Rauthy (no app data or volumes are deleted).
                      </p>
                    </Show>
                    <div class={styles.actions}>
                      <button
                        type="button"
                        class={sharedStyles.primaryAction}
                        disabled={busy()}
                        onClick={() => void confirmEnableSafeMode()}
                      >
                        {replacingExternal()
                          ? 'Replace external & enable Safe Mode'
                          : 'Start defaults & enable Safe Mode'}
                      </button>
                      <button
                        type="button"
                        class={sharedStyles.secondaryAction}
                        disabled={busy()}
                        onClick={() => setShowEnableSafeModeModal(false)}
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                </Show>
              </section>

              <Show
                when={
                  !status().safe_mode || status().drift_detected || status().core_proxy.decoupled
                }
              >
                <section class={styles.card} aria-label="Reverse Proxy">
                  <div class={styles.cardHeader}>
                    <div>
                      <h3>Reverse Proxy</h3>
                      <p class={styles.hint}>
                        Controls who owns ports 80/443 for <code>.local</code> routing.
                      </p>
                    </div>
                  </div>

                  <Show when={status().drift_detected || status().core_proxy.decoupled}>
                    <div class={sharedStyles.calloutNotice} role="status">
                      {status().core_proxy.decoupled
                        ? `Caddy is decoupled (${status().core_proxy.decoupled_reason || 'manual'}).`
                        : 'Manual edits were detected in Caddyfile. Homestead will not overwrite them.'}
                    </div>
                  </Show>

                  <Show when={!status().safe_mode}>
                    <div
                      class={styles.optionGroup}
                      role="radiogroup"
                      aria-label="Reverse proxy mode"
                    >
                      {(
                        [
                          { id: 'caddy', title: 'Default', desc: 'Caddy' },
                          { id: 'builtin', title: 'Fallback', desc: 'HTTP only · no TLS' },
                          { id: 'external', title: 'Self-Managed', desc: '' },
                        ] as const
                      ).map((option) => {
                        const currentMode = (): ProxyMode =>
                          status().core_proxy.proxy_mode ??
                          (status().core_proxy.enabled ? 'caddy' : 'builtin');
                        const active = (): boolean => currentMode() === option.id;
                        return (
                          <button
                            type="button"
                            role="radio"
                            aria-checked={active()}
                            class={active() ? styles.optionButtonActive : styles.optionButton}
                            disabled={busy()}
                            onClick={() => {
                              if (active()) return;
                              if (
                                currentMode() === 'caddy' &&
                                (option.id === 'builtin' || option.id === 'external')
                              ) {
                                setPendingProxyMode(option.id);
                                return;
                              }
                              setPendingProxyMode(undefined);
                              void switchProxyMode(option.id, undefined, 'Proxy mode updated.');
                            }}
                          >
                            <span class={styles.optionTitle}>{option.title}</span>
                            <Show when={option.desc}>
                              <span class={styles.optionDesc}>{option.desc}</span>
                            </Show>
                          </button>
                        );
                      })}
                    </div>

                    <Show when={pendingProxyMode()}>
                      {(targetMode) => (
                        <div
                          class={sharedStyles.calloutNotice}
                          role="dialog"
                          aria-label="Confirm proxy mode change"
                        >
                          <p>
                            <strong>
                              Switch to {targetMode() === 'builtin' ? 'Fallback' : 'Self-Managed'}
                            </strong>
                          </p>
                          <p class={styles.hint}>
                            What would you like to do with the <b>Caddy</b> container? Persistent
                            data and your local CA certificate are always preserved.
                          </p>
                          <div class={styles.actions}>
                            <button
                              type="button"
                              class={sharedStyles.primaryAction}
                              disabled={busy()}
                              onClick={() => {
                                const next = targetMode();
                                setPendingProxyMode(undefined);
                                void switchProxyMode(
                                  next,
                                  'stop',
                                  'Proxy mode updated. Caddy container paused.',
                                );
                              }}
                            >
                              Pause Caddy (keep container)
                            </button>
                            <button
                              type="button"
                              class={sharedStyles.dangerAction}
                              disabled={busy()}
                              onClick={() => {
                                const next = targetMode();
                                setPendingProxyMode(undefined);
                                void switchProxyMode(
                                  next,
                                  'remove',
                                  'Proxy mode updated. Caddy container removed (data preserved).',
                                );
                              }}
                            >
                              Delete Caddy (keep data)
                            </button>
                            <button
                              type="button"
                              class={sharedStyles.secondaryAction}
                              disabled={busy()}
                              onClick={() => setPendingProxyMode(undefined)}
                            >
                              Cancel
                            </button>
                          </div>
                        </div>
                      )}
                    </Show>
                  </Show>

                  <Show when={isExternalProxy() && !status().safe_mode}>
                    <label class={styles.hint}>
                      <input
                        type="checkbox"
                        checked={status().core_proxy.trust_loopback_proxy === true}
                        disabled={busy()}
                        onChange={(event) =>
                          void runCoreAction(
                            () =>
                              updateCoreModes({
                                trust_loopback_proxy: event.currentTarget.checked,
                              }),
                            'Loopback proxy trust updated.',
                          )
                        }
                      />{' '}
                      Trust loopback proxy headers (<code>X-Real-IP</code>,{' '}
                      <code>X-Forwarded-Proto</code>, <code>Remote-User</code>)
                    </label>
                  </Show>

                  <Show when={!status().safe_mode && status().core_proxy.proxy_mode === 'caddy'}>
                    <div class={styles.actions}>
                      <Show
                        when={status().core_proxy.decoupled}
                        fallback={
                          <button
                            type="button"
                            class={sharedStyles.secondaryAction}
                            disabled={busy()}
                            onClick={() =>
                              void runCoreAction(
                                () => decoupleCoreProxy('manual'),
                                'Caddy decoupled for manual control with zero data loss.',
                              )
                            }
                          >
                            Decouple Caddyfile
                          </button>
                        }
                      >
                        <button
                          type="button"
                          class={sharedStyles.primaryAction}
                          disabled={busy()}
                          onClick={() =>
                            void runCoreAction(
                              enableCoreProxy,
                              'Homestead reclaimed Caddyfile management.',
                            )
                          }
                        >
                          Reclaim management
                        </button>
                      </Show>
                    </div>
                  </Show>
                </section>
              </Show>

              <Show
                when={
                  !status().safe_mode || status().drift_detected || status().core_proxy.decoupled
                }
              >
                <section class={styles.card} aria-label="Household SSO">
                  <div class={styles.cardHeader}>
                    <div>
                      <h3>Household SSO</h3>
                      <p class={styles.hint}>
                        Provides OIDC, Passkeys, avatars, and opt-in app protection.
                      </p>
                    </div>
                  </div>

                  <Show when={!status().safe_mode}>
                    <div
                      class={styles.optionGroup}
                      role="radiogroup"
                      aria-label="Household SSO provider"
                    >
                      {(
                        [
                          { id: 'rauthy', title: 'Default', desc: 'Rauthy' },
                          { id: 'external', title: 'Self-Managed', desc: '' },
                          { id: 'none', title: 'Off', desc: 'Local password only' },
                        ] as const
                      ).map((option) => {
                        const currentProvider = (): AuthProvider =>
                          status().core_proxy.auth_provider ??
                          (status().core_proxy.sso_enabled ? 'rauthy' : 'none');
                        const active = (): boolean => currentProvider() === option.id;
                        return (
                          <button
                            type="button"
                            role="radio"
                            aria-checked={active()}
                            class={active() ? styles.optionButtonActive : styles.optionButton}
                            disabled={busy()}
                            onClick={() => {
                              if (active()) return;
                              if (
                                currentProvider() === 'rauthy' &&
                                (option.id === 'external' || option.id === 'none')
                              ) {
                                setPendingAuthMode(option.id);
                                return;
                              }
                              setPendingAuthMode(undefined);
                              void runCoreAction(
                                () => updateCoreModes({ auth_provider: option.id }),
                                'SSO provider updated.',
                              );
                            }}
                          >
                            <span class={styles.optionTitle}>{option.title}</span>
                            <Show when={option.desc}>
                              <span class={styles.optionDesc}>{option.desc}</span>
                            </Show>
                          </button>
                        );
                      })}
                    </div>

                    <Show when={pendingAuthMode()}>
                      {(targetAuth) => (
                        <div
                          class={sharedStyles.calloutNotice}
                          role="dialog"
                          aria-label="Confirm SSO mode change"
                        >
                          <p>
                            <strong>
                              Switch SSO to {targetAuth() === 'external' ? 'Self-Managed' : 'Off'}
                            </strong>
                          </p>
                          <p class={styles.hint}>
                            What would you like to do with the <b>Rauthy</b> container? Persistent
                            data and encryption keys are always preserved.
                          </p>
                          <div class={styles.actions}>
                            <button
                              type="button"
                              class={sharedStyles.primaryAction}
                              disabled={busy()}
                              onClick={() => {
                                const next = targetAuth();
                                setPendingAuthMode(undefined);
                                void runCoreAction(
                                  () =>
                                    updateCoreModes({
                                      auth_provider: next,
                                      previous_auth_action: 'stop',
                                    }),
                                  'SSO provider updated. Rauthy container paused.',
                                );
                              }}
                            >
                              Pause Rauthy (keep container)
                            </button>
                            <button
                              type="button"
                              class={sharedStyles.dangerAction}
                              disabled={busy()}
                              onClick={() => {
                                const next = targetAuth();
                                setPendingAuthMode(undefined);
                                void runCoreAction(
                                  () =>
                                    updateCoreModes({
                                      auth_provider: next,
                                      previous_auth_action: 'remove',
                                    }),
                                  'SSO provider updated. Rauthy container removed (data preserved).',
                                );
                              }}
                            >
                              Delete Rauthy (keep data)
                            </button>
                            <button
                              type="button"
                              class={sharedStyles.secondaryAction}
                              disabled={busy()}
                              onClick={() => setPendingAuthMode(undefined)}
                            >
                              Cancel
                            </button>
                          </div>
                        </div>
                      )}
                    </Show>
                  </Show>

                  <Show when={isExternalSSO() && !status().safe_mode}>
                    <form
                      class={styles.formGrid}
                      onSubmit={(event) => void handleSaveExternalSSO(event)}
                    >
                      <div class={styles.field}>
                        <label for="ext-oidc-issuer">OIDC issuer URL</label>
                        <input
                          id="ext-oidc-issuer"
                          placeholder="https://sso.example.com"
                          value={extIssuerURL()}
                          disabled={busy()}
                          onInput={(event) => setExtIssuerURL(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-oidc-client-id">OIDC client ID</label>
                        <input
                          id="ext-oidc-client-id"
                          placeholder="homestead"
                          value={extClientID()}
                          disabled={busy()}
                          onInput={(event) => setExtClientID(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-oidc-client-secret">OIDC client secret</label>
                        <input
                          id="ext-oidc-client-secret"
                          type="password"
                          autocomplete="off"
                          value={extClientSecret()}
                          disabled={busy()}
                          onInput={(event) => setExtClientSecret(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-sso-addr">Forward-auth address (optional)</label>
                        <input
                          id="ext-sso-addr"
                          placeholder="127.0.0.1:9000"
                          value={extAddr()}
                          disabled={busy()}
                          onInput={(event) => setExtAddr(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-sso-uri">Verify URI</label>
                        <input
                          id="ext-sso-uri"
                          placeholder="/outpost.goauthentik.io/auth/caddy"
                          value={extURI()}
                          disabled={busy()}
                          onInput={(event) => setExtURI(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-sso-portal">Admin portal URL (optional)</label>
                        <input
                          id="ext-sso-portal"
                          placeholder="https://auth.example.com/if/admin/"
                          value={extPortalURL()}
                          disabled={busy()}
                          onInput={(event) => setExtPortalURL(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="ext-sso-group">Manager group name</label>
                        <input
                          id="ext-sso-group"
                          value={extManagerGroup()}
                          disabled={busy()}
                          onInput={(event) => setExtManagerGroup(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.actions}>
                        <button type="submit" class={sharedStyles.primaryAction} disabled={busy()}>
                          Save external SSO
                        </button>
                      </div>
                    </form>
                  </Show>

                  <Show when={isRauthy()}>
                    <div class={styles.actions}>
                      <a
                        class={sharedStyles.primaryAction}
                        href="https://rauthy.local/auth/v1/admin"
                        target="_blank"
                        rel="noreferrer"
                      >
                        Open Rauthy Admin UI ↗
                      </a>
                    </div>
                  </Show>
                </section>
              </Show>

              <Show
                when={isSSOActive()}
                fallback={
                  <section class={styles.card} aria-label="Change Admin Password">
                    <div class={styles.cardHeader}>
                      <div>
                        <h3>Local Admin Password</h3>
                        <p class={styles.hint}>
                          Stored as an Argon2id hash in a separate 0600 file.
                        </p>
                      </div>
                    </div>
                    <form
                      class={styles.formGrid}
                      onSubmit={(event) => void handleChangePassword(event)}
                    >
                      <div class={styles.field}>
                        <label for="sec-current-password">Current password</label>
                        <input
                          id="sec-current-password"
                          type="password"
                          autocomplete="current-password"
                          value={currentPassword()}
                          disabled={busy()}
                          onInput={(event) => setCurrentPassword(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="sec-new-password">New password</label>
                        <input
                          id="sec-new-password"
                          type="password"
                          autocomplete="new-password"
                          value={newPassword()}
                          disabled={busy()}
                          onInput={(event) => setNewPassword(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.field}>
                        <label for="sec-confirm-password">Confirm new password</label>
                        <input
                          id="sec-confirm-password"
                          type="password"
                          autocomplete="new-password"
                          value={confirmNewPassword()}
                          disabled={busy()}
                          onInput={(event) => setConfirmNewPassword(event.currentTarget.value)}
                        />
                      </div>
                      <div class={styles.actions}>
                        <button type="submit" class={sharedStyles.primaryAction} disabled={busy()}>
                          Update password
                        </button>
                      </div>
                    </form>
                  </section>
                }
              >
                <section class={styles.card} aria-label="Recovery Code">
                  <div class={styles.cardHeader}>
                    <div>
                      <h3>Recovery Code</h3>
                      <p class={styles.hint}>
                        Store this somewhere safe, you can use it to get back in if you&apos;re ever
                        locked out.
                      </p>
                    </div>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={busy()}
                      onClick={() => void handleRegenerateRecovery()}
                    >
                      Regenerate
                    </button>
                  </div>
                </section>
              </Show>
            </>
          );
        }}
      </Show>

      <section class={styles.card} aria-label="Active Sessions">
        <div class={styles.cardHeader}>
          <div>
            <h3>Active Sessions</h3>
            <p class={styles.hint}>Signed-in browsers holding a valid local admin cookie.</p>
          </div>
          <Show when={sessions().some((s) => !s.current)}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={busy()}
              onClick={() => void handleRevokeOthers()}
            >
              Sign out other sessions
            </button>
          </Show>
        </div>
        <Show
          when={sessions().length > 0}
          fallback={<p class={styles.hint}>No active sessions reported.</p>}
        >
          <ul class={styles.sessionList}>
            <For each={sessions()}>
              {(session) => (
                <li class={styles.sessionItem}>
                  <div class={styles.sessionMeta}>
                    <span class={styles.sessionTitle}>
                      {session.client_ip || 'Unknown client'}
                      <Show when={session.current}>
                        <span class={styles.statusActive}>Current</span>
                      </Show>
                    </span>
                    <span class={styles.sessionSub}>
                      {session.user_agent || 'Browser session'} · Last seen{' '}
                      {new Date(session.last_seen_at).toLocaleString()}
                    </span>
                  </div>
                  <Show when={!session.current}>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={busy()}
                      onClick={() => void handleRevokeSession(session.id)}
                    >
                      Revoke
                    </button>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </section>

      <CATrustPanel onOpenStandalone={props.onOpenCA} />

      <Show when={newRecoveryCode()}>
        {(code) => (
          <RecoveryCodeModal
            code={code()}
            copied={recoveryCopied()}
            onCopy={() => void handleCopyRecovery()}
            onClose={closeRecoveryModal}
          />
        )}
      </Show>
    </div>
  );
}
