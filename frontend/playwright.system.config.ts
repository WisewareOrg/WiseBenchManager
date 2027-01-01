/* eslint-disable @typescript-eslint/naming-convention -- Playwright's own name, and those of Souschef's settings */
import { defineConfig, devices } from '@playwright/test';

const UPSTREAMS = '127.0.0.1:18191';
const SOUSCHEF = '127.0.0.1:18194';

/**
 * The system tests: the built pages on the built server, in front of the mock Jenkins and bakery. `DB_URL` names an
 * empty PostgreSQL database, and `npm run build` has made the pages.
 */
export default defineConfig({
  testDir: 'tests/system',
  forbidOnly: Boolean(process.env['CI']),
  retries: 0,
  // They share one Souschef, and one of them ends the run that goes on.
  workers: 1,
  reporter: 'list',
  use: { ...devices['Desktop Chrome'], baseURL: `http://${SOUSCHEF}`, timezoneId: 'UTC' },
  webServer: [
    {
      command: `go -C ../backend run ./internal/mock/serve ${UPSTREAMS}`,
      url: `http://${UPSTREAMS}`,
      timeout: 180_000,
    },
    {
      command: 'go -C ../backend run ./cmd -pages ../frontend/build',
      url: `http://${SOUSCHEF}/healthz`,
      timeout: 180_000,
      env: {
        SOUSCHEF_LISTEN: SOUSCHEF,
        JENKINS_URL: `http://${UPSTREAMS}/jenkins`,
        JENKINS_USER: 'reader',
        JENKINS_PASSWORD: 'secret',
        BAKERY_URL: `http://${UPSTREAMS}/bakery`,
        BAKERY_ORG: 'org',
        SOUSCHEF_DEV_LOGIN: '1',
      },
    },
  ],
});
