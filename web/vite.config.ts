import { defineConfig } from 'vite';

// cognos-web builds straight into the Go embed FS (../../web/dist is the
// source dir's sibling — the binary embeds `web/dist` at the module root).
// Dev: the Vite server proxies /api + /ws to the Go daemon on 127.0.0.1:8080.
export default defineConfig({
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
        ws: true,
      },
    },
  },
});
