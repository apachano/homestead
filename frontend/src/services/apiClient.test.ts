import { afterEach, describe, expect, it, vi } from 'vitest';

import { deleteApp, installMarketplaceApp, startApp } from './apiClient';

describe('mutating API requests', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('sets JSON content type for requests without a body', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
    vi.stubGlobal('fetch', fetchMock);

    await startApp('media');
    await deleteApp('media');
    await installMarketplaceApp('nginx-demo');

    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/apps/media/start',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/apps/media',
      expect.objectContaining({ method: 'DELETE', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      '/api/marketplace/nginx-demo/install',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
  });
});
