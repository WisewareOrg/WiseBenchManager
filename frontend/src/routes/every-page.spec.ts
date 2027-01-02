/* eslint-disable @typescript-eslint/naming-convention -- the titles of panels are keys here */
/** What holds for every page alike: `loud`, `gaps` and `asks` have a row for each, or they do not compile. */
import {
  type Build,
  type BuildDetail,
  type BuildRow,
  getGetBuildsUrl,
  getGetBuildUrl,
  getGetDependenciesUrl,
  getGetImagesUrl,
  getGetImageUrl,
  getGetInsightsUrl,
  getGetLatestUrl,
  getGetProductUrl,
  getGetProjectsUrl,
  getGetRebuiltUrl,
  getGetRunUrl,
  getGetTestOutputUrl,
  getGetTestsUrl,
  getGetTestUrl,
  type ImageHistory,
  type ImageRow,
  type LatestResult,
  type MadeAgain,
  type PastBuild,
  type Run,
  type TestRow,
} from '../lib/boundary';
import {
  buildsPage,
  cachesPage,
  imagesPage,
  insightsPage,
  livePage,
  runPage,
  testsPage,
} from '../../tests/support/addresses';
import { panel } from '../../tests/support/reading';
import { type Body, expect, type Souschef, test } from '../../tests/support/souschef';
import { scriptedAt, withScripts } from '../../tests/support/scripts';
import { standingOut } from '../../tests/support/standing-out';
import {
  at,
  baked,
  build,
  buildImage,
  buildRow,
  cache,
  commit,
  ended,
  holder,
  IMAGE,
  imageHistory,
  imageRow,
  images,
  insights,
  latestResult,
  machine,
  madeAgain,
  margin,
  max,
  min,
  now,
  pastBuild,
  pastImage,
  project,
  reliability,
  result,
  run,
  status,
  step,
  testHistory,
  testRow,
  testRun,
  value,
} from '../../tests/support/views';

const ORCHARD = project({ machines: [{ machine: 'apple', products: [IMAGE] }] });

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

/** Every page, and every tab of a past build. */
type Page =
  | 'what goes on'
  | 'an unfinished run'
  | 'a past run'
  | 'a past build'
  | 'the build caches of a past build'
  | 'the software of a past build'
  | 'the warnings of a past build'
  | 'why a past build was built'
  | 'past builds'
  | 'past images'
  | 'past tests'
  | 'what the tests tell'
  | 'the caches';
/** A row for each page, and as many more as it takes. */
type Pages<Row> = Record<Page, Row> & Record<string, Row>;

const JOB = 'group/orchard';
const TOPIC = `run:${JOB}/7`;
const over = { startedAt: at('11:00:00'), durationMs: 54_000 };
const waiting = { state: 'waiting', startedAt: null, holder: holder() } as const;
const BEYOND = value({
  name: 'wake time',
  value: 75,
  limits: [max(60, 'SRS012', -15)],
  left: -0.25,
  standing: 'beyond',
});
const CLOSE = value({
  name: 'sleep time',
  value: 57,
  limits: [max(60, 'SRS012', 3)],
  left: 0.05,
  standing: 'close',
});

/** A run with a failed part, and a failed test run with something of every kind in it. */
const mixed = (of: Partial<Run>): Run => {
  const results = [
    result({ name: 'test_dries', order: 2, outcome: 'failed', ms: 62_000, reason: 'wet' }),
    result({ name: 'test_climbs', order: 1, outcome: 'skipped', ms: null }),
    result({ order: 3, values: [value(), BEYOND, CLOSE] }),
    result({ name: 'test_holds', order: 4, outcome: 'error', ms: 5000, reason: 'the rig is gone' }),
  ];
  return ended({
    builds: [
      build({ ...over, state: 'passed' }),
      build({ part: 'apple.third', label: 'Tools', ...over, state: 'stopped' }),
    ],
    tests: [
      testRun({ state: 'failed', durationMs: 120_000, total: 4, results }),
      testRun({ part: 'apple.soak', label: 'Soak tests', startedAt: null, state: 'notrun' }),
    ],
    ...of,
  });
};
/** Answers for the page of images: its rows, and the image from build to build. */
const pictured = (souschef: Souschef, rows: ImageRow[], history: ImageHistory = imageHistory()): void => {
  souschef.answers({
    [getGetImagesUrl(ORCHARD.project, 'apple', '0')]: { rows, next: null },
    [getGetImageUrl(ORCHARD.project, 'apple', IMAGE.name)]: history,
  });
};
/** The answer for the past builds, each of the image unless it says otherwise. */
const builtRows = (rows: Array<Partial<BuildRow>>): Record<string, Body> => ({
  [getGetBuildsUrl(ORCHARD.project, 'apple', '0')]: {
    rows: rows.map((of) => buildRow({ products: [IMAGE], ...of })),
    next: null,
  },
});
/** Answers for the page of the builds: its rows, and how long each build of the image took. */
const built = (souschef: Souschef, rows: Array<Partial<BuildRow>>, builds: PastBuild[] = [pastBuild()]): void => {
  souschef.answers({
    ...builtRows(rows),
    [getGetProductUrl(ORCHARD.project, 'apple', IMAGE.name)]: { builds },
  });
};
/** Answers for the page of the tests: its rows, and the latest result of each set. */
const tested = (souschef: Souschef, rows: TestRow[], results: LatestResult[] = []): void => {
  souschef.answers({
    [getGetTestsUrl(ORCHARD.project, 'apple', '0')]: { rows, next: null },
    [getGetLatestUrl(ORCHARD.project, 'apple')]: results,
  });
};
/** Answers for why a past build was built: it has fruit, which needs water, unless nothing of that was recorded. */
const explained = (souschef: Souschef, what: Partial<BuildDetail>, of: Partial<Build> = {}, recorded = true): void => {
  const needs = recorded ? { software: ['fruit', 'water'], needs: [[0, 1]] } : { software: null, needs: null };
  souschef.answers({ ...baked(what, of), [getGetDependenciesUrl(JOB, '7', 'apple.compile')]: needs });
};
/** Answers for the page of the caches: the builds of the image, and what is made again. */
const cached = (souschef: Souschef, rows: Array<Partial<BuildRow>>, again: MadeAgain = madeAgain()): void => {
  souschef.answers({
    ...builtRows(rows),
    [getGetRebuiltUrl(ORCHARD.project, 'apple')]: again,
  });
};
/** What stands out of the failed test run on the page of its run. */
const failedTests = [
  'failed',
  'Board tests, failed, 2 m 00 s',
  '2 failed',
  'Dries, failed, 1 m 02 s',
  'Holds, error, 5 s',
  '2 Dries test_power.py 1 m 02 s wet',
  '4 Holds test_power.py 5 s the rig is gone',
  'Measured values',
  '−25 %',
  'Measured values',
  '5 %',
];

/** Each page with something of every kind in it, and all that may stand out there, from the top down. */
const loud: Pages<{ at: string; given: (souschef: Souschef) => void; opens?: string; out: string[] }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      const silent = { silent: true, lastOutputAt: at('11:24:00') };
      const failed = result({ name: 'test_dries[TST034]', order: 1, outcome: 'failed', ms: 62_000, reason: 'wet' });
      const broke = result({ name: 'test_holds', order: 2, outcome: 'error', ms: 5000, reason: 'the rig is gone' });
      const builds = [
        build({ ...over, state: 'passed' }),
        build({ part: 'apple.second', label: 'Bundle', ...over, state: 'failed' }),
        build({ part: 'apple.third', label: 'Tools', ...over, state: 'stopped' }),
        build({ part: 'pear.compile', machine: 'pear', ...silent }),
        build({ part: 'pear.second', machine: 'pear', ...waiting }),
      ];
      const tests = [
        testRun({
          total: 9,
          results: [
            failed,
            broke,
            result({ order: 3 }),
            result({ name: 'test_climbs', order: 4, outcome: 'skipped', ms: null }),
            result({ name: 'test_lasts', order: 5, outcome: 'running', ms: null, startedAt: at('11:50:00') }),
          ],
        }),
        testRun({ part: 'apple.host', label: 'Host tests', ...over, state: 'failed' }),
        testRun({ part: 'apple.soak', label: 'Soak tests', startedAt: null, state: 'notrun' }),
        testRun({ part: 'apple.lint', label: 'Lint', ...over, state: 'unknown' }),
        testRun({ part: 'pear.check', label: 'Pear tests', machine: 'pear', ...silent }),
      ];
      souschef.send(
        'status',
        status({
          jenkins: { ok: false, error: 'Jenkins answered HTTP 500', at: at('11:58:00') },
          keeping: { ok: false, error: 'the storage is full' },
        }),
      );
      souschef.send(
        'now',
        now({
          runs: [run({ builds, tests })],
          unread: [{ job: 'group/meadow', run: '3', error: 'Jenkins answered HTTP 500' }],
          queued: [{ job: 'group/orchard', why: 'Waiting for big', since: at('11:32:00') }],
          machines: [
            machine({ state: 'busy' }),
            machine({ name: 'rig1', state: 'offline', reason: 'The rig failed' }),
            machine({ name: 'rig2', state: 'offline' }),
          ],
          caches: [
            cache({ stale: true, at: at('11:56:00') }),
            cache({ kind: 'downloads', bytes: 2 ** 30, left: 0 }),
            cache({ project: 'meadow', bytes: null, stale: true }),
          ],
          images: images({ bytes: null, knownBytes: 2 ** 30, count: 3, sizeUnknown: 1, stale: true }),
        }),
      );
    },
    out: [
      'Jenkins has not answered since 11:58. What is shown may be out of date.',
      'Figures cannot be kept: the storage is full.',
      'Bundle 54 s',
      'Host tests 54 s',
      '2 failed',
      'silent for 34 m',
      'silent for 34 m',
      'Not read since 11:56, may be out of date',
      'Not read since 11:58, may be out of date',
    ],
  },
  'a past run': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const files = [{ path: 'disk.img', size: 812, image: true, deleted: true }];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: mixed({ state: 'failed', log: 'deleted', files }) });
    },
    out: ['Failed', ...failedTests],
  },
  'a past run that someone stopped': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const results = [
        result({ values: [CLOSE] }),
        result({ name: 'test_climbs', order: 2, outcome: 'skipped', ms: null }),
        result({ name: 'test_lasts', order: 3, outcome: 'unfinished', ms: null }),
      ];
      const builds = [
        build({ ...over, state: 'passed' }),
        build({ part: 'apple.third', label: 'Tools', ...over, state: 'stopped' }),
      ];
      const tests = [
        testRun({ state: 'stopped', durationMs: 120_000, total: 3, results }),
        testRun({ part: 'apple.soak', label: 'Soak tests', startedAt: null, state: 'notrun' }),
      ];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ state: 'stopped', builds, tests }) });
    },
    out: ['Measured values', '5 %'],
  },
  'an opened test of a past run that passed': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const tests = [
        testRun({ state: 'passed', durationMs: 120_000, total: 1, results: [result({ values: [BEYOND, CLOSE] })] }),
      ];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ state: 'passed', tests }) });
    },
    opens: 'passed 1 Boots test_power.py',
    out: ['75 s', '57 s', 'Measured values', '−25 %', 'Measured values', '5 %'],
  },
  'an opened test of an unfinished run': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      souschef.send(TOPIC, run({ tests: [testRun({ total: 2, results: [result({ values: [BEYOND, CLOSE] })] })] }));
    },
    opens: 'Boots test_power.py',
    out: ['75 s', '57 s'],
  },
  'a past build': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const steps = [
        step({ step: 'fetch' }),
        step({ state: 'failed' }),
        step({ software: 'water', state: 'stopped' }),
        step({ software: 'stone', step: 'package_setscene' }),
      ];
      const load = { bucketMs: 60_000, processor: [1], memory: [1] };
      const failures = [{ software: 'fruit', step: 'compile', reason: 'no ladder' }];
      const warnings = [{ text: 'WARNING: the ladder is old', count: 4 }];
      const rebuilt = [{ software: 'fruit', ms: 60_000, causes: null, notHeld: false }];
      souschef.answers(baked({ steps, load, rebuilt }, { state: 'failed', failures, warnings }));
    },
    out: ['Failed', 'failed', 'Build, failed, 3 m 20 s', 'fruit compile no ladder', 'Steps by software'],
  },
  'the build caches of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'caches'),
    given: (souschef) => {
      const outputs = [{ software: 'fruit', step: 'package' }];
      souschef.answers(baked({ outputs }, { state: 'failed', lookups: { wanted: 10, found: 0 } }));
    },
    opens: 'fruit 1',
    out: ['Failed', 'failed', 'Build, failed, 3 m 20 s'],
  },
  'the software of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'software'),
    given: (souschef) => {
      const changes = [
        { name: 'libfruit', was: '1.0', now: '1.1' },
        { name: 'libwater', was: null, now: '2.0' },
        { name: 'libstone', was: '3.0', now: null },
      ];
      const since = { job: JOB, run: '6', part: 'apple.compile' };
      souschef.answers(baked({ images: [buildImage({ since, changes })] }, { state: 'failed' }));
    },
    out: ['Failed', 'failed', 'Build, failed, 3 m 20 s'],
  },
  'the warnings of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'warnings'),
    given: (souschef) => {
      const warnings = [{ text: 'WARNING: the ladder is old', count: 4 }];
      souschef.answers(baked({}, { state: 'failed', warnings }));
    },
    out: ['Failed', 'failed', 'Build, failed, 3 m 20 s'],
  },
  'why a past build was built': {
    at: runPage(JOB, '7', 'apple.compile', 'why'),
    given: (souschef) => {
      const causes = [{ software: 'water', step: 'fetch', inputs: ['SRC_URI'] }];
      const rebuilt = [
        { software: 'fruit', ms: 60_000, causes, notHeld: false },
        { software: 'water', ms: 2000, causes, notHeld: false },
        { software: 'stone', ms: 1000, causes: [], notHeld: true },
      ];
      const since = { job: JOB, run: '6', part: 'apple.compile' };
      const changes = [{ layer: 'meta-fruit', was: '1'.repeat(40), now: null }];
      const layers = [{ product: 'orchard-image', count: 2, since, changes }];
      const failures = [{ software: 'fruit', step: 'compile', reason: 'no ladder' }];
      const steps = [step({ state: 'failed' }), step({ software: 'water', state: 'stopped' })];
      explained(souschef, { steps, rebuilt, layers }, { state: 'failed', failures });
    },
    out: ['Failed', 'failed', 'Build, failed, 3 m 20 s', 'fruit compile no ladder', 'fruit 1 m 00 s'],
  },
  'a past run with a test run that broke down': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const tests = [testRun({ state: 'failed', durationMs: 120_000, total: 1, results: [result()] })];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ state: 'failed', tests }) });
    },
    out: ['Failed', 'failed', 'Board tests, failed, 2 m 00 s', 'broke down'],
  },
  'an unfinished run': {
    at: livePage(JOB, '7', 'pear.compile'),
    given: (souschef) => {
      const silent = { silent: true, lastOutputAt: at('11:26:00') };
      const builds = [
        build({ part: 'pear.compile', machine: 'pear', ...silent }),
        build({ part: 'pear.b', machine: 'pear', ...waiting }),
      ];
      souschef.send(TOPIC, mixed({ state: 'running', endedAt: null, builds }));
    },
    out: [...failedTests.slice(0, 2), 'silent for 34 m', 'silent for 34 m'],
  },
  'an unfinished run whose test run is silent': {
    at: livePage(JOB, '7', 'pear.check'),
    given: (souschef) => {
      const silent = { silent: true, lastOutputAt: at('11:26:00') };
      souschef.send(TOPIC, run({ tests: [testRun({ part: 'pear.check', machine: 'pear', ...silent })] }));
    },
    out: ['silent for 34 m', 'silent for 34 m'],
  },
  'past images': {
    at: imagesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const grown = [{ software: 'fruit', was: '1.0', now: '1.1', grew: 200 * 2 ** 20 }];
      pictured(
        souschef,
        [
          imageRow({ run: '4', number: 4, grew: 200 * 2 ** 20, changes: grown }),
          imageRow({ run: '3', number: 3, state: 'failed' }),
          imageRow({ state: 'stopped' }),
        ],
        imageHistory({ images: [pastImage(), pastImage({ run: '4', bytes: 500 * 2 ** 20 })], software: [] }),
      );
    },
    out: ['orchard #3'],
  },
  'past builds': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const failures = [{ software: 'fruit', step: 'compile', reason: 'no ladder' }];
      built(
        souschef,
        [
          { run: '5', number: 5, part: null, products: [], state: 'failed' },
          { run: '4', number: 4, state: 'failed', failures },
          { run: '3', number: 3, state: 'stopped', rebuilt: 900, lookups: { wanted: 10, found: 0 } },
          { run: '2', number: 2, state: 'unknown' },
          { run: '1', number: 1 },
        ],
        [
          pastBuild(),
          pastBuild({ run: '2', state: 'unknown' }),
          pastBuild({ run: '3', state: 'stopped' }),
          pastBuild({ run: '4', state: 'failed' }),
        ],
      );
    },
    opens: 'orchard #4',
    out: [
      'orchard #4, 14 Jan 2030, 09:00, 1 h 00 m, failed',
      'failed',
      'orchard #5',
      'failed',
      'orchard #4',
      'fruit compile no ladder',
    ],
  },
  'past tests': {
    at: testsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const failed = { outcome: 'failed', ms: 1000 } as const;
      const passed = { outcome: 'passed', ms: 1000 } as const;
      const skipped = { outcome: 'skipped', ms: null } as const;
      const failures = [{ test: 'dries', name: 'test_dries', reason: 'wet' }];
      tested(
        souschef,
        [
          testRow({ run: '5', number: 5, state: 'failed', strip: [passed, failed, skipped], failures }),
          testRow({ run: '4', number: 4, state: 'failed', strip: [passed] }),
          testRow({ run: '6', number: 6, state: 'failed', strip: [{ outcome: 'error', ms: 1000 }], failures: [] }),
          testRow({ run: '3', number: 3, state: 'stopped', strip: [passed, { outcome: 'unfinished', ms: null }] }),
          testRow({ run: '2', number: 2, state: 'unknown', strip: null }),
          testRow(),
        ],
        [
          latestResult({ state: 'failed', failed: 3 }),
          latestResult({ label: 'Host tests', state: 'failed', passed: null }),
          latestResult({ label: 'Lint' }),
        ],
      );
    },
    opens: 'orchard #5',
    out: [
      'failed',
      '3 failed',
      'failed',
      'failed',
      'failed',
      'orchard #5',
      '1 passed, 1 failed, 1 skipped',
      '1 failed',
      'Dries wet',
      'failed',
      'orchard #4',
      'broke down',
      'failed',
      'orchard #6',
      '1 failed',
      '1 failed',
    ],
  },
  'what the tests tell': {
    at: insightsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const none = { unit: null, left: null };
      const first = { job: 'orchard', run: '1', at: at('09:00:00') };
      const second = { job: 'orchard', run: '2', at: at('10:00:00') };
      souschef.answers({
        [getGetInsightsUrl(ORCHARD.project, 'apple')]: insights({
          margins: [margin({ value: BEYOND }), margin({ value: CLOSE }), margin()],
          reliability: [
            reliability({
              test: 'dries',
              name: 'test_dries',
              passes: 0,
              latest: [{ ...first, outcome: 'error' }],
            }),
            reliability({
              passes: 1,
              runs: 2,
              latest: [
                { ...first, outcome: 'failed' },
                { ...second, outcome: 'passed' },
              ],
            }),
            reliability({ test: 'climbs', name: 'test_climbs', latest: [{ ...second, outcome: 'skipped' }] }),
          ],
          zero: [
            margin({
              value: value({
                ...none,
                name: 'resets',
                value: 3,
                limits: [max(0, 'SRS007', -3)],
                standing: 'beyond',
              }),
            }),
            margin({ value: value({ ...none, name: 'stalls', value: 0, limits: [max(0, 'SRS007', 0)] }) }),
            // It is close to its other limit, which this list does not show.
            margin({ value: { ...CLOSE, limits: [min(0, null, 57), ...CLOSE.limits] } }),
          ],
        }),
      });
      // What the rows of the lists open to.
      const results = testHistory().results.map((one) => ({ ...one, outcome: 'failed', reason: 'wet' }) as const);
      const values = [{ name: 'boot time', unit: 's', points: [{ ...first, value: value() }] }];
      for (const test of [reliability().test, 'dries', 'climbs']) {
        souschef.answers({ [getGetTestUrl(ORCHARD.project, 'apple', test)]: testHistory({ results, values }) });
      }
    },
    opens: 'Every test in every run',
    out: [
      'Measured values',
      '−25 %',
      'Measured values',
      '5 %',
      'orchard #1, 15 Jan 2030, 09:00, error',
      'orchard #1, 15 Jan 2030, 09:00, failed',
      '3',
      'Dries, orchard #1, 15 Jan 2030, 09:00, error',
      'Boots, orchard #1, 15 Jan 2030, 09:00, failed',
    ],
  },
  'the caches': {
    at: cachesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const none = { wanted: 1000, found: 0 };
      cached(souschef, [
        { run: '4', number: 4, lookups: none },
        { run: '3', number: 3, lookups: none, state: 'failed' },
        { run: '2', number: 2, lookups: { wanted: 1000, found: 999 }, state: 'stopped' },
        { state: 'unknown' },
      ]);
    },
    out: ['orchard #3'],
  },
};
for (const [name, { at: address, given, opens, out }] of Object.entries(loud)) {
  test(`lets exactly what failed, fell silent or may be wrong stand out: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);
    if (opens !== undefined) await page.getByRole('button', { name: opens }).click();

    await expect.poll(() => standingOut(page)).toEqual(out);
  });
}

/** What a page would say if it took a figure that is missing for one. */
const MADE_UP = /\b0\b|100 %|none failed|null|NaN|undefined|Invalid|1970/;

/** Answers for a past build that recorded nothing. */
const unrecorded = (souschef: Souschef): void => {
  const images = [buildImage({ bytes: null, software: null })];
  souschef.answers(baked({ outputs: null, images }, { lookups: null, warnings: null }));
};
/** Each page with a gap wherever there can be one, and what each of its panels then says. */
const gaps: Pages<{ at: string; given: (souschef: Souschef) => void; says: Record<string, string[]> }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      const unknown = { commit: null, startedAt: null, lastOutputAt: null, waits: null };
      const builds = [
        build({ ...unknown, part: '-.compile', machine: null, steps: null }),
        build({ ...unknown, state: 'passed' }),
      ];
      const tests = [
        testRun({ ...unknown, total: null, results: null }),
        testRun({
          ...unknown,
          part: 'apple.host',
          label: 'Host tests',
          total: null,
          results: [result({ outcome: 'failed' })],
        }),
        testRun({ ...waiting, part: 'apple.soak', label: 'Soak tests', holder: holder({ text: '' }) }),
      ];
      souschef.send(
        'now',
        now({
          runs: [run({ commit: null, builds, tests })],
          caches: [cache({ bytes: null, stale: true })],
          images: images({ bytes: null }),
        }),
      );
    },
    says: {
      'orchard #7': [
        'Build not recorded',
        'Board tests not recorded',
        'Host tests 1 failed 1 done',
        'Soak tests for what is not recorded',
      ],
      'Build caches': ['Not read'],
      'Kept images': ['Not recorded'],
    },
  },
  'what goes on, before Jenkins and bakery have answered once': {
    at: '/',
    given: (souschef) => {
      souschef.send('status', status({ jenkins: { ok: false, error: 'Jenkins has not answered yet', at: null } }));
      souschef.send('now', now({ machines: null, caches: null, images: images({ bytes: null, stale: true }) }));
    },
    says: {
      'Running and waiting': ['Not read'],
      Machines: ['Not read'],
      'Build caches': ['Not read'],
      'Kept images': ['Not recorded'],
    },
  },
  'a past run': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const unknown = {
        commit: null,
        startedAt: null,
        endedAt: null,
        durationMs: null,
        lastOutputAt: null,
        waits: null,
      };
      souschef.answers({
        [getGetRunUrl(JOB, '7')]: ended({
          state: 'unknown',
          endedAt: null,
          commit: null,
          files: null,
          tests: [testRun({ ...unknown, state: 'unknown', machine: null, total: null, results: null })],
        }),
      });
    },
    says: {
      Unknown: [
        'commit not recorded',
        'how long is not recorded',
        'Board tests not recorded',
        'What Board tests waited for is not recorded.',
      ],
      'Board tests Unknown machine': ['Not recorded', 'commit not recorded'],
      'Room left to each limit': ['Not recorded'],
    },
  },
  'what goes on, of a commit whose message nobody recorded': {
    at: '/',
    given: (souschef) => {
      souschef.send(
        'now',
        now({ runs: [run({ commit: commit({ message: null }) })], images: images({ bytes: null }) }),
      );
    },
    says: { 'orchard #7': ['08d3b46'] },
  },
  'a past run of a commit whose message nobody recorded': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const unnamed = commit({ message: null });
      const tests = [testRun({ ...over, state: 'stopped', commit: unnamed, total: null, results: null })];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ commit: unnamed, tests }) });
    },
    says: {
      Passed: ['commit 08d3b46', 'message not recorded'],
      'Board tests apple': ['commit 08d3b46', 'message not recorded'],
    },
  },
  'a past build': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const of = { state: 'failed', durationMs: null, warnings: null } as const;
      souschef.answers(baked({ steps: null, load: null, outputs: null, rebuilt: null }, of));
    },
    says: {
      Timeline: ['Processor in use Not recorded', 'Memory in use Not recorded'],
    },
  },
  'the build caches of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'caches'),
    given: unrecorded,
    says: { 'Found in the build caches': ['Not recorded'], 'Outputs made again': ['Not recorded'] },
  },
  'the software of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'software'),
    given: unrecorded,
    says: { 'Software in orchard-image': ['Not recorded'] },
  },
  'the warnings of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'warnings'),
    given: unrecorded,
    says: { Warnings: ['Not recorded'] },
  },
  'why a past build was built': {
    at: runPage(JOB, '7', 'apple.compile', 'why'),
    given: (souschef) => {
      const layers = [{ product: 'orchard-image', count: null, since: null, changes: null }];
      explained(souschef, { steps: null, rebuilt: null, layers }, { state: 'failed', durationMs: null }, false);
    },
    says: {
      'Layers that changed': ['Not recorded'],
      'What set it off': ['Not recorded'],
      'Made again': ['Not recorded'],
    },
  },
  'why a past build was built that recorded neither times nor causes': {
    at: runPage(JOB, '7', 'apple.compile', 'why'),
    given: (souschef) => {
      const rebuilt = [{ software: 'fruit', ms: null, causes: null, notHeld: false }];
      explained(souschef, { steps: null, rebuilt }, { state: 'failed', durationMs: null });
    },
    says: {
      'What set it off': ['Not known'],
      'Made again': ['fruit not recorded'],
      'Why fruit was made again': ['Not known'],
    },
  },
  'a past run whose tests measured nothing': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const mute = result({ outcome: 'failed', ms: null });
      const waits = [{ from: at('11:00:00'), until: at('11:00:22'), holder: holder({ text: '' }) }];
      const tests = [testRun({ state: 'failed', durationMs: 60_000, total: null, results: [mute], waits })];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ state: 'failed', tests }) });
    },
    says: {
      Failed: ['Board tests waited 22 s; for what is not recorded.'],
      'Board tests apple': ['1 Boots test_power.py not recorded reason not recorded'],
      'Room left to each limit': ['Not recorded'],
    },
  },
  'an unfinished run': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      souschef.send(
        TOPIC,
        run({ commit: null, files: null, builds: [build({ steps: null, startedAt: null, waits: null })] }),
      );
    },
    says: {
      Running: ['commit not recorded', 'Build not recorded', 'What Build waited for is not recorded.'],
      'Build apple': ['Not recorded', 'No step reported yet'],
    },
  },
  'an unfinished run whose tests tell little': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      const results = [result({ name: 'test_dries', outcome: 'failed' }), result({ order: 2, ms: null })];
      souschef.send(TOPIC, run({ tests: [testRun({ startedAt: null, total: null, results })] }));
    },
    says: {
      'Board tests apple': [
        '2 done',
        '1 Dries test_power.py 41 s reason not recorded',
        '2 Boots test_power.py not recorded',
      ],
    },
  },
  'an unfinished run whose tests tell nothing': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      souschef.send(TOPIC, run({ tests: [testRun({ total: null, results: null })] }));
    },
    says: { 'Board tests apple': ['Not recorded'] },
  },
  'past images': {
    at: imagesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const unknown = { bytes: null, sized: false };
      pictured(
        souschef,
        [
          imageRow({ ...unknown, grew: null, changes: null }),
          imageRow({ ...unknown, run: '1', number: 1, grew: null, since: null, changes: null }),
        ],
        { images: [pastImage(unknown), pastImage({ ...unknown, run: '2' })], software: [] },
      );
    },
    says: {
      'Size of each image': ['Not recorded'],
      'What takes the space': ['Not recorded'],
      'Images, run by run': ['1 left out: changes not recorded'],
    },
  },
  'past builds': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      built(souschef, [{ durationMs: null, state: 'unknown' }], [pastBuild({ durationMs: null, state: 'unknown' })]);
    },
    says: {
      'Build time': ['Not recorded'],
      'Builds, run by run': ['orchard #1 not recorded not recorded'],
    },
  },
  'past builds that name no product': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      built(souschef, [{ products: [] }]);
      souschef.answers({ [getGetProjectsUrl()]: [project()] });
    },
    says: { 'Build time': ['Not recorded'] },
  },
  'past tests': {
    at: testsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const nothing = { strip: null, durationMs: null };
      tested(
        souschef,
        [testRow({ ...nothing, state: 'unknown' }), testRow({ ...nothing, run: '2', number: 2, state: 'failed' })],
        [latestResult({ passed: null })],
      );
    },
    says: {
      'Latest results': ['Board tests not recorded orchard #1'],
      'Tests, run by run': [
        'orchard #1 Board tests not recorded not recorded',
        'orchard #2 Board tests not recorded not recorded',
      ],
    },
  },
  'what the tests tell': {
    at: insightsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      souschef.answers({
        [getGetInsightsUrl(ORCHARD.project, 'apple')]: insights({
          reliability: [reliability({ passes: 1, runs: 2 })],
        }),
      });
    },
    says: {
      'Room left to each limit': ['Not recorded'],
      'Limits of zero': ['Not recorded'],
      'Least reliable tests': ['Boots test_power.py 50 %'],
    },
  },
  'the caches': {
    at: cachesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      cached(souschef, [{ lookups: null }], { runs: 0, software: null });
    },
    says: { 'What is made again': ['Not recorded'], 'What each build found': ['orchard #1 not recorded'] },
  },
};
for (const [name, { at: address, given, says }] of Object.entries(gaps)) {
  test(`says what is not recorded, and makes nothing up: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);

    for (const [title, words] of Object.entries(says)) {
      for (const text of words) await expect(panel(page, title)).toContainText(text, { useInnerText: true });
    }
    await expect(page.getByRole('main')).not.toContainText(MADE_UP, { useInnerText: true });
    await expect(page.getByRole('main')).not.toContainText('Nothing is running or waiting.');
  });
}

const LADDER = 'fix: the "<b>top</b>" & all &amp; more';
const ROPE = 'feat: a rope';

/** Each page that shows commits, and the message in each of its panels that has one. */
const messages: Record<
  string,
  { at: string; given: (souschef: Souschef) => void; opens?: string; has: Record<string, string> }
> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      const other = run({ run: '8', number: 8, commit: commit({ message: ROPE }) });
      souschef.send('now', now({ runs: [run({ commit: commit({ message: LADDER }) }), other] }));
    },
    has: { 'orchard #7': LADDER, 'orchard #8': ROPE },
  },
  'a past run': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const rope = commit({ message: ROPE });
      const tests = [testRun({ ...over, state: 'passed', commit: rope, total: 1, results: [result()] })];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ commit: commit({ message: LADDER }), tests }) });
    },
    has: { Passed: LADDER, 'Board tests apple': ROPE },
  },
  'an unfinished run': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      const builds = [build({ commit: commit({ message: LADDER }) })];
      souschef.send(TOPIC, run({ commit: commit({ message: ROPE }), builds }));
    },
    has: { Running: ROPE, 'Build apple': LADDER },
  },
  'past builds': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      built(souschef, [{ commit: commit({ message: LADDER }) }]);
    },
    has: { 'Builds, run by run': LADDER },
  },
  'an opened image': {
    at: imagesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      const other = imageRow({ run: '3', number: 3, commit: commit({ message: ROPE }) });
      pictured(souschef, [other, imageRow({ commit: commit({ message: LADDER }) })]);
    },
    opens: 'orchard #2',
    has: { 'Images, run by run': LADDER },
  },
};
for (const [name, { at: address, given, opens, has }] of Object.entries(messages)) {
  test(`shows each commit with its own message, unchanged: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);
    if (opens !== undefined) await page.getByRole('button', { name: opens }).click();

    for (const [title, message] of Object.entries(has)) {
      await expect(panel(page, title)).toContainText(message, { useInnerText: true });
      await expect(panel(page, title)).not.toContainText(message === ROPE ? LADDER : ROPE, { useInnerText: true });
    }
  });
}

/** Each page, what it shows once it is there, and all that it asks for besides the projects of the menu. */
const asks: Pages<{ at: string; given: (souschef: Souschef) => void; shows: string; for: string[] }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      souschef.send('now', now());
    },
    shows: 'Nothing is running or waiting.',
    for: ['/api/live?t=status&t=now'],
  },
  'past builds': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      built(souschef, [{}]);
    },
    shows: 'orchard #1',
    for: [
      '/api/live?t=status',
      getGetBuildsUrl(ORCHARD.project, 'apple', '0'),
      getGetProductUrl(ORCHARD.project, 'apple', IMAGE.name),
    ],
  },
  'past images': {
    at: imagesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      pictured(souschef, [imageRow()]);
    },
    shows: 'orchard #2',
    for: [
      '/api/live?t=status',
      getGetImagesUrl(ORCHARD.project, 'apple', '0'),
      getGetImageUrl(ORCHARD.project, 'apple', IMAGE.name),
    ],
  },
  'past tests': {
    at: testsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      tested(souschef, [testRow()]);
    },
    shows: 'orchard #1',
    for: [
      '/api/live?t=status',
      getGetTestsUrl(ORCHARD.project, 'apple', '0'),
      getGetLatestUrl(ORCHARD.project, 'apple'),
    ],
  },
  'what the tests tell': {
    at: insightsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      souschef.answers({ [getGetInsightsUrl(ORCHARD.project, 'apple')]: insights() });
    },
    shows: 'Boots',
    for: ['/api/live?t=status', getGetInsightsUrl(ORCHARD.project, 'apple')],
  },
  'the caches': {
    at: cachesPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      cached(souschef, [{}]);
    },
    shows: 'orchard #1',
    for: [
      '/api/live?t=status',
      getGetBuildsUrl(ORCHARD.project, 'apple', '0'),
      getGetRebuiltUrl(ORCHARD.project, 'apple'),
    ],
  },
  'a past run': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended() });
    },
    shows: 'orchard #7',
    for: ['/api/live?t=status', getGetRunUrl(JOB, '7')],
  },
  'a past build': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      souschef.answers(baked());
    },
    shows: 'Processor in use',
    for: ['/api/live?t=status', getGetRunUrl(JOB, '7'), getGetBuildUrl(JOB, '7', 'apple.compile')],
  },
  'the build caches of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'caches'),
    given: (souschef) => {
      souschef.answers(baked());
    },
    shows: 'Found in the build caches',
    for: ['/api/live?t=status', getGetRunUrl(JOB, '7'), getGetBuildUrl(JOB, '7', 'apple.compile')],
  },
  'the software of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'software'),
    given: (souschef) => {
      souschef.answers(baked({ images: [buildImage()] }));
    },
    shows: 'Software in orchard-image',
    for: ['/api/live?t=status', getGetRunUrl(JOB, '7'), getGetBuildUrl(JOB, '7', 'apple.compile')],
  },
  'the warnings of a past build': {
    at: runPage(JOB, '7', 'apple.compile', 'warnings'),
    given: (souschef) => {
      souschef.answers(baked());
    },
    shows: 'None.',
    for: ['/api/live?t=status', getGetRunUrl(JOB, '7'), getGetBuildUrl(JOB, '7', 'apple.compile')],
  },
  'why a past build was built': {
    at: runPage(JOB, '7', 'apple.compile', 'why'),
    given: (souschef) => {
      explained(souschef, {});
    },
    shows: 'What set it off',
    for: [
      '/api/live?t=status',
      getGetRunUrl(JOB, '7'),
      getGetBuildUrl(JOB, '7', 'apple.compile'),
      getGetDependenciesUrl(JOB, '7', 'apple.compile'),
    ],
  },
  'an unfinished run': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      souschef.send(TOPIC, run());
    },
    shows: 'orchard #7',
    for: [`/api/live?t=status&t=${TOPIC}`],
  },
};
for (const [name, { at: address, given, shows, for: wanted }] of Object.entries(asks)) {
  test(`keeps what goes on and the past apart: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);
    await expect(page.getByRole('main')).toContainText(shows);

    const asked = (): string[] => [...new Set(souschef.asked().map((one) => decodeURIComponent(one)))].sort();
    const expected = [getGetProjectsUrl(), ...wanted].map((one) => `GET ${decodeURIComponent(one)}`).sort();
    await expect.poll(asked).toEqual(expected);
  });
}

/** The pages that ask for more than the stream. */
const ofThePast = Object.entries(asks).filter(([, { for: wanted }]) => wanted.length > 1);
for (const [name, { at: address, given, shows, for: wanted }] of ofThePast) {
  test(`keeps what it shows while the past cannot be read again: ${name}`, async ({ page, souschef }) => {
    const past = [getGetProjectsUrl(), ...wanted.filter((one) => !one.startsWith('/api/live?'))];
    const main = page.getByRole('main');
    given(souschef);
    await page.goto(address);
    await expect(main).toContainText(shows);
    await expect(main.getByRole('region', { name: 'Loading', exact: true })).toHaveCount(0);
    const shown = await main.innerText();

    for (const one of past) souschef.fails(one, 503);
    const answered = past.map((one) => page.waitForResponse((response) => response.url().endsWith(one)));
    souschef.send('status', status({ history: 2 }));
    for (const response of answered) await (await response).finished();
    await page.evaluate(() => new Promise((drawn) => requestAnimationFrame(() => requestAnimationFrame(drawn))));

    expect(await main.innerText()).toBe(shown);
  });
}

/** What the pages of `loud` can show besides, where nothing may stand out or what comes only after a press. */
const quiet: Record<string, { at: string; given: (souschef: Souschef) => void; comes?: string }> = {
  'what the machines do, and what waits': {
    at: '/',
    given: (souschef) => {
      const user = { name: 'bigbox', job: 'group/meadow', run: '3', part: 'pear.compile', offline: false };
      const builds = [
        build({ working: [{ software: 'fruit', step: 'compile', since: null }] }),
        build({ part: 'apple.b', label: 'Bundle', ...waiting, holder: holder({ kind: 'machine', machines: [user] }) }),
      ];
      const work = { job: JOB, run: '7', part: 'apple.compile' };
      souschef.send(
        'now',
        now({
          runs: [run({ builds })],
          machines: [machine({ state: 'busy', on: [work, { ...work, job: 'group/meadow', part: null }] })],
          caches: [cache({ software: [{ software: 'fruit', bytes: 2 ** 20 }] })],
        }),
      );
    },
  },
  'what the test that is on has printed': {
    at: livePage(JOB, '7'),
    given: (souschef) => {
      const results = [result({ name: 'test_lasts', outcome: 'running', ms: null, startedAt: at('11:50:00') })];
      souschef.send(TOPIC, run({ tests: [testRun({ printed: 1, results })] }));
      souschef.answers({
        [getGetTestOutputUrl(JOB, '7', 'apple.check')]: { test: 'test_lasts', lines: ['it is ripe'] },
      });
    },
    comes: 'it is ripe',
  },
  'the files of a past run': {
    at: runPage(JOB, '7'),
    given: (souschef) => {
      const files = [{ path: 'notes.txt', size: 812, image: false, deleted: false }];
      souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ files }) });
    },
  },
};
for (const [name, { at: address, given, comes = '' }] of Object.entries<(typeof quiet)[string]>({
  ...loud,
  ...quiet,
})) {
  test(`runs no script in a text that a build, a test or a person chose: ${name}`, async ({ page, souschef }) => {
    const ran: string[] = [];
    page.on('dialog', (dialog) => {
      ran.push(dialog.message());
      void dialog.dismiss();
    });
    const scripts = withScripts(souschef);
    scripts.answers({ [getGetProjectsUrl()]: [ORCHARD] });
    given(scripts);

    await page.goto(scriptedAt(address));
    const main = page.getByRole('main');
    await expect(main, 'the page shows a text with a script').toContainText('onerror=alert(1)');
    const buttons = main.getByRole('button');
    for (let i = 0; i < (await buttons.count()); i += 1) {
      const button = buttons.nth(i);
      if ((await button.getAttribute('aria-expanded')) !== 'true') await button.click();
    }
    await expect(main).toContainText(comes);

    // A browser tells of a script some time after it has met it, so one that comes last is waited for.
    await page.evaluate(() => {
      document.body.insertAdjacentHTML('beforeend', '<img src onerror="alert(`the last`)">');
    });
    await expect.poll(() => ran, 'the scripts that ran').toContain('the last');
    expect(ran, 'the scripts that ran').toEqual(['the last']);
  });
}
