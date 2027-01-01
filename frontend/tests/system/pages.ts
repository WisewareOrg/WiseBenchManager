/** What the system tests share: the pages that there are, and how somebody gets in. */
import { expect, type Page } from '@playwright/test';
import { buildsPage, cachesPage, imagesPage, insightsPage, livePage, runPage, testsPage } from '../support/addresses';

const ORCHARD = 'https://git.example/group/orchard.git';
const JOB = 'group/orchard';

/** Every kind of page, with something that it shows. */
export const PAGES: Array<{ name: string; at: string; shows: string }> = [
  { name: 'Live', at: '/', shows: 'orchard #3' },
  { name: 'Builds', at: buildsPage(ORCHARD, 'apple'), shows: 'orchard #1' },
  { name: 'Insights', at: insightsPage(ORCHARD, 'apple'), shows: 'Dry' },
  { name: 'Tests', at: testsPage(ORCHARD, 'apple'), shows: 'Soak runs' },
  { name: 'Images', at: imagesPage(ORCHARD, 'apple'), shows: 'orchard #2' },
  { name: 'Caches', at: cachesPage(ORCHARD, 'apple'), shows: 'orchard #1' },
  { name: 'An unfinished run', at: livePage(JOB, '3'), shows: 'group/orchard #3' },
  { name: 'A past run', at: runPage(JOB, '1'), shows: 'group/orchard #1' },
];

/** Signs the browser of a page in, with the no-password account. */
export async function signIn(page: Page): Promise<void> {
  await page.goto('/');
  await page.getByRole('button', { name: 'Use the no-password account' }).click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
}
