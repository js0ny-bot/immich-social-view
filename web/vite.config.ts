import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

// `pnpm dev` proxies API and media to a running backend (default :8080).
const backend = process.env.ISV_BACKEND ?? 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [tailwindcss(), svelte()],
  build: { outDir: 'dist', emptyOutDir: false, assetsInlineLimit: 0, sourcemap: false },
  server: { proxy: { '/api': backend, '/media': backend } },
  test: { include: ['src/**/*.test.ts'] },
});
