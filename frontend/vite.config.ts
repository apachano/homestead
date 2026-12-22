import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';

const apiTarget = 'http://127.0.0.1:8080';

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
            if (request.headers.origin) {
              proxyRequest.setHeader('Origin', apiTarget);
            }
          });
        },
      },
    },
  },
});
