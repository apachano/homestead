import type { DetailsTab } from '@/modals/AppDetailsModal';

/** Top-level pages routed under <server>.local. */
export type AppPage = 'dashboard' | 'marketplace' | 'settings' | 'ca';

/** Supported Settings sidebar category identifiers (also used as URL segments). */
export const SETTINGS_CATEGORY_IDS = ['theme', 'updates', 'security', 'network', 'system'] as const;

/** Union of valid Settings sidebar category identifiers. */
export type SettingsCategoryId = (typeof SETTINGS_CATEGORY_IDS)[number];

/** Parsed client-side route state derived from window.location.pathname. */
export interface ParsedRoute {
  readonly page: AppPage;
  readonly settingsCategory?: SettingsCategoryId;
  readonly marketplaceID?: string;
  readonly appName?: string;
  readonly containerID?: string;
  readonly detailsTab?: DetailsTab;
  readonly openUpdates?: boolean;
}

/** Type guard verifying a path segment is a valid Settings category ID. */
export function isSettingsCategoryId(value: string): value is SettingsCategoryId {
  return (SETTINGS_CATEGORY_IDS as readonly string[]).includes(value);
}

/** Decodes a URL path segment safely without throwing on malformed percent-encoding. */
function decodeSegment(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

/** Parses an optional details tab path suffix ('configuration' | 'compose' | 'logs') into a DetailsTab. */
function parseDetailsTab(raw: string | undefined): DetailsTab {
  if (raw === 'configuration' || raw === 'compose' || raw === 'logs') return raw;
  return 'details';
}

/**
 * Parses a browser pathname into the active page, Settings category, or deep-linked modal.
 * @param pathname - Path component from window.location.pathname.
 * @returns Normalized route object.
 */
export function parseRoute(pathname: string): ParsedRoute {
  const segments = pathname.split('/').filter((segment) => segment.length > 0);
  const first = segments[0];
  if (!first) return { page: 'dashboard' };

  if (first === 'marketplace') {
    const id = segments[1] ? decodeSegment(segments[1]) : undefined;
    return id ? { page: 'marketplace', marketplaceID: id } : { page: 'marketplace' };
  }
  if (first === 'settings') {
    const rawCategory = segments[1] ? decodeSegment(segments[1]) : '';
    if (rawCategory === 'server-name') {
      return { page: 'settings', settingsCategory: 'network' };
    }
    const category = isSettingsCategoryId(rawCategory) ? rawCategory : 'theme';
    return { page: 'settings', settingsCategory: category };
  }
  if (first === 'apps' && segments[1]) {
    return {
      page: 'dashboard',
      appName: decodeSegment(segments[1]),
      detailsTab: parseDetailsTab(segments[2]),
    };
  }
  if (first === 'containers' && segments[1]) {
    return {
      page: 'dashboard',
      containerID: decodeSegment(segments[1]),
      detailsTab: parseDetailsTab(segments[2]),
    };
  }
  if (first === 'updates') {
    return { page: 'dashboard', openUpdates: true };
  }
  if (first === 'ca') {
    return { page: 'ca' };
  }
  return { page: 'dashboard' };
}

/**
 * Builds the canonical URL path for a given route state.
 * @param route - Target route state.
 * @returns Absolute pathname starting with '/'.
 */
export function buildRoutePath(route: ParsedRoute): string {
  if (route.page === 'marketplace') {
    return route.marketplaceID
      ? `/marketplace/${encodeURIComponent(route.marketplaceID)}`
      : '/marketplace';
  }
  if (route.page === 'settings') {
    return `/settings/${route.settingsCategory ?? 'theme'}`;
  }
  if (route.page === 'ca') {
    return '/ca';
  }
  if (route.openUpdates) {
    return '/updates';
  }
  if (route.appName) {
    const suffix =
      route.detailsTab === 'configuration' ||
      route.detailsTab === 'compose' ||
      route.detailsTab === 'logs'
        ? `/${route.detailsTab}`
        : '';
    return `/apps/${encodeURIComponent(route.appName)}${suffix}`;
  }
  if (route.containerID) {
    const suffix =
      route.detailsTab === 'configuration' ||
      route.detailsTab === 'compose' ||
      route.detailsTab === 'logs'
        ? `/${route.detailsTab}`
        : '';
    return `/containers/${encodeURIComponent(route.containerID)}${suffix}`;
  }
  return '/';
}
