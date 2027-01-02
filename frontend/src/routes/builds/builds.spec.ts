import type { Locator, Page } from '@playwright/test';
import {
  type BuildRow,
  getGetBuildsUrl,
  getGetProductUrl,
  getGetProjectsUrl,
  type ProductHistory,
} from '../../lib/boundary';
import { buildsPage, runPage } from '../../../tests/support/addresses';
import { lines } from '../../../tests/support/reading';
import { expect, type Souschef, test } from '../../../tests/support/souschef';
import { at, buildRow, commit, pastBuild, project, status } from '../../../tests/support/views';

const IMAGE = { name: 'orchard-image', image: true };
const TOOLS = { name: 'tools', image: false };
const ORCHARD = project({ machines: [{ machine: 'apple', products: [IMAGE] }] });
const HERE = buildsPage(ORCHARD.project, 'apple');
const ROWS = getGetBuildsUrl(ORCHARD.project, 'apple', '0');
const OLDER = getGetBuildsUrl(ORCHARD.project, 'apple', 'older');
const historyOf = (product: string): string => getGetProductUrl(ORCHARD.project, 'apple', product);

const times = (page: Page): Locator => page.getByRole('region', { name: 'Build time', exact: true });
const list = (page: Page): Locator => page.getByRole('region', { name: 'Builds, run by run', exact: true });
const rows = (page: Page): Locator => list(page).getByRole('list', { name: 'Builds' }).getByRole('listitem');
const failedSteps = (page: Page): Locator =>
  list(page).getByRole('list', { name: 'Failed steps' }).getByRole('listitem');
const more = (page: Page): Locator => list(page).getByRole('button', { name: 'More', exact: true });
/** What each bar of the build times says. */
const bars = (page: Page): Promise<Array<string | null>> =>
  times(page)
    .getByRole('group', { name: 'Build time', exact: true })
    .getByRole('img')
    .evaluateAll((all) => all.map((bar) => bar.getAttribute('aria-label')));
/** A build by the number of its run. */
const row = (number: number, over: Partial<BuildRow> = {}): BuildRow =>
  buildRow({ run: String(number), number, products: [IMAGE], ...over });
/** Answers for both panels: the list, and the times of the image. */
const gives = (souschef: Souschef, all: BuildRow[], builds: ProductHistory['builds'] = []): void => {
  souschef.answers({ [ROWS]: { rows: all, next: null }, [historyOf(IMAGE.name)]: { builds } });
};

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

test('lists the builds as given, each with its commit, its time and what it made again', async ({ page, souschef }) => {
  const queued = 'gh-readonly-queue%2Fmain%2Fpr-632-03846c1def2874c68e48a320d89d69f3b72709f7';
  gives(souschef, [
    row(1, { job: `orchard-queue/${queued}`, rebuilt: 12, commit: commit({ message: 'feat: a rope' }) }),
    row(4, { state: 'failed', rebuilt: 1, durationMs: 47_000, commit: commit() }),
    row(3, { state: 'stopped', rebuilt: 0, commit: commit({ message: null }) }),
    row(2, { state: 'unknown', durationMs: null }),
  ]);

  await page.goto(HERE);

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Builds apple');
  await expect
    .poll(() => lines(rows(page)))
    .toEqual([
      'passed pr-632 #1 feat: a rope 1 h 00 m 12 pieces 14 Jan 2030, 09:00',
      'failed orchard #4 feat: a longer ladder 47 s 1 piece 14 Jan 2030, 09:00',
      'stopped orchard #3 08d3b46 1 h 00 m none 14 Jan 2030, 09:00',
      'unknown orchard #2 not recorded not recorded 14 Jan 2030, 09:00',
    ]);
  await expect(rows(page).last().getByRole('link')).toHaveAttribute('href', runPage('orchard', '2', 'apple.compile'));
});

test('tells a build that tests made from the one that was planned', async ({ page, souschef }) => {
  const during = { part: 'apple.board.build', inside: 'apple.board', label: 'Build' };
  gives(souschef, [row(1, during), row(1)]);

  await page.goto(HERE);

  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).first()).toContainText('Build, during tests');
  await expect(rows(page).last()).not.toContainText('during');
  await expect(rows(page).first().getByRole('link')).toHaveAttribute('href', runPage('orchard', '1', during.part));
});

test('says that a run failed before its first build, and draws no time for it', async ({ page, souschef }) => {
  const nothing: Partial<BuildRow> = { part: null, label: null, products: [], state: 'failed', commit: commit() };
  gives(souschef, [row(2, nothing), row(1, { rebuilt: 3 })], [pastBuild()]);

  await page.goto(HERE);

  await expect
    .poll(() => lines(rows(page).first()))
    .toEqual(['failed orchard #2 feat: a longer ladder Ended before its first build 14 Jan 2030, 09:00']);
  await expect(rows(page).first().getByRole('link')).toHaveAttribute('href', runPage('orchard', '2'));
  expect(await bars(page)).toEqual(['orchard #1, 14 Jan 2030, 09:00, 1 h 00 m']);
});

test('opens a build that failed to its failed steps and their reasons, one at a time', async ({ page, souschef }) => {
  const failures = [
    { software: 'fruit', step: 'compile', reason: 'fruit.c:12: error: no ladder' },
    { software: 'water', step: 'fetch', reason: null },
  ];
  gives(souschef, [
    row(3, { state: 'failed', failures }),
    row(2, { state: 'failed', failures: [{ software: 'stone', step: 'install', reason: 'no room' }] }),
    row(1),
  ]);
  const third = list(page).getByRole('button', { name: /orchard #3 / });
  const second = list(page).getByRole('button', { name: /orchard #2 / });
  await page.goto(HERE);
  await expect(third).toHaveAttribute('aria-expanded', 'false');
  await expect(list(page).getByRole('button', { name: /orchard #1 / }), 'it has nothing to open').toHaveCount(0);

  await third.click();

  await expect(third).toHaveAttribute('aria-expanded', 'true');
  expect(await lines(failedSteps(page))).toEqual([
    'failed fruit compile fruit.c:12: error: no ladder',
    'failed water fetch reason not recorded',
  ]);
  await expect(list(page).getByRole('link', { name: 'Open the run' })).toHaveAttribute(
    'href',
    runPage('orchard', '3', 'apple.compile'),
  );

  await second.click();

  await expect(third).toHaveAttribute('aria-expanded', 'false');
  await expect(failedSteps(page)).toHaveText([/stone install\s+no room/]);

  await second.click();

  await expect(second).toHaveAttribute('aria-expanded', 'false');
  await expect(failedSteps(page)).toHaveCount(0);
});

test('lists more builds on demand, and only those that failed', async ({ page, souschef }) => {
  souschef.answers({
    [ROWS]: { rows: [row(5), row(4, { state: 'failed' }), row(3, { state: 'stopped' })], next: 'older' },
    [OLDER]: { rows: [row(2, { state: 'failed', part: null }), row(1)], next: null },
    [historyOf(IMAGE.name)]: { builds: [] },
  });
  const all = list(page).getByRole('button', { name: 'All', exact: true });
  const failed = list(page).getByRole('button', { name: 'Failed only', exact: true });
  await page.goto(HERE);
  await expect(rows(page)).toHaveText([/orchard #5/, /orchard #4/, /orchard #3/]);
  await expect(all).toHaveAttribute('aria-pressed', 'true');

  await failed.click();

  await expect(failed).toHaveAttribute('aria-pressed', 'true');
  await expect(rows(page)).toHaveText([/orchard #4/]);

  await more(page).click();

  await expect(rows(page)).toHaveText([/orchard #4/, /orchard #2/]);
  await expect(more(page)).toBeHidden();

  await all.click();

  await expect(rows(page)).toHaveText([/orchard #5/, /orchard #4/, /orchard #3/, /orchard #2/, /orchard #1/]);
});

/** Builds of which none is listed, and what is said in place of a list. */
const unlisted: Record<string, { all: BuildRow[]; next?: string; failedOnly: boolean; says: string }> = {
  'there is none': { all: [], failedOnly: false, says: 'No build yet.' },
  'none failed': { all: [row(2), row(1)], failedOnly: true, says: 'No build failed.' },
  'none of the newest failed, and there are older ones': {
    all: [row(3), row(2)],
    next: 'older',
    failedOnly: true,
    says: 'None of the newest 2 failed.',
  },
};
for (const [name, { all, next = null, failedOnly, says }] of Object.entries(unlisted)) {
  test(`says why no build is listed: ${name}`, async ({ page, souschef }) => {
    souschef.answers({ [ROWS]: { rows: all, next }, [historyOf(IMAGE.name)]: { builds: [] } });
    await page.goto(HERE);
    if (failedOnly) await list(page).getByRole('button', { name: 'Failed only', exact: true }).click();

    await expect(list(page)).toContainText(says);
    await expect(rows(page)).toHaveCount(0);
    await expect(more(page)).toHaveCount(next === null ? 0 : 1);
  });
}

test('shows how long each build of a product took, in the order given', async ({ page, souschef }) => {
  const builds = [
    pastBuild({ durationMs: 4_620_000 }),
    pastBuild({ run: '2', durationMs: 2_310_000, state: 'failed' }),
    pastBuild({ run: '3', durationMs: null, state: 'unknown' }),
    pastBuild({ run: '3', part: 'apple.board.build', at: at('10:00:00'), durationMs: 47_000, state: 'stopped' }),
  ];
  gives(souschef, [], builds);

  await page.goto(HERE);

  await expect
    .poll(() => bars(page))
    .toEqual([
      'orchard #1, 14 Jan 2030, 09:00, 1 h 17 m',
      'orchard #2, 14 Jan 2030, 09:00, 38 m 30 s, failed',
      'orchard #3, 14 Jan 2030, 09:00, not recorded, unknown',
      'orchard #3, 15 Jan 2030, 10:00, 47 s, stopped',
    ]);
  await expect(times(page)).toContainText('of orchard-image');
  await expect(times(page).getByRole('group', { name: 'Product', exact: true }), 'nothing to choose').toHaveCount(0);
});

test('shows the times of one product at a time, and every build in the list', async ({ page, souschef }) => {
  souschef.answers({
    [getGetProjectsUrl()]: [project({ machines: [{ machine: 'apple', products: [TOOLS, IMAGE] }] })],
    [ROWS]: { rows: [row(3, { products: [TOOLS] }), row(2), row(1, { products: [] })], next: null },
    [historyOf(IMAGE.name)]: { builds: [pastBuild({ run: '2' })] },
    [historyOf(TOOLS.name)]: { builds: [pastBuild({ run: '3', durationMs: 47_000 })] },
  });
  const product = times(page).getByRole('group', { name: 'Product', exact: true }).getByRole('button');
  const all = [/orchard #3/, /orchard #2/, /orchard #1/];
  await page.goto(HERE);
  await expect(product).toHaveText([TOOLS.name, IMAGE.name]);
  await expect(product.last(), 'the first image is shown at first').toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => bars(page)).toEqual(['orchard #2, 14 Jan 2030, 09:00, 1 h 00 m']);
  await expect(rows(page)).toHaveText(all);

  await product.first().click();

  await expect(product.first()).toHaveAttribute('aria-pressed', 'true');
  await expect(product.last()).toHaveAttribute('aria-pressed', 'false');
  await expect.poll(() => bars(page)).toEqual(['orchard #3, 14 Jan 2030, 09:00, 47 s']);
  await expect(rows(page)).toHaveText(all);
});

test('shows a run that ends, and the runs of a server that has started again, untouched', async ({
  page,
  souschef,
}) => {
  const [first, second, third] = [row(1), row(2), row(3)];
  souschef.send('status', status({ history: 7 }));
  gives(souschef, [first], [pastBuild()]);
  await page.goto(HERE);
  await expect(rows(page)).toHaveText([/orchard #1/]);

  gives(souschef, [second, first], [pastBuild(), pastBuild({ run: '2' })]);
  souschef.send('status', status({ history: 8 }));
  await expect(rows(page)).toHaveText([/orchard #2/, /orchard #1/]);
  await expect.poll(() => bars(page)).toHaveLength(2);

  gives(souschef, [third, second, first]);
  souschef.send('status', status({ history: 0 }));
  await expect(rows(page)).toHaveText([/orchard #3/, /orchard #2/, /orchard #1/]);
});

test('keeps the newer list when the answer to an older question comes later', async ({ page, souschef }) => {
  const asked = (): number => souschef.asked().filter((request) => request.endsWith(ROWS)).length;
  gives(souschef, [row(2), row(1)]);
  const answerLate = souschef.holds(ROWS);
  await page.goto(HERE);
  await expect.poll(asked).toBeGreaterThan(0);
  souschef.send('status', status({ history: 8 }));
  await expect(rows(page)).toHaveText([/orchard #2/, /orchard #1/]);

  const late = page.waitForEvent('requestfinished', (request) => request.url().endsWith(ROWS));
  answerLate({ rows: [row(1)], next: null });
  await late;
  await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));

  await expect(rows(page)).toHaveText([/orchard #2/, /orchard #1/]);
});

test('says nothing of the times while only the name of the product is known', async ({ page, souschef }) => {
  const answerProjects = souschef.holdsAll(getGetProjectsUrl());
  const answerTimes = souschef.holdsAll(historyOf(IMAGE.name));
  souschef.answers({ [ROWS]: { rows: [row(1)], next: null } });
  await page.goto(HERE);
  await expect(rows(page)).toHaveCount(1);

  answerProjects([ORCHARD]);
  await expect.poll(() => souschef.asked()).toContain(`GET ${historyOf(IMAGE.name)}`);
  await expect(times(page).getByText('Not recorded')).toBeHidden();

  answerTimes({ builds: [pastBuild()] });
  await expect.poll(() => bars(page)).toHaveLength(1);
});

test('says that the builds of a project that Souschef does not know cannot be read', async ({ page, souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [] });
  souschef.fails(ROWS, 404);

  await page.goto(HERE);

  await expect(list(page)).toContainText('These builds cannot be read.');
  await expect(times(page)).toContainText('These figures cannot be read.');
});

test('keeps the builds it shows while older ones cannot be read', async ({ page, souschef }) => {
  souschef.answers({ [ROWS]: { rows: [row(2)], next: 'older' }, [historyOf(IMAGE.name)]: { builds: [] } });
  souschef.fails(OLDER, 503);
  await page.goto(HERE);
  const unread = page.waitForResponse((response) => response.url().endsWith(OLDER));
  await more(page).click();
  await unread;

  souschef.answers({ [OLDER]: { rows: [row(1)], next: null } });
  await more(page).click();

  await expect(rows(page)).toHaveText([/orchard #2/, /orchard #1/]);
});

test('asks again for the past when it has changed, and not when something else has', async ({ page, souschef }) => {
  gives(souschef, [row(1)], [pastBuild()]);
  await page.goto(HERE);
  await expect(rows(page)).toHaveCount(1);
  gives(souschef, [row(2), row(1)], [pastBuild(), pastBuild({ run: '2' })]);
  souschef.send('status', status({ history: 2 }));
  await expect(rows(page)).toHaveCount(2);
  await expect.poll(() => bars(page)).toHaveLength(2);
  const before = souschef.asked();

  souschef.send('status', status({ history: 2, jenkins: { ok: false, error: 'down', at: null } }));
  await expect(page.getByRole('status')).toHaveText('Jenkins has not answered yet.');
  souschef.send('status', status({ history: 2 }));
  await expect(page.getByRole('status')).toHaveText('');

  expect(souschef.asked()).toEqual(before);
});

/** The question behind each panel, what the panel says without an answer, and the other panel, which has its own. */
const questions: Record<string, { address: string; says: string; lacks: (page: Page) => Locator }> = {
  'the builds': { address: ROWS, says: 'These builds cannot be read.', lacks: list },
  'their times': { address: historyOf(IMAGE.name), says: 'These figures cannot be read.', lacks: times },
  'their project': { address: getGetProjectsUrl(), says: 'These figures cannot be read.', lacks: times },
};
for (const [name, { address, says, lacks }] of Object.entries(questions)) {
  test(`says what cannot be read, and shows it once it can: ${name}`, async ({ page, souschef }) => {
    const shown = async (): Promise<number[]> => [(await bars(page)).length, await rows(page).count()];
    gives(souschef, [row(1)], [pastBuild()]);
    souschef.fails(address, 503);
    await page.goto(HERE);
    await expect(lacks(page)).toContainText(says);
    await expect.poll(shown, 'the other panel stays').toEqual(address === ROWS ? [1, 0] : [0, 1]);

    gives(souschef, [row(1)], [pastBuild()]);
    souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
    souschef.send('status', status({ history: 2 }));

    await expect.poll(shown).toEqual([1, 1]);
    await expect(page.getByText(/cannot be read/)).toHaveCount(0);
  });
}
