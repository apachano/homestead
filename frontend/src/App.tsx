import {
  createMemo,
  createSignal,
  ErrorBoundary,
  For,
  onCleanup,
  onMount,
  Show,
  type JSX,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';

import { ThemeProvider, useTheme } from '@/context/ThemeContext';
import { CATrustPanel } from '@/components/CATrustPanel';
import { ContainerInventory } from '@/components/ContainerInventory';
import { HeaderMenu } from '@/components/HeaderMenu';
import { StatusBadge } from '@/components/StatusBadge';
import { UpdateBanner } from '@/components/UpdateBanner';
import { UpdateStatusPill } from '@/components/UpdateStatusPill';
import { AppDetailsModal, type DetailsTab } from '@/modals/AppDetailsModal';
import { CoreServicesModal } from '@/modals/CoreServicesModal';
import { DeleteContainerModal, type DeleteTarget } from '@/modals/DeleteContainerModal';
import { DeployModal } from '@/modals/DeployModal';
import { DisableSafeModeModal } from '@/modals/DisableSafeModeModal';
import { ImportContainerModal } from '@/modals/ImportContainerModal';
import { UpdateContainerModal, type UpdateTarget } from '@/modals/UpdateContainerModal';
import { UpdateModal } from '@/modals/UpdateModal';
import { AuthPage } from '@/pages/AuthPage';
import { MarketplacePage } from '@/pages/MarketplacePage';
import { SettingsPage } from '@/pages/SettingsPage';
import { getAuthStatus, getCoreStatus, logoutSession } from '@/services/authClient';
import type { AuthProvider, AuthStatus, CoreStatusResponse } from '@/types/authTypes';
import {
  checkAppUpdates,
  checkContainerUpdates,
  deleteApp,
  deleteContainer,
  deleteImportedProject,
  detachApp,
  getApps,
  getContainers,
  getImportedApps,
  getMarketplace,
  getSettings,
  getSystem,
  getUpdateStatus,
  HomesteadApiError,
  importContainer,
  installMarketplaceApp,
  promoteSystemApp,
  restartApp,
  restartContainer,
  startApp,
  startContainer,
  stopApp,
  stopContainer,
  updateApp,
  updateContainer,
  updateDomain,
  updateSettings,
  upgradeMarketplaceApp,
} from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import type {
  AppStack,
  AppStatus,
  ImportedApp,
  MarketplaceApp,
  SystemState,
} from '@/types/appTypes';
import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';
import type { SettingsResponse } from '@/types/settingsTypes';
import type { UpdateStatus } from '@/types/updateTypes';
import { deriveImportedStatus, type ImportedStackStatus } from '@/utils/containerStatus';
import { getErrorMessage } from '@/utils/errors';
import {
  buildRoutePath,
  parseRoute,
  type AppPage,
  type ParsedRoute,
  type SettingsCategoryId,
} from '@/utils/routes';
import styles from './App.module.css';

const DISMISSED_UPDATE_KEY = 'homestead.dismissedUpdateVersion';

/** Reads the last dismissed update version from localStorage safely. */
function readDismissedUpdateVersion(): string {
  try {
    return window.localStorage.getItem(DISMISSED_UPDATE_KEY) ?? '';
  } catch {
    return '';
  }
}

/** Locally displayed lifecycle state while the API operation settles. */
interface PendingAppOperation {
  readonly status: Extract<
    AppStatus,
    'starting' | 'stopping' | 'restarting' | 'updating' | 'deleting'
  >;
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
  const initialRoute = parseRoute(window.location.pathname);
  const { mode, setMode, applyServerDefault } = useTheme();
  const [authStatus, setAuthStatus] = createSignal<AuthStatus | undefined>(undefined);
  const [authProvider, setAuthProvider] = createSignal<AuthProvider>('none');
  const [ssoAdminURL, setSSOAdminURL] = createSignal('');
  const [safeMode, setSafeMode] = createSignal(false);
  const [coreServicesOpen, setCoreServicesOpen] = createSignal(false);
  const [authError, setAuthError] = createSignal('');
  const [system, setSystem] = createSignal<SystemState>({
    server_name: 'homestead',
    is_configured: true,
    hostnames: ['homestead.local'],
    docker_reachable: true,
  });
  const [apps, setApps] = createStore<AppStack[]>([]);
  const [importedApps, setImportedApps] = createStore<ImportedApp[]>([]);
  const [containers, setContainers] = createStore<ContainerTelemetry[]>([]);
  const [deleteTarget, setDeleteTarget] = createSignal<DeleteTarget | undefined>(undefined);
  const [deleteError, setDeleteError] = createSignal('');
  const [isDeletingTarget, setIsDeletingTarget] = createSignal(false);
  const [updateTarget, setUpdateTarget] = createSignal<UpdateTarget | undefined>(undefined);
  const [updateTargetError, setUpdateTargetError] = createSignal('');
  const [isUpdatingTarget, setIsUpdatingTarget] = createSignal(false);
  const [importTarget, setImportTarget] = createSignal<ContainerTelemetry | undefined>(undefined);
  const [importTargetError, setImportTargetError] = createSignal('');
  const [isImportingTarget, setIsImportingTarget] = createSignal(false);
  const [safeModePrompt, setSafeModePrompt] = createSignal<
    { readonly actionLabel: string; readonly onDisabled?: (() => void) | undefined } | undefined
  >(undefined);
  const [safeModePromptError, setSafeModePromptError] = createSignal('');
  const [isDisablingSafeMode, setIsDisablingSafeMode] = createSignal(false);
  const [isCheckingContainerUpdates, setIsCheckingContainerUpdates] = createSignal(false);
  const [appActionError, setAppActionError] = createSignal('');
  const [appActionNotice, setAppActionNotice] = createSignal('');
  const [marketplace, setMarketplace] = createSignal<MarketplaceApp[]>([]);
  const [marketplaceLoaded, setMarketplaceLoaded] = createSignal(false);
  const [page, setPage] = createSignal<AppPage>(initialRoute.page);
  const [highlightedMarketplaceID, setHighlightedMarketplaceID] = createSignal(
    initialRoute.marketplaceID ?? '',
  );
  const [settingsCategory, setSettingsCategory] = createSignal<SettingsCategoryId>(
    initialRoute.settingsCategory ?? 'theme',
  );
  const [showUpdateBanners, setShowUpdateBanners] = createSignal(true);
  const [selectedAppName, setSelectedAppName] = createSignal(initialRoute.appName ?? '');
  const [selectedImportProject, setSelectedImportProject] = createSignal('');
  const [selectedContainerID, setSelectedContainerID] = createSignal(
    initialRoute.containerID ?? '',
  );
  const [detailsInitialTab, setDetailsInitialTab] = createSignal<DetailsTab>(
    initialRoute.detailsTab ?? 'primary',
  );
  const [pendingMarketplaceInstalls, setPendingMarketplaceInstalls] = createSignal<
    Record<string, boolean>
  >({});
  const [pendingOperations, setPendingOperations] = createSignal<
    Record<string, PendingAppOperation>
  >({});
  const [pendingContainerOperations, setPendingContainerOperations] = createSignal<
    Record<string, ContainerOperation>
  >({});
  const [deployOpen, setDeployOpen] = createSignal(false);
  const [updateModalOpen, setUpdateModalOpen] = createSignal(initialRoute.openUpdates === true);
  const [updateStatus, setUpdateStatus] = createSignal<UpdateStatus | undefined>(undefined);
  const [dismissedUpdateVersion, setDismissedUpdateVersion] = createSignal(
    readDismissedUpdateVersion(),
  );
  const [error, setError] = createSignal('');
  const [refreshError, setRefreshError] = createSignal('');
  const [containerError, setContainerError] = createSignal('');
  /** Sorted view of managed apps preserving reconciled store references across polls. */
  const sortedApps = createMemo<AppStack[]>(() =>
    [...apps].sort((left, right) => left.app_name.localeCompare(right.app_name)),
  );
  /** Apps running in Marketplace mode (including promoted caddy/rauthy). */
  const marketplaceApps = createMemo<AppStack[]>(() =>
    sortedApps().filter((app) => app.source === 'marketplace'),
  );
  /** Apps running in Managed mode (Deploy Custom App, Import, or Migrate to Managed). */
  const managedApps = createMemo<AppStack[]>(() =>
    sortedApps().filter((app) => app.source !== 'marketplace'),
  );
  /** Whether caddy or rauthy has been explicitly promoted from System to Marketplace. */
  const isCaddyPromoted = createMemo<boolean>(() =>
    apps.some(
      (app) =>
        app.origin === 'system' && (app.compose_project === 'core' || app.app_name === 'caddy'),
    ),
  );
  const isRauthyPromoted = createMemo<boolean>(() =>
    apps.some(
      (app) =>
        app.origin === 'system' && (app.compose_project === 'rauthy' || app.app_name === 'rauthy'),
    ),
  );
  /** Sorted view of imported apps preserving reconciled store references across polls. */
  const sortedImportedApps = createMemo<ImportedApp[]>(() =>
    [...importedApps].sort((left, right) => left.project_name.localeCompare(right.project_name)),
  );
  /** Resolves the selected app against the latest polled app state. */
  const selectedApp = (): AppStack | undefined =>
    apps.find((app) => app.app_name === selectedAppName());
  /** Resolves the selected imported project against the latest polled imports. */
  const selectedImportedApp = (): ImportedApp | undefined =>
    importedApps.find((imported) => imported.project_name === selectedImportProject());
  /** Resolves the selected container against the latest polled container inventory. */
  const selectedContainer = (): ContainerTelemetry | undefined =>
    containers.find((container) => container.id === selectedContainerID());
  /** Returns discovered containers belonging to a Compose project name. */
  const containersForProject = (projectName: string): ContainerTelemetry[] =>
    containers.filter((container) => container.project_name === projectName);
  /** Identifies unpromoted System containers (socket proxy + caddy when not yet in Marketplace). */
  const isCoreContainer = (container: ContainerTelemetry): boolean => {
    const clean = container.name.replace(/^\//, '');
    if (clean.startsWith('homestead-docker-socket-proxy')) return true;
    return clean === 'homestead-caddy' && !isCaddyPromoted();
  };
  /** Rauthy SSO container displayed in the System section until promoted to Marketplace. */
  const rauthyContainer = createMemo<ContainerTelemetry | undefined>(() => {
    if (isRauthyPromoted()) return undefined;
    return containers.find((container) => container.name.replace(/^\//, '') === 'homestead-rauthy');
  });
  /** Sorted core service containers displayed inside the System section. */
  const coreContainers = createMemo<ContainerTelemetry[]>(() =>
    containers.filter(isCoreContainer).sort((left, right) => left.name.localeCompare(right.name)),
  );
  /** Number of grouped core service containers currently running. */
  const coreRunningCount = createMemo<number>(
    () => coreContainers().filter((container) => container.status === 'running').length,
  );
  /** Whether every discovered core service container is currently running. */
  const coreAllRunning = createMemo<boolean>(
    () => coreContainers().length > 0 && coreRunningCount() === coreContainers().length,
  );
  /** Container IDs hidden from the Foreign inventory because they belong to System cards. */
  const groupedCoreContainerIDs = createMemo<ReadonlySet<string>>(() => {
    const ids = new Set<string>();
    const rauthy = rauthyContainer();
    if (rauthy) ids.add(rauthy.id);
    for (const container of coreContainers()) ids.add(container.id);
    return ids;
  });
  /** Compose project names already represented by cards in the top apps grid. */
  const managedProjectNames = (): ReadonlySet<string> => {
    const names = new Set<string>();
    for (const app of apps) {
      names.add(app.compose_project || `homestead-${app.app_name}`);
    }
    for (const imported of importedApps) names.add(imported.project_name);
    return names;
  };
  /** Reports transitional state used to disable app actions and settings. */
  const isAppBusy = (app: AppStack): boolean =>
    pendingOperations()[app.app_name] !== undefined ||
    app.operation_in_progress ||
    app.status === 'deploying' ||
    app.status === 'starting' ||
    app.status === 'stopping' ||
    app.status === 'restarting' ||
    app.status === 'updating' ||
    app.status === 'deleting';
  /** Prefers the locally pending status while the server reports an older snapshot. */
  const displayedAppStatus = (app: AppStack): AppStatus =>
    pendingOperations()[app.app_name]?.status ?? app.status;

  const syncUrl = (route: ParsedRoute, replace = false): void => {
    const nextPath = buildRoutePath(route);
    if (window.location.pathname === nextPath) return;
    if (replace) window.history.replaceState(null, '', nextPath);
    else window.history.pushState(null, '', nextPath);
  };

  const applyRoute = (route: ParsedRoute): void => {
    setPage(route.page);
    setHighlightedMarketplaceID(route.marketplaceID ?? '');
    if (route.settingsCategory) setSettingsCategory(route.settingsCategory);
    setSelectedAppName(route.appName ?? '');
    setSelectedImportProject('');
    setSelectedContainerID(route.containerID ?? '');
    setDetailsInitialTab(route.detailsTab ?? 'primary');
    setUpdateModalOpen(route.openUpdates === true);
  };

  let hasCompletedInitialRefresh = false;
  let activeRefresh: Promise<void> | undefined;
  let refreshRequested = false;
  let refreshController: AbortController | undefined;
  /** Runs one poll cycle of system, app, container, and import state. */
  const runRefreshCycle = async (): Promise<void> => {
    refreshController?.abort();
    const controller = new AbortController();
    refreshController = controller;
    const isStale = (): boolean => controller.signal.aborted;
    try {
      const updatedSystem = await getSystem();
      if (isStale()) return;
      setSystem(updatedSystem);
      const updatedApps = await getApps();
      if (isStale()) return;
      setApps(reconcile(updatedApps, { key: 'app_name' }));
      setRefreshError('');
      let containersRefreshed = false;
      let importsRefreshed = false;
      if (updatedSystem.docker_reachable) {
        try {
          const updatedContainers = await getContainers();
          if (isStale()) return;
          setContainers(reconcile(updatedContainers, { key: 'id' }));
          setContainerError('');
          containersRefreshed = true;
        } catch (containerRefreshError) {
          if (isStale()) return;
          setContainerError(
            getErrorMessage(containerRefreshError, 'Could not load Docker containers'),
          );
        }
        try {
          const updatedImports = await getImportedApps();
          if (isStale()) return;
          setImportedApps(reconcile(updatedImports, { key: 'project_name' }));
          importsRefreshed = true;
        } catch {
          // Keep dashboard usable if /api/imports is unavailable on older backends or test mocks.
        }
      } else {
        setContainers(reconcile([], { key: 'id' }));
        setContainerError('');
        containersRefreshed = true;
      }
      if (isStale()) return;
      if (selectedAppName() && !updatedApps.some((app) => app.app_name === selectedAppName())) {
        if (hasCompletedInitialRefresh || updatedApps.length > 0) {
          setSelectedAppName('');
          if (window.location.pathname.startsWith('/apps/')) {
            syncUrl({ page: 'dashboard' }, true);
          }
        }
      }
      if (importsRefreshed && selectedImportProject()) {
        const stillImported = importedApps.some(
          (imp) => imp.project_name === selectedImportProject(),
        );
        if (!stillImported) setSelectedImportProject('');
      }
      if (containersRefreshed && selectedContainerID()) {
        const stillExists = containers.some((container) => container.id === selectedContainerID());
        if (!stillExists) {
          setSelectedContainerID('');
          if (window.location.pathname.startsWith('/containers/')) {
            syncUrl({ page: 'dashboard' }, true);
          }
        }
      }
      hasCompletedInitialRefresh = true;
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
            (operation.status === 'restarting' && app.status === 'running') ||
            (operation.status === 'updating' && app.status === 'running') ||
            (operation.status === 'stopping' && app.status === 'stopped');
          const isComplete =
            !app.operation_in_progress && (app.status === 'failed' || reachedTarget);
          if (isComplete) {
            delete next[appName];
          } else {
            next[appName] = { ...operation, missingPolls: 0 };
          }
        }
        return next;
      });
    } catch (caughtError) {
      setRefreshError(getErrorMessage(caughtError, 'Could not connect'));
    }
  };

  /** Refreshes system and application data, coalescing concurrent callers so each awaits fresh data. */
  const refresh = (): Promise<void> => {
    if (activeRefresh) {
      refreshRequested = true;
      return activeRefresh;
    }
    activeRefresh = (async (): Promise<void> => {
      try {
        do {
          refreshRequested = false;
          await runRefreshCycle();
        } while (refreshRequested);
      } finally {
        activeRefresh = undefined;
      }
    })();
    return activeRefresh;
  };

  const refreshUpdates = async (): Promise<void> => {
    try {
      setUpdateStatus(await getUpdateStatus());
    } catch {
      // Keep the dashboard usable even when update status is temporarily unavailable.
    }
  };

  const handleDismissUpdate = (version: string): void => {
    setDismissedUpdateVersion(version);
    try {
      window.localStorage.setItem(DISMISSED_UPDATE_KEY, version);
    } catch {
      // Ignore storage errors in restricted browsing modes.
    }
  };

  const handleResetDismissedUpdate = (): void => {
    setDismissedUpdateVersion('');
    try {
      window.localStorage.removeItem(DISMISSED_UPDATE_KEY);
    } catch {
      // Ignore storage errors in restricted browsing modes.
    }
  };

  const loadSettingsPreferences = async (): Promise<void> => {
    try {
      const response = await getSettings();
      setShowUpdateBanners(response.settings.show_update_banners);
      applyServerDefault(response.settings.default_theme);
    } catch {
      // Keep dashboard usable if /api/settings is unavailable on older backends or test mocks.
    }
  };

  const handleSettingsSaved = (updated: SettingsResponse): void => {
    setShowUpdateBanners(updated.settings.show_update_banners);
    void refresh();
    void refreshUpdates();
  };

  const loadMarketplace = async (): Promise<void> => {
    try {
      setMarketplace(await getMarketplace());
    } catch (marketplaceError) {
      setError(getErrorMessage(marketplaceError, 'Could not load marketplace'));
    } finally {
      setMarketplaceLoaded(true);
    }
  };

  const syncCoreStatus = (coreStatus: CoreStatusResponse): void => {
    setSafeMode(coreStatus.safe_mode);
    const provider =
      coreStatus.core_proxy.auth_provider ??
      (coreStatus.core_proxy.sso_enabled ? 'rauthy' : 'none');
    setAuthProvider(provider);
    setSSOAdminURL(
      provider === 'rauthy'
        ? (coreStatus.sso_admin_url ?? '')
        : provider === 'external'
          ? (coreStatus.core_proxy.external_sso?.admin_portal_url ?? '')
          : '',
    );
  };

  const loadCorePreferences = async (): Promise<void> => {
    try {
      syncCoreStatus(await getCoreStatus());
    } catch {
      // Keep UI usable when /api/core/status is unavailable on older backends or test mocks.
    }
  };

  const startDashboardLoops = (): (() => void) => {
    void refresh();
    void refreshUpdates();
    void loadSettingsPreferences();
    void loadCorePreferences();
    void loadMarketplace();
    const interval = window.setInterval(() => void refresh(), 2000);
    const updateInterval = window.setInterval(() => void refreshUpdates(), 30000);
    return (): void => {
      window.clearInterval(interval);
      window.clearInterval(updateInterval);
    };
  };

  let stopLoops: (() => void) | undefined;

  const ensureAuthenticatedLoops = (): void => {
    if (!stopLoops) {
      stopLoops = startDashboardLoops();
    }
  };

  const handleAuthenticated = (sessionID: string): void => {
    setAuthError('');
    setAuthStatus({
      initialized: true,
      authenticated: true,
      require_auth: true,
      session_id: sessionID,
    });
    ensureAuthenticatedLoops();
  };

  /** Clears prior-session data, errors, and open modals when signing out. */
  const resetDashboardState = (): void => {
    refreshController?.abort();
    refreshController = undefined;
    refreshRequested = false;
    hasCompletedInitialRefresh = false;
    setApps(reconcile([], { key: 'app_name' }));
    setImportedApps(reconcile([], { key: 'project_name' }));
    setContainers(reconcile([], { key: 'id' }));
    setMarketplace([]);
    setMarketplaceLoaded(false);
    setUpdateStatus(undefined);
    setError('');
    setRefreshError('');
    setContainerError('');
    setAppActionError('');
    setAppActionNotice('');
    setDeleteError('');
    setDeleteTarget(undefined);
    setUpdateTargetError('');
    setUpdateTarget(undefined);
    setSelectedAppName('');
    setSelectedImportProject('');
    setSelectedContainerID('');
    setDeployOpen(false);
    setUpdateModalOpen(false);
    setCoreServicesOpen(false);
    setPendingOperations({});
    setPendingContainerOperations({});
    setPendingMarketplaceInstalls({});
  };

  const handleSignOut = async (): Promise<void> => {
    try {
      await logoutSession();
    } catch {
      // Clear local auth view even if the session already expired server-side.
    }
    if (stopLoops) {
      stopLoops();
      stopLoops = undefined;
    }
    resetDashboardState();
    setAuthStatus((prev) => ({
      initialized: prev?.initialized ?? true,
      authenticated: false,
      require_auth: true,
    }));
  };

  onMount(() => {
    const handlePopState = (): void => {
      applyRoute(parseRoute(window.location.pathname));
    };
    window.addEventListener('popstate', handlePopState);
    void (async (): Promise<void> => {
      try {
        const status = await getAuthStatus();
        setAuthStatus(status);
        if (status.auth_provider) {
          setAuthProvider(status.auth_provider);
        }
        if (!status.require_auth || status.authenticated) {
          ensureAuthenticatedLoops();
        }
      } catch (caughtError) {
        setAuthError(getErrorMessage(caughtError, 'Could not verify authentication status'));
      }
    })();
    onCleanup(() => {
      window.removeEventListener('popstate', handlePopState);
      refreshController?.abort();
      if (stopLoops) stopLoops();
    });
  });

  /** Runs a stack lifecycle action and refreshes the dashboard after acceptance. */
  const handleLifecycle = async (
    operation: (name: string) => Promise<void>,
    appName: string,
    pendingStatus: PendingAppOperation['status'],
    onError: (message: string) => void = setError,
    reportConflict = false,
  ): Promise<boolean> => {
    setPendingOperations((current) => ({
      ...current,
      [appName]: { status: pendingStatus, missingPolls: 0 },
    }));
    try {
      await operation(appName);
      onError('');
      await refresh();
      return true;
    } catch (operationError) {
      setPendingOperations((current) => {
        const next = { ...current };
        delete next[appName];
        return next;
      });
      if (operationError instanceof HomesteadApiError && operationError.code === 'Conflict') {
        if (reportConflict) {
          onError(operationError.message || 'Another operation is already in progress');
        } else {
          onError('');
          await refresh();
          return true;
        }
        return false;
      }
      onError(getErrorMessage(operationError, 'Operation failed'));
      return false;
    }
  };

  /** Starts, stops, restarts, or imports a discovered Docker container. */
  const handleContainerOperation = async (
    containerID: string,
    operation: ContainerOperation,
  ): Promise<void> => {
    if (
      operation !== 'starting' &&
      operation !== 'stopping' &&
      operation !== 'restarting' &&
      operation !== 'importing'
    ) {
      return;
    }
    setPendingContainerOperations((current) => ({ ...current, [containerID]: operation }));
    try {
      let importedProjectName = '';
      if (operation === 'starting') await startContainer(containerID);
      else if (operation === 'stopping') await stopContainer(containerID);
      else if (operation === 'restarting') await restartContainer(containerID);
      else {
        const result = await importContainer(containerID);
        importedProjectName = result.project_name;
      }
      setError('');
      setAppActionError('');
      await refresh();
      if (importedProjectName && selectedContainerID() === containerID) {
        openImportedDetails(
          importedProjectName,
          'Imported into Homestead. Compose is read-only — edit the original file on disk.',
        );
      }
    } catch (operationError) {
      const message = getErrorMessage(operationError, 'Container operation failed');
      if (selectedAppName() || selectedImportProject() || selectedContainerID())
        setAppActionError(message);
      else setError(message);
    } finally {
      setPendingContainerOperations((current) => {
        const next = { ...current };
        delete next[containerID];
        return next;
      });
    }
  };

  /** Requests installation of an approved catalog entry. */
  const handleMarketplaceInstall = async (id: string): Promise<void> => {
    setPendingMarketplaceInstalls((current) => ({ ...current, [id]: true }));
    try {
      await installMarketplaceApp(id);
      setError('');
      await refresh();
    } catch (installError) {
      setError(getErrorMessage(installError, 'Marketplace install failed'));
    } finally {
      setPendingMarketplaceInstalls((current) => {
        const next = { ...current };
        delete next[id];
        return next;
      });
    }
  };

  /** Refreshes app state whenever the user switches dashboard pages. */
  const navigate = (destination: AppPage): void => {
    setPage(destination);
    setHighlightedMarketplaceID('');
    setSelectedAppName('');
    setSelectedImportProject('');
    setSelectedContainerID('');
    setUpdateModalOpen(false);
    if (destination === 'settings') {
      syncUrl({ page: 'settings', settingsCategory: settingsCategory() });
    } else {
      syncUrl({ page: destination });
    }
    if (destination !== 'ca' && authStatus() !== undefined && !isAuthGated()) {
      void refresh();
    }
  };

  /** Clears a deep-linked marketplace highlight and returns to the catalog URL. */
  const clearMarketplaceHighlight = (): void => {
    setHighlightedMarketplaceID('');
    syncUrl({ page: 'marketplace' }, true);
  };

  /** Switches the active Settings category and keeps the URL in sync. */
  const handleSettingsCategoryChange = (category: SettingsCategoryId): void => {
    setSettingsCategory(category);
    syncUrl({ page: 'settings', settingsCategory: category });
  };

  /** Opens details for a selected application card. */
  const openAppDetails = (appName: string): void => {
    setAppActionError('');
    setAppActionNotice('');
    setSelectedImportProject('');
    setSelectedContainerID('');
    setDetailsInitialTab('primary');
    setSelectedAppName(appName);
    syncUrl({ page: 'dashboard', appName, detailsTab: 'primary' });
  };

  /** Opens details for an imported Compose project card. */
  const openImportedDetails = (projectName: string, notice = ''): void => {
    setAppActionError('');
    setAppActionNotice(notice);
    setSelectedAppName('');
    setSelectedContainerID('');
    setDetailsInitialTab('primary');
    setSelectedImportProject(projectName);
  };

  /** Opens the unified modal for an individual container on the requested tab. */
  const openContainerDetails = (
    container: ContainerTelemetry,
    tab: DetailsTab = 'primary',
  ): void => {
    setAppActionError('');
    setAppActionNotice('');
    setSelectedAppName('');
    setSelectedImportProject('');
    setDetailsInitialTab(tab);
    setSelectedContainerID(container.id);
    syncUrl({ page: 'dashboard', containerID: container.id, detailsTab: tab });
  };

  /** Opens the Manager Updates dialog and syncs the URL path. */
  const openUpdatesModal = (): void => {
    setUpdateModalOpen(true);
    syncUrl({ page: 'dashboard', openUpdates: true });
  };

  /** Closes the Manager Updates dialog and restores the current page URL. */
  const closeUpdatesModal = (): void => {
    setUpdateModalOpen(false);
    if (page() === 'settings') {
      syncUrl({ page: 'settings', settingsCategory: settingsCategory() });
    } else {
      syncUrl({ page: page() });
    }
  };

  /** Saves routing settings and optional SSO toggle for the selected app. */
  const saveSelectedAppConfiguration = async (
    domain: string,
    port: number,
    requireSSO?: boolean,
  ): Promise<void> => {
    const app = selectedApp();
    if (!app) throw new Error('Application is no longer available');
    if (requireSSO === undefined) {
      await updateDomain(app.app_name, domain, port);
    } else {
      await updateDomain(app.app_name, domain, port, requireSSO);
    }
    await refresh();
  };

  /** Starts the app currently shown in the details dialog. */
  const startSelectedApp = (): void => {
    const app = selectedApp();
    if (app) void handleLifecycle(startApp, app.app_name, 'starting', setAppActionError);
  };

  /** Stops the app currently shown in the details dialog. */
  const stopSelectedApp = (): void => {
    const app = selectedApp();
    if (app) void handleLifecycle(stopApp, app.app_name, 'stopping', setAppActionError);
  };

  /** Restarts the app currently shown in the details dialog. */
  const restartSelectedApp = (): void => {
    const app = selectedApp();
    if (app) void handleLifecycle(restartApp, app.app_name, 'restarting', setAppActionError);
  };

  /** Runs a manual registry digest check across all discovered containers. */
  const handleCheckContainerUpdates = async (): Promise<void> => {
    setIsCheckingContainerUpdates(true);
    try {
      setContainers(reconcile(await checkContainerUpdates(), { key: 'id' }));
      setContainerError('');
    } catch (caughtError) {
      setError(getErrorMessage(caughtError, 'Could not check container updates'));
    } finally {
      setIsCheckingContainerUpdates(false);
    }
  };

  /** Runs a manual registry digest check for containers in one app stack. */
  const handleCheckAppUpdates = async (appName: string): Promise<void> => {
    setIsCheckingContainerUpdates(true);
    setAppActionError('');
    try {
      setContainers(reconcile(await checkAppUpdates(appName), { key: 'id' }));
    } catch (caughtError) {
      setAppActionError(getErrorMessage(caughtError, 'Could not check app updates'));
    } finally {
      setIsCheckingContainerUpdates(false);
    }
  };

  /** Opens confirmation modal for a single-container image update, warning if part of a stack. */
  const openUpdateContainer = (container: ContainerTelemetry): void => {
    const stackCount = container.project_name
      ? containersForProject(container.project_name).length
      : 1;
    setUpdateTargetError('');
    setUpdateTarget({
      kind: 'container',
      name: container.name,
      id: container.id,
      image: container.image,
      projectName: container.project_name || undefined,
      isMultiContainerStack: stackCount > 1,
    });
  };

  /** Opens confirmation modal for updating a whole custom app stack. */
  const openUpdateApp = (): void => {
    const app = selectedApp();
    if (!app) return;
    setUpdateTargetError('');
    setUpdateTarget({
      kind: 'app',
      name: app.app_name,
      projectName: app.compose_project || `homestead-${app.app_name}`,
      isMultiContainerStack:
        containersForProject(app.compose_project || `homestead-${app.app_name}`).length > 1,
    });
  };

  /** Opens confirmation modal for upgrading a Marketplace-managed app to the catalog version. */
  const openUpgradeMarketplaceApp = (): void => {
    const app = selectedApp();
    if (!app) return;
    setUpdateTargetError('');
    setUpdateTarget({
      kind: 'marketplace-app',
      name: app.app_name,
      projectName: `homestead-${app.app_name}`,
      currentVersion: app.marketplace_version,
      targetVersion: app.marketplace_latest_version,
    });
  };

  /** Detaches the selected Marketplace app so it becomes a custom, editable Compose app. */
  const handleDetachSelectedApp = async (): Promise<void> => {
    const app = selectedApp();
    if (!app) return;
    try {
      await detachApp(app.app_name);
      setAppActionError('');
      await refresh();
    } catch (caughtError) {
      setAppActionError(getErrorMessage(caughtError, 'Could not detach app'));
      throw caughtError;
    }
  };

  /** Executes the confirmed container, stack, or Marketplace upgrade. */
  const confirmUpdateTarget = async (): Promise<void> => {
    const target = updateTarget();
    if (!target) return;
    setIsUpdatingTarget(true);
    setUpdateTargetError('');
    try {
      if (target.kind === 'marketplace-app') {
        const ok = await handleLifecycle(
          upgradeMarketplaceApp,
          target.name,
          'updating',
          setUpdateTargetError,
          true,
        );
        if (!ok) return;
      } else if (target.kind === 'app') {
        const ok = await handleLifecycle(
          updateApp,
          target.name,
          'updating',
          setUpdateTargetError,
          true,
        );
        if (!ok) return;
      } else if (target.id) {
        const targetID = target.id;
        setPendingContainerOperations((current) => ({ ...current, [targetID]: 'updating' }));
        try {
          await updateContainer(targetID);
          await refresh();
        } finally {
          setPendingContainerOperations((current) => {
            const next = { ...current };
            delete next[targetID];
            return next;
          });
        }
      }
      setUpdateTarget(undefined);
    } catch (caughtError) {
      setUpdateTargetError(getErrorMessage(caughtError, 'Update failed'));
    } finally {
      setIsUpdatingTarget(false);
    }
  };

  /**
   * Opens the deletion confirmation modal with ownership metadata matched from
   * managed apps, imported Compose projects, or unmanaged foreign containers.
   */
  const openDeleteContainer = (container: ContainerTelemetry): void => {
    setDeleteError('');
    if (container.origin === 'homestead' && container.app_name) {
      const matchedApp = apps.find((app) => app.app_name === container.app_name);
      if (matchedApp) {
        setDeleteTarget({
          kind: 'managed-app',
          name: matchedApp.app_name,
          projectName: matchedApp.compose_project ?? container.project_name,
          origin: matchedApp.origin,
          image: container.image,
        });
        return;
      }
      const matchedImport = importedApps.find((imp) => imp.project_name === container.project_name);
      if (matchedImport) {
        setDeleteTarget({
          kind: 'imported-app',
          name: matchedImport.project_name,
          projectName: matchedImport.project_name,
          containerCount: matchedImport.container_count,
          image: container.image,
        });
        return;
      }
    }
    setDeleteTarget({
      kind: 'foreign-container',
      name: container.name,
      id: container.id,
      projectName: container.project_name || undefined,
      image: container.image,
    });
  };

  /**
   * Executes deletion for the pending target via the ownership-appropriate API:
   * full app teardown for managed apps, stack removal for imported projects,
   * or container-only removal (with pending state tracking) for foreign containers.
   */
  const confirmDeleteTarget = async (): Promise<void> => {
    const target = deleteTarget();
    if (!target) return;
    setIsDeletingTarget(true);
    setDeleteError('');
    try {
      if (target.kind === 'managed-app') {
        const ok = await handleLifecycle(deleteApp, target.name, 'deleting', setDeleteError, true);
        if (!ok) return;
      } else if (target.kind === 'imported-app' && target.projectName) {
        await deleteImportedProject(target.projectName);
        setError('');
        await refresh();
      } else if (target.kind === 'foreign-container' && target.id) {
        const targetID = target.id;
        setPendingContainerOperations((current) => ({ ...current, [targetID]: 'deleting' }));
        try {
          await deleteContainer(targetID);
          setError('');
          await refresh();
        } finally {
          setPendingContainerOperations((current) => {
            const next = { ...current };
            delete next[targetID];
            return next;
          });
        }
      }
      setDeleteTarget(undefined);
    } catch (caughtError) {
      setDeleteError(getErrorMessage(caughtError, 'Delete failed'));
    } finally {
      setIsDeletingTarget(false);
    }
  };

  /** Confirms deletion for the app currently shown in the details dialog. */
  const deleteSelectedApp = (): void => {
    const app = selectedApp();
    if (app) {
      setDeleteError('');
      setDeleteTarget({
        kind: 'managed-app',
        name: app.app_name,
        projectName: app.compose_project ?? `homestead-${app.app_name}`,
        origin: app.origin,
      });
    }
  };

  /** Executes the confirmed Foreign -> Managed import. */
  const confirmImportTarget = async (): Promise<void> => {
    const target = importTarget();
    if (!target) return;
    setIsImportingTarget(true);
    setImportTargetError('');
    try {
      await importContainer(target.id);
      setImportTarget(undefined);
      setSelectedContainerID('');
      await refresh();
    } catch (caughtError) {
      setImportTargetError(getErrorMessage(caughtError, 'Import failed'));
    } finally {
      setIsImportingTarget(false);
    }
  };

  /** Opens the shared Safe Mode warning popup before running a protected action. */
  const requestDisableSafeMode = (actionLabel: string, onDisabled?: () => void): void => {
    setSafeModePromptError('');
    setSafeModePrompt({ actionLabel, onDisabled });
  };

  /** Turns off Safe Mode after confirmation and continues the pending protected action if any. */
  const confirmDisableSafeModePrompt = async (): Promise<void> => {
    const prompt = safeModePrompt();
    if (!prompt) return;
    setIsDisablingSafeMode(true);
    setSafeModePromptError('');
    try {
      await updateSettings({ safe_mode: false });
      syncCoreStatus(await getCoreStatus());
      setSafeModePrompt(undefined);
      prompt.onDisabled?.();
    } catch (caughtError) {
      setSafeModePromptError(getErrorMessage(caughtError, 'Could not disable Safe Mode'));
    } finally {
      setIsDisablingSafeMode(false);
    }
  };

  /** Executes the confirmed System -> Marketplace promotion for caddy or rauthy. */
  const handlePromoteSystemApp = async (id: 'caddy' | 'rauthy'): Promise<void> => {
    try {
      await promoteSystemApp(id);
      setAppActionError('');
      setSelectedContainerID('');
      await refresh();
      setSelectedAppName(id);
    } catch (caughtError) {
      setAppActionError(getErrorMessage(caughtError, `Could not migrate ${id} to Marketplace`));
      throw caughtError;
    }
  };

  const isAuthGated = (): boolean => {
    const status = authStatus();
    if (!status) return false;
    return status.require_auth && !status.authenticated;
  };

  return (
    <ErrorBoundary
      fallback={(err) => (
        <main class={styles.shell}>
          <section class={styles.errorBanner} role="alert">
            <h2>Something went wrong</h2>
            <p>{err instanceof Error ? err.message : 'An unexpected UI error occurred.'}</p>
            <button
              type="button"
              class={sharedStyles.primaryAction}
              onClick={() => window.location.reload()}
            >
              Reload Homestead Manager
            </button>
          </section>
        </main>
      )}
    >
      <Show
        when={authStatus() !== undefined || authError() !== '' || page() === 'ca'}
        fallback={
          <main class={styles.shell}>
            <p class={sharedStyles.eyebrow}>Loading Homestead Manager...</p>
          </main>
        }
      >
        <Show
          when={!(page() !== 'ca' && isAuthGated())}
          fallback={
            <AuthPage
              initialized={() => authStatus()?.initialized ?? false}
              authProvider={authProvider}
              onAuthenticated={handleAuthenticated}
              onOpenCA={() => navigate('ca')}
            />
          }
        >
          <Show
            when={!authError() || page() === 'ca'}
            fallback={
              <main class={styles.shell}>
                <section class={styles.errorBanner} role="alert">
                  {authError()}
                </section>
              </main>
            }
          >
            <main class={styles.shell}>
              <header class={styles.header}>
                <div class={styles.headerTitle}>
                  <p class={sharedStyles.eyebrow}>Homestead Manager</p>
                  <h1>
                    {page() === 'marketplace'
                      ? 'Marketplace'
                      : page() === 'settings'
                        ? 'Settings'
                        : page() === 'ca'
                          ? 'Local HTTPS Certificate'
                          : system().server_name || 'homestead'}
                  </h1>
                </div>
                <nav class={styles.navigation} aria-label="Main navigation">
                  <button
                    type="button"
                    class={page() === 'dashboard' ? styles.navButtonActive : styles.navButton}
                    aria-current={page() === 'dashboard' ? 'page' : undefined}
                    onClick={() => navigate('dashboard')}
                  >
                    Dashboard
                  </button>
                  <button
                    type="button"
                    class={page() === 'marketplace' ? styles.navButtonActive : styles.navButton}
                    aria-current={page() === 'marketplace' ? 'page' : undefined}
                    onClick={() => navigate('marketplace')}
                  >
                    Marketplace
                  </button>
                </nav>
                <div class={styles.headerActions}>
                  <HeaderMenu
                    mode={mode}
                    availableUpdateVersion={() => updateStatus()?.available_update?.version}
                    onOpenSettings={() => navigate('settings')}
                    onOpenUpdates={openUpdatesModal}
                    onToggleTheme={() => setMode(mode() === 'dark' ? 'light' : 'dark')}
                    onSignOut={
                      authStatus()?.require_auth && authStatus()?.authenticated
                        ? (): void => {
                            void handleSignOut();
                          }
                        : undefined
                    }
                  />
                </div>
              </header>

              <UpdateBanner
                status={updateStatus}
                dismissedVersion={dismissedUpdateVersion}
                showAvailable={showUpdateBanners}
                onOpenModal={openUpdatesModal}
                onDismiss={handleDismissUpdate}
              />

              <Show when={error()}>
                <section class={styles.errorBanner} role="alert">
                  {error()}
                </section>
              </Show>
              <Show when={refreshError()}>
                <section class={styles.errorBanner} role="alert">
                  {refreshError()}
                </section>
              </Show>
              <Show when={containerError()}>
                <section class={styles.errorBanner} role="alert">
                  {containerError()}
                </section>
              </Show>

              <Show
                when={page() === 'dashboard'}
                fallback={
                  <Show
                    when={page() === 'marketplace'}
                    fallback={
                      <Show
                        when={page() === 'ca'}
                        fallback={
                          <SettingsPage
                            category={settingsCategory}
                            onCategoryChange={handleSettingsCategoryChange}
                            onSaved={handleSettingsSaved}
                            onResetDismissedBanner={handleResetDismissedUpdate}
                            onOpenUpdates={openUpdatesModal}
                            onOpenCA={() => navigate('ca')}
                            onCoreChanged={syncCoreStatus}
                            safeMode={safeMode}
                            authProvider={authProvider}
                            ssoAdminURL={ssoAdminURL}
                            hasDismissedBanner={() => dismissedUpdateVersion() !== ''}
                          />
                        }
                      >
                        <CATrustPanel standalone />
                      </Show>
                    }
                  >
                    <MarketplacePage
                      catalog={marketplace}
                      loaded={marketplaceLoaded}
                      apps={() => apps}
                      dockerReachable={() => system().docker_reachable}
                      pending={pendingMarketplaceInstalls}
                      highlightedID={highlightedMarketplaceID}
                      onClearHighlight={clearMarketplaceHighlight}
                      onInstall={(id) => void handleMarketplaceInstall(id)}
                    />
                  </Show>
                }
              >
                <Show when={!system().docker_reachable}>
                  <section class={styles.bannerDanger} role="alert">
                    Docker is unavailable. Start the Docker socket proxy and retry.
                  </section>
                </Show>
                <Show when={containers.length > 0}>
                  <div class={styles.dashboardToolbar}>
                    <button
                      type="button"
                      class={sharedStyles.secondaryAction}
                      disabled={!system().docker_reachable || isCheckingContainerUpdates()}
                      onClick={() => void handleCheckContainerUpdates()}
                    >
                      {isCheckingContainerUpdates() ? 'Checking...' : 'Check for updates'}
                    </button>
                  </div>
                </Show>

                <Show when={apps.length === 0 && importedApps.length === 0}>
                  <section class={styles.empty}>No applications deployed yet.</section>
                </Show>

                <Show when={marketplaceApps().length > 0}>
                  <section class={styles.modeSection} aria-labelledby="section-marketplace">
                    <header class={sharedStyles.sectionHeader}>
                      <h2 id="section-marketplace" class={sharedStyles.sectionTitle}>
                        Marketplace
                      </h2>
                      <span class={sharedStyles.sectionHint}>
                        Curated apps from the marketplace
                      </span>
                    </header>
                    <div class={styles.grid}>
                      <For each={marketplaceApps()}>
                        {(app) => {
                          const handleCardClick = (): void => openAppDetails(app.app_name);
                          const handleTitleClick = (event: MouseEvent): void => {
                            event.stopPropagation();
                            openAppDetails(app.app_name);
                          };
                          return (
                            <article
                              class={`${styles.card} ${styles.clickableCard}`}
                              aria-busy={isAppBusy(app)}
                              onClick={handleCardClick}
                            >
                              <div class={styles.cardHeader}>
                                <button
                                  type="button"
                                  class={styles.appTitleButton}
                                  aria-label={`View ${app.app_name} details`}
                                  onClick={handleTitleClick}
                                >
                                  {app.app_name}
                                </button>
                                <StatusBadge
                                  status={() => displayedAppStatus(app)}
                                  busy={() => isAppBusy(app)}
                                />
                              </div>
                              <Show when={app.port > 0}>
                                <p>
                                  <b>Address:</b> {app.domain}.local
                                </p>
                                <p>
                                  <b>Port:</b> {app.port}
                                </p>
                              </Show>
                              <p>
                                <b>Mode:</b> Marketplace
                                {app.marketplace_version ? ` v${app.marketplace_version}` : ''}
                              </p>
                              <Show
                                when={
                                  app.update_error ||
                                  (app.marketplace_upgrade_available &&
                                    app.marketplace_latest_version)
                                }
                              >
                                <div class={styles.badgeRow}>
                                  <Show when={app.update_error}>
                                    <span class={styles.statusFailed}>Update failed</span>
                                  </Show>
                                  <Show
                                    when={
                                      app.marketplace_upgrade_available &&
                                      app.marketplace_latest_version
                                    }
                                  >
                                    <UpdateStatusPill
                                      status="available"
                                      label={`Upgrade available (v${app.marketplace_version} → v${app.marketplace_latest_version})`}
                                    />
                                  </Show>
                                </div>
                              </Show>
                            </article>
                          );
                        }}
                      </For>
                    </div>
                  </section>
                </Show>

                <section class={styles.modeSection} aria-labelledby="section-managed">
                  <header class={sharedStyles.sectionHeader}>
                    <h2 id="section-managed" class={sharedStyles.sectionTitle}>
                      Managed
                    </h2>
                    <span class={sharedStyles.sectionHint}>
                      Custom, imported, and migrated apps
                    </span>
                  </header>
                  <div class={styles.grid}>
                    <For each={managedApps()}>
                      {(app) => {
                        const handleCardClick = (): void => openAppDetails(app.app_name);
                        const handleTitleClick = (event: MouseEvent): void => {
                          event.stopPropagation();
                          openAppDetails(app.app_name);
                        };
                        return (
                          <article
                            class={`${styles.card} ${styles.clickableCard}`}
                            aria-busy={isAppBusy(app)}
                            onClick={handleCardClick}
                          >
                            <div class={styles.cardHeader}>
                              <button
                                type="button"
                                class={styles.appTitleButton}
                                aria-label={`View ${app.app_name} details`}
                                onClick={handleTitleClick}
                              >
                                {app.app_name}
                              </button>
                              <StatusBadge
                                status={() => displayedAppStatus(app)}
                                busy={() => isAppBusy(app)}
                              />
                            </div>
                            <Show when={app.port > 0}>
                              <p>
                                <b>Address:</b> {app.domain}.local
                              </p>
                              <p>
                                <b>Port:</b> {app.port}
                              </p>
                            </Show>
                            <p>
                              <b>Mode:</b> Managed{app.origin === 'import' ? ' (Imported)' : ''}
                            </p>
                            <Show when={app.update_error}>
                              <div class={styles.badgeRow}>
                                <span class={styles.statusFailed}>Update failed</span>
                              </div>
                            </Show>
                          </article>
                        );
                      }}
                    </For>
                    <For each={sortedImportedApps()}>
                      {(imported) => {
                        const importedStatus = (): ImportedStackStatus =>
                          deriveImportedStatus(
                            containersForProject(imported.project_name),
                            pendingContainerOperations(),
                          );
                        const badgeClass = (): string | undefined => {
                          if (importedStatus() === 'updating') return styles.statusUpdating;
                          if (importedStatus() === 'running') return styles.statusRunning;
                          return styles.status;
                        };
                        return (
                          <article
                            class={`${styles.card} ${styles.clickableCard}`}
                            onClick={() => openImportedDetails(imported.project_name)}
                          >
                            <div class={styles.cardHeader}>
                              <button
                                type="button"
                                class={styles.appTitleButton}
                                aria-label={`View ${imported.project_name} details`}
                                onClick={(event) => {
                                  event.stopPropagation();
                                  openImportedDetails(imported.project_name);
                                }}
                              >
                                {imported.project_name}
                              </button>
                              <span class={badgeClass()}>{importedStatus()}</span>
                            </div>
                            <p>
                              <b>Containers:</b> {imported.container_count}
                            </p>
                            <p>
                              <b>Mode:</b> Managed (Imported)
                            </p>
                          </article>
                        );
                      }}
                    </For>
                    <button
                      type="button"
                      class={styles.deployCard}
                      aria-label="+ Deploy Custom App"
                      title={safeMode() ? 'Requires turning off Safe Mode' : undefined}
                      onClick={() => {
                        if (safeMode()) {
                          requestDisableSafeMode('deploy a custom app', () => setDeployOpen(true));
                          return;
                        }
                        setDeployOpen(true);
                      }}
                    >
                      <span>+ Deploy Custom App</span>
                      <span class={styles.deployCardHint}>
                        {safeMode()
                          ? 'Requires turning off Safe Mode'
                          : 'Deploy a custom Compose stack'}
                      </span>
                    </button>
                  </div>
                </section>

                <Show
                  when={
                    rauthyContainer() !== undefined ||
                    (!isRauthyPromoted() && authProvider() === 'rauthy') ||
                    coreContainers().length > 0
                  }
                >
                  <section class={styles.modeSection} aria-labelledby="section-system">
                    <header class={sharedStyles.sectionHeader}>
                      <h2 id="section-system" class={sharedStyles.sectionTitle}>
                        System
                      </h2>
                      <span class={sharedStyles.sectionHint}>
                        Core Homestead infrastructure
                        {safeMode() ? ' (locked by Safe Mode)' : ''}
                      </span>
                    </header>
                    <div class={styles.grid}>
                      <Show
                        when={
                          rauthyContainer() !== undefined ||
                          (!isRauthyPromoted() && authProvider() === 'rauthy')
                        }
                      >
                        <article
                          class={`${styles.card} ${rauthyContainer() ? styles.clickableCard : ''}`}
                          onClick={() => {
                            const container = rauthyContainer();
                            if (container) openContainerDetails(container, 'primary');
                          }}
                        >
                          <div class={styles.cardHeader}>
                            <button
                              type="button"
                              class={styles.appTitleButton}
                              aria-label="View rauthy details"
                              onClick={(event) => {
                                event.stopPropagation();
                                const container = rauthyContainer();
                                if (container) openContainerDetails(container, 'primary');
                              }}
                            >
                              rauthy
                            </button>
                            <span
                              class={
                                rauthyContainer()?.status === 'running'
                                  ? styles.statusRunning
                                  : styles.status
                              }
                            >
                              {rauthyContainer()?.status ?? 'not started'}
                            </span>
                          </div>
                          <p>
                            <b>Address:</b>{' '}
                            <a
                              href={`https://rauthy${system().local_suffix ?? ''}.local/auth/v1/admin`}
                              target="_blank"
                              rel="noreferrer"
                              onClick={(event) => event.stopPropagation()}
                            >
                              {`rauthy${system().local_suffix ?? ''}.local/auth/v1/admin`} ↗
                            </a>
                          </p>
                          <p>
                            <b>Account:</b>{' '}
                            <a
                              href={`https://rauthy${system().local_suffix ?? ''}.local/auth/v1/account`}
                              target="_blank"
                              rel="noreferrer"
                              onClick={(event) => event.stopPropagation()}
                            >
                              Passkeys &amp; profile ↗
                            </a>
                          </p>
                          <p>
                            <b>Mode:</b> System{safeMode() ? ' (Locked)' : ''}
                          </p>
                        </article>
                      </Show>
                      <Show when={safeMode() && coreContainers().length > 0}>
                        <article
                          class={`${styles.card} ${styles.clickableCard}`}
                          onClick={() => setCoreServicesOpen(true)}
                        >
                          <div class={styles.cardHeader}>
                            <button
                              type="button"
                              class={styles.appTitleButton}
                              aria-label="View Core Services details"
                              onClick={(event) => {
                                event.stopPropagation();
                                setCoreServicesOpen(true);
                              }}
                            >
                              Core Services
                            </button>
                            <span class={coreAllRunning() ? styles.statusRunning : styles.status}>
                              {coreAllRunning() ? 'protected' : 'degraded'}
                            </span>
                          </div>
                          <p>
                            <b>Services:</b> {coreRunningCount()}/{coreContainers().length} running
                          </p>
                          <p>
                            <b>Mode:</b> System (Locked)
                          </p>
                        </article>
                      </Show>
                      <Show when={!safeMode()}>
                        <For each={coreContainers()}>
                          {(container) => (
                            <article
                              class={`${styles.card} ${styles.clickableCard}`}
                              onClick={() => openContainerDetails(container, 'primary')}
                            >
                              <div class={styles.cardHeader}>
                                <button
                                  type="button"
                                  class={styles.appTitleButton}
                                  aria-label={`View ${container.name} details`}
                                  onClick={(event) => {
                                    event.stopPropagation();
                                    openContainerDetails(container, 'primary');
                                  }}
                                >
                                  {container.name}
                                </button>
                                <span
                                  class={
                                    container.status === 'running'
                                      ? styles.statusRunning
                                      : styles.status
                                  }
                                >
                                  {container.status}
                                </span>
                              </div>
                              <Show when={container.image}>
                                <p>
                                  <b>Image:</b> {container.image}
                                </p>
                              </Show>
                              <p>
                                <b>Mode:</b> System
                              </p>
                            </article>
                          )}
                        </For>
                      </Show>
                    </div>
                  </section>
                </Show>

                <ContainerInventory
                  containers={() => containers}
                  managedProjectNames={managedProjectNames}
                  managedContainerIDs={groupedCoreContainerIDs}
                  pending={pendingContainerOperations}
                  onSelect={(container) => openContainerDetails(container, 'primary')}
                />

                <Show when={coreServicesOpen()}>
                  <CoreServicesModal
                    containers={coreContainers}
                    onOpenSecurity={() => {
                      setSettingsCategory('security');
                      setPage('settings');
                      syncUrl({ page: 'settings', settingsCategory: 'security' });
                    }}
                    onClose={() => setCoreServicesOpen(false)}
                  />
                </Show>

                <Show when={deployOpen()}>
                  <DeployModal
                    onClose={() => setDeployOpen(false)}
                    onDeployed={() => void refresh()}
                  />
                </Show>
              </Show>
              <Show when={updateModalOpen()}>
                <UpdateModal
                  status={updateStatus}
                  onStatusChange={setUpdateStatus}
                  onUpdated={() => {
                    void refresh();
                    void refreshUpdates();
                  }}
                  onClose={closeUpdatesModal}
                />
              </Show>
              <Show when={selectedApp()}>
                {(app) => (
                  <AppDetailsModal
                    app={app}
                    initialTab={detailsInitialTab()}
                    onTabChange={(tab) =>
                      syncUrl({ page: 'dashboard', appName: app().app_name, detailsTab: tab }, true)
                    }
                    containers={() =>
                      containersForProject(app().compose_project || `homestead-${app().app_name}`)
                    }
                    pendingContainers={pendingContainerOperations}
                    dockerReachable={() => system().docker_reachable}
                    busy={() => isAppBusy(app())}
                    safeMode={safeMode}
                    onRequestDisableSafeMode={requestDisableSafeMode}
                    status={() => displayedAppStatus(app())}
                    actionError={appActionError}
                    onClose={() => {
                      setAppActionError('');
                      setSelectedAppName('');
                      syncUrl({ page: 'dashboard' });
                    }}
                    onStart={startSelectedApp}
                    onStop={stopSelectedApp}
                    onRestart={restartSelectedApp}
                    onUpdate={openUpdateApp}
                    onUpgradeMarketplace={openUpgradeMarketplaceApp}
                    onDetach={handleDetachSelectedApp}
                    onCheckUpdates={() => void handleCheckAppUpdates(app().app_name)}
                    isCheckingUpdates={isCheckingContainerUpdates}
                    onDelete={deleteSelectedApp}
                    onSaveConfiguration={saveSelectedAppConfiguration}
                    onComposeApplied={() => void refresh()}
                    onStartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'starting')
                    }
                    onStopContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'stopping')
                    }
                    onRestartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'restarting')
                    }
                    onUpdateContainer={openUpdateContainer}
                  />
                )}
              </Show>
              <Show when={selectedImportedApp()}>
                {(imported) => (
                  <AppDetailsModal
                    importedApp={imported}
                    containers={() => containersForProject(imported().project_name)}
                    pendingContainers={pendingContainerOperations}
                    dockerReachable={() => system().docker_reachable}
                    busy={() => false}
                    actionError={appActionError}
                    actionNotice={appActionNotice}
                    onClose={() => {
                      setAppActionError('');
                      setAppActionNotice('');
                      setSelectedImportProject('');
                    }}
                    onDelete={() => {
                      setDeleteError('');
                      setDeleteTarget({
                        kind: 'imported-app',
                        name: imported().project_name,
                        projectName: imported().project_name,
                        containerCount: imported().container_count,
                      });
                    }}
                    onComposeApplied={() => void refresh()}
                    onStartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'starting')
                    }
                    onStopContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'stopping')
                    }
                    onRestartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'restarting')
                    }
                    onUpdateContainer={openUpdateContainer}
                  />
                )}
              </Show>
              <Show when={selectedContainer()}>
                {(container) => (
                  <AppDetailsModal
                    container={container}
                    initialTab={detailsInitialTab()}
                    onTabChange={(tab) =>
                      syncUrl(
                        { page: 'dashboard', containerID: container().id, detailsTab: tab },
                        true,
                      )
                    }
                    containers={() => [container()]}
                    pendingContainers={pendingContainerOperations}
                    dockerReachable={() => system().docker_reachable}
                    busy={() => pendingContainerOperations()[container().id] !== undefined}
                    safeMode={safeMode}
                    onRequestDisableSafeMode={requestDisableSafeMode}
                    actionError={appActionError}
                    onClose={() => {
                      setAppActionError('');
                      setSelectedContainerID('');
                      syncUrl({ page: 'dashboard' });
                    }}
                    onDelete={() => openDeleteContainer(container())}
                    onDeleteContainer={openDeleteContainer}
                    onUpdateContainer={openUpdateContainer}
                    onImportContainer={(containerID) => {
                      const target = containers.find((c) => c.id === containerID);
                      if (target) {
                        setImportTargetError('');
                        setImportTarget(target);
                      }
                    }}
                    onPromoteSystemApp={handlePromoteSystemApp}
                    onComposeApplied={() => void refresh()}
                    onStartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'starting')
                    }
                    onStopContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'stopping')
                    }
                    onRestartContainer={(containerID) =>
                      void handleContainerOperation(containerID, 'restarting')
                    }
                  />
                )}
              </Show>
              <Show when={updateTarget()}>
                {(target) => (
                  <UpdateContainerModal
                    target={target()}
                    isUpdating={isUpdatingTarget()}
                    error={updateTargetError()}
                    onConfirm={() => void confirmUpdateTarget()}
                    onClose={() => {
                      setUpdateTargetError('');
                      setUpdateTarget(undefined);
                    }}
                  />
                )}
              </Show>
              <Show when={safeModePrompt()}>
                {(prompt) => (
                  <DisableSafeModeModal
                    actionLabel={prompt().actionLabel}
                    isDisabling={isDisablingSafeMode()}
                    error={safeModePromptError() || undefined}
                    onConfirm={() => void confirmDisableSafeModePrompt()}
                    onClose={() => {
                      setSafeModePromptError('');
                      setSafeModePrompt(undefined);
                    }}
                  />
                )}
              </Show>
              <Show when={importTarget()}>
                {(target) => (
                  <ImportContainerModal
                    container={target()}
                    isImporting={isImportingTarget()}
                    error={importTargetError()}
                    onConfirm={() => void confirmImportTarget()}
                    onClose={() => {
                      setImportTargetError('');
                      setImportTarget(undefined);
                    }}
                  />
                )}
              </Show>
              <Show when={deleteTarget()}>
                {(target) => (
                  <DeleteContainerModal
                    target={target()}
                    isDeleting={isDeletingTarget()}
                    error={deleteError()}
                    onConfirm={() => void confirmDeleteTarget()}
                    onClose={() => {
                      setDeleteError('');
                      setDeleteTarget(undefined);
                    }}
                  />
                )}
              </Show>
            </main>
          </Show>
        </Show>
      </Show>
    </ErrorBoundary>
  );
}
