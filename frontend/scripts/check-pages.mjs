/**
 * Opens every page of a running instance in a real browser, plus every page those link to, and fails on a console
 * error, an uncaught error or an error status. A 200 from the server does not show a page that breaks once it runs.
 *
 * The instance needs its no-password account turned on. It needs `playwright-core` and a Chromium: `APP_URL` is the instance, `CHROME` the browser executable (otherwise
 * Playwright's own), `MIN_PAGES` how many pages it must find, so an app that shows nothing cannot pass.
 */
import { chromium } from 'playwright-core';

const { APP_URL = 'http://127.0.0.1:18090', CHROME, MIN_PAGES = '5' } = process.env;
const START = ['/', '/builds', '/tests', '/images', '/caches'];
const LIMIT = 60;

const browser = await chromium.launch(CHROME ? { executablePath: CHROME } : {});
const page = await browser.newPage();
const problems = [];
let where = '';
page.on('console', (m) => m.type() === 'error' && problems.push(`${where}: console: ${m.text()}`));
page.on('pageerror', (e) => problems.push(`${where}: ${String(e)}`));

await page.goto(APP_URL);
await page.getByRole('button', { name: 'no-password' }).click();
await page.locator('nav').waitFor();
problems.length = 0; // the browser reports the 401 of the sign-in page

const seen = new Set();
const queue = [...START];
while (queue.length > 0 && seen.size < LIMIT) {
  const path = queue.shift();
  if (seen.has(path)) continue;
  seen.add(path);
  where = path;
  const response = await page.goto(APP_URL + path, { waitUntil: 'networkidle' });
  if (!response || response.status() >= 400) problems.push(`${path}: status ${String(response?.status())}`);
  const heading = await page
    .locator('h1')
    .first()
    .textContent({ timeout: 2000 })
    .catch(() => null);
  if (heading === null || /^\s*(\d{3}\b|Internal Error)/.test(heading)) problems.push(`${path}: no page heading`);
  const links = await page.$$eval('a[href^="/"]', (as) => as.map((a) => a.getAttribute('href')));
  for (const href of links) {
    if (href && !href.includes('/download/') && !href.endsWith('/log')) queue.push(href.split('#')[0]);
  }
}
await browser.close();

console.log(`${String(seen.size)} pages opened`);
if (seen.size < Number(MIN_PAGES)) problems.push(`only ${String(seen.size)} pages found, expected at least ${MIN_PAGES}`);
for (const p of problems) console.log(p);
process.exit(problems.length > 0 ? 1 : 0);
