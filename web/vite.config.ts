import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    // Preserve the browser baseline used by the NAS console before Vite 8.
    target: ['chrome107', 'edge107', 'firefox104', 'safari16'],
    outDir: '../server/internal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:8787',
      '/health': 'http://127.0.0.1:8787',
    },
  },
});
