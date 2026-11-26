import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// In development, /api is RAK's api on this machine: the same path the image's
// nginx proxies. RAK_API_URL points it elsewhere.
const apiURL = process.env.RAK_API_URL || 'http://localhost:8080';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: apiURL },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.js'],
    css: false,
    restoreMocks: true,
    // Each test's own budget, above the waits' 10 s (src/test/setup.js).
    testTimeout: 30_000,
  },
});
