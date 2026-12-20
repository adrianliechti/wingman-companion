import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// In development the UI talks to `go run ./cmd/wingmand -ui 127.0.0.1:4243`.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:4243',
        changeOrigin: true,
      },
    },
  },
});
