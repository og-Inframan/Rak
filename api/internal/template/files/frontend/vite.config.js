import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// In development, /api is the backend on this machine (go run . in backend/,
// port 8080): the same path the app's one server answers once it has one.
const apiURL = process.env.API_URL || 'http://localhost:8080';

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
  },
});
