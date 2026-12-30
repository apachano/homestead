import { describe, expect, it } from 'vitest';

import { buildRoutePath, parseRoute } from './routes';

describe('routes', () => {
  it('parses top-level, settings category, marketplace, updates, and deep-link paths', () => {
    expect(parseRoute('/')).toEqual({ page: 'dashboard' });
    expect(parseRoute('/marketplace')).toEqual({ page: 'marketplace' });
    expect(parseRoute('/marketplace/nginx-demo')).toEqual({
      page: 'marketplace',
      marketplaceID: 'nginx-demo',
    });
    expect(parseRoute('/settings')).toEqual({
      page: 'settings',
      settingsCategory: 'server-name',
    });
    expect(parseRoute('/settings/updates')).toEqual({
      page: 'settings',
      settingsCategory: 'updates',
    });
    expect(parseRoute('/settings/security')).toEqual({
      page: 'settings',
      settingsCategory: 'security',
    });
    expect(parseRoute('/settings/unknown')).toEqual({
      page: 'settings',
      settingsCategory: 'server-name',
    });
    expect(parseRoute('/apps/media')).toEqual({
      page: 'dashboard',
      appName: 'media',
      detailsTab: 'primary',
    });
    expect(parseRoute('/apps/media/compose')).toEqual({
      page: 'dashboard',
      appName: 'media',
      detailsTab: 'compose',
    });
    expect(parseRoute('/containers/abc123/logs')).toEqual({
      page: 'dashboard',
      containerID: 'abc123',
      detailsTab: 'logs',
    });
    expect(parseRoute('/updates')).toEqual({
      page: 'dashboard',
      openUpdates: true,
    });
    expect(parseRoute('/ca')).toEqual({
      page: 'ca',
    });
    expect(parseRoute('/users')).toEqual({
      page: 'users',
    });
  });

  it('builds canonical paths round-tripping route state', () => {
    expect(buildRoutePath({ page: 'dashboard' })).toBe('/');
    expect(buildRoutePath({ page: 'marketplace' })).toBe('/marketplace');
    expect(buildRoutePath({ page: 'marketplace', marketplaceID: 'nginx-demo' })).toBe(
      '/marketplace/nginx-demo',
    );
    expect(buildRoutePath({ page: 'users' })).toBe('/users');
    expect(buildRoutePath({ page: 'settings', settingsCategory: 'theme' })).toBe('/settings/theme');
    expect(buildRoutePath({ page: 'ca' })).toBe('/ca');
    expect(buildRoutePath({ page: 'dashboard', appName: 'media', detailsTab: 'primary' })).toBe(
      '/apps/media',
    );
    expect(buildRoutePath({ page: 'dashboard', appName: 'media', detailsTab: 'compose' })).toBe(
      '/apps/media/compose',
    );
    expect(buildRoutePath({ page: 'dashboard', containerID: 'abc123', detailsTab: 'logs' })).toBe(
      '/containers/abc123/logs',
    );
    expect(buildRoutePath({ page: 'dashboard', openUpdates: true })).toBe('/updates');
  });
});
