import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';

const apiTarget = 'http://127.0.0.1:8080';
const allowedDevOrigins = new Set(['http://127.0.0.1:5173', 'http://localhost:5173']);

export default defineConfig({
  plugins: [solid()],
  resolve: { alias: { '@': '/src' } },
  server: {
    proxy: {
      '/api': {
        target: apiTarget,
        changeOrigin: true,
        configure: (proxy) => {
          proxy.on('proxyReq', (proxyRequest, request) => {
            if (request.headers.origin && allowedDevOrigins.has(request.headers.origin)) {
              proxyRequest.setHeader('Origin', apiTarget);
            }
          });
        },
      },
    },
  },
});
