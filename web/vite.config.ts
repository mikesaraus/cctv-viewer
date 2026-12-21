import { defineConfig } from 'vitest/config';
import preact from '@preact/preset-vite';

// `npm run dev` serves the frontend on :5173 and forwards /api (including
// the stream WebSocket) to the gateway started by scripts/run-mac.sh.
// The Host header is kept, so the gateway's Origin == Host check passes.
export default defineConfig({
  plugins: [preact()],
  server: {
    proxy: {
      '/api': { target: 'http://127.0.0.1:8090', ws: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true, // npm run build / scripts/build.sh put dist/.gitkeep back
  },
  test: {
    include: ['src/**/*.test.{ts,tsx}'],
  },
});
