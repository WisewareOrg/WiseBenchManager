import { expect, type Page, test } from '@playwright/test';
import { buildsPage, cachesPage, imagesPage, insightsPage, livePage, runPage, testsPage } from '../support/addresses';
import { PHONE } from '../support/reading';

const ORCHARD = 'https://git.example/group/orchard.git';
const JOB = 'group/orchard';
const BUILDS = buildsPage(ORCHARD, 'apple');

/** Every kind of page, with something that it shows. */
const PAGES = [
  { name: 'Live', at: '/', shows: 'orchard #3' },
  { name: 'Builds', at: BUILDS, shows: 'orchard #1' },
  { name: 'Insights', at: insightsPage(ORCHARD, 'apple'), shows: 'Dry' },
  { name: 'Tests', at: testsPage(ORCHARD, 'apple'), shows: 'Soak runs' },
  { name: 'Images', at: imagesPage(ORCHARD, 'apple'), shows: 'orchard #2' },
  { name: 'Caches', at: cachesPage(ORCHARD, 'apple'), shows: 'orchard #1' },
  { name: 'An unfinished run', at: livePage(JOB, '3'), shows: 'group/orchard #3' },
  { name: 'A past run', at: runPage(JOB, '1'), shows: 'group/orchard #1' },
];
const WIDTHS = { desktop: { width: 1440, height: 900 }, phone: PHONE };

/** Signs the browser of a page in, with the no-password account. */
async function signIn(page: Page): Promise<void> {
  await page.goto('/');
  await page.getByRole('button', { name: 'Use the no-password account' }).click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
}

/** Lists from now on what goes wrong on a page, in the console or on the way to the server. */
function troubles(page: Page): string[] {
  const found: string[] = [];
  page.on('console', (message) => {
    if (message.type() === 'error') found.push(message.text());
  });
  page.on('pageerror', (error) => found.push(String(error)));
  page.on('requestfailed', (request) => found.push(`${request.url()}: ${request.failure()?.errorText ?? ''}`));
  page.on('response', (response) => {
    if (response.status() >= 400) found.push(`${response.url()}: ${String(response.status())}`);
  });
  return found;
}

for (const [width, viewport] of Object.entries(WIDTHS)) {
  for (const { name, at, shows } of PAGES) {
    test(`${name} opens at ${width} width`, async ({ context }) => {
      await signIn(await context.newPage());
      const page = await context.newPage();
      await page.setViewportSize(viewport);
      const found = troubles(page);

      const streams = page.waitForResponse(/\/api\/live\?/);
      await page.goto(at);
      await streams;
      await expect(page.getByRole('main')).toContainText(shows);

      expect(found).toEqual([]);
      const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(over, 'the page is wider than the window').toBeLessThanOrEqual(0);
    });
  }
}

test('a page of the past hears from the server before it takes it for silent', async ({ page, context }) => {
  await signIn(page);
  await page.goto(BUILDS);
  const browser = await context.newCDPSession(page);
  await browser.send('Network.enable');
  const beat = new Promise<string>((resolve) => {
    browser.on('Network.eventSourceMessageReceived', ({ data }) => {
      if (data.includes('"topic":"beat"')) resolve('a beat');
    });
  });
  const silence = page.getByText('Souschef has not answered since').waitFor();

  const first = await Promise.race([beat, silence.then(() => 'silence')]);

  expect(first).toBe('a beat');
});

test('someone signs in, sees a run end, and signs out', async ({ page, request }) => {
  const rows = page.getByRole('list', { name: 'Builds' }).getByRole('listitem');
  await signIn(page);
  await page.goto(BUILDS);
  await expect(rows.first()).toContainText('orchard #2');

  await request.post('http://127.0.0.1:18191/end');

  await expect(rows.first()).toContainText('orchard #4', { timeout: 30_000 });
  await page.getByRole('button', { name: 'Sign out' }).click();
  await page.goto(BUILDS);
  await expect(page.getByRole('button', { name: 'Use the no-password account' })).toBeVisible();
  await expect(rows).toHaveCount(0);
});
