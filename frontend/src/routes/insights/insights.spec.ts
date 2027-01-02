import type { Locator, Page } from '@playwright/test';
import {
  getGetInsightsUrl,
  getGetProjectsUrl,
  getGetTestUrl,
  type Insights,
  type PastResult,
  type Point,
  type ResultOutcome,
  type RunLeft,
  type RunOutcome,
  type Value,
} from '../../lib/boundary';
import { insightsPage, runPage, testPage } from '../../../tests/support/addresses';
import { labels, lines, panel, rows, told, unfold } from '../../../tests/support/reading';
import { expect, type Souschef, test } from '../../../tests/support/souschef';
import {
  insights,
  margin,
  max,
  min,
  project,
  reliability,
  status,
  testHistory,
  value,
} from '../../../tests/support/views';

const ORCHARD = project();
const HERE = insightsPage(ORCHARD.project, 'apple');
const ASKED = getGetInsightsUrl(ORCHARD.project, 'apple');
const historyOf = (id: string): string => getGetTestUrl(ORCHARD.project, 'apple', id);
const BOOTS = margin().test;
const NINE = Date.parse('2030-01-14T09:00:00Z');
const HOUR = 3_600_000;

const room = (page: Page): Locator => panel(page, 'Room left to each limit');
const least = (page: Page): Locator => panel(page, 'Least reliable tests');
const zero = (page: Page): Locator => panel(page, 'Limits of zero');
const every = (page: Page): Locator => panel(page, 'Every test in every run');
const opener = (within: Locator, name: string): Locator =>
  within.getByRole('button', { name: new RegExp(String.raw`\b${name}\b`) });
const gives = (souschef: Souschef, over: Partial<Insights>): void => {
  souschef.answers({ [ASKED]: insights(over) });
};

/** The share left in runs 1, 2 and so on. */
const shares = (...all: Array<number | null>): RunLeft[] =>
  all.map((left, i) => ({ job: 'orchard', run: String(i + 1), left }));
/** How a test ended in runs 1, 2 and so on. */
const outcomes = (...all: ResultOutcome[]): RunOutcome[] =>
  all.map((outcome, i) => ({ job: 'orchard', run: String(i + 1), at: NINE, outcome }));
/** A test's results in runs 1, 2 and so on. */
const results = (...all: Array<Partial<PastResult>>): PastResult[] =>
  all.map((of, i) => ({
    job: 'orchard',
    run: String(i + 1),
    part: 'apple.check',
    at: NINE,
    outcome: 'passed',
    ms: 41_000,
    reason: null,
    ...of,
  }));
/** A value in runs 1, 2 and so on. */
const points = (...all: Array<Partial<Value> | null>): Point[] =>
  all.map((of, i) => ({ job: 'orchard', run: String(i + 1), at: NINE, value: of && value(of) }));

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

test('shows the values in the order given, with their requirement, their test and what was left in each run', async ({
  page,
  souschef,
}) => {
  const wake = value({ name: 'wake time', limits: [max(60, null, -15)], value: 75, left: -0.25, standing: 'beyond' });
  const supply = value({
    name: 'supply',
    value: 4.9,
    unit: 'V',
    limits: [max(5, 'SRS001', 0.1), min(4.5, 'SRS002', 0.4)],
    left: 0.02,
    standing: 'close',
  });
  gives(souschef, {
    margins: [
      margin({ value: wake, latest: shares(0.5, null, -0.25) }),
      margin({ test: `${BOOTS}[SRS012]`, latest: shares(0.4, 1 / 3) }),
      margin({ test: 'hums', file: '', name: 'test_hums[TST020]', value: supply, latest: shares(0.02) }),
    ],
  });

  await page.goto(HERE);

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Insights apple');
  await expect
    .poll(() => lines(rows(room(page), 'Measured values')))
    .toEqual([
      '−25 % wake time requirement not recorded Boots test_power.py −25 %',
      '33 % boot time SRS012 Boots test_power.py 33 %',
      '2 % supply SRS001 SRS002 Hums TST020 2 %',
    ]);
  expect(await labels(rows(room(page), 'Measured values').getByRole('group'))).toEqual([
    'Left, run by run: 50 %, not recorded, −25 %',
    'Left, run by run: 40 %, 33 %',
    'Left, run by run: 2 %',
  ]);
  await expect(rows(room(page), 'Key')).toHaveText(['limit', 'close to the limit', 'beyond the limit']);
});

test('tells values of one name apart, by the test and its file, and by the unit where one test measured both', async ({
  page,
  souschef,
}) => {
  const tests = [
    {},
    { test: 'checks/board/test_wear.py::test_boots', file: 'checks/board/test_wear.py' },
    { test: 'holds', file: '', name: 'test_holds' },
  ];
  const peak = value({ name: 'peak' });
  const stalls = value({ name: 'stalls', value: 0, unit: null, limits: [max(0, 'SRS008', 0)], left: null });
  gives(souschef, {
    margins: [...tests.map((of) => margin({ ...of, value: peak })), margin({ value: { ...peak, unit: 'MB' } })],
    zero: [...tests.map((of) => margin({ ...of, value: stalls })), margin({ value: { ...stalls, unit: 's' } })],
  });

  await page.goto(HERE);

  await expect
    .poll(() => lines(rows(room(page), 'Measured values')))
    .toEqual([
      '33 % peak in s SRS012 Boots test_power.py 33 %',
      '33 % peak SRS012 Boots test_wear.py 33 %',
      '33 % peak SRS012 Holds 33 %',
      '33 % peak in MB SRS012 Boots test_power.py 33 %',
    ]);
  expect(await lines(rows(zero(page), 'Measured values'))).toEqual([
    'stalls SRS008 Boots test_power.py at most 0 0',
    'stalls SRS008 Boots test_wear.py at most 0 0',
    'stalls SRS008 Holds at most 0 0',
    'stalls in s SRS008 Boots test_power.py at most 0 s 0 s',
  ]);
});

test('ends the line of a value without a dot where the latest run did not measure it', async ({ page, souschef }) => {
  gives(souschef, {
    margins: [
      margin({ value: value({ name: 'wake time' }), latest: shares(0.5, null) }),
      margin({ latest: shares(null, 0.5) }),
    ],
  });
  const lineOf = (name: string): Locator =>
    rows(room(page), 'Measured values').filter({ hasText: name }).getByRole('group');
  const middle = (of: Locator): Promise<{ x: number; y: number }> =>
    of.evaluate((one) => {
      const { x, y, width, height } = one.getBoundingClientRect();
      return { x: x + width / 2, y: y + height / 2 };
    });

  await page.goto(HERE);

  const dot = lineOf('boot time').getByRole('img');
  await expect(dot).toHaveAccessibleName('50 %');
  const [end, line] = [await middle(dot), await middle(lineOf('boot time'))];
  expect(end.x, 'it stands at the latest run').toBeGreaterThan(line.x);
  expect(end.y, 'the more is left, the higher it stands').toBeLessThan(line.y);
  await expect(lineOf('wake time')).toBeVisible();
  await expect(lineOf('wake time').getByRole('img')).toHaveCount(0);
});

test('opens a value to what it was in each run and how far that was from each limit it had then', async ({
  page,
  souschef,
}) => {
  const other = 'checks/board/test_noise.py::test_hums[TST020]';
  const noise = value({ name: 'noise', value: 12, unit: 'dB', limits: [max(20, 'SRS020', 8)], left: 0.4 });
  gives(souschef, { margins: [margin({ run: '6' }), margin({ test: other, value: noise })] });
  const boot = points(
    {},
    null,
    { value: 75, limits: [max(60, 'SRS012', -15)] },
    { value: 57, limits: [max(70, 'SRS099', 13)] },
    { value: 50, limits: [max(60, 'SRS012', 10), min(10, 'SRS013', 40)] },
    { limits: [], left: null, standing: null },
  );
  const values = [
    { name: 'age', unit: 's', points: points(null, null, null, null, null, null) },
    { name: 'boot time', unit: 'MB', points: points({ value: 512, unit: 'MB' }) },
    { name: 'boot time', unit: 's', points: boot },
  ];
  souschef.answers({
    [historyOf(BOOTS)]: testHistory({ values }),
    [historyOf(other)]: testHistory({ values: [{ name: 'noise', unit: 'dB', points: points(noise) }] }),
  });
  const row = opener(room(page), 'boot time');
  const next = opener(room(page), 'noise');
  await page.goto(HERE);
  await expect(row).toHaveAttribute('aria-expanded', 'false');

  await row.click();

  await expect(row).toHaveAttribute('aria-expanded', 'true');
  await expect.poll(() => lines(rows(room(page), 'Limits'))).toEqual(['at most 60 s SRS012 20 s left']);
  await expect(room(page).getByRole('link', { name: 'Open the run' })).toHaveAttribute('href', runPage('orchard', '6'));
  await expect
    .poll(() => told(room(page), 'boot time in each run'))
    .toEqual([
      'orchard #1, 14 Jan 2030, 09:00, 40 s, at most 60 s: 20 s left',
      'orchard #2, 14 Jan 2030, 09:00, not recorded',
      'orchard #3, 14 Jan 2030, 09:00, 75 s, at most 60 s: 15 s beyond',
      'orchard #4, 14 Jan 2030, 09:00, 57 s, at most 70 s: 13 s left',
      'orchard #5, 14 Jan 2030, 09:00, 50 s, at most 60 s: 10 s left, at least 10 s: 40 s left',
      'orchard #6, 14 Jan 2030, 09:00, 40 s, limit not recorded',
    ]);

  await next.click();

  await expect(row, 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  await expect
    .poll(() => told(room(page), 'noise in each run'))
    .toEqual(['orchard #1, 14 Jan 2030, 09:00, 12 dB, at most 20 dB: 8 dB left']);

  await next.click();
  await expect(next).toHaveAttribute('aria-expanded', 'false');
  await expect(rows(room(page), 'Limits')).toHaveCount(0);
});

test('shows the tests in the order given, with their file, their share of passes and how each latest run ended', async ({
  page,
  souschef,
}) => {
  gives(souschef, {
    reliability: [
      reliability({
        test: 'checks/board/test_wear.py::test_boots',
        passes: 29,
        runs: 50,
        latest: outcomes('skipped', 'failed'),
      }),
      reliability({
        test: 'dries',
        name: 'test_dries[TST034]',
        passes: 0,
        runs: 2,
        latest: outcomes('failed', 'error'),
      }),
      reliability({ passes: 49, runs: 50, latest: outcomes('failed') }),
      reliability({ test: 'holds', name: 'test_holds', passes: 50, runs: 50, latest: outcomes('passed') }),
      reliability({ test: 'lasts', name: 'test_lasts', passes: 2, runs: 3, latest: outcomes('passed') }),
    ],
  });
  const ended = (run: number, outcome: string): string => `orchard #${String(run)}, 14 Jan 2030, 09:00, ${outcome}`;

  await page.goto(HERE);

  await expect
    .poll(() => lines(rows(least(page), 'Tests')))
    .toEqual([
      `${ended(1, 'skipped')} ${ended(2, 'failed')} Boots test_wear.py 58 %`,
      `${ended(1, 'failed')} ${ended(2, 'error')} Dries TST034 0 %`,
      `${ended(1, 'failed')} Boots test_power.py 98 %`,
      `${ended(1, 'passed')} Holds 100 %`,
      `${ended(1, 'passed')} Lasts 66 %`,
    ]);
});

test('opens a test to its time in each run and the reason of every failure', async ({ page, souschef }) => {
  const well = 'checks/board/test_wear.py::test_lasts';
  gives(souschef, {
    reliability: [
      reliability({ test: BOOTS, passes: 1, runs: 4 }),
      reliability({ test: well, name: 'test_lasts', passes: 1, runs: 1 }),
    ],
  });
  souschef.answers({
    [historyOf(BOOTS)]: testHistory({
      results: results(
        {},
        { part: 'apple.soak', outcome: 'failed', ms: 62_000, reason: 'wet' },
        { outcome: 'skipped', ms: null },
        { outcome: 'error', ms: null, reason: 'the rig is gone' },
        { outcome: 'failed', ms: 1000 },
        { outcome: 'unfinished', ms: null },
      ),
    }),
    [historyOf(well)]: testHistory({ results: results({}) }),
  });
  const failures = rows(least(page), 'Failures');
  await page.goto(HERE);
  await expect(opener(least(page), 'Boots')).toBeVisible();

  await opener(least(page), 'Boots').click();

  await expect(opener(least(page), 'Boots')).toHaveAttribute('aria-expanded', 'true');
  await expect(least(page)).toContainText('passed in 1 of 4 runs');
  await expect
    .poll(() => told(least(page), 'Time of Boots in each run'))
    .toEqual([
      'orchard #1, 14 Jan 2030, 09:00, passed, 41 s',
      'orchard #2, 14 Jan 2030, 09:00, failed, 1 m 02 s',
      'orchard #3, 14 Jan 2030, 09:00, skipped',
      'orchard #4, 14 Jan 2030, 09:00, error, not recorded',
      'orchard #5, 14 Jan 2030, 09:00, failed, 1 s',
      'orchard #6, 14 Jan 2030, 09:00, unfinished',
    ]);
  expect(await lines(failures), 'the newest first').toEqual([
    'orchard #5 14 Jan 2030, 09:00 reason not recorded',
    'orchard #4 14 Jan 2030, 09:00 the rig is gone',
    'orchard #2 14 Jan 2030, 09:00 wet',
  ]);
  await expect(
    failures.last().getByRole('link', { name: 'orchard #2' }),
    'it leads to the test in the test run that held it',
  ).toHaveAttribute('href', testPage('orchard', '2', 'apple.soak', BOOTS));

  await opener(least(page), 'Lasts').click();

  await expect(opener(least(page), 'Boots'), 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  await expect(least(page)).toContainText('passed in 1 of 1 run');
  await expect(least(page)).toContainText('None failed.');
  await expect(failures).toHaveCount(0);

  await opener(least(page), 'Lasts').click();
  await expect(opener(least(page), 'Lasts')).toHaveAttribute('aria-expanded', 'false');
});

test('lists the limits of zero apart, each with its latest figure, and opens one to every run', async ({
  page,
  souschef,
}) => {
  const count = { unit: null, left: null };
  const resets = value({ ...count, name: 'resets', value: 3, limits: [max(0, 'SRS007', -3)], standing: 'beyond' });
  gives(souschef, {
    zero: [
      margin({ value: value({ ...count, name: 'stalls', value: 0, limits: [max(0, 'SRS008', 0)] }) }),
      margin({ value: resets }),
      margin({
        value: value({ name: 'swing', value: -2, unit: 'V', limits: [max(5, 'SRS001', 7), min(0, null, -2)] }),
      }),
    ],
  });
  const none = value({ ...resets, value: 0, limits: [max(0, 'SRS007', 0)], standing: 'within' });
  souschef.answers({
    [historyOf(BOOTS)]: testHistory({ values: [{ name: 'resets', unit: null, points: points(none, null, resets) }] }),
  });
  await page.goto(HERE);
  await expect
    .poll(() => lines(rows(zero(page), 'Measured values')))
    .toEqual([
      'stalls SRS008 Boots test_power.py at most 0 0',
      'resets SRS007 Boots test_power.py at most 0 3',
      'swing requirement not recorded Boots test_power.py at least 0 V −2 V',
    ]);

  await opener(zero(page), 'resets').click();

  await expect
    .poll(() => told(zero(page), 'resets in each run'))
    .toEqual([
      'orchard #1, 14 Jan 2030, 09:00, 0, at most 0: 0 left',
      'orchard #2, 14 Jan 2030, 09:00, not recorded',
      'orchard #3, 14 Jan 2030, 09:00, 3, at most 0: 3 beyond',
    ]);

  await opener(zero(page), 'resets').click();
  await expect(opener(zero(page), 'resets')).toHaveAttribute('aria-expanded', 'false');
});

test('draws a value that was zero in every run on the line of its limit of zero', async ({ page, souschef }) => {
  const resets = value({ name: 'resets', unit: null, value: 0, limits: [max(0, 'SRS007', 0)], left: null });
  gives(souschef, { zero: [margin({ value: resets })] });
  souschef.answers({
    [historyOf(BOOTS)]: testHistory({ values: [{ name: 'resets', unit: null, points: points(resets, resets) }] }),
  });
  const graph = zero(page).getByRole('group', { name: 'resets in each run', exact: true });
  const edges = (of: Locator, edge: 'top' | 'bottom'): Promise<number[]> =>
    of.evaluateAll((all, side) => all.map((one) => Math.round(one.getBoundingClientRect()[side])), edge);
  await page.goto(HERE);

  await opener(zero(page), 'resets').click();

  await expect(graph.getByRole('img')).toHaveCount(2);
  const [foot] = await edges(graph, 'bottom');
  // The line of a limit has no name of its own, as the dot of each run tells the limit.
  expect(await edges(graph.locator('.bound'), 'top')).toEqual([foot, foot]);
  expect(await edges(graph.getByRole('img'), 'top')).toEqual([foot, foot]);
});

/** The lists that begin with their first eight rows, and how each gets ten. */
const long: Record<string, { rows: (page: Page) => Locator; within: (page: Page) => Locator; of: Partial<Insights> }> =
  {
    values: {
      within: room,
      rows: (page) => rows(room(page), 'Measured values'),
      of: { margins: Array.from({ length: 10 }, (_, i) => margin({ value: value({ name: `value ${String(i)}` }) })) },
    },
    tests: {
      within: least,
      rows: (page) => rows(least(page), 'Tests'),
      of: {
        reliability: Array.from({ length: 10 }, (_, i) =>
          reliability({ test: `test_${String(i)}`, name: `test_${String(i)}` }),
        ),
      },
    },
  };
for (const [name, { rows: shown, within, of }] of Object.entries(long)) {
  test(`shows the first eight ${name}, and all of them on demand`, async ({ page, souschef }) => {
    gives(souschef, of);
    await page.goto(HERE);
    await expect(shown(page)).toHaveCount(8);
    await expect(within(page)).toContainText('and 2 more');

    await within(page).getByRole('button', { name: 'More', exact: true }).click();
    await expect(shown(page)).toHaveCount(10);
    await expect(within(page)).not.toContainText('and 2 more');

    await within(page).getByRole('button', { name: 'Less', exact: true }).click();
    await expect(shown(page)).toHaveCount(8);
  });
}

test('draws every test in every run, the runs in the order they started', async ({ page, souschef }) => {
  const earliest = { job: 'orchard', run: '1', at: NINE };
  const between = { job: 'nightly', run: '1', at: NINE + HOUR };
  const newest = { job: 'orchard', run: '2', at: NINE + 2 * HOUR };
  gives(souschef, {
    reliability: [
      reliability({
        test: 'checks/board/test_wear.py::test_dries[TST034]',
        name: 'test_dries[TST034]',
        latest: [
          { ...earliest, outcome: 'failed' },
          { ...newest, outcome: 'passed' },
        ],
      }),
      reliability({
        test: 'checks/board/test_power.py::test_dries[TST034]',
        name: 'test_dries[TST034]',
        latest: [{ ...newest, outcome: 'failed' }],
      }),
      reliability({ test: 'holds', name: 'test_holds', latest: [{ ...newest, outcome: 'failed' }] }),
      reliability({
        test: 'lints',
        name: 'test_lints',
        label: 'Host tests',
        latest: [{ ...newest, outcome: 'passed' }],
      }),
      reliability({
        latest: [
          { ...earliest, outcome: 'passed' },
          { ...between, outcome: 'skipped' },
          { ...newest, outcome: 'passed' },
        ],
      }),
    ],
  });
  const cells = (test: string, first: string, second: string, third: string): string =>
    [
      `${test}, orchard #1, 14 Jan 2030, 09:00, ${first}`,
      `${test}, nightly #1, 14 Jan 2030, 10:00, ${second}`,
      `${test}, orchard #2, 14 Jan 2030, 11:00, ${third}`,
    ].join(' ');
  const dries = cells('Dries TST034', 'failed', 'not in this run', 'passed');
  const others = [
    `${cells('Dries TST034', 'not in this run', 'not in this run', 'failed')} Dries TST034 test_power.py`,
    `${cells('Holds', 'not in this run', 'not in this run', 'failed')} Holds`,
  ];
  const boots = cells('Boots', 'passed', 'skipped', 'passed');
  const lints = cells('Lints', 'not in this run', 'not in this run', 'passed');
  await page.goto(HERE);

  await unfold(page, 'Every test in every run');

  await expect(rows(every(page), 'Runs')).toHaveText(['orchard #1', 'nightly #1', 'orchard #2']);
  expect(await lines(rows(every(page), 'Board tests')), 'only a test that failed has its name and its file').toEqual([
    `${dries} Dries TST034 test_wear.py`,
    ...others,
    boots,
  ]);
  expect(await lines(rows(every(page), 'Host tests'))).toEqual([lints]);
  await expect(rows(every(page), 'Key')).toHaveText(['passed', 'failed', 'skipped', 'not in this run']);

  await every(page).getByRole('button', { name: 'More', exact: true }).click();

  await expect
    .poll(() => lines(rows(every(page), 'Board tests')))
    .toEqual([`${dries} Dries TST034 test_wear.py`, ...others, `${boots} Boots test_power.py`]);
  expect(await lines(rows(every(page), 'Host tests'))).toEqual([`${lints} Lints`]);
});

test('explains no gap where every test was in every run', async ({ page, souschef }) => {
  gives(souschef, {
    reliability: ['dries', 'holds'].map((name) => reliability({ test: name, latest: outcomes('passed', 'passed') })),
  });
  await page.goto(HERE);

  await unfold(page, 'Every test in every run');

  await expect(rows(every(page), 'Key')).toHaveText(['passed']);
});

/** Insights that lack something, and what is said in its place. */
const lacks: Record<string, { of: Partial<Insights>; within: (page: Page) => Locator; says: string }> = {
  'no value has a limit of zero': {
    of: { margins: [margin()] },
    within: zero,
    says: 'No value has a limit of zero.',
  },
  'every limit is zero': {
    of: { zero: [margin({ value: value({ limits: [max(0, null, 0)], left: null }) })] },
    within: room,
    says: 'No value has a limit other than zero.',
  },
  'every test was skipped': { of: { reliability: [] }, within: least, says: 'Every test was skipped.' },
};
for (const [name, { of, within, says }] of Object.entries(lacks)) {
  test(`says why a list is empty: ${name}`, async ({ page, souschef }) => {
    gives(souschef, of);

    await page.goto(HERE);

    await expect(within(page)).toContainText(says);
    await expect(within(page)).not.toContainText('Not recorded');
  });
}

test('says that there is no test only once that is known', async ({ page, souschef }) => {
  const none = page.getByText('No test yet.');
  const answer = souschef.holdsAll(ASKED);
  await page.goto(HERE);
  await expect(page.getByRole('region', { name: 'Loading', exact: true })).toHaveCount(2);
  await expect(page.getByText(/No test yet|cannot be read/)).toHaveCount(0);

  answer(insights({ until: null, reliability: [] }));

  await expect(none).toBeVisible();
  await expect(page.getByText('Not recorded')).toBeHidden();
});

test('says that the figures cannot be read, and shows them once they can', async ({ page, souschef }) => {
  const unread = page.getByText('These figures cannot be read.');
  souschef.fails(ASKED, 503);
  await page.goto(HERE);
  await expect(unread).toBeVisible();

  gives(souschef, { margins: [margin()] });
  souschef.send('status', status({ history: 2 }));

  await expect(rows(room(page), 'Measured values')).toHaveCount(1);
  await expect(unread).toBeHidden();
});

/** The rows that open to the history of a test, and a graph in it. */
const opening: Record<string, { within: (page: Page) => Locator; row: string; graph: string }> = {
  'a value': { within: room, row: 'boot time', graph: 'boot time in each run' },
  'a test': { within: least, row: 'Boots', graph: 'Time of Boots in each run' },
};
for (const [name, { within, row, graph }] of Object.entries(opening)) {
  test(`says that the history of ${name} cannot be read, and keeps the row open until it can`, async ({
    page,
    souschef,
  }) => {
    const unread = within(page).getByText('This history cannot be read.');
    gives(souschef, { margins: [margin()], reliability: [reliability({ test: BOOTS })] });
    souschef.fails(historyOf(BOOTS), 503);
    await page.goto(HERE);
    await opener(within(page), row).click();
    await expect(unread).toBeVisible();

    souschef.answers({
      [historyOf(BOOTS)]: testHistory({
        results: results({}),
        values: [{ name: 'boot time', unit: 's', points: points({}) }],
      }),
    });
    souschef.send('status', status({ history: 2 }));

    await expect.poll(() => told(within(page), graph)).toHaveLength(1);
    await expect(unread).toBeHidden();
    await expect(opener(within(page), row)).toHaveAttribute('aria-expanded', 'true');

    souschef.fails(historyOf(BOOTS), 503);
    gives(souschef, {
      margins: [margin({ run: '2' })],
      reliability: [reliability({ test: BOOTS, passes: 2, runs: 3 })],
    });
    const failed = page.waitForResponse((response) => response.url().endsWith(historyOf(BOOTS)));
    souschef.send('status', status({ history: 3 }));
    await (await failed).finished();
    await expect(rows(least(page), 'Tests').first()).toContainText('66 %');

    expect(await told(within(page), graph), 'what was read stays').toHaveLength(1);
    await expect(unread).toBeHidden();
  });
}

test('shows a run that ends while someone looks, in the lists and in the opened row', async ({ page, souschef }) => {
  const history = (...all: Array<Partial<PastResult>>): void => {
    souschef.answers({ [historyOf(BOOTS)]: testHistory({ results: results(...all) }) });
  };
  const tests = rows(least(page), 'Tests').filter({ hasText: 'Boots' });
  gives(souschef, { reliability: [reliability({ test: BOOTS, passes: 1, runs: 1 })] });
  history({});
  await page.goto(HERE);
  await opener(least(page), 'Boots').click();
  await expect.poll(() => told(least(page), 'Time of Boots in each run')).toHaveLength(1);
  await expect(tests).toContainText('100 %');

  gives(souschef, { reliability: [reliability({ test: BOOTS, passes: 1, runs: 2 })] });
  history({}, { outcome: 'failed', reason: 'wet' });
  souschef.send('status', status({ history: 2 }));

  await expect(tests).toContainText('50 %');
  await expect.poll(() => told(least(page), 'Time of Boots in each run')).toHaveLength(2);
  await expect(rows(least(page), 'Failures')).toHaveText([/wet/]);
});
