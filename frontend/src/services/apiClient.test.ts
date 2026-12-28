import { afterEach, describe, expect, it, vi } from 'vitest';

import {
  deleteApp,
  getAppLogs,
  getContainers,
  importContainer,
  installMarketplaceApp,
  startApp,
  startContainer,
  stopContainer,
} from './apiClient';

describe('mutating API requests', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  describe('application log requests', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it('fetches log output with an optional cancellation signal', async () => {
      const fetchMock = vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ logs: 'latest logs', truncated: false }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
      vi.stubGlobal('fetch', fetchMock);
      const controller = new AbortController();

      await expect(getAppLogs('media', controller.signal)).resolves.toEqual({
        logs: 'latest logs',
        truncated: false,
      });
      expect(fetchMock).toHaveBeenCalledWith('/api/apps/media/logs', { signal: controller.signal });
    });
  });

  it('fetches containers from the all-origin inventory endpoint', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify([
          {
            id: 'a1b2c3d4e5f6',
            name: 'outside-web',
            app_name: '',
            project_name: '',
            origin: 'foreign',
            status: 'running',
            can_import: false,
            cpu_percent: 0,
            memory_bytes: 0,
            network_rx_bytes: 0,
            network_tx_bytes: 0,
          },
        ]),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    vi.stubGlobal('fetch', fetchMock);

    await expect(getContainers()).resolves.toMatchObject([
      { id: 'a1b2c3d4e5f6', origin: 'foreign', status: 'running' },
    ]);
    expect(fetchMock).toHaveBeenCalledWith('/api/containers');
  });

  it('explains when the running backend does not provide container discovery', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response('404 page not found', { status: 404 })),
    );

    await expect(getContainers()).rejects.toThrow(
      'The running Homestead backend does not support container discovery (HTTP 404). Restart or update the backend.',
    );
  });

  it('rejects malformed container telemetry payloads', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify([
            {
              id: 'a1b2c3d4e5f6',
              name: 'outside-web',
              app_name: '',
              project_name: '',
              origin: 'unexpected',
              status: 'running',
              can_import: false,
              cpu_percent: 0,
              memory_bytes: 0,
              network_rx_bytes: 0,
              network_tx_bytes: 0,
            },
          ]),
          { status: 200 },
        ),
      ),
    );

    await expect(getContainers()).rejects.toThrow(
      'Container API returned invalid container telemetry',
    );
  });

  it('handles non-JSON mutation errors without throwing a SyntaxError', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response('404 page not found', {
          status: 404,
          statusText: 'Not Found',
        }),
      ),
    );

    await expect(stopContainer('a1b2c3d4e5f6')).rejects.toMatchObject({
      name: 'Error',
      code: 'HTTP_ERROR',
      message: 'Not Found',
    });
  });

  it('sets JSON content type for requests without a body', async () => {
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      if (String(input).endsWith('/import')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({ status: 'imported', project_name: 'pantry', app_name: '' }),
            { status: 201 },
          ),
        );
      }
      return Promise.resolve(new Response(null, { status: 202 }));
    });
    vi.stubGlobal('fetch', fetchMock);

    await startApp('media');
    await deleteApp('media');
    await installMarketplaceApp('nginx-demo');
    await startContainer('a1b2c3d4e5f6');
    await stopContainer('a1b2c3d4e5f6');
    await importContainer('a1b2c3d4e5f6');

    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/apps/media/start',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/apps/media',
      expect.objectContaining({
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      '/api/marketplace/nginx-demo/install',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      4,
      '/api/containers/a1b2c3d4e5f6/start',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      5,
      '/api/containers/a1b2c3d4e5f6/stop',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      6,
      '/api/containers/a1b2c3d4e5f6/import',
      expect.objectContaining({ method: 'POST', headers: { 'Content-Type': 'application/json' } }),
    );
  });
});
