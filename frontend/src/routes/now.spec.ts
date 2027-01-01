import type { Locator, Page } from '@playwright/test';
import { getGetProjectsUrl, type KeptImages } from '../lib/boundary';
import { livePage } from '../../tests/support/addresses';
import { lines } from '../../tests/support/reading';
import { expect, test } from '../../tests/support/souschef';
import { at, build, cache, holder, images, now, result, run, testRun } from '../../tests/support/views';

const IDLE = 'Nothing is running or waiting.';
const panel = (page: Page, name: string): Locator => page.getByRole('region', { name, exact: true });
const rows = (within: Locator, list: string): Locator =>
  within.getByRole('list', { name: list, exact: true }).getByRole('listitem');
const titles = (page: Page): Locator => page.getByRole('main').getByRole('heading', { level: 2 });

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [] });
});

test('shows every unfinished run with its parts, in the order they started', async ({ page, souschef }) => {
  const waits = { state: 'waiting', startedAt: null, holder: holder({ text: 'Waiting for rig' }) } as const;
  const orchard = run({
    builds: [
      build({ startedAt: at('11:00:00'), state: 'passed', endedAt: at('11:07:46'), durationMs: 466_000 }),
      build({
        part: 'apple.board.build',
        inside: 'apple.board',
        startedAt: at('11:50:00'),
        steps: { done: 398, total: 514 },
      }),
      build({ part: 'pear.compile', machine: 'pear', startedAt: at('11:01:00'), steps: { done: 5297, total: 12_345 } }),
      build({ part: 'pear.bundle', machine: 'pear', ...waits }),
      build({ part: '-.tools', label: 'Tools', machine: null, state: 'unknown', durationMs: 20_000 }),
    ],
    tests: [
      testRun({
        part: 'apple.host',
        label: 'Host tests',
        startedAt: at('11:08:00'),
        state: 'failed',
        durationMs: 54_000,
      }),
      testRun({ part: 'apple.lint', label: 'Lint', startedAt: at('11:45:00'), state: 'stopped', durationMs: 121_000 }),
      testRun({ part: 'apple.board', startedAt: at('11:40:00'), total: 31, results: [result()] }),
      testRun({ part: 'apple.soak', label: 'Soak tests', startedAt: null, state: 'notrun' }),
      testRun({ part: 'pear.host', label: 'Host tests', machine: 'pear', ...waits }),
    ],
  });
  const other = run({ job: 'meadow/main%2Fpr-625-d5e51a22', run: '1', number: 1, startedAt: at('10:00:00') });
  souschef.send('now', now({ runs: [orchard, other] }));

  await page.goto('/');

  await expect(titles(page)).toHaveText([
    'orchard #7',
    'Board tests apple, orchard #7',
    'Build 2 apple, orchard #7, during Board tests',
    'Build pear, orchard #7',
    'pr-625-d5e51a22 #1',
    'Build caches',
    'Kept images',
  ]);
  const shown = panel(page, 'orchard #7');
  await expect(shown).toContainText('commit 08d3b46');
  await expect(shown).toContainText('running 1 h 00 m');
  await expect(page.getByTitle('meadow/main/pr-625-d5e51a22 #1').first()).toBeVisible();
  expect(await lines(rows(shown, 'apple'))).toEqual([
    'passed Build 7 m 46 s',
    'failed Host tests 54 s',
    'running Board tests 1 of 31',
    'running Build 2 77 % during Board tests',
    'stopped Lint 2 m 01 s',
    'not run Soak tests not run',
  ]);
  expect(await lines(rows(shown, 'pear'))).toEqual([
    'running Build 42 %',
    'waiting Build 2 Waiting for rig',
    'waiting Host tests Waiting for rig',
  ]);
  expect(await lines(rows(shown, 'Unknown machine'))).toEqual(['unknown Tools 20 s']);
});

test('says what each waiting part waits for', async ({ page, souschef }) => {
  const machine = { name: 'bench-1', offline: false, job: null, run: null, part: null };
  const used = (by: string, part: string): object => ({ ...machine, job: 'group/orchard', run: by, part });
  const held = {
    'the builds before it': { kind: 'part', text: '', parts: ['pear.compile', 'apple.compile'] },
    'the bench, which another run uses': { kind: 'machine', machines: [used('5', 'apple.check')] },
    'the bench, which a run with a number used twice uses': {
      kind: 'machine',
      machines: [used('5~1893456000', 'apple.check')],
    },
    'the bench, which its own run uses': { kind: 'machine', machines: [used('7', 'apple.compile')] },
    'either bench': { kind: 'machine', machines: [machine, { ...machine, name: 'bench-2', offline: true }] },
    'what Jenkins says': { kind: 'jenkins', text: 'In the quiet period. Expires in 4 sec' },
    'nobody knows': { kind: 'jenkins', text: '' },
  } as const;
  const tests = Object.entries(held).map(([label, by], i) =>
    testRun({
      part: `pear.${String(i)}`,
      label,
      machine: 'pear',
      state: 'waiting',
      startedAt: null,
      holder: holder(by as Partial<ReturnType<typeof holder>>),
    }),
  );
  const builds = [build(), build({ part: 'pear.compile', machine: 'pear' })];
  souschef.send('now', now({ runs: [run({ builds, tests })] }));

  await page.goto('/');

  const waiting = rows(panel(page, 'orchard #7'), 'pear').filter({ has: page.getByRole('img', { name: 'waiting' }) });
  await expect(waiting).toHaveCount(tests.length);
  expect(await lines(waiting)).toEqual([
    'waiting the builds before it after Build and Build apple',
    'waiting the bench, which another run uses for bench-1, in use by orchard #5',
    'waiting the bench, which a run with a number used twice uses for bench-1, in use by orchard #5',
    'waiting the bench, which its own run uses for bench-1, in use by Build apple',
    'waiting either bench for bench-1, in use or bench-2, offline',
    'waiting what Jenkins says In the quiet period. Expires in 4 sec',
    'waiting nobody knows for what is not recorded',
  ]);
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
  souschef.send('now', now({ runs: [run({ builds: [build({ steps: { done: 5297, total: 5298 }, working })] })] }));
  await page.goto('/');
  const shown = panel(page, 'Build apple, orchard #7');
  const steps = rows(shown, 'Steps on now');
  const longest = ['kernel compile 18 m 20 s', 'app configure 1 m 02 s', 'lib compile 47 s', 'tool install 10 s'];
  await expect(shown).toContainText('running 30 m 00 s');
  await expect(shown).toContainText('99 %');
  await expect(shown).toContainText('5,297 of 5,298 steps');
  await expect(shown).toContainText('and 2 more');
  expect(await lines(steps)).toEqual(longest);

  await shown.getByRole('button', { name: 'More' }).click();

  await expect(steps).toHaveCount(6);
  expect(await lines(steps)).toEqual([...longest, 'icon fetch 1 s', 'font package not recorded']);
  await expect(shown).not.toContainText('more');
});

test('says that a build is between two steps', async ({ page, souschef }) => {
  souschef.send('now', now({ runs: [run({ builds: [build()] })] }));

  await page.goto('/');

  await expect(panel(page, 'Build apple, orchard #7')).toContainText('Between steps');
});

test('shows how far a test run is, and its failures first', async ({ page, souschef }) => {
  const reason = 'AssertionError: back after 61.8 s\nassert 61.8 < 60';
  const results = [
    result({ name: 'TestPower::test_back_after_a_fault[TST034]', order: 2, outcome: 'failed', ms: 61_800, reason }),
    result({ name: 'test_holds', order: 4, outcome: 'error', ms: 5000, reason: 'the rig is gone' }),
    result({ name: 'test_starts', order: 1 }),
    result({ name: 'test_dries', order: 3, outcome: 'skipped', ms: null }),
    result({ name: 'test_climbs', order: 5, ms: 2000 }),
    result({ name: 'test_boots[TST035]', order: 6, outcome: 'running', ms: null, startedAt: at('11:59:48') }),
  ];
  souschef.send('now', now({ runs: [run({ tests: [testRun({ total: 31, results })] })] }));
  await page.goto('/');
  const shown = panel(page, 'Board tests apple, orchard #7');
  const list = rows(shown, 'Results');
  const first = [
    'failed Back after a fault TST034 1 m 02 s AssertionError: back after 61.8 s assert 61.8 < 60',
    'error Holds 5 s the rig is gone',
    'passed Climbs 2 s',
    'skipped Dries skipped',
  ];
  await expect(shown).toContainText('running 30 m 00 s');
  await expect(shown).toContainText('5 of 31');
  await expect(shown).toContainText('2 failed');
  expect(await lines(rows(shown, 'Test on now'))).toEqual(['Boots TST035 12 s']);
  expect(await lines(list)).toEqual(first);
  const bars = shown.getByRole('group', { name: 'Time of each test' }).getByRole('img');
  expect(await bars.evaluateAll((all) => all.map((bar) => bar.getAttribute('aria-label')))).toEqual([
    'Starts, passed, 41 s',
    'Back after a fault TST034, failed, 1 m 02 s',
    'Dries, skipped',
    'Holds, error, 5 s',
    'Climbs, passed, 2 s',
    'Boots TST035, running, 12 s',
  ]);
  await expect(rows(shown, 'Key')).toHaveText(['passed', 'failed', 'skipped', 'on now', 'still to come']);

  await shown.getByRole('button', { name: 'More' }).click();

  await expect(list).toHaveCount(5);
  expect(await lines(list)).toEqual([...first, 'passed Starts 41 s']);
});

test('names no failure while there is none, and only what is in view', async ({ page, souschef }) => {
  souschef.send('now', now({ runs: [run({ tests: [testRun({ total: 1, results: [result()] })] })] }));

  await page.goto('/');

  const shown = panel(page, 'Board tests apple, orchard #7');
  await expect(shown).toContainText('1 of 1');
  await expect(shown).toContainText('none failed');
  await expect(shown).toContainText('Between tests');
  await expect(rows(shown, 'Key')).toHaveText(['passed']);
  await expect(shown.getByRole('button', { name: 'More' })).toHaveCount(0);
});

test('shows a run that is queued, and one that cannot be read, beside the others', async ({ page, souschef }) => {
  const error = 'Jenkins answered HTTP 500';
  souschef.send(
    'now',
    now({
      runs: [run({ builds: [build()] }), run({ run: '6', number: 6, builds: [build()] })],
      unread: [
        { job: 'group/orchard', run: '6', error },
        { job: 'group/meadow', run: '3', error },
      ],
      queued: [{ job: 'group/orchard', why: 'Waiting for big', since: at('11:32:00') }],
    }),
  );

  await page.goto('/');

  await expect(titles(page)).toHaveText([
    'orchard #7',
    'Build apple, orchard #7',
    'orchard #6',
    'Build apple, orchard #6',
    'meadow #3',
    'In the queue',
    'Build caches',
    'Kept images',
  ]);
  await expect(panel(page, 'orchard #7')).not.toContainText('Cannot be read');
  await expect(panel(page, 'orchard #6')).toContainText(`Cannot be read: ${error}`);
  await expect(panel(page, 'orchard #6')).not.toContainText('running');
  expect(await lines(rows(panel(page, 'orchard #6'), 'apple'))).toEqual(['running Build 50 %']);
  await expect(panel(page, 'meadow #3')).toContainText(`Cannot be read: ${error}`);
  expect(await lines(rows(panel(page, 'In the queue'), 'In the queue'))).toEqual([
    'orchard Waiting for big since 11:32',
  ]);
  await expect(page.getByText(IDLE)).toHaveCount(0);
});

test('keeps up by itself, and leaves what was opened open', async ({ page, souschef }) => {
  const steps = ['kernel', 'lib', 'app', 'font', 'tool'].map((software) => ({
    software,
    step: 'compile',
    since: at('11:59:50'),
  }));
  const waits = testRun({
    state: 'waiting',
    startedAt: null,
    holder: holder({ kind: 'part', parts: ['apple.compile'] }),
  });
  souschef.send(
    'now',
    now({ runs: [run({ builds: [build({ working: steps })], tests: [waits] })], caches: [cache()] }),
  );
  await page.goto('/');
  const tiles = rows(panel(page, 'orchard #7'), 'apple');
  const builds = panel(page, 'Build apple, orchard #7');
  const tests = panel(page, 'Board tests apple, orchard #7');
  const caches = rows(panel(page, 'Build caches'), 'Build caches');
  await expect.poll(() => lines(tiles)).toEqual(['running Build 50 %', 'waiting Board tests after Build']);
  await builds.getByRole('button', { name: 'More' }).click();
  await expect(rows(builds, 'Steps on now')).toHaveCount(5);

  await page.clock.setFixedTime(at('12:00:10'));
  await expect(builds).toContainText('running 30 m 10 s');

  const later = build({
    steps: { done: 90, total: 100 },
    working: [...steps, { software: 'icon', step: 'fetch', since: null }],
  });
  souschef.send(
    'now',
    now({ runs: [run({ builds: [later], tests: [waits] })], caches: [cache({ bytes: 9 * 2 ** 30 })] }),
  );
  await expect(rows(builds, 'Steps on now')).toHaveCount(6);
  await expect(builds.getByRole('button', { name: 'Less' })).toBeFocused();
  await expect.poll(() => lines(caches)).toEqual(['9.0 GiB Shared state orchard no limit set']);

  const done = build({ state: 'passed', endedAt: at('12:00:00'), durationMs: 1_800_000 });
  const running = { ...waits, state: 'running', startedAt: at('12:00:00'), holder: null } as const;
  souschef.send('now', now({ runs: [run({ builds: [done], tests: [running] })] }));
  await expect.poll(() => lines(tiles)).toEqual(['passed Build 30 m 00 s', 'running Board tests 0 of 2']);
  await expect(builds).toHaveCount(0);

  souschef.send('now', now({ runs: [run({ builds: [done], tests: [{ ...running, results: [result()] }] })] }));
  await expect.poll(() => lines(rows(tests, 'Results'))).toEqual(['passed Boots 41 s']);

  souschef.send('now', now());
  await expect(page.getByText(IDLE)).toBeVisible();
  await expect(titles(page)).toHaveText(['Running and waiting', 'Build caches', 'Kept images']);
});

test('leads to the page of a run and of each of its parts', async ({ page, souschef }) => {
  const waits = testRun({ state: 'waiting', startedAt: null, holder: holder() });
  souschef.send('now', now({ runs: [run({ builds: [build()], tests: [waits] })] }));

  await page.goto('/');

  const shown = panel(page, 'orchard #7');
  await expect(shown.getByRole('link', { name: 'Open the run' })).toHaveAttribute(
    'href',
    livePage('group/orchard', '7'),
  );
  await expect(rows(shown, 'apple').getByRole('link')).toHaveCount(1);
  await expect(rows(shown, 'apple').getByRole('link')).toHaveAttribute(
    'href',
    livePage('group/orchard', '7', 'apple.compile'),
  );
});

test('folds a panel, which then still says the main thing', async ({ page, souschef }) => {
  souschef.send('now', now({ runs: [run({ builds: [build()] })] }));
  await page.goto('/');
  const shown = panel(page, 'Build apple, orchard #7');
  const fold = shown.getByRole('button', { name: 'Build apple, orchard #7' });
  await expect(fold).toHaveAttribute('aria-expanded', 'true');

  await fold.click();

  await expect(fold).toHaveAttribute('aria-expanded', 'false');
  await expect(shown.getByText('50 of 100 steps')).toBeHidden();
  await expect(shown.getByText('running 30 m 00 s')).toBeVisible();
});

test('leaves the kept images folded on a phone', async ({ page, souschef }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  souschef.send('now', now({ images: images({ bytes: 2 ** 30, knownBytes: 2 ** 30, count: 1 }) }));

  await page.goto('/');

  const shown = panel(page, 'Kept images');
  await expect(shown.getByRole('button', { name: 'Kept images' })).toHaveAttribute('aria-expanded', 'false');
  await expect(shown).toContainText('1.0 GiB');
  await expect(shown.getByText('taken by 1 image')).toBeHidden();
});

test('says nothing of what goes on before it is told', async ({ page, souschef }) => {
  await page.goto('/');
  await expect(page.getByLabel('Loading').first()).toBeVisible();
  await expect(page.getByText(IDLE)).toHaveCount(0);

  souschef.send('now', now());

  await expect(page.getByText(IDLE)).toBeVisible();
  await expect(page.getByLabel('Loading')).toHaveCount(0);
});

test('shows the space in each cache, and nothing to change it with', async ({ page, souschef }) => {
  souschef.send(
    'now',
    now({
      caches: [
        cache({ kind: 'downloads', bytes: 4 * 2 ** 30, left: 512 * 2 ** 20 }),
        cache(),
        cache({ project: 'meadow', bytes: 0, left: 2 ** 40 }),
        cache({ project: 'pasture', bytes: 2 ** 40, left: 0 }),
        cache({ project: 'swamp', bytes: null, stale: true }),
        cache({ project: 'swamp', kind: 'attic', bytes: 812 }),
      ],
    }),
  );

  await page.goto('/');

  const shown = panel(page, 'Build caches');
  await expect(rows(shown, 'Build caches')).toHaveCount(6);
  expect(await lines(rows(shown, 'Build caches'))).toEqual([
    '4.0 GiB Downloads orchard 512 MiB left',
    '8.7 GiB Shared state orchard no limit set',
    '0 B Shared state meadow 1.0 TiB left',
    '1.0 TiB Shared state pasture 0 B left',
    'Not read Shared state swamp',
    '812 B attic swamp no limit set',
  ]);
  for (const name of ['Build caches', 'Kept images']) {
    await expect(panel(page, name).getByRole('button')).toHaveCount(1);
    await expect(panel(page, name).getByRole('button')).toHaveAccessibleName(name);
    await expect(panel(page, name).getByRole('link')).toHaveCount(0);
  }
});

/** What is kept, and every line that is then said of it. */
const kept: Record<string, { of: Partial<KeptImages>; says: string }> = {
  none: { of: {}, says: '0 B taken by 0 images' },
  one: { of: { bytes: 2 ** 30, knownBytes: 2 ** 30, count: 1 }, says: '1.0 GiB taken by 1 image' },
  several: { of: { bytes: 3.5 * 2 ** 30, knownBytes: 3.5 * 2 ** 30, count: 34 }, says: '3.5 GiB taken by 34 images' },
  'some of a size that is not known': {
    of: { bytes: null, knownBytes: 3.5 * 2 ** 30, count: 34, sizeUnknown: 2 },
    says: 'at least 3.5 GiB taken by 34 images 2 not read',
  },
  'perhaps more than are known': {
    of: { bytes: null, knownBytes: 2 ** 30, count: 3 },
    says: 'at least 1.0 GiB taken by 3 images',
  },
};
for (const [name, { of, says }] of Object.entries(kept)) {
  test(`shows the space that the kept images take: ${name}`, async ({ page, souschef }) => {
    souschef.send('now', now({ images: images(of) }));

    await page.goto('/');

    await expect(panel(page, 'Kept images')).toBeVisible();
    expect(await lines(panel(page, 'Kept images'))).toEqual([`Kept images ${says}`]);
  });
}
