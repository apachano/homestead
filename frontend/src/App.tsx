import { createSignal, For, onCleanup, onMount, Show, type JSX } from 'solid-js';

import { ThemeProvider, useTheme } from '@/context/ThemeContext';
import {
  deleteApp,
  deployApp,
  getApps,
  getSystem,
  HomesteadApiError,
  renameServer,
  startApp,
  stopApp,
  updateDomain,
} from '@/services/apiClient';
import type { AppStack, AppStatus, SystemState } from '@/types/appTypes';
import { validateAppName, validateDomain, validatePort, validateServerName } from '@/utils/formValidators';
import styles from './App.module.css';

/** Locally displayed lifecycle state while the API operation settles. */
interface PendingAppOperation {
  readonly status: Extract<AppStatus, 'starting' | 'stopping' | 'deleting'>;
  readonly missingPolls: number;
}

/**
 * Renders the Homestead Manager user interface.
 * @returns The application tree wrapped in its theme provider.
 */
export function App(): JSX.Element {
  return (
    <ThemeProvider>
      <HomesteadApp />
    </ThemeProvider>
  );
}

/** Owns dashboard state and coordinates system and application actions. */
function HomesteadApp(): JSX.Element {
  const { mode, setMode } = useTheme();
  const [system, setSystem] = createSignal<SystemState>({
    server_name: 'appliance',
    is_configured: false,
    hostnames: ['appliance.local'],
    docker_reachable: true,
  });
  const [apps, setApps] = createSignal<AppStack[]>([]);
  const [pendingOperations, setPendingOperations] = createSignal<Record<string, PendingAppOperation>>({});
  const [deployOpen, setDeployOpen] = createSignal(false);
  const [error, setError] = createSignal('');
  const [serverName, setServerName] = createSignal('');

  /** Refreshes system and application data from the API. */
  const refresh = async (): Promise<void> => {
    try {
      setSystem(await getSystem());
      const updatedApps = await getApps();
      setApps(updatedApps);
      setPendingOperations((current) => {
        const next = { ...current };
        for (const [appName, operation] of Object.entries(current)) {
          const app = updatedApps.find((candidate) => candidate.app_name === appName);
          if (!app) {
            if (operation.missingPolls >= 1) {
              delete next[appName];
            } else {
              next[appName] = { ...operation, missingPolls: operation.missingPolls + 1 };
            }
            continue;
          }
          const reachedTarget =
            (operation.status === 'starting' && app.status === 'running') ||
            (operation.status === 'stopping' && app.status === 'stopped');
          const isComplete = !app.operation_in_progress && (app.status === 'failed' || reachedTarget);
          if (isComplete) {
            delete next[appName];
          } else {
            next[appName] = { ...operation, missingPolls: 0 };
          }
        }
        return next;
      });
    } catch (refreshError) {
      setError(refreshError instanceof Error ? refreshError.message : 'Could not connect');
    }
  };

  onMount(() => {
    void refresh();
    const interval = window.setInterval(() => void refresh(), 2000);
    onCleanup(() => window.clearInterval(interval));
  });

  /** Validates and submits the initial server name. */
  const handleRename = async (): Promise<void> => {
    const validation = validateServerName(serverName());
    if (validation) {
      setError(validation);
      return;
    }
    try {
      await renameServer(serverName());
      setError('');
      await refresh();
    } catch (renameError) {
      setError(renameError instanceof Error ? renameError.message : 'Could not rename server');
    }
  };

  /** Runs a stack lifecycle action and refreshes the dashboard after acceptance. */
  const handleLifecycle = async (
    operation: (name: string) => Promise<void>,
    appName: string,
    pendingStatus: PendingAppOperation['status'],
  ): Promise<void> => {
    setPendingOperations((current) => ({
      ...current,
      [appName]: { status: pendingStatus, missingPolls: 0 },
    }));
    try {
      await operation(appName);
      await refresh();
    } catch (operationError) {
      setPendingOperations((current) => {
        const next = { ...current };
        delete next[appName];
        return next;
      });
      if (operationError instanceof HomesteadApiError && operationError.code === 'Conflict') {
        setError('');
        await refresh();
        return;
      }
      setError(operationError instanceof Error ? operationError.message : 'Operation failed');
    }
  };

  return (
    <main class={styles.shell}>
      <header class={styles.header}>
        <div>
          <p class={styles.eyebrow}>Homestead Manager</p>
          <h1>{system().is_configured ? system().server_name : 'Initial setup'}</h1>
        </div>
        <div class={styles.headerActions}>
          <button type="button" class={styles.secondaryButton} onClick={() => setMode(mode() === 'dark' ? 'light' : 'dark')}>
            {mode() === 'dark' ? 'Light' : 'Dark'} theme
          </button>
          <button type="button" class={styles.primaryButton} onClick={() => setDeployOpen(true)}>+ Deploy Stack</button>
        </div>
      </header>

      <Show when={!system().docker_reachable}>
        <section class={styles.bannerDanger}>Docker is unavailable. Start the Docker socket proxy and retry.</section>
      </Show>
      <Show when={!system().is_configured}>
        <section class={styles.setupBanner}>
          <div>
            <h2>Name this server</h2>
            <p>Set the name used for settings and application hostnames.</p>
          </div>
          <div class={styles.inlineForm}>
            <input aria-label="Server name" value={serverName()} onInput={(event) => setServerName(event.currentTarget.value)} placeholder="mycloud" />
            <button type="button" class={styles.primaryButton} onClick={() => void handleRename()}>Save name</button>
          </div>
        </section>
      </Show>
      <Show when={error()}>
        <section class={styles.errorBanner}>{error()}</section>
      </Show>

      <section class={styles.grid}>
        <For each={apps()}>
          {(app) => {
            const pendingOperation = (): PendingAppOperation | undefined => pendingOperations()[app.app_name];
            const isBusy = (): boolean => pendingOperation() !== undefined ||
              app.operation_in_progress ||
              app.status === 'deploying' || app.status === 'starting' ||
              app.status === 'stopping' || app.status === 'deleting';
            return (
              <article class={styles.card} aria-busy={isBusy()}>
                <div class={styles.cardHeader}>
                  <h2>{app.app_name}</h2>
                  <span class={app.status === 'running' && !pendingOperation() ? styles.statusRunning : styles.status} aria-live="polite">
                    {pendingOperation()?.status ?? app.status}
                  </span>
                </div>
                <p><b>Address:</b> <a href={`http://${app.domain}.local`}>{app.domain}.local</a></p>
                <p><b>Port:</b> {app.port}</p>
                <Show when={app.last_error}><p class={styles.appError}>{app.last_error}</p></Show>
                <div class={styles.cardActions}>
                  <button type="button" class={styles.secondaryButton} disabled={isBusy() || app.status !== 'stopped'} onClick={() => void handleLifecycle(startApp, app.app_name, 'starting')}>Start</button>
                  <button type="button" class={styles.secondaryButton} disabled={isBusy() || app.status !== 'running'} onClick={() => void handleLifecycle(stopApp, app.app_name, 'stopping')}>Stop</button>
                  <button type="button" class={styles.secondaryButton} disabled={isBusy()} onClick={() => void editDomain(app)}>mDNS settings</button>
                  <button type="button" class={styles.dangerButton} disabled={isBusy()} onClick={() => void confirmDelete(app)}>Delete</button>
                </div>
              </article>
            );
          }}
        </For>
      </section>

      <Show when={apps().length === 0}>
        <section class={styles.empty}>No applications deployed yet.</section>
      </Show>

      <Show when={deployOpen()}>
        <DeployModal onClose={() => setDeployOpen(false)} onDeployed={() => void refresh()} onError={setError} />
      </Show>
    </main>
  );

  /** Prompts for and saves an app's local hostname and port. */
  async function editDomain(app: AppStack): Promise<void> {
    const domain = window.prompt('Application .local domain', app.domain);
    if (!domain) return;
    const portText = window.prompt('Loopback port', String(app.port));
    if (!portText) return;
    const port = Number(portText);
    const validation = validateDomain(domain) ?? validatePort(port);
    if (validation) {
      setError(validation);
      return;
    }
    try {
      await updateDomain(app.app_name, domain, port);
      await refresh();
    } catch (updateError) {
      setError(updateError instanceof Error ? updateError.message : 'Could not update domain');
    }
  }

  /** Confirms destructive removal before scheduling app deletion. */
  async function confirmDelete(app: AppStack): Promise<void> {
    if (!window.confirm(`Delete ${app.app_name}? Its volumes will be deleted.`)) return;
    await handleLifecycle(deleteApp, app.app_name, 'deleting');
  }
}

/** Callbacks required by the Compose deployment dialog. */
interface DeployModalProps {
  onClose: () => void;
  onDeployed: () => void;
  onError: (message: string) => void;
}

/** Collects and submits a Compose project for deployment. */
function DeployModal(props: DeployModalProps): JSX.Element {
  const [appName, setAppName] = createSignal('');
  const [domain, setDomain] = createSignal('');
  const [port, setPort] = createSignal(8080);
  const [compose, setCompose] = createSignal('');

  /** Validates deployment fields and submits the Compose request. */
  const handleDeploy = async (): Promise<void> => {
    const validation = validateAppName(appName()) ?? validateDomain(domain()) ?? validatePort(port());
    if (validation) {
      props.onError(validation);
      return;
    }
    if (!compose().trim()) {
      props.onError('Compose YAML is required');
      return;
    }
    try {
      await deployApp(appName(), domain(), port(), compose());
      props.onClose();
      props.onDeployed();
    } catch (deployError) {
      props.onError(deployError instanceof Error ? deployError.message : 'Deployment failed');
    }
  };

  return (
    <div class={styles.modalBackdrop} onClick={(event) => event.target === event.currentTarget && props.onClose()}>
      <section class={styles.modal} role="dialog" aria-modal="true" aria-labelledby="deploy-title">
        <div class={styles.cardHeader}>
          <h2 id="deploy-title">Deploy Compose Stack</h2>
          <button type="button" class={styles.secondaryButton} aria-label="Close" onClick={props.onClose}>×</button>
        </div>
        <label>App name<input value={appName()} onInput={(event) => setAppName(event.currentTarget.value)} placeholder="nginx" /></label>
        <label>Local domain<input value={domain()} onInput={(event) => setDomain(event.currentTarget.value)} placeholder="portal" /></label>
        <label>Loopback port<input type="number" value={port()} onInput={(event) => setPort(Number(event.currentTarget.value))} /></label>
        <label>docker-compose.yml<textarea value={compose()} onInput={(event) => setCompose(event.currentTarget.value)} rows={12} /></label>
        <button type="button" class={styles.primaryButton} onClick={() => void handleDeploy()}>Deploy</button>
      </section>
    </div>
  );
}
