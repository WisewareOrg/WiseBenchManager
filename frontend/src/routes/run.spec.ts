import type { Locator, Page } from '@playwright/test';
import {
  getGetBuildsUrl,
  getGetBuildUrl,
  getGetLogUrl,
  getGetProjectsUrl,
  getGetRunUrl,
  getGetTestOutputUrl,
  type Result,
  type Run,
} from '../lib/boundary';
import { fileOf, livePage, runPage, testPage } from '../../tests/support/addresses';
import { labels, lines, panel, PHONE, rows, unfold } from '../../tests/support/reading';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import {
  at,
  build,
  buildRow,
  commit,
  detail,
  ended,
  holder,
  max,
  min,
  project,
  result,
  run,
  status,
  testRun,
  value,
} from '../../tests/support/views';

const JOB = 'group/orchard';
const TOPIC = `run:${JOB}/7`;
const LOG = getGetLogUrl(JOB, '7');
/** Opens the files of the run, which are folded at first. */
const files = async (page: Page): Promise<Locator> =>
  rows(await unfold(page, 'Files of this run'), 'Files of this run');
/** The head of the run, which goes by how the run stands. */
const headOf = (page: Page): Locator => page.getByRole('region', { name: /^(Passed|Failed|Stopped|Running|Unknown)$/ });
const chosen = (page: Page): Locator => headOf(page).locator('a[aria-current="true"]');
/** Where each of some links leads. */
const leadsTo = (links: Locator): Promise<Array<string | null>> =>
  links.evaluateAll((all) => all.map((link) => link.getAttribute('href')));
const gives = (souschef: Souschef, of: Run): void => {
  souschef.answers({ [getGetRunUrl(JOB, '7')]: of });
};

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetBuildUrl(JOB, '7', 'apple.compile')]: detail() });
});

test('shows how a past run and each part of it ended, when, and what each waited for', async ({ page, souschef }) => {
  const bench = { name: 'bench-1', offline: false, job: JOB, run: '5', part: 'apple.check' };
  const byBench = holder({ kind: 'machine', machines: [bench] });
  const waited = [
    { from: at('09:00:00'), until: at('09:20:00'), holder: byBench },
    { from: at('09:20:00'), until: at('09:30:00'), holder: holder({ kind: 'part', parts: ['pear.compile'] }) },
  ];
  const builds = [
    build({ state: 'passed', startedAt: at('09:30:00'), durationMs: 600_000, waits: waited }),
    build({
      part: 'apple.check.build',
      inside: 'apple.check',
      state: 'passed',
      startedAt: at('09:45:00'),
      durationMs: 300_000,
    }),
    build({
      part: 'pear.compile',
      machine: 'pear',
      state: 'stopped',
      startedAt: at('09:00:00'),
      durationMs: 1_800_000,
    }),
  ];
  const tests = [
    testRun({
      state: 'failed',
      startedAt: at('09:40:00'),
      durationMs: 1_200_000,
      commit: commit({ id: '3f2a9c1d55' }),
    }),
    testRun({ part: 'pear.check', machine: 'pear', state: 'notrun', startedAt: null }),
  ];
  gives(souschef, ended({ state: 'failed', builds, tests }));

  await page.goto(runPage(JOB, '7'));

  const head = headOf(page);
  await expect(head).toHaveAccessibleName('Failed');
  for (const text of ['group/orchard #7', 'commit 08d3b46', '15 Jan 2030, 09:00', 'took 1 h 00 m']) {
    await expect(head).toContainText(text);
  }
  expect(await lines(rows(head, 'apple'))).toEqual([
    'passed Build 10 m 00 s',
    'failed Board tests 20 m 00 s',
    'passed Build 2 5 m 00 s during Board tests',
  ]);
  expect(await lines(rows(head, 'pear'))).toEqual(['stopped Build 30 m 00 s', 'not run Board tests not run']);
  await expect(rows(head, 'Key')).toHaveText(['passed', 'failed', 'stopped', 'waited']);
  await expect(chosen(page)).toContainText('Board tests');
  await expect(panel(page, 'Board tests apple')).toContainText('commit 3f2a9c1');
  await expect(head).not.toContainText('waited 20 m');

  const axis = head.getByRole('group', { name: 'When each part ran' });
  const blocks = axis.getByRole('img');
  expect(await labels(blocks)).toEqual([
    'Build, waited, 30 m 00 s',
    'Build, passed, 10 m 00 s',
    'Board tests, failed, 20 m 00 s',
    'Build 2, passed, 5 m 00 s',
    'Build, stopped, 30 m 00 s',
  ]);
  const places = await blocks.evaluateAll((all) => all.map((block) => block.getBoundingClientRect()));
  const [wait, first, outer, inner, other] = places as [DOMRect, DOMRect, DOMRect, DOMRect, DOMRect];
  expect(other.left, 'the wait and the other build begin with the run').toBeCloseTo(wait.left, -1);
  expect(first.left, 'the build begins where its wait ends, in the middle of the run').toBeCloseTo(wait.right, -1);
  expect(outer.width / first.width, 'a part twice as long is twice as wide').toBeCloseTo(2, 0);
  expect(inner.top, 'a build inside a test run is below it').toBeGreaterThanOrEqual(outer.bottom);

  await rows(head, 'apple')
    .getByRole('link', { name: /^passed Build 10/ })
    .click();

  await expect(page).toHaveURL(runPage(JOB, '7', 'apple.compile'));
  await expect(head).toContainText(
    'Build waited 20 m 00 s for bench-1, in use by orchard #5, then 10 m 00 s for Build pear',
  );
});

for (const [name, address] of Object.entries({ 'a past': runPage(JOB, '7'), 'an unfinished': livePage(JOB, '7') })) {
  test(`leads to the run in Jenkins for as long as it is there: ${name} run`, async ({ page, souschef }) => {
    const jenkins = 'https://ci.example/job/group/job/orchard/7/';
    const given = (way: string | null): void => {
      gives(souschef, ended({ jenkins: way }));
      souschef.send(TOPIC, run({ jenkins: way }));
    };
    const way = headOf(page).getByRole('link', { name: 'Open in Jenkins', exact: true });
    given(jenkins);
    await page.goto(address);
    await expect(way).toHaveAttribute('href', jenkins);
    await expect(way).toHaveAttribute('target', '_blank');

    given(null);
    await page.reload();

    await expect(headOf(page)).toBeVisible();
    await expect(way).toHaveCount(0);
  });
}

test('shows a past run whose end nobody knows', async ({ page, souschef }) => {
  const builds = [build({ state: 'unknown', startedAt: at('09:10:00') })];
  const tests = [testRun({ state: 'passed', startedAt: at('09:30:00'), durationMs: 600_000 })];
  gives(souschef, ended({ state: 'unknown', endedAt: null, builds, tests }));

  await page.goto(runPage(JOB, '7'));

  const head = headOf(page);
  await expect(head).toContainText('how long is not recorded');
  expect(await lines(rows(head, 'apple'))).toEqual(['unknown Build not recorded', 'passed Board tests 10 m 00 s']);
  const blocks = head.getByRole('group', { name: 'When each part ran' }).getByRole('img');
  expect(await labels(blocks)).toEqual(['Board tests, passed, 10 m 00 s']);
  await expect(head, 'the axis ends with the last part that has an end').toContainText('40 m 00 s');
});

test('says in the words of Jenkins what a part waited for', async ({ page, souschef }) => {
  const waits = [{ from: at('09:00:00'), until: at('09:00:10'), holder: holder() }];
  gives(souschef, ended({ builds: [build({ state: 'passed', startedAt: at('09:00:10'), durationMs: 1000, waits })] }));

  await page.goto(runPage(JOB, '7'));

  await expect(headOf(page)).toContainText('Build waited 10 s: Waiting for next available executor.');
});

/** The run of each address, and the part that is then chosen. */
const choices: Record<string, { of: Partial<Run>; part?: string; is: string }> = {
  'the one that the address names': {
    of: {
      builds: [build({ state: 'failed', durationMs: 1000 })],
      tests: [testRun({ state: 'passed', durationMs: 2000 })],
    },
    part: 'apple.check',
    is: 'passed Board tests 2 s',
  },
  'the last that failed': {
    of: {
      builds: [build({ state: 'failed', durationMs: 1000 })],
      tests: [
        testRun({ state: 'failed', startedAt: at('11:31:00'), durationMs: 2000 }),
        testRun({ part: 'apple.soak', label: 'Soak', state: 'passed', startedAt: at('11:32:00'), durationMs: 3000 }),
      ],
    },
    is: 'failed Board tests 2 s',
  },
  'the last, where none failed': {
    of: {
      builds: [build({ state: 'passed', durationMs: 1000 })],
      tests: [testRun({ state: 'passed', startedAt: at('11:31:00'), durationMs: 2000 })],
    },
    part: 'apple.nothing',
    is: 'passed Board tests 2 s',
  },
};
for (const [name, { of, part, is }] of Object.entries(choices)) {
  test(`chooses a part at first: ${name}`, async ({ page, souschef }) => {
    gives(souschef, ended(of));

    await page.goto(runPage(JOB, '7', part));

    await expect(chosen(page)).toHaveCount(1);
    expect(await lines(chosen(page))).toEqual([is]);
  });
}

test('shows every result of a past test run in the order they ran, and each failure with its whole reason', async ({
  page,
  souschef,
}) => {
  const long = 'the arm is down\n\nassert 61.8 < 60';
  const results = [
    result({ name: 'test_back_after_a_fault[TST034]', order: 3, outcome: 'failed', ms: 62_000, reason: long }),
    result({
      test: 'holds',
      file: '',
      name: 'test_holds',
      order: 4,
      outcome: 'error',
      ms: 5000,
      reason: 'the rig is gone',
    }),
    result({ name: 'test_starts', order: 1 }),
    result({ name: 'test_dries', order: 2, outcome: 'skipped', ms: null }),
    result({ name: 'test_climbs', order: 5, ms: 2000 }),
    result({
      test: 'checks/board/test_wear.py::test_back_after_a_fault[TST034]',
      file: 'checks/board/test_wear.py',
      name: 'test_back_after_a_fault[TST034]',
      order: 6,
      outcome: 'failed',
      ms: 3000,
      reason: 'wet',
    }),
  ];
  gives(
    souschef,
    ended({ state: 'failed', tests: [testRun({ state: 'failed', durationMs: 71_000, total: 6, results })] }),
  );
  await page.goto(runPage(JOB, '7'));
  const shown = panel(page, 'Board tests apple');
  for (const text of ['1 m 11 s', '2 of 5', '3 failed', '1 skipped']) await expect(shown).toContainText(text);
  expect(await lines(rows(shown, 'Results'))).toEqual([
    'passed 1 Starts test_power.py 41 s',
    'skipped 2 Dries test_power.py skipped',
    'failed 3 Back after a fault TST034 test_power.py 1 m 02 s the arm is down assert 61.8 < 60',
    'error 4 Holds 5 s the rig is gone',
    'passed 5 Climbs test_power.py 2 s',
    'failed 6 Back after a fault TST034 test_wear.py 3 s wet',
  ]);
  const bars = shown.getByRole('group', { name: 'Time of each test' }).getByRole('button');
  expect(await labels(bars)).toEqual([
    'Starts, passed, 41 s',
    'Dries, skipped',
    'Back after a fault TST034, failed, 1 m 02 s',
    'Holds, error, 5 s',
    'Climbs, passed, 2 s',
    'Back after a fault TST034, failed, 3 s',
  ]);
  await expect(rows(shown, 'Key')).toHaveText(['passed', 'failed', 'skipped']);
});

const numbered = (count: number): string[] => Array.from({ length: count }, (_, i) => `line ${String(i + 1)}`);
/** Reasons, and as much of each as is shown until the whole is asked for. */
const reasons: Record<string, { reason: string; first: string; folds: boolean }> = {
  'has many lines': { reason: numbered(300).join('\n'), first: `${numbered(8).join(' ')}…`, folds: true },
  'has one line more than is shown': {
    reason: numbered(9).join('\n'),
    first: `${numbered(8).join(' ')}…`,
    folds: true,
  },
  'is one very long line': { reason: 'x'.repeat(5000), first: `${'x'.repeat(600)}…`, folds: true },
  'has as many lines as are shown': { reason: numbered(8).join('\n'), first: numbered(8).join(' '), folds: false },
  'is a line as long as is shown': { reason: 'x'.repeat(600), first: 'x'.repeat(600), folds: false },
};
/** Answers with a run of one test, which failed for this reason. */
const failsFor = (souschef: Souschef, reason: string): void => {
  const results = [result({ outcome: 'failed', reason })];
  const tests = [testRun({ state: 'failed', durationMs: 1000, total: 1, results })];
  gives(souschef, ended({ state: 'failed', tests }));
};
for (const [name, { reason, first, folds }] of Object.entries(reasons)) {
  test(`shows the whole reason of a failure, or offers it, where it ${name}`, async ({ page, souschef }) => {
    failsFor(souschef, reason);
    await page.goto(runPage(JOB, '7'));
    const shown = rows(panel(page, 'Board tests apple'), 'Results');
    await expect
      .poll(() => lines(shown))
      .toEqual([`failed 1 Boots test_power.py 41 s ${first}${folds ? ' Show the whole reason' : ''}`]);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(over, 'the page is wider than the window').toBeLessThanOrEqual(0);
  });
}
for (const [name, { reason, first }] of Object.entries(reasons).filter(([, { folds }]) => folds)) {
  test(`shows the whole reason of a failure on demand, where it ${name}`, async ({ page, souschef }) => {
    const whole = reason.replaceAll('\n', ' ');
    failsFor(souschef, reason);
    await page.goto(runPage(JOB, '7'));
    const shown = rows(panel(page, 'Board tests apple'), 'Results');
    const opens = shown.getByRole('button', { name: 'Show the whole reason' });
    await expect(opens).toHaveAttribute('aria-expanded', 'false');

    await opens.click();

    const closes = shown.getByRole('button', { name: 'Show less' });
    await expect(closes).toHaveAttribute('aria-expanded', 'true');
    expect(await lines(shown)).toEqual([`failed 1 Boots test_power.py 41 s ${whole} Show less`]);
    await closes.click();
    await expect.poll(() => lines(shown)).toEqual([`failed 1 Boots test_power.py 41 s ${first} Show the whole reason`]);
  });
}

test('leaves the whole reason of a failure open while a test run goes on', async ({ page, souschef }) => {
  const failed = result({ outcome: 'failed', reason: numbered(20).join('\n') });
  const whole = `failed 1 Boots test_power.py 41 s ${numbered(20).join(' ')} Show less`;
  souschef.send(TOPIC, run({ tests: [testRun({ total: 3, results: [failed] })] }));
  await page.goto(livePage(JOB, '7'));
  const shown = rows(panel(page, 'Board tests apple'), 'Results');
  await shown.getByRole('button', { name: 'Show the whole reason' }).click();
  await expect.poll(() => lines(shown)).toEqual([whole]);

  souschef.send(
    TOPIC,
    run({ tests: [testRun({ total: 3, results: [failed, result({ name: 'test_dries', order: 2 })] })] }),
  );

  await expect.poll(() => lines(shown)).toEqual([whole, 'passed 2 Dries test_power.py 41 s']);
});

/** Results that leave tests out, and what is and what is not said of them then. */
const partial: Record<string, { of: Parameters<typeof testRun>[0]; says: string[]; lists: string[]; never: RegExp }> = {
  'it was cut short': {
    of: {
      state: 'stopped',
      total: 9,
      results: [
        result({ startedAt: at('09:00:01') }),
        result({ name: 'test_holds', order: 2, outcome: 'unfinished', ms: null, startedAt: at('09:00:42') }),
      ],
    },
    says: ['7 of 9 tests not recorded'],
    lists: ['passed 1 Boots test_power.py 41 s', 'unfinished 2 Holds test_power.py unfinished'],
    never: /none failed|2 passed| of 2/,
  },
  'it broke down though no test failed': {
    of: { state: 'failed', total: 31, results: [result({ startedAt: at('09:00:01') })] },
    says: ['30 of 31 tests not recorded', 'broke down'],
    lists: ['passed 1 Boots test_power.py 41 s'],
    never: /none failed|0 failed/,
  },
  'only its failures have names': {
    of: { state: 'failed', total: 30, results: [result({ outcome: 'failed', reason: 'wet' })] },
    says: ['29 of 30 tests not recorded', '1 failed'],
    lists: ['failed Boots test_power.py 41 s wet'],
    never: /0 of 1|29 passed|0 passed/,
  },
  'every test failed': {
    of: {
      state: 'failed',
      results: [
        result({ outcome: 'failed', reason: 'wet' }),
        result({ name: 'test_holds', order: 2, outcome: 'error', reason: 'the rig is gone' }),
      ],
    },
    says: ['0 of 2', '2 failed'],
    lists: ['failed 1 Boots test_power.py 41 s wet', 'error 2 Holds test_power.py 41 s the rig is gone'],
    never: /0 passed|none failed|broke down/,
  },
  'every test was skipped': {
    of: {
      state: 'passed',
      results: [
        result({ outcome: 'skipped', ms: null }),
        result({ name: 'test_holds', order: 2, outcome: 'skipped', ms: null }),
      ],
    },
    says: ['none carried out', '2 skipped'],
    lists: ['skipped 1 Boots test_power.py skipped', 'skipped 2 Holds test_power.py skipped'],
    never: /\d of \d|%|NaN|0 passed/,
  },
  'nobody knows how many tests there were': {
    of: { state: 'passed', total: null, results: [result()] },
    says: ['number of tests not recorded'],
    lists: ['passed 1 Boots test_power.py 41 s'],
    never: / of \d|none failed|%/,
  },
  'nothing failed': {
    of: { state: 'passed', total: 1, results: [result()] },
    says: ['1 of 1', 'none failed'],
    lists: ['passed 1 Boots test_power.py 41 s'],
    never: /not rec/,
  },
  'it ended before its first test': {
    of: { state: 'stopped', total: 9, results: [] },
    says: ['Not recorded'],
    lists: [],
    never: /none failed| of /,
  },
  'it broke down before its first test': {
    of: { state: 'failed', total: 9, results: [] },
    says: ['Not recorded', 'broke down'],
    lists: [],
    never: /none failed|0 failed| of /,
  },
};
for (const [name, { of, says, lists, never }] of Object.entries(partial)) {
  test(`says what the results of a past test run are worth: ${name}`, async ({ page, souschef }) => {
    gives(souschef, ended({ tests: [testRun({ durationMs: 60_000, ...of })] }));

    await page.goto(runPage(JOB, '7'));

    const shown = panel(page, 'Board tests apple');
    for (const text of says) await expect(shown).toContainText(text);
    expect(await lines(rows(shown, 'Results'))).toEqual(lists);
    await expect(shown).not.toContainText(never, { useInnerText: true });
  });
}

test('shows what is left to each limit, the thinnest first, and the requirement behind it', async ({
  page,
  souschef,
}) => {
  const values = [
    value(),
    value({ name: 'noise', value: 12, unit: 'dB', limits: [], left: null, standing: null }),
    value({ name: 'stalls', value: 0, unit: null, limits: [max(0, 'SRS007', 0)], left: null }),
    value({
      name: 'supply',
      value: 4.9,
      unit: 'V',
      limits: [max(5, 'SRS001', 5 - 4.9), min(4.5, 'SRS002', 4.9 - 4.5)],
      left: 0.02,
      standing: 'close',
    }),
  ];
  const others = [
    value({ name: 'wake time', value: 75, limits: [max(60, null, -15)], left: -0.25, standing: 'beyond' }),
    value({ name: 'resets', value: 3, unit: null, limits: [max(0, 'SRS007', -3)], left: null, standing: 'beyond' }),
  ];
  const results = [
    result({ name: 'test_boots[SRS012]', values }),
    result({ name: 'test_wakes[TST031]', order: 2, values: others }),
  ];
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 60_000, results })] }));

  await page.goto(runPage(JOB, '7'));

  const shown = panel(page, 'Room left to each limit');
  await expect(rows(shown, 'Measured values')).toHaveCount(6);
  expect(await lines(rows(shown, 'Measured values'))).toEqual([
    'resets Wakes TST031 test_power.py 3 beyond at most 0 SRS007 3 beyond',
    'wake time Wakes TST031 test_power.py 75 s −25 % at most 60 s requirement not recorded 15 s beyond',
    'supply Boots SRS012 test_power.py 4.9 V 2 % at most 5 V SRS001 0.1 V left at least 4.5 V SRS002 0.4 V left',
    'boot time Boots test_power.py 40 s 33 % at most 60 s SRS012 20 s left',
    'noise Boots SRS012 test_power.py 12 dB limit not recorded',
    'stalls Boots SRS012 test_power.py 0 at most 0 SRS007 0 left',
  ]);
  await expect(rows(shown, 'Key')).toHaveText(['limit', 'close to the limit', 'beyond the limit']);
});

test('tells values of one name apart by the test that measured each, and its file', async ({ page, souschef }) => {
  const stalls = value({ name: 'stalls', value: 0, unit: null, limits: [max(0, 'SRS008', 0)], left: null });
  const values = [value(), stalls];
  const results = [
    result({ values }),
    result({ test: 'wear', file: 'checks/board/test_wear.py', order: 2, values }),
    result({ test: 'holds', file: '', name: 'test_holds', order: 3, values }),
  ];
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 60_000, total: 3, results })] }));

  await page.goto(runPage(JOB, '7'));

  await expect
    .poll(() => lines(rows(panel(page, 'Room left to each limit'), 'Measured values')))
    .toEqual([
      'boot time Boots test_power.py 40 s 33 % at most 60 s SRS012 20 s left',
      'boot time Boots test_wear.py 40 s 33 % at most 60 s SRS012 20 s left',
      'boot time Holds 40 s 33 % at most 60 s SRS012 20 s left',
      'stalls Boots test_power.py 0 at most 0 SRS008 0 left',
      'stalls Boots test_wear.py 0 at most 0 SRS008 0 left',
      'stalls Holds 0 at most 0 SRS008 0 left',
    ]);
});

/** A path too long for its row, whose beginning and ending are shown. */
const LONG = 'out/orchard-image-apple-20300115090000.rootfs.wic.zst.sha256';
/** What is known of the log and the files of a run, and what is then said of them. */
const held: Record<string, { of: Partial<Run>; holds: string[]; offers: string[]; log: string; opens: string[] }> = {
  'all kept': {
    of: {
      files: [
        { path: 'out/first disk#1.img', size: 3.5 * 2 ** 30, image: true, deleted: false },
        { path: 'report.xml', size: null, image: false, deleted: false },
        { path: LONG, size: 812, image: false, deleted: false },
      ],
    },
    holds: [
      'out/first disk#1.img 3.5 GiB Download',
      'report.xml not recorded Download',
      `${LONG.slice(0, 24)}…${LONG.slice(-24)} 812 B Download`,
    ],
    offers: ['out/first disk#1.img', 'report.xml', LONG],
    log: 'Open the log',
    opens: [LOG],
  },
  'some deleted, and the log with them': {
    of: {
      log: 'deleted',
      files: [
        { path: 'out/disk.img', size: 812, image: true, deleted: true },
        { path: 'report.xml', size: 812, image: false, deleted: false },
      ],
    },
    holds: ['out/disk.img 812 B deleted', 'report.xml 812 B Download'],
    offers: ['report.xml'],
    log: 'Jenkins has deleted this log.',
    opens: [],
  },
};
for (const [name, { of, holds, offers, log, opens }] of Object.entries(held)) {
  test(`offers the log and the files: ${name}`, async ({ page, souschef }) => {
    gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, results: [result()] })], ...of }));

    await page.goto(runPage(JOB, '7'));

    await expect(panel(page, 'Files of this run')).toHaveText(
      new RegExp(`^Files of this run\\s*${String(holds.length)}$`),
      {
        useInnerText: true,
      },
    );
    const list = await files(page);
    await expect(list).toHaveCount(holds.length);
    expect(await lines(list)).toEqual(holds);
    expect(await leadsTo(list.getByRole('link', { name: 'Download' }))).toEqual(
      offers.map((path) => fileOf(JOB, '7', path)),
    );
    await expect(panel(page, 'Log of this run')).toContainText(log);
    expect(await leadsTo(panel(page, 'Log of this run').getByRole('link'))).toEqual(opens);
  });
}

/** Runs without a file to offer, and why there is none. */
const without: Record<string, { of: Run; live?: boolean; heads: string; says: string }> = {
  'it kept none': { of: ended(), heads: 'none', says: 'This run kept no files.' },
  'they went before Souschef came': {
    of: ended({ filesGoneEarly: true }),
    heads: '',
    says: 'This run kept files that Jenkins deleted before Souschef saw them.',
  },
  'nobody knows': { of: ended({ files: null }), heads: '', says: 'Not recorded' },
  'it goes on': { of: run(), live: true, heads: 'none', says: 'No files yet.' },
};
for (const [name, { of, live, heads, says }] of Object.entries(without)) {
  test(`says why a run has no files to offer: ${name}`, async ({ page, souschef }) => {
    gives(souschef, of);
    souschef.send(TOPIC, of);

    await page.goto((live ? livePage : runPage)(JOB, '7'));

    await expect(panel(page, 'Files of this run')).toHaveText(new RegExp(`^Files of this run\\s*${heads}$`), {
      useInnerText: true,
    });
    const shown = await unfold(page, 'Files of this run');
    await expect(shown).toContainText(says, { useInnerText: true });
    await expect(shown.getByRole('listitem')).toHaveCount(0);
  });
}

test('keeps offering what Jenkins holds while Jenkins is out of reach', async ({ page, souschef }) => {
  const file = { path: 'report.xml', size: 812, image: false, deleted: false };
  souschef.send('status', status({ jenkins: { ok: false, error: 'down', at: at('11:58:00') } }));
  gives(souschef, ended({ files: [file] }));

  await page.goto(runPage(JOB, '7'));

  const list = await files(page);
  await expect(list).toHaveCount(1);
  expect(await lines(list)).toEqual(['report.xml 812 B Download']);
  await expect(page.getByRole('link', { name: 'Open the log' })).toBeVisible();
});

test('shows a run to its end while someone watches, with the same part chosen', async ({ page, souschef }) => {
  const baked = build({ state: 'passed', startedAt: at('11:10:00'), durationMs: 1_200_000 });
  const waits = testRun({
    state: 'waiting',
    startedAt: null,
    holder: holder({ kind: 'part', parts: ['apple.compile'] }),
    waits: [{ from: at('11:00:00'), until: null, holder: holder({ kind: 'part', parts: ['apple.compile'] }) }],
  });
  const later = testRun({ part: 'apple.soak', label: 'Soak', state: 'waiting', startedAt: null, holder: holder() });
  const shown = panel(page, 'Board tests apple');
  const head = headOf(page);
  const goes = (tests: Run['tests'], over: Partial<Run> = {}): void => {
    souschef.send(TOPIC, run({ builds: [baked], tests, ...over }));
  };
  souschef.send(TOPIC, run({ builds: [build()], tests: [waits, later] }));
  await page.goto(livePage(JOB, '7', 'apple.check'));
  await expect(head).toContainText('running 1 h 00 m');
  await expect(head).toContainText('Board tests waited 1 h 00 m for Build');
  await expect(shown).toContainText('Waiting after Build');

  const first = result({ name: 'test_starts', order: 1 });
  goes([testRun({ results: [first] }), later]);
  await expect.poll(() => lines(rows(shown, 'Results'))).toEqual(['passed 1 Starts test_power.py 41 s']);
  await expect(shown).toContainText('1 of 2');

  const second = result({ name: 'test_dries', order: 2, outcome: 'failed', ms: 1000, reason: 'wet' });
  goes([testRun({ state: 'failed', durationMs: 1_500_000, results: [second, first] }), later]);
  await expect
    .poll(() => lines(rows(shown, 'Results')))
    .toEqual(['passed 1 Starts test_power.py 41 s', 'failed 2 Dries test_power.py 1 s wet']);
  await expect.poll(() => lines(chosen(page))).toEqual(['failed Board tests 25 m 00 s']);

  goes(
    [
      testRun({ state: 'failed', durationMs: 1_500_000, results: [second, first] }),
      { ...later, state: 'notrun', holder: null },
    ],
    { state: 'failed', endedAt: at('12:00:00') },
  );
  await expect(head).toContainText('took 1 h 00 m');
  await expect
    .poll(() => lines(rows(head, 'apple')))
    .toEqual(['passed Build 20 m 00 s', 'failed Board tests 25 m 00 s', 'not run Soak not run']);
  await expect.poll(() => lines(chosen(page))).toEqual(['failed Board tests 25 m 00 s']);
});

test('shows how far a build is and which steps it is on', async ({ page, souschef }) => {
  const working = [
    { software: 'lib', step: 'compile', since: at('11:59:13') },
    { software: 'kernel', step: 'compile', since: at('11:41:40') },
    { software: 'font', step: 'package', since: null },
    { software: 'app', step: 'configure', since: at('11:58:58') },
    { software: 'icon', step: 'fetch', since: at('11:59:59') },
    { software: 'tool', step: 'install', since: at('11:59:50') },
  ];
  souschef.send(TOPIC, run({ builds: [build({ steps: { done: 5297, total: 5298 }, working })] }));
  await page.goto(livePage(JOB, '7'));
  const shown = panel(page, 'Build apple');
  const steps = rows(shown, 'Steps on now');
  const longest = ['kernel compile 18 m 20 s', 'app configure 1 m 02 s', 'lib compile 47 s', 'tool install 10 s'];
  await expect(shown).toContainText('running 30 m 00 s');
  await expect(shown).toContainText('99 %');
  await expect(shown).toContainText('5,297 of 5,298 steps');
  await expect(steps).toHaveCount(6);
  expect(await lines(steps)).toEqual([...longest, 'icon fetch 1 s', 'font package not recorded']);
});

test('says that a build is between two steps', async ({ page, souschef }) => {
  souschef.send(TOPIC, run({ builds: [build()] }));

  await page.goto(livePage(JOB, '7'));

  await expect(panel(page, 'Build apple')).toContainText('Between steps');
});

test('shows how far a test run is, and each test so far in the order they ran', async ({ page, souschef }) => {
  const reason = 'AssertionError: back after 61.8 s\nassert 61.8 < 60';
  const results = [
    result({ name: 'TestPower::test_back_after_a_fault[TST034]', order: 2, outcome: 'failed', ms: 61_800, reason }),
    result({ name: 'test_holds', order: 4, outcome: 'error', ms: 5000, reason: 'the rig is gone' }),
    result({ name: 'test_starts', order: 1 }),
    result({ name: 'test_dries', order: 3, outcome: 'skipped', ms: null }),
    result({ name: 'test_climbs', order: 5, ms: 2000 }),
    result({ name: 'test_boots[TST035]', order: 6, outcome: 'running', ms: null, startedAt: at('11:59:48') }),
  ];
  souschef.send(TOPIC, run({ tests: [testRun({ total: 31, results })] }));
  await page.goto(livePage(JOB, '7'));
  const shown = panel(page, 'Board tests apple');
  await expect(shown).toContainText('running 30 m 00 s');
  await expect(shown).toContainText('5 of 31');
  await expect(shown).toContainText('2 failed');
  expect(await lines(rows(shown, 'Test on now'))).toEqual(['Boots TST035 12 s']);
  const bars = shown.getByRole('group', { name: 'Time of each test' }).getByRole('button');
  expect(await labels(bars)).toEqual([
    'Starts, passed, 41 s',
    'Back after a fault TST034, failed, 1 m 02 s',
    'Dries, skipped',
    'Holds, error, 5 s',
    'Climbs, passed, 2 s',
    'Boots TST035, running, 12 s',
  ]);
  await expect(rows(shown, 'Key')).toHaveText(['passed', 'failed', 'skipped', 'on now', 'still to come']);

  expect(await lines(rows(shown, 'Results'))).toEqual([
    'passed 1 Starts test_power.py 41 s',
    'failed 2 Back after a fault TST034 test_power.py 1 m 02 s AssertionError: back after 61.8 s assert 61.8 < 60',
    'skipped 3 Dries test_power.py skipped',
    'error 4 Holds test_power.py 5 s the rig is gone',
    'passed 5 Climbs test_power.py 2 s',
    'running 6 Boots TST035 test_power.py 12 s',
  ]);
});

test('names no failure while there is none, and only what is in view', async ({ page, souschef }) => {
  souschef.send(TOPIC, run({ tests: [testRun({ total: 1, results: [result()] })] }));

  await page.goto(livePage(JOB, '7'));

  const shown = panel(page, 'Board tests apple');
  await expect(shown).toContainText('1 of 1');
  await expect(shown).toContainText('none failed');
  await expect(shown).toContainText('Between tests');
  await expect(rows(shown, 'Key')).toHaveText(['passed']);
});

/** The tests of a run, each to be opened. */
const opener = (page: Page, name: RegExp): Locator =>
  panel(page, 'Board tests apple').getByRole('list', { name: 'Results', exact: true }).getByRole('button', { name });
const bar = (page: Page, name: RegExp): Locator =>
  panel(page, 'Board tests apple').getByRole('group', { name: 'Time of each test' }).getByRole('button', { name });
const opened = (page: Page): Locator =>
  panel(page, 'Board tests apple').getByRole('group', { name: 'This test', exact: true });
/** More tests than a window holds; the last has failed and measured a value. */
const many = [
  ...Array.from({ length: 40 }, (_, i) => result({ name: `test_step_${String(i + 1)}`, order: i + 1 })),
  result({ name: 'test_wakes[TST031]', order: 41, outcome: 'failed', reason: 'late', values: [value()] }),
];

/** What one can press to open a test, besides its row. */
const pressValue = (page: Page): Promise<void> =>
  rows(panel(page, 'Room left to each limit'), 'Measured values')
    .getByRole('button', { name: /^boot time/ })
    .click();
const ways: Record<string, (page: Page) => Promise<void>> = {
  'its bar': (page) => bar(page, /^Wakes/).click(),
  'its bar, from the keyboard': (page) => bar(page, /^Wakes/).press('Enter'),
  'a value it measured': pressValue,
  'a value it measured, while the tests are folded': async (page) => {
    await panel(page, 'Board tests apple').getByRole('button', { name: 'Board tests apple', exact: true }).click();
    await expect(opener(page, /Wakes/)).toHaveCount(0);
    await pressValue(page);
  },
};
for (const [name, press] of Object.entries(ways)) {
  test(`opens a test at its place among the others: ${name}`, async ({ page, souschef }) => {
    gives(souschef, ended({ tests: [testRun({ state: 'failed', durationMs: 1000, total: 41, results: many })] }));
    await page.goto(runPage(JOB, '7'));
    await expect(opener(page, /Wakes/)).toHaveAttribute('aria-expanded', 'false');
    await page.evaluate(() => {
      window.scrollTo(0, 0);
    });
    await expect(opener(page, /Wakes/)).not.toBeInViewport();

    await press(page);

    await expect(opener(page, /Wakes/)).toHaveAttribute('aria-expanded', 'true');
    await expect(opener(page, /Wakes/)).toBeInViewport();
    await expect(opener(page, /Wakes/)).toBeFocused();
    await expect(opened(page)).toContainText('41 of 41');

    await press(page);
    await expect(opener(page, /Wakes/), 'it leads there again').toHaveAttribute('aria-expanded', 'true');
  });
}

test('shows a test that it finds further up below the title of the page on a phone', async ({ page, souschef }) => {
  await page.setViewportSize(PHONE);
  const rests = result({ name: 'test_rests', order: 20, values: [value({ name: 'rest time' })] });
  const results = many.with(19, rests);
  gives(souschef, ended({ tests: [testRun({ state: 'failed', durationMs: 1000, total: 41, results })] }));
  await page.goto(runPage(JOB, '7'));
  const measured = rows(panel(page, 'Room left to each limit'), 'Measured values');
  const title = page.locator('.title');
  const edges = (of: Locator): Promise<DOMRect> => of.evaluate((one) => one.getBoundingClientRect());

  await measured.getByRole('button', { name: /^rest time/ }).click();

  await expect(opener(page, /Rests/)).toBeFocused();
  const { bottom } = await edges(title);
  expect(bottom, 'the title stays at the top').toBeGreaterThan(0);
  expect((await edges(opener(page, /Rests/))).top, 'the title covers the test').toBeGreaterThanOrEqual(bottom);
  await expect(opener(page, /Rests/)).toBeInViewport({ ratio: 1 });
});

test('opens one test at a time, and shuts it when it is pressed again', async ({ page, souschef }) => {
  const results = [result(), result({ name: 'test_dries', order: 2 })];
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, results })] }));
  await page.goto(runPage(JOB, '7'));
  await expect(opened(page)).toHaveCount(0);

  await opener(page, /Boots/).click();
  await expect(opened(page)).toContainText('test_boots');

  await opener(page, /Dries/).click();
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('test_dries');
  await expect(opener(page, /Boots/)).toHaveAttribute('aria-expanded', 'false');

  await opener(page, /Dries/).click();
  await expect(opened(page)).toHaveCount(0);
  await expect(opener(page, /Dries/)).toHaveAttribute('aria-expanded', 'false');
});

test('tells a test that ran twice in one test run apart', async ({ page, souschef }) => {
  const again = result({ order: 3, ms: 2000, values: [value()] });
  const results = [result(), result({ name: 'test_dries', order: 2 }), again];
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, total: 3, results })] }));

  await page.goto(testPage(JOB, '7', 'apple.check', again.test));
  await expect(opened(page), 'its address opens the first').toContainText('1 of 3');

  await opener(page, /Boots.* 2 s/).click();
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('3 of 3');

  await bar(page, /^Boots, passed, 41 s/).click();
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('1 of 3');

  await rows(panel(page, 'Room left to each limit'), 'Measured values').getByRole('button').click();
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('3 of 3');
});

test('opens the first time that a test failed where its address names one that ran more than once', async ({
  page,
  souschef,
}) => {
  const results = [
    result(),
    result({ order: 2, outcome: 'error', reason: 'the rig is gone' }),
    result({ order: 3, outcome: 'failed', reason: 'late' }),
  ];
  gives(souschef, ended({ tests: [testRun({ state: 'failed', durationMs: 1000, total: 3, results })] }));

  await page.goto(testPage(JOB, '7', 'apple.check', result().test));

  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('2 of 3');
});

test('opens no test by a key that only passes its bar', async ({ page, souschef }) => {
  const results = [result({ order: 1 }), result({ name: 'test_wakes', order: 2 })];
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, results })] }));
  await page.goto(runPage(JOB, '7'));

  await bar(page, /^Boots/).press('Tab');

  await expect(bar(page, /^Wakes/)).toBeFocused();
  await expect(opened(page)).toHaveCount(0);
});

test('has an address for a test, which opens it once and in view', async ({ page, souschef }) => {
  const wakes = result({ name: 'test_wakes[a&b=c+1%20]', order: 41, outcome: 'failed', reason: 'late' });
  const board = testRun({ state: 'failed', durationMs: 1000, total: 41, results: [...many.slice(0, 40), wakes] });
  const host = testRun({
    part: 'apple.host',
    label: 'Host tests',
    state: 'failed',
    durationMs: 1000,
    results: [wakes],
  });
  const address = testPage(JOB, '7', board.part, wakes.test);
  gives(souschef, ended({ tests: [board, host] }));

  await page.goto(address);

  await expect(opener(page, /Wakes/)).toHaveAttribute('aria-expanded', 'true');
  await expect(opener(page, /Wakes/)).toBeInViewport();
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page)).toContainText('41 of 41');

  await opener(page, /Step 40/).click();
  await expect(opened(page)).toContainText('test_step_40');
  await expect(page, 'pressing another leaves the address').toHaveURL(address);

  gives(souschef, ended({ tests: [{ ...board, durationMs: 62_000 }, host] }));
  souschef.send('status', status({ history: 2 }));
  await expect(panel(page, 'Board tests apple')).toContainText('1 m 02 s');
  await expect(opened(page), 'what one has opened since stays open').toContainText('test_step_40');
});

test('shows a run as ever where the address names a test that it does not hold', async ({ page, souschef }) => {
  gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, total: 1, results: [result()] })] }));

  await page.goto(testPage(JOB, '7', 'apple.check', 'checks/board/test_power.py::test_gone'));

  await expect(opener(page, /Boots/)).toHaveAttribute('aria-expanded', 'false');
  await expect(opened(page)).toHaveCount(0);
});

/** A test, and what it says once it is opened; it is the third of five, each with times of its own. */
const tellings: Record<string, { of: Partial<Result>; total?: number; live?: boolean; says: string }> = {
  'one that measured much, and recorded no requirement': {
    of: {
      name: 'TestPower::test_back_after_a_fault[TST034]',
      outcome: 'failed',
      startedAt: at('09:01:12'),
      ms: 62_000,
      reason: 'late',
      values: [
        value({ name: 'wake time', value: 75, limits: [max(60, 'SRS012', -15)] }),
        value({
          name: 'supply',
          value: 4.9,
          unit: 'V',
          limits: [max(5, 'SRS001', 0.1), min(4.5, 'SRS012', 0.4)],
        }),
        value({ name: 'peak', value: 12, limits: [], left: null, standing: null }),
        value({ name: 'peak', value: 512, unit: 'MB', limits: [], left: null, standing: null }),
      ],
    },
    says:
      'Name TestPower::test_back_after_a_fault[TST034] File checks/board/test_power.py ' +
      'Place 3 of 5 Started 09:01:12 Took 1 m 02 s Outcome failed Measured ' +
      'wake time 75 s at most 60 s SRS012 15 s beyond ' +
      'supply 4.9 V at most 5 V SRS001 0.1 V left at least 4.5 V SRS012 0.4 V left ' +
      'peak 12 s limit not recorded peak 512 MB limit not recorded Open the log at this test',
  },
  'one of which little is known': {
    of: { ms: null },
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 5 Started not recorded Took not recorded ' +
      'Outcome passed Open the log',
  },
  'one whose length is not known': {
    of: { ms: null, startedAt: at('09:01:12') },
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 5 Started 09:01:12 Took not recorded ' +
      'Outcome passed Open the log at this test',
  },
  'one that has ended while others go on': {
    of: { ms: 9000, startedAt: at('11:50:12') },
    total: 31,
    live: true,
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 31 Started 11:50:12 Took 9 s Outcome passed ' +
      'Open the log at this test',
  },
  'one with a limit of no recorded requirement': {
    of: { values: [value({ limits: [max(60, null, 20)] })] },
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 5 Started not recorded Took 41 s Outcome passed ' +
      'Measured boot time 40 s at most 60 s requirement not recorded 20 s left Open the log',
  },
  'one that recorded a requirement and measured nothing': {
    of: { requirement: 'SRS030' },
    says:
      'Name test_boots File checks/board/test_power.py Requirement SRS030 Place 3 of 5 Started not recorded ' +
      'Took 41 s Outcome passed Open the log',
  },
  'one that recorded a requirement and measured a value without a limit': {
    of: { requirement: 'SRS030', values: [value({ limits: [], left: null, standing: null })] },
    says:
      'Name test_boots File checks/board/test_power.py Requirement SRS030 Place 3 of 5 Started not recorded ' +
      'Took 41 s Outcome passed Measured boot time 40 s limit not recorded Open the log',
  },
  'one that recorded another requirement than that of its limit': {
    of: {
      requirement: 'SRS030',
      values: [value(), value({ name: 'wake time', limits: [max(60, 'SRS030', 20)] })],
    },
    says:
      'Name test_boots File checks/board/test_power.py Requirement SRS030 Place 3 of 5 Started not recorded ' +
      'Took 41 s Outcome passed Measured boot time 40 s at most 60 s SRS012 20 s left ' +
      'wake time 40 s at most 60 s SRS030 20 s left Open the log',
  },
  'one whose place is not known': {
    of: {},
    total: 30,
    says: 'Name test_boots File checks/board/test_power.py Started not recorded Took 41 s Outcome passed Open the log',
  },
  'one that was skipped': {
    of: { outcome: 'skipped', ms: null, startedAt: at('09:01:12') },
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 5 Started 09:01:12 Outcome skipped ' +
      'Open the log at this test',
  },
  'the one on now': {
    of: { outcome: 'running', ms: null, startedAt: at('11:59:48') },
    total: 31,
    live: true,
    says:
      'Name test_boots File checks/board/test_power.py Place 3 of 31 Started 11:59:48 Took 12 s Outcome on now ' +
      'Open the log at this test',
  },
};
for (const [name, { of, total = 5, live, says }] of Object.entries(tellings)) {
  test(`says all that is known of an opened test: ${name}`, async ({ page, souschef }) => {
    const others = [1, 2, 4, 5].map((order) =>
      result({
        name: `test_other_${String(order)}`,
        order,
        startedAt: at(`08:0${String(order)}:00`),
        ms: order * 1000,
      }),
    );
    const results = [...(live ? others.slice(0, 2) : others), result({ order: 3, ...of })];
    gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, total, results })] }));
    souschef.send(TOPIC, run({ tests: [testRun({ total, results })] }));
    await page.goto((live ? livePage : runPage)(JOB, '7'));

    await opener(page, /Boots|Back after/).click();

    await expect.poll(() => lines(opened(page))).toEqual([says]);
  });
}

test('leaves an opened test open while its test run goes on and ends', async ({ page, souschef }) => {
  const on = result({ outcome: 'running', ms: null, startedAt: at('11:59:48') });
  const over = result({ startedAt: at('11:59:48'), ms: 9000 });
  const next = result({ name: 'test_dries', order: 2, startedAt: at('11:59:57'), ms: 2000 });
  souschef.send(TOPIC, run({ tests: [testRun({ results: [on] })] }));
  await page.goto(livePage(JOB, '7'));
  await opener(page, /Boots/).click();
  await expect(opened(page)).toContainText('on now');

  const builds = [build({ part: 'pear.compile', machine: 'pear', startedAt: at('11:59:58') })];
  souschef.send(TOPIC, run({ builds, tests: [testRun({ results: [over, next] })] }));
  await expect(headOf(page), 'another part has begun').toContainText('pear');
  await expect(opener(page, /Dries/)).toBeVisible();
  await expect(opened(page)).toContainText(/Took\s+9 s\s+Outcome\s+passed/, { useInnerText: true });

  const tests = [testRun({ state: 'passed', durationMs: 11_000, results: [over, next] })];
  souschef.send(TOPIC, run({ builds, tests }));
  await expect(panel(page, 'Room left to each limit')).toBeVisible();
  await expect(opener(page, /Boots/)).toHaveAttribute('aria-expanded', 'true');
  await expect(opened(page)).toContainText('test_boots');
});

for (const live of [false, true]) {
  test(`leads to the place of a test in the log of ${live ? 'an unfinished' : 'a past'} run`, async ({
    page,
    souschef,
  }) => {
    const name = 'test_back-to-back[TST034]';
    const begins = (time: string): string => `[2030-01-15T${time}Z] checks/board/test_power.py::${name} `;
    const filling = Array.from({ length: 500 }, (_, i) => `[2030-01-15T09:00:00.000Z] line ${String(i)}`);
    const begun = { apple: '09:01:12.346', pear: '09:01:12.345' };
    const log = [...filling, begins(begun.pear), ...filling, begins(begun.apple), ...filling].join('\n');
    await page.context().route(
      (url) => url.pathname === LOG,
      (route) => route.fulfill({ contentType: 'text/plain; charset=utf-8', body: log }),
    );
    const tests = Object.entries(begun).map(([machine, time]) =>
      testRun({
        part: `${machine}.check`,
        machine,
        state: 'passed',
        durationMs: 1000,
        total: 1,
        results: [result({ name, startedAt: at(time) })],
      }),
    );
    gives(souschef, ended({ tests }));
    souschef.send(TOPIC, run({ tests }));
    const inView = (reading: Page, line: string): Promise<boolean> =>
      reading.evaluate((text) => {
        const shown = document.querySelector('pre')?.firstChild;
        const from = shown?.textContent?.indexOf(text) ?? -1;
        if (!shown || from < 0) return false;
        const range = document.createRange();
        range.setStart(shown, from);
        range.setEnd(shown, from + text.length);
        const { top, bottom } = range.getBoundingClientRect();
        return top >= 0 && bottom <= window.innerHeight;
      }, line);

    for (const [machine, own, other] of [
      ['apple', begun.apple, begun.pear],
      ['pear', begun.pear, begun.apple],
    ] as const) {
      const shown = panel(page, `Board tests ${machine}`);
      await page.goto((live ? livePage : runPage)(JOB, '7', `${machine}.check`));
      await rows(shown, 'Results')
        .getByRole('button', { name: /Back-to-back/ })
        .click();
      const arrives = page.context().waitForEvent('page');
      await shown.getByRole('link', { name: 'Open the log at this test', exact: true }).click();
      const reading = await arrives;

      await expect.poll(() => inView(reading, begins(own)), machine).toBe(true);
      expect(await inView(reading, begins(other)), 'the same test on the other kind of machine').toBe(false);
    }
  });
}

/** What an opened test has of a log in which its place is not known, or that is gone. */
const logs: Record<string, { of: Partial<Run>; startedAt: number | null; says: string; to: string[] }> = {
  'nobody knows where in it': { of: {}, startedAt: null, says: 'Open the log', to: [LOG] },
  'it was deleted': {
    of: { log: 'deleted' },
    startedAt: at('09:01:12'),
    says: 'Jenkins has deleted this log.',
    to: [],
  },
};
for (const [name, { of, startedAt, says, to }] of Object.entries(logs)) {
  test(`offers of the log of a test what there is: ${name}`, async ({ page, souschef }) => {
    const results = [result({ startedAt })];
    gives(souschef, ended({ tests: [testRun({ state: 'passed', durationMs: 1000, total: 1, results })], ...of }));
    await page.goto(runPage(JOB, '7'));

    await opener(page, /Boots/).click();

    await expect(opened(page)).toContainText(says);
    expect(await leadsTo(opened(page).getByRole('link'))).toEqual(to);
  });
}

/** What the test that is on has written, in the panel of its test run. */
const OUTPUT = getGetTestOutputUrl(JOB, '7', 'apple.check');
const onNow = (page: Page): Locator => rows(panel(page, 'Board tests apple'), 'Test on now').getByRole('button');
const printed = (page: Page): Locator =>
  panel(page, 'Board tests apple').getByRole('region', { name: 'What this test prints', exact: true });
const askedForOutput = (souschef: Souschef): number =>
  souschef.asked().filter((request) => request === `GET ${OUTPUT}`).length;
/** A run with a test that is on and has written so many lines. */
const going = (name: string, count: number | null): Run => {
  const on = result({ name, outcome: 'running', ms: null, startedAt: at('11:59:48') });
  return run({ tests: [testRun({ printed: count, results: [on] })] });
};
/** Lets a test be on that has written these lines; null when the log does not tell. */
const writes = (souschef: Souschef, name: string, lines: string[] | null): void => {
  souschef.answers({ [OUTPUT]: { test: result({ name }).test, lines } });
  souschef.send(TOPIC, going(name, lines?.length ?? null));
};

test('shows on demand what the test on now has printed, and goes on to the next test', async ({ page, souschef }) => {
  const lines = ['up', '', '  <deep> and dry'];
  writes(souschef, 'test_boots', lines);
  await page.goto(livePage(JOB, '7'));
  await expect(onNow(page)).toHaveAttribute('aria-expanded', 'false');
  await expect(printed(page)).toHaveCount(0);
  expect(askedForOutput(souschef), 'nobody has asked to see it').toBe(0);

  await onNow(page).click();
  await expect.poll(() => printed(page).innerText()).toBe(lines.join('\n'));

  writes(souschef, 'test_boots', [...lines, 'in the same moment']);
  await expect.poll(() => printed(page).innerText()).toBe([...lines, 'in the same moment'].join('\n'));

  writes(souschef, 'test_holds', ['a', 'b', 'c', 'as many as the one before']);
  await expect.poll(() => printed(page).innerText()).toBe('a\nb\nc\nas many as the one before');
  await expect(onNow(page)).toContainText('Holds');
  await expect(onNow(page)).toHaveAttribute('aria-expanded', 'true');

  await onNow(page).click();
  await expect(printed(page)).toHaveCount(0);
  writes(souschef, 'test_climbs', ['d']);
  await expect(onNow(page)).toContainText('Climbs');
  expect(askedForOutput(souschef), 'once for each change while it was open').toBe(3);
});

/** What the server can say of the output other than lines, and what is then read. */
const wordless: Record<string, { lines: string[] | null; says: string }> = {
  'it has printed nothing': { lines: [], says: 'This test has printed nothing yet.' },
  'the log does not tell': { lines: null, says: 'The log does not tell which test printed what.' },
};
for (const [name, { lines: given, says }] of Object.entries(wordless)) {
  test(`says so where there is no output to show: ${name}`, async ({ page, souschef }) => {
    writes(souschef, 'test_boots', given);
    await page.goto(livePage(JOB, '7'));

    await onNow(page).click();

    await expect(printed(page)).toHaveText(says);
  });
}

test('says that no test can be told from another where a test run names none', async ({ page, souschef }) => {
  souschef.send(TOPIC, run({ tests: [testRun({ total: 2, results: [] })] }));

  await page.goto(livePage(JOB, '7'));

  const shown = panel(page, 'Board tests apple');
  for (const text of ['0 of 2', 'none failed', 'The log does not tell which test printed what.']) {
    await expect(shown).toContainText(text);
  }
  await expect(shown).not.toContainText('Between tests');
  await expect(shown.getByRole('list', { name: 'Results', exact: true })).toHaveCount(0);
});

test('keeps the output it has while it cannot be read', async ({ page, souschef }) => {
  writes(souschef, 'test_boots', ['up']);
  souschef.fails(OUTPUT, 500);
  await page.goto(livePage(JOB, '7'));
  await onNow(page).click();
  await expect(printed(page)).toHaveText('This output cannot be read.');

  writes(souschef, 'test_boots', ['up', 'and on']);
  await expect.poll(() => printed(page).innerText()).toBe('up\nand on');

  const asked = askedForOutput(souschef);
  souschef.fails(OUTPUT, 500);
  souschef.send(TOPIC, going('test_boots', 3));
  await expect.poll(() => askedForOutput(souschef)).toBe(asked + 1);
  await expect.poll(() => printed(page).innerText()).toBe('up\nand on');
});

test('asks for the output again only when the test has printed more', async ({ page, souschef }) => {
  const goesOn = (others: string[]): void => {
    const builds = others.map((machine) => build({ part: `${machine}.compile`, machine }));
    souschef.send(TOPIC, { ...going('test_boots', 1), builds });
  };
  souschef.answers({ [OUTPUT]: { test: result({ name: 'test_boots' }).test, lines: ['up'] } });
  goesOn([]);
  await page.goto(livePage(JOB, '7', 'apple.check'));
  await onNow(page).click();
  await expect(printed(page)).toHaveText('up');
  const before = askedForOutput(souschef);

  for (const others of [['pear'], ['pear', 'plum'], ['pear', 'plum', 'fig']]) {
    goesOn(others);
    await expect(page.getByRole('main')).toContainText(others.at(-1) ?? '');
  }

  expect(askedForOutput(souschef)).toBe(before);
});

test('follows the end of a long output until one looks further up', async ({ page, souschef }) => {
  const long = Array.from({ length: 100 }, (_, i) => `line ${String(i)}`);
  const toTheEnd = page.getByRole('button', { name: 'Go to the end', exact: true });
  const fromEnd = (): Promise<number> =>
    printed(page).evaluate((box) => Math.round(box.scrollHeight - box.clientHeight - box.scrollTop));
  writes(souschef, 'test_boots', long);
  await page.goto(livePage(JOB, '7'));
  await onNow(page).click();
  await expect(printed(page)).toContainText('line 99');
  await expect.poll(fromEnd).toBeLessThan(2);
  await expect(toTheEnd).toHaveCount(0);

  await printed(page).evaluate((box) => {
    box.scrollTop = 0;
  });
  await expect(toTheEnd).toBeVisible();
  writes(souschef, 'test_boots', [...long, 'line 100']);
  await expect(printed(page)).toContainText('line 100');
  expect(await printed(page).evaluate((box) => box.scrollTop), 'it stays where one reads').toBe(0);

  await toTheEnd.click();
  await expect.poll(fromEnd).toBeLessThan(2);
  await expect(toTheEnd).toHaveCount(0);
  writes(souschef, 'test_boots', [...long, 'line 100', 'line 101']);
  await expect(printed(page)).toContainText('line 101');
  await expect.poll(fromEnd).toBeLessThan(2);
});

/** A part that runs or never ran, and what its own panel says while it is chosen. */
const parts: Record<string, { of: Partial<Run>; part?: string; title: string; says: string[] }> = {
  'a build that a test run made': {
    of: {
      builds: [build({ state: 'passed' }), build({ part: 'apple.check.build', inside: 'apple.check' })],
      tests: [testRun()],
    },
    part: 'apple.check.build',
    title: 'Build 2 apple, during Board tests',
    says: ['50 of 100 steps'],
  },
  'a part that did not run': {
    of: { tests: [testRun({ state: 'notrun', startedAt: null })] },
    title: 'Board tests apple',
    says: ['It did not run.'],
  },
};
for (const [name, { of, part, title, says }] of Object.entries(parts)) {
  test(`shows the chosen part of an unfinished run whole: ${name}`, async ({ page, souschef }) => {
    souschef.send(TOPIC, run(of));

    await page.goto(livePage(JOB, '7', part));

    for (const text of says) await expect(panel(page, title)).toContainText(text);
  });
}

test('shows what has changed of a past run once the past has', async ({ page, souschef }) => {
  const file = { path: 'report.xml', size: 812, image: false, deleted: false };
  gives(souschef, ended({ files: [file] }));
  await page.goto(runPage(JOB, '7'));
  const list = await files(page);
  await expect.poll(() => lines(list)).toEqual(['report.xml 812 B Download']);

  gives(souschef, ended({ files: [{ ...file, deleted: true }] }));
  souschef.send('status', status({ history: 2 }));

  await expect.poll(() => lines(list)).toEqual(['report.xml 812 B deleted']);

  souschef.fails(getGetRunUrl(JOB, '7'), 404);
  souschef.send('status', status({ history: 3 }));

  await expect(page.getByRole('main')).toContainText('Souschef does not know this run.');
  await expect(list).toHaveCount(0);
});

/** A past run that there is nothing to show of, and what the page says instead. */
const absent: Record<string, { how: number | 'no answer'; says: string }> = {
  'a past run that Souschef does not know': { how: 404, says: 'Souschef does not know this run.' },
  'a past run while the storage is gone': { how: 503, says: 'This run cannot be read.' },
  'a past run while nobody answers': { how: 'no answer', says: 'This run cannot be read.' },
};
for (const [name, { how, says }] of Object.entries(absent)) {
  test(`says that there is nothing to show of ${name}`, async ({ page, souschef }) => {
    souschef.fails(getGetRunUrl(JOB, '7'), how);

    await page.goto(runPage(JOB, '7'));

    await expect(page.getByRole('main')).toContainText(says);
  });
}

test('says that there is nothing to show of an unfinished run that Souschef does not know, once that is known', async ({
  page,
  souschef,
}) => {
  await page.goto(livePage(JOB, '7'));
  await expect(page.getByRole('region', { name: 'Loading', exact: true })).toBeVisible();

  souschef.send(TOPIC, null);

  await expect(page.getByRole('main')).toContainText('Souschef does not know this run.');
});

test('shows nothing of the run one was at before under the name of a run that cannot be read', async ({
  page,
  souschef,
}) => {
  const orchard = project();
  gives(souschef, ended({ commit: commit({ message: 'feat: a rope' }) }));
  souschef.answers({
    [getGetProjectsUrl()]: [orchard],
    [getGetBuildsUrl(orchard.project, 'apple', '0')]: {
      rows: [buildRow({ job: JOB, run: '8', number: 8, part: null })],
      next: null,
    },
    [getGetRunUrl(JOB, '8')]: ended({ run: '8', number: 8, commit: commit({ message: 'feat: a longer ladder' }) }),
  });
  const main = page.getByRole('main');
  await page.goto(runPage(JOB, '7'));
  await expect(main).toContainText('feat: a rope');
  await page.getByRole('link', { name: 'Builds', exact: true }).click();
  await page.getByRole('link', { name: 'orchard #8' }).click();
  await expect(main).toContainText('feat: a longer ladder');

  souschef.fails(getGetRunUrl(JOB, '7'), 503);
  await page.evaluate(() => {
    history.go(-2);
  });

  await expect(page.getByRole('heading', { level: 1 })).toContainText('orchard #7');
  await expect(main).toContainText('This run cannot be read.');
  await expect(main).not.toContainText('feat: a longer ladder');
});
