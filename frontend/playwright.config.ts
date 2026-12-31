import { defineConfig, devices } from '@playwright/test';

const PORT = 4173;

/** The tests of the pages, each on Vite's development server and with the answers of Souschef's server mocked. */
export default defineConfig({
  testDir: 'src',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  forbidOnly: Boolean(process.env['CI']),
  retries: 0,
  workers: 2,
  reporter: 'list',
  use: {
    ...devices['Desktop Chrome'],
    // eslint-disable-next-line @typescript-eslint/naming-convention -- Playwright's own name
    baseURL: `http://127.0.0.1:${String(PORT)}`,
    viewport: { width: 1440, height: 900 },
    timezoneId: 'UTC',
  },
  webServer: {
    command: `node_modules/.bin/vite dev --host 127.0.0.1 --port ${String(PORT)} --strictPort`,
    url: `http://127.0.0.1:${String(PORT)}`,
    stdout: 'ignore',
    stderr: 'pipe',
  },
});
