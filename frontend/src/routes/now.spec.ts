import type { Locator, Page } from '@playwright/test';
import {
  type Build,
  type Cache,
  type Holder,
  type KeptImages,
  type Machine,
  type Queued,
  type Run,
} from '../lib/boundary';
import { livePage } from '../../tests/support/addresses';
import { lines, panel, rows } from '../../tests/support/reading';
import { expect, test } from '../../tests/support/souschef';
import { at, build, cache, holder, images, machine, now, result, run, testRun } from '../../tests/support/views';

const IDLE = 'Nothing is running or waiting.';
const titles = (page: Page): Locator => page.getByRole('main').getByRole('heading', { level: 2 });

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
  const job = 'meadow/main%2Fpr-625-d5e51a22';
  const other = run({ job, run: '1', number: 1, startedAt: at('10:00:00'), commit: null });
  souschef.send('now', now({ runs: [orchard, other] }));

  await page.goto('/');

  await expect(titles(page)).toHaveText([
    'orchard #7',
    'pr-625-d5e51a22 #1',
    'Machines',
    'Build caches',
    'Kept images',
  ]);
  const shown = panel(page, 'orchard #7');
  await expect(shown).not.toContainText('08d3b46');
  await expect(panel(page, 'pr-625-d5e51a22 #1')).not.toContainText('commit');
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
  const machine: Holder['machines'][number] = { name: 'bench-1', offline: false, job: null, run: null, part: null };
  const used = (by: string, part: string): typeof machine => ({ ...machine, job: 'group/orchard', run: by, part });
  const held: Record<string, Partial<Holder>> = {
    'the builds before it': { kind: 'part', parts: ['pear.compile', 'apple.compile'] },
    'the bench, which another run uses': { kind: 'machine', machines: [used('5', 'apple.check')] },
    'the bench, which a run with a number used twice uses': {
      kind: 'machine',
      machines: [used('5~1893456000', 'apple.check')],
    },
    'the bench, which its own run uses': { kind: 'machine', machines: [used('7', 'apple.compile')] },
    'either bench': { kind: 'machine', machines: [machine, { ...machine, name: 'bench-2', offline: true }] },
    'what Jenkins says': { kind: 'jenkins', text: 'In the quiet period. Expires in 4 sec' },
  };
  const tests = Object.entries(held).map(([label, by], i) =>
    testRun({
      part: `pear.${String(i)}`,
      label,
      machine: 'pear',
      state: 'waiting',
      startedAt: null,
      holder: holder(by),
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
  ]);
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
    'orchard #6',
    'meadow #3',
    'In the queue',
    'Machines',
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

test('follows the runs that wait in the queue, each with its own cause', async ({ page, souschef }) => {
  const waits = (job: string, why: string): Queued => ({ job: `group/${job}`, why, since: at('11:32:00') });
  const meadow = waits('meadow', 'Waiting for rig');
  const waiting = rows(panel(page, 'In the queue'), 'In the queue');
  souschef.send('now', now());
  await page.goto('/');
  await expect(page.getByText(IDLE)).toBeVisible();
  await expect(waiting).toHaveCount(0);

  for (const [queued, shown] of [
    [[waits('orchard', 'Waiting for big')], ['orchard Waiting for big since 11:32']],
    [
      [waits('orchard', 'Waiting for big'), meadow],
      ['orchard Waiting for big since 11:32', 'meadow Waiting for rig since 11:32'],
    ],
    [
      [waits('orchard', 'In the quiet period'), meadow],
      ['orchard In the quiet period since 11:32', 'meadow Waiting for rig since 11:32'],
    ],
  ] as const) {
    souschef.send('now', now({ queued: [...queued] }));
    await expect.poll(() => lines(waiting)).toEqual(shown);
  }

  souschef.send('now', now({ runs: [run()], queued: [meadow] }));
  await expect.poll(() => lines(waiting)).toEqual(['meadow Waiting for rig since 11:32']);
  await expect(panel(page, 'orchard #7')).toBeVisible();
});

/** What a running part does, as one line of its tile. */
const busy: Record<string, { of: Partial<Run>; says: string }> = {
  'the step that has run longest': {
    of: {
      builds: [
        build({
          steps: { done: 5297, total: 5298 },
          working: [
            { software: 'lib', step: 'compile', since: at('11:59:13') },
            { software: 'kernel', step: 'compile', since: at('11:41:40') },
            { software: 'font', step: 'package', since: null },
          ],
        }),
      ],
    },
    says: 'running Build 99 % kernel compile 18 m 20 s',
  },
  'the test on now, and how many have failed': {
    of: {
      tests: [
        testRun({
          total: 31,
          results: [
            result({ order: 2, outcome: 'failed', reason: 'wet' }),
            result({ name: 'test_holds', order: 3, outcome: 'error', reason: 'the rig is gone' }),
            result({ name: 'test_starts', order: 1 }),
            result({ name: 'test_dries[TST035]', order: 4, outcome: 'running', ms: null, startedAt: at('11:59:48') }),
          ],
        }),
      ],
    },
    says: 'running Board tests 2 failed 3 of 31 Dries TST035 12 s',
  },
};
for (const [name, { of, says }] of Object.entries(busy)) {
  test(`says what a running part is busy with: ${name}`, async ({ page, souschef }) => {
    souschef.send('now', now({ runs: [run(of)] }));

    await page.goto('/');

    await expect.poll(() => lines(rows(panel(page, 'orchard #7'), 'apple'))).toEqual([says]);
  });
}

test('keeps up by itself, and leaves as it is what was folded', async ({ page, souschef }) => {
  const working = (software: string): Build['working'] => [{ software, step: 'compile', since: at('11:59:50') }];
  const waits = testRun({
    state: 'waiting',
    startedAt: null,
    holder: holder({ kind: 'part', parts: ['apple.compile'] }),
  });
  souschef.send(
    'now',
    now({ runs: [run({ builds: [build({ working: working('kernel') })], tests: [waits] })], caches: [cache()] }),
  );
  await page.goto('/');
  const shown = panel(page, 'orchard #7');
  const tiles = rows(shown, 'apple');
  const caches = rows(panel(page, 'Build caches'), 'Build caches');
  const fold = panel(page, 'Kept images').getByRole('button', { name: 'Kept images' });
  await expect
    .poll(() => lines(tiles))
    .toEqual(['running Build 50 % kernel compile 10 s', 'waiting Board tests after Build']);
  await fold.click();
  await expect(panel(page, 'Kept images').getByText('taken by 0 images')).toBeHidden();

  await page.clock.setFixedTime(at('12:00:10'));
  await expect(shown).toContainText('running 1 h 00 m');
  await expect.poll(async () => (await lines(tiles))[0]).toBe('running Build 50 % kernel compile 20 s');

  const later = build({ steps: { done: 90, total: 100 }, working: working('lib') });
  souschef.send(
    'now',
    now({ runs: [run({ builds: [later], tests: [waits] })], caches: [cache({ bytes: 9 * 2 ** 30 })] }),
  );
  await expect.poll(async () => (await lines(tiles))[0]).toBe('running Build 90 % lib compile 20 s');
  await expect.poll(() => lines(caches)).toEqual(['9.0 GiB Shared state orchard no limit set']);
  await expect(fold).toHaveAttribute('aria-expanded', 'false');
  await expect(fold).toBeFocused();

  const done = build({ state: 'passed', endedAt: at('12:00:00'), durationMs: 1_800_000 });
  const running = { ...waits, state: 'running', startedAt: at('12:00:00'), holder: null } as const;
  souschef.send('now', now({ runs: [run({ builds: [done], tests: [running] })] }));
  await expect.poll(() => lines(tiles)).toEqual(['passed Build 30 m 00 s', 'running Board tests 0 of 2']);

  souschef.send('now', now({ runs: [run({ builds: [done], tests: [{ ...running, results: [result()] }] })] }));
  await expect.poll(() => lines(tiles)).toEqual(['passed Build 30 m 00 s', 'running Board tests 1 of 2']);

  souschef.send('now', now());
  await expect(page.getByText(IDLE)).toBeVisible();
  await expect(titles(page)).toHaveText(['Running and waiting', 'Machines', 'Build caches', 'Kept images']);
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

test('says nothing of what goes on before it is told', async ({ page, souschef }) => {
  await page.goto('/');
  await expect(page.getByLabel('Loading').first()).toBeVisible();
  await expect(page.getByText(IDLE)).toHaveCount(0);

  souschef.send('now', now());

  await expect(page.getByText(IDLE)).toBeVisible();
  await expect(page.getByLabel('Loading')).toHaveCount(0);
});

test('says what each machine does, and follows it', async ({ page, souschef }) => {
  const plum = { job: 'group/plum', run: '4' };
  const runs = [
    run({
      builds: [build(), build({ part: 'apple.again', startedAt: at('11:40:00') })],
      tests: [testRun({ part: 'pear.check', machine: 'pear' })],
    }),
    run({ ...plum, number: 4, builds: [build({ part: '-.tools', label: 'Tools', machine: null })] }),
  ];
  const on = (...parts: Array<string | null>): Machine['on'] =>
    parts.map((part) => ({ job: 'group/orchard', run: '7', part }));
  const machines = [
    machine(),
    machine({ name: 'rig1', state: 'busy', on: on('pear.check') }),
    machine({ name: 'oven', state: 'busy', on: [...on('apple.again'), { ...plum, part: '-.tools' }] }),
    machine({ name: 'mill', state: 'busy', on: [...on(null), { job: 'meadow', run: '3', part: 'apple.compile' }] }),
    machine({ name: 'shed', state: 'busy' }),
    machine({ name: 'rig2', state: 'offline', reason: 'Unplugged by <hand>' }),
    machine({ name: 'rig3', state: 'offline' }),
    machine({ name: 'kiln', state: 'offline', reason: 'Too hot', on: on('apple.compile') }),
  ];
  souschef.send('now', now({ runs, machines }));

  await page.goto('/');

  const shown = rows(panel(page, 'Machines'), 'Machines');
  await expect
    .poll(() => lines(shown))
    .toEqual([
      'bigbox doing nothing',
      'running rig1 Board tests pear, orchard #7',
      'running oven Build 2 apple, orchard #7 Tools Unknown machine, plum #4',
      'running mill orchard #7 meadow #3',
      'shed busy',
      'rig2 offline: Unplugged by <hand>',
      'rig3 offline: no reason given',
      'running kiln offline: Too hot Build apple, orchard #7',
    ]);
  const ways = await shown.getByRole('link').evaluateAll((links) => links.map((link) => link.getAttribute('href')));
  expect(ways).toEqual([
    livePage('group/orchard', '7', 'pear.check'),
    livePage('group/orchard', '7', 'apple.again'),
    livePage('group/plum', '4', '-.tools'),
    livePage('group/orchard', '7'),
    livePage('meadow', '3', 'apple.compile'),
    livePage('group/orchard', '7', 'apple.compile'),
  ]);

  const barn = machine({ name: 'barn', state: 'offline', reason: 'In repair' });
  souschef.send('now', now({ machines: [machine({ name: 'rig1' }), machine({ name: 'shed' }), barn] }));

  await expect
    .poll(() => lines(shown))
    .toEqual(['rig1 doing nothing', 'shed doing nothing', 'barn offline: In repair']);
  await expect(page.getByText(IDLE)).toBeVisible();
});

test('says that there is no machine', async ({ page, souschef }) => {
  souschef.send('now', now());

  await page.goto('/');

  await expect(panel(page, 'Machines')).toContainText('Jenkins has no machine.');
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
  const taken = await shown
    .locator('[stroke-dasharray]')
    .evaluateAll((arcs) => arcs.map((arc) => Math.round(parseFloat(arc.getAttribute('stroke-dasharray') ?? ''))));
  expect(taken, 'a half circle is filled by what is taken, in per cent').toEqual([89, 0, 100]);
  for (const [name, buttons] of Object.entries({
    'Build caches': ['Build caches', 'More'],
    'Kept images': ['Kept images'],
  })) {
    await expect(panel(page, name).getByRole('button')).toHaveText(buttons);
    await expect(panel(page, name).getByRole('link')).toHaveCount(0);
  }
});

test('shows on demand what takes the space in each cache, and follows it', async ({ page, souschef }) => {
  const pieces = (...all: Array<[string, number]>): Cache['software'] =>
    all.map(([software, mib]) => ({ software, bytes: mib * 2 ** 20 }));
  const small = Array.from({ length: 12 }, (_, i): [string, number] => [`lib-${String(i)}`, 90 - i]);
  const meadow = cache({ project: 'meadow', bytes: 2 ** 30, stale: true, at: at('11:32:00') });
  const caches = [
    cache({ kind: 'downloads', bytes: 4 * 2 ** 30 }),
    cache({ software: pieces(['kernel', 4096], ['webkit', 1536], ...small) }),
    { ...meadow, software: pieces(['kernel', 512]) },
    cache({ project: 'pasture' }),
    cache({ project: 'swamp', bytes: 0, software: [] }),
  ];
  souschef.send('now', now({ caches }));
  await page.goto('/');
  const shown = panel(page, 'Build caches');
  const spaces = shown.getByRole('group', { name: /^What takes the space in / });
  const spaceIn = (project: string): Locator =>
    shown.getByRole('group', { name: `What takes the space in Shared state, ${project}`, exact: true });
  const piecesIn = (project: string): Promise<string[]> => lines(spaceIn(project).getByRole('listitem'));
  await expect(rows(shown, 'Build caches')).toHaveCount(caches.length);
  await expect(spaces).toHaveCount(0);

  await shown.getByRole('button', { name: 'More', exact: true }).click();

  await expect(spaces, 'the sources name no software').toHaveCount(4);
  expect(await piecesIn('orchard')).toEqual([
    'kernel 4.0 GiB',
    'webkit 1.5 GiB',
    ...small.map(([name, mib]) => `${name} ${String(mib)} MiB`),
  ]);
  expect(await piecesIn('meadow')).toEqual(['kernel 512 MiB']);
  await expect(spaceIn('pasture')).toContainText('Not read');
  await expect(spaceIn('swamp')).toContainText('Nothing in it.');
  await expect(rows(shown, 'Build caches')).toHaveCount(caches.length);

  souschef.send('now', now({ caches: [cache({ software: pieces(['lib-3', 2048], ['webkit', 1536]) })] }));
  await expect.poll(() => piecesIn('orchard')).toEqual(['lib-3 2.0 GiB', 'webkit 1.5 GiB']);
  await expect(spaces).toHaveCount(1);

  await shown.getByRole('button', { name: 'Less', exact: true }).click();
  await expect(spaces).toHaveCount(0);

  souschef.send('now', now({ caches: [cache({ kind: 'downloads' })] }));
  await expect(shown.getByRole('button')).toHaveText(['Build caches']);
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
