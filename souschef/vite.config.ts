import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [sveltekit({ adapter: adapter({ fallback: 'index.html' }) })],
  // The pages ask the server that start.sh runs.
  server: { proxy: { '/api': 'http://127.0.0.1:18090', '/download': 'http://127.0.0.1:18090' } },
  test: { include: ['src/**/*.test.ts'] },
});
