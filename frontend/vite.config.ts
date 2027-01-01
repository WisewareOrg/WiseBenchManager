import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import istanbul from 'vite-plugin-istanbul';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [
    sveltekit({ adapter: adapter({ fallback: 'index.html' }) }),
    // Measures the pages' tests, and only where VITE_COVERAGE is true.
    istanbul({ include: 'src/**/*.{ts,svelte}', extension: ['.ts', '.svelte'], requireEnv: true }),
  ],
  // The pages ask the server at the address where it listens unless SOUSCHEF_LISTEN names another.
  server: { proxy: { '/api': 'http://127.0.0.1:18090', '/download': 'http://127.0.0.1:18090' } },
  test: { include: ['src/**/*.test.ts'] },
});
