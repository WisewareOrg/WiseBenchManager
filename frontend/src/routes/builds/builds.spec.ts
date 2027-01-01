import type { Locator, Page } from '@playwright/test';
import { getGetBuildsUrl, getGetProjectsUrl } from '../../lib/boundary';
import { buildsPage } from '../../../tests/support/addresses';
import { expect, test } from '../../../tests/support/souschef';
import { buildRow, project, status } from '../../../tests/support/views';

const PROJECT = project();
const MACHINE = 'apple';
const page = (before: string): string => getGetBuildsUrl(PROJECT.project, MACHINE, before);
const rows = (on: Page): Locator => on.getByRole('list', { name: 'Builds' }).getByRole('listitem');

test('lists the builds as given, and more of them on demand', async ({ page: screen, souschef }) => {
  souschef.answers({
    [getGetProjectsUrl()]: [PROJECT],
    [page('0')]: {
      rows: [
        buildRow({ run: '4', number: 4, state: 'failed' }),
        buildRow({ job: 'pear', run: '9', number: 9, state: 'stopped' }),
        buildRow({ run: '3', number: 3, state: 'unknown' }),
      ],
      next: 'older',
    },
    [page('older')]: { rows: [buildRow({ run: '2', number: 2, state: 'passed' })], next: null },
  });
  const more = screen.getByRole('button', { name: 'More' });
  await screen.goto(buildsPage(PROJECT.project, MACHINE));
  await expect(rows(screen)).toContainText(['orchard #4', 'pear #9', 'orchard #3']);

  await more.click();

  await expect(rows(screen)).toContainText(['orchard #4', 'pear #9', 'orchard #3', 'orchard #2']);
  for (const [i, state] of ['failed', 'stopped', 'unknown', 'passed'].entries()) {
    await expect(rows(screen).nth(i).getByRole('img', { name: state, exact: true })).toBeVisible();
  }
  await expect(more).toBeHidden();
});

test('shows a run that ends, and the runs of a server that has started again, untouched', async ({
  page: screen,
  souschef,
}) => {
  const first = buildRow({ run: '1', number: 1 });
  const second = buildRow({ run: '2', number: 2 });
  const third = buildRow({ run: '3', number: 3 });
  souschef.send('status', status({ history: 7 }));
  souschef.answers({ [getGetProjectsUrl()]: [PROJECT], [page('0')]: { rows: [first], next: null } });
  await screen.goto(buildsPage(PROJECT.project, MACHINE));
  await expect(rows(screen)).toContainText(['orchard #1']);

  souschef.answers({ [page('0')]: { rows: [second, first], next: null } });
  souschef.send('status', status({ history: 8 }));
  await expect(rows(screen)).toContainText(['orchard #2', 'orchard #1']);

  souschef.answers({ [page('0')]: { rows: [third, second, first], next: null } });
  souschef.send('status', status({ history: 0 }));
  await expect(rows(screen)).toContainText(['orchard #3', 'orchard #2', 'orchard #1']);
});

test('keeps the newer list when the answer to an older question comes later', async ({ page: screen, souschef }) => {
  const first = buildRow({ run: '1', number: 1 });
  const second = buildRow({ run: '2', number: 2 });
  const asked = (): number => souschef.asked().filter((request) => request.endsWith(page('0'))).length;
  souschef.answers({ [getGetProjectsUrl()]: [PROJECT], [page('0')]: { rows: [second, first], next: null } });
  const answerLate = souschef.holds(page('0'));
  await screen.goto(buildsPage(PROJECT.project, MACHINE));
  await expect.poll(asked).toBeGreaterThan(0);
  souschef.send('status', status({ history: 8 }));
  await expect(rows(screen)).toContainText(['orchard #2', 'orchard #1']);

  const late = screen.waitForEvent('requestfinished', (request) => request.url().endsWith(page('0')));
  answerLate({ rows: [first], next: null });
  await late;
  await screen.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));

  await expect(rows(screen)).toHaveText([/orchard #2/, /orchard #1/]);
});

test('says that the builds cannot be read, and shows them once they can', async ({ page: screen, souschef }) => {
  const unread = screen.getByText('These builds cannot be read.');
  souschef.answers({ [getGetProjectsUrl()]: [PROJECT] });
  souschef.fails(page('0'), 503);
  await screen.goto(buildsPage(PROJECT.project, MACHINE));
  await expect(unread).toBeVisible();
  await expect(rows(screen)).toHaveCount(0);

  souschef.answers({ [page('0')]: { rows: [buildRow()], next: null } });
  souschef.send('status', status({ history: 2 }));

  await expect(rows(screen)).toContainText(['orchard #1']);
  await expect(unread).toBeHidden();
});
