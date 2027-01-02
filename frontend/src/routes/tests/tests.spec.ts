import type { Locator, Page } from '@playwright/test';
import {
  getGetLatestUrl,
  getGetProjectsUrl,
  getGetTestsUrl,
  type LatestResult,
  type Strip,
  type TestRow,
} from '../../lib/boundary';
import { runPage, testPage, testsPage } from '../../../tests/support/addresses';
import { lines, panel, rows } from '../../../tests/support/reading';
import { expect, type Souschef, test } from '../../../tests/support/souschef';
import { at, latestResult, project, status, testRow } from '../../../tests/support/views';

const ORCHARD = project();
const HERE = testsPage(ORCHARD.project, 'apple');
const ROWS = getGetTestsUrl(ORCHARD.project, 'apple', '0');
const OLDER = getGetTestsUrl(ORCHARD.project, 'apple', 'older');
const LATEST = getGetLatestUrl(ORCHARD.project, 'apple');

const latest = (page: Page): Locator => panel(page, 'Latest results');
const list = (page: Page): Locator => panel(page, 'Tests, run by run');
const press = (page: Page, name: string): Locator => list(page).getByRole('button', { name, exact: true });
/** A test run by the number of its run. */
const row = (number: number, over: Partial<TestRow> = {}): TestRow => testRow({ run: String(number), number, ...over });
const passed = (ms: number | null = 1000): Strip => ({ outcome: 'passed', ms });
const skipped: Strip = { outcome: 'skipped', ms: null };
/** A test run with one test that failed. */
const failed = (number: number, over: Partial<TestRow> = {}): TestRow =>
  row(number, {
    state: 'failed',
    strip: [{ outcome: 'failed', ms: 1000 }],
    failures: [{ test: 'dries', name: 'test_dries', reason: 'wet' }],
    ...over,
  });
/** Answers for both panels. */
const gives = (souschef: Souschef, all: TestRow[], results: LatestResult[] = []): void => {
  souschef.answers({ [ROWS]: { rows: all, next: null }, [LATEST]: results });
};

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

test('shows the latest result of each set of tests in the order given, with its run', async ({ page, souschef }) => {
  gives(
    souschef,
    [],
    [
      latestResult({ label: 'Soak tests', run: '4', passed: 27, at: at('09:30:00') }),
      latestResult({ label: 'Board tests', run: '3', part: 'apple.b', state: 'failed', passed: 20, failed: 3 }),
      latestResult({ label: 'Host tests', run: '2', state: 'failed', passed: null, failed: 1 }),
      latestResult({ label: 'Lint', run: '2', passed: null }),
      latestResult({ label: 'Rig tests', run: '2', state: 'failed', passed: null }),
      latestResult({ label: 'Smoke tests', run: '1~1893456000', passed: 0 }),
    ],
  );

  await page.goto(HERE);

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Tests apple');
  await expect
    .poll(() => lines(rows(latest(page), 'Latest results')))
    .toEqual([
      'passed Soak tests 27 passed orchard #4 15 Jan 2030, 09:30',
      'failed Board tests 3 failed orchard #3 14 Jan 2030, 09:00',
      'failed Host tests 1 failed orchard #2 14 Jan 2030, 09:00',
      'passed Lint not recorded orchard #2 14 Jan 2030, 09:00',
      'failed Rig tests failed orchard #2 14 Jan 2030, 09:00',
      'passed Smoke tests none passed orchard #1 14 Jan 2030, 09:00',
    ]);
  await expect(latest(page).getByRole('link', { name: 'orchard #3' })).toHaveAttribute(
    'href',
    runPage('orchard', '3', 'apple.b'),
  );
});

test('lists the test runs as given, each with its set, its tests and its time', async ({ page, souschef }) => {
  gives(souschef, [
    failed(5, {
      strip: [passed(), { outcome: 'error', ms: 5 }, skipped, { outcome: 'failed', ms: 1000 }],
      failures: [
        { test: 'holds', name: 'test_holds', reason: null },
        { test: 'dries', name: 'test_dries', reason: 'wet' },
      ],
    }),
    row(4, { label: 'Host tests', strip: [passed(), passed(), skipped], durationMs: 47_000 }),
    row(3, { state: 'stopped', strip: [passed(), { outcome: 'unfinished', ms: null }] }),
    row(2, { state: 'failed' }),
    row(2, { part: 'apple.lint', label: 'Lint', strip: [skipped] }),
    row(1, { state: 'unknown', strip: null, durationMs: null }),
  ]);

  await page.goto(HERE);

  await expect
    .poll(() => lines(rows(list(page), 'Tests')))
    .toEqual([
      'failed 1 passed, 2 failed, 1 skipped orchard #5 Board tests 2 failed 2 m 00 s 14 Jan 2030, 09:00',
      'passed 2 passed, 1 skipped orchard #4 Host tests 2 passed 47 s 14 Jan 2030, 09:00',
      'stopped 1 passed, 1 unfinished orchard #3 Board tests 1 passed 2 m 00 s 14 Jan 2030, 09:00',
      'failed 1 passed orchard #2 Board tests broke down 2 m 00 s 14 Jan 2030, 09:00',
      'passed 1 skipped orchard #2 Lint none passed 2 m 00 s 14 Jan 2030, 09:00',
      'unknown orchard #1 Board tests not recorded not recorded 14 Jan 2030, 09:00',
    ]);
  await expect(rows(list(page), 'Key')).toHaveText(['passed', 'failed', 'skipped', 'unfinished']);
  await expect(rows(list(page), 'Tests').nth(4).getByRole('link')).toHaveAttribute(
    'href',
    runPage('orchard', '2', 'apple.lint'),
  );
});

test('draws each test higher the longer it took, and one that failed as high as can be', async ({ page, souschef }) => {
  gives(souschef, [failed(1, { strip: [passed(40_000), passed(10_000), { outcome: 'failed', ms: 100 }] })]);
  const bars = rows(list(page), 'Tests').getByRole('img', { name: '2 passed, 1 failed' }).locator('rect');

  await page.goto(HERE);

  await expect(bars).toHaveCount(3);
  const heights = await bars.evaluateAll((all) => all.map((bar) => bar.getBoundingClientRect().height));
  const [long = 0, short = 0, broken = 0] = heights;
  expect(long).toBeGreaterThan(0);
  expect(short / long, 'a quarter of the time is half the height').toBeCloseTo(0.5, 1);
  expect(broken / long, 'a failed test is as high as the longest').toBeCloseTo(1, 1);
});

test('opens a test run that failed to its failures and their reasons, one at a time', async ({ page, souschef }) => {
  const failures = [
    { test: 'checks/board/test_power.py::test_dries[TST034]', name: 'test_dries[TST034]', reason: 'assert 61.8 < 60' },
    { test: 'checks/board/test_wear.py::test_dries[TST034]', name: 'test_dries[TST034]', reason: 'wet' },
    { test: 'holds', name: 'test_holds', reason: null },
  ];
  gives(souschef, [failed(3, { part: 'apple.b', failures }), failed(2), row(1)]);
  const third = list(page).getByRole('button', { name: /orchard #3 / });
  const second = list(page).getByRole('button', { name: /orchard #2 / });
  const shown = rows(list(page), 'Failures');
  await page.goto(HERE);
  await expect(third).toHaveAttribute('aria-expanded', 'false');
  await expect(list(page).getByRole('button', { name: /orchard #1 / }), 'it has nothing to open').toHaveCount(0);

  await third.click();

  await expect(third).toHaveAttribute('aria-expanded', 'true');
  expect(await lines(shown)).toEqual([
    'Dries TST034 test_power.py assert 61.8 < 60',
    'Dries TST034 test_wear.py wet',
    'Holds reason not recorded',
  ]);
  await expect(list(page).getByRole('link', { name: 'Open the run' })).toHaveAttribute(
    'href',
    runPage('orchard', '3', 'apple.b'),
  );
  await expect(
    shown.first().getByRole('link', { name: /^Dries\s*TST034$/ }),
    'a failure leads to itself',
  ).toHaveAttribute('href', testPage('orchard', '3', 'apple.b', 'checks/board/test_power.py::test_dries[TST034]'));

  await second.click();

  await expect(third).toHaveAttribute('aria-expanded', 'false');
  await expect(shown).toHaveText([/Dries\s+wet/]);

  await second.click();

  await expect(second).toHaveAttribute('aria-expanded', 'false');
  await expect(shown).toHaveCount(0);
});

test('lists one set of tests, only those that failed, and more on demand', async ({ page, souschef }) => {
  /** A set that the pipeline calls what the page calls all of them. */
  const host = { part: 'apple.host', label: 'All tests' };
  souschef.answers({
    [ROWS]: { rows: [row(6, host), row(5, host), failed(4), row(3)], next: 'older' },
    [OLDER]: { rows: [failed(2, host), row(1)], next: null },
    [LATEST]: [],
  });
  const sets = list(page).getByRole('group', { name: 'Set', exact: true }).getByRole('button');
  const tests = rows(list(page), 'Tests');
  await page.goto(HERE);
  await expect(tests).toHaveText([/orchard #6/, /orchard #5/, /orchard #4/, /orchard #3/]);
  await expect(sets).toHaveText(['All tests', 'All tests', 'Board tests']);
  await expect(sets.first()).toHaveAttribute('aria-pressed', 'true');
  await expect(press(page, 'All')).toHaveAttribute('aria-pressed', 'true');

  await sets.nth(1).click();

  await expect(sets.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await expect(sets.first()).toHaveAttribute('aria-pressed', 'false');
  await expect(tests).toHaveText([/orchard #6/, /orchard #5/]);

  await press(page, 'Failed only').click();

  await expect(press(page, 'Failed only')).toHaveAttribute('aria-pressed', 'true');
  await expect(tests).toHaveCount(0);
  await expect(list(page), 'it counts those of the set').toContainText('None of the newest 2 failed.');

  await press(page, 'More').click();

  await expect(tests).toHaveText([/orchard #2/]);
  await expect(press(page, 'More')).toBeHidden();

  await sets.first().click();
  await expect(tests).toHaveText([/orchard #4/, /orchard #2/]);

  await press(page, 'All').click();
  await expect(tests).toHaveText([6, 5, 4, 3, 2, 1].map((number) => new RegExp(`orchard #${String(number)}`)));
});

test('says that no test run failed, and offers no choice of sets where there is one', async ({ page, souschef }) => {
  souschef.answers({ [ROWS]: { rows: [row(1)], next: 'older' }, [LATEST]: [] });
  await page.goto(HERE);
  await expect(rows(list(page), 'Tests')).toHaveCount(1);
  await expect(list(page).getByRole('group', { name: 'Set', exact: true })).toHaveCount(0);

  await press(page, 'Failed only').click();

  await expect(list(page)).toContainText('The newest did not fail.');

  gives(souschef, [row(2), row(1)]);
  souschef.send('status', status({ history: 2 }));

  await expect(list(page)).toContainText('No test failed.');
  await expect(rows(list(page), 'Tests')).toHaveCount(0);
});

test('says that there is no test and no result only once that is known', async ({ page, souschef }) => {
  const answerRows = souschef.holdsAll(ROWS);
  const answerLatest = souschef.holdsAll(LATEST);
  await page.goto(HERE);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Loading', exact: true })).toHaveCount(2);
  await expect(page.getByText(/No test yet|None yet|cannot be read/)).toHaveCount(0);

  answerRows({ rows: [], next: null });
  await expect(list(page)).toContainText('No test yet.');

  answerLatest([]);
  await expect(latest(page)).toContainText('None yet.');
});

/** The question behind each panel, what the panel says without an answer, and how many results and rows are left. */
const questions: Record<
  string,
  { address: string; says: string; lacks: (page: Page) => Locator; left: [number, number] }
> = {
  'the test runs': { address: ROWS, says: 'These tests cannot be read.', lacks: list, left: [1, 0] },
  'the latest results': { address: LATEST, says: 'These figures cannot be read.', lacks: latest, left: [0, 1] },
};
for (const [name, { address, says, lacks, left }] of Object.entries(questions)) {
  test(`says what cannot be read, and shows it once it can: ${name}`, async ({ page, souschef }) => {
    const shown = (): Promise<number[]> =>
      Promise.all([rows(latest(page), 'Latest results').count(), rows(list(page), 'Tests').count()]);
    gives(souschef, [row(1)], [latestResult()]);
    souschef.fails(address, 503);
    await page.goto(HERE);
    await expect(lacks(page)).toContainText(says);
    await expect.poll(shown, 'the other panel stays').toEqual(left);

    gives(souschef, [row(1)], [latestResult()]);
    souschef.send('status', status({ history: 2 }));

    await expect.poll(shown).toEqual([1, 1]);
    await expect(page.getByText(/cannot be read/)).toHaveCount(0);
  });
}

test('shows a run that ends while someone looks, and leaves an opened one open', async ({ page, souschef }) => {
  gives(souschef, [failed(1)], [latestResult({ state: 'failed', passed: 0, failed: 1 })]);
  const first = list(page).getByRole('button', { name: /orchard #1 / });
  /** The test runs, without the failures in an opened one. */
  const runs = rows(list(page), 'Tests').filter({ hasText: /orchard #/ });
  await page.goto(HERE);
  await first.click();
  await expect(rows(latest(page), 'Latest results')).toHaveText([/1 failed\s+orchard #1/]);

  gives(souschef, [row(2), failed(1)], [latestResult({ run: '2' })]);
  souschef.send('status', status({ history: 2 }));

  await expect(runs).toHaveText([/orchard #2/, /orchard #1/]);
  await expect(rows(latest(page), 'Latest results')).toHaveText([/1 passed\s+orchard #2/]);
  await expect(first).toHaveAttribute('aria-expanded', 'true');
  await expect(rows(list(page), 'Failures')).toHaveText([/wet/]);
});
