import type { Locator, Page } from '@playwright/test';
import {
  type BuildDetail,
  type BuildImage,
  getGetBuildUrl,
  getGetDependenciesUrl,
  getGetRunUrl,
  type Lookups,
  type StepFailure,
} from '../lib/boundary';
import { livePage, runPage } from '../../tests/support/addresses';
import { lines, panel, rows } from '../../tests/support/reading';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { at, baked, build, buildImage, detail, ended, run, status, step } from '../../tests/support/views';

const JOB = 'group/orchard';
const PART = 'apple.compile';
const DETAIL = getGetBuildUrl(JOB, '7', PART);
const NEEDS = getGetDependenciesUrl(JOB, '7', PART);
const HERE = runPage(JOB, '7', PART);
const TOPIC = `run:${JOB}/7`;

const timeline = (page: Page): Locator => panel(page, 'Timeline');
/** The pieces of software on the timeline. */
const pieces = (page: Page): Locator =>
  timeline(page).getByRole('list', { name: 'Steps by software' }).getByRole('button');
const tabs = (page: Page): Locator => page.getByRole('navigation', { name: 'Build', exact: true }).getByRole('link');
const gives = (souschef: Souschef, ...of: Parameters<typeof baked>): void => {
  souschef.answers(baked(...of));
};

/** Steps of three pieces, two of them at the same time. */
const STEPS = [
  step({ step: 'fetch', start: at('09:00:00'), ms: 10_000 }),
  step({ software: 'water', step: 'compile', start: at('09:00:05'), ms: 190_000 }),
  step({ step: 'compile', start: at('09:00:12'), ms: 121_000, state: 'failed' }),
  step({ software: 'stone', step: 'package_setscene', start: at('09:00:02'), ms: 1000, state: 'stopped' }),
];

test('shows the steps of each piece of software with their start and their time', async ({ page, souschef }) => {
  gives(souschef, { steps: STEPS });
  await page.goto(HERE);
  await expect(timeline(page)).toContainText('3 m 20 s');
  await expect.poll(() => lines(pieces(page))).toEqual(['water 3 m 10 s', 'fruit 2 m 11 s', 'stone 1 s']);

  await timeline(page).getByRole('button', { name: 'By start', exact: true }).click();
  await expect.poll(() => lines(pieces(page))).toEqual(['fruit 2 m 11 s', 'stone 1 s', 'water 3 m 10 s']);

  await pieces(page).first().click();

  await expect(pieces(page).first()).toHaveAttribute('aria-expanded', 'true');
  expect(await lines(rows(timeline(page), 'Steps of fruit'))).toEqual([
    'fetch from 0 s 10 s',
    'compile from 12 s 2 m 01 s, failed',
  ]);
  const bar = (title: string): Promise<{ x: number; width: number } | null> =>
    rows(timeline(page), 'Steps of fruit').getByTitle(title, { exact: true }).boundingBox();
  const [fetched, compiled] = [await bar('fetch, 10 s'), await bar('compile, 2 m 01 s')];
  if (!fetched || !compiled) throw new Error('the bars of the steps are not drawn');
  expect(fetched.x + fetched.width, 'a step that came first ends before the next begins').toBeLessThan(compiled.x);

  await pieces(page).nth(1).click();

  await expect(pieces(page).first(), 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  expect(await lines(rows(timeline(page), 'Steps of stone'))).toEqual(['package setscene from 2 s 1 s, stopped']);
});

test('begins with the first step where the start of the build is not recorded', async ({ page, souschef }) => {
  const steps = [
    step({ software: 'water', start: at('09:00:12'), ms: 30_000 }),
    step({ step: 'fetch', start: at('09:00:05'), ms: 7000 }),
  ];
  gives(souschef, { steps }, { startedAt: null });
  await page.goto(HERE);

  await pieces(page).filter({ hasText: 'fruit' }).click();
  await expect.poll(() => lines(rows(timeline(page), 'Steps of fruit'))).toEqual(['fetch from 0 s 7 s']);

  await pieces(page).filter({ hasText: 'water' }).click();
  await expect.poll(() => lines(rows(timeline(page), 'Steps of water'))).toEqual(['compile from 7 s 30 s']);
});

test('tells how much of the processor and the memory was in use at each moment', async ({ page, souschef }) => {
  const load = { bucketMs: 40_000, processor: [null, 1, 0.456, 0, null], memory: [0.3, 0.05, 0.5, 0.999, null] };
  gives(souschef, { load });
  const moment = timeline(page).getByRole('slider', { name: 'Moment' });
  const inUse = timeline(page)
    .getByRole('img', { name: / in use$/ })
    .locator('..');
  const first = '40 s: processor 100 %, memory 5 %';
  await page.goto(HERE);
  await expect(moment, 'the first moment that has both figures').toHaveAttribute('aria-valuetext', first);

  for (const [second, says, processor, memory] of [
    ['0', '0 s: no processor figure, memory 30 %', 'none at 0 s', '30 %'],
    ['119', '1 m 59 s: processor 45 %, memory 50 %', '45 %', '50 %'],
    ['120', '2 m 00 s: processor 0 %, memory 99 %', '0 %', '99 %'],
    ['200', '3 m 20 s: no processor figure, no memory figure', 'none at 3 m 20 s', 'none at 3 m 20 s'],
  ] as const) {
    await moment.fill(second);
    await expect(moment).toHaveAttribute('aria-valuetext', says);
    await expect(inUse).toHaveText([`Processor in use ${processor}`, `Memory in use ${memory}`]);
  }
  await expect(timeline(page)).not.toContainText('ot recorded');

  const graph = await timeline(page).getByRole('img', { name: 'Memory in use' }).boundingBox();
  if (!graph) throw new Error('the graph of the memory is not drawn');
  await page.mouse.move(graph.x + graph.width / 2, graph.y + graph.height / 2);
  await expect(moment).toHaveAttribute('aria-valuetext', '1 m 40 s: processor 45 %, memory 50 %');

  await page.mouse.move(0, 0);

  await expect(moment).toHaveAttribute('aria-valuetext', first);
});

/** Builds that never recorded both at once, what is read out first, and what is said of one they never recorded. */
const alone: Record<
  string,
  { processor: Array<number | null>; memory: Array<number | null>; says: string; lacks?: string }
> = {
  'each at another moment': {
    processor: [null, null, null, 0.7],
    memory: [null, 0.4, null, null],
    says: '50 s: no processor figure, memory 40 %',
  },
  'the processor alone': {
    processor: [null, 0.7],
    memory: [null, null],
    says: '1 m 40 s: processor 70 %, no memory figure',
    lacks: 'Memory in use Not recorded',
  },
  'the memory alone': {
    processor: [null, null],
    memory: [null, 0.4],
    says: '1 m 40 s: no processor figure, memory 40 %',
    lacks: 'Processor in use Not recorded',
  },
};
for (const [name, { processor, memory, says, lacks }] of Object.entries(alone)) {
  test(`reads out the first moment with one figure where none has both: ${name}`, async ({ page, souschef }) => {
    gives(souschef, { load: { bucketMs: 200_000 / processor.length, processor, memory } });

    await page.goto(HERE);

    await expect(timeline(page).getByRole('slider', { name: 'Moment' })).toHaveAttribute('aria-valuetext', says);
    if (lacks) await expect(timeline(page)).toContainText(lacks, { useInnerText: true });
  });
}

test('has no moment to choose where a build recorded neither', async ({ page, souschef }) => {
  gives(souschef, { load: { bucketMs: 100_000, processor: [null, null], memory: [null, null] } });

  await page.goto(HERE);

  await expect(timeline(page)).toContainText('Processor in use Not recorded', { useInnerText: true });
  await expect(timeline(page)).toContainText('Memory in use Not recorded', { useInnerText: true });
  await expect(timeline(page).getByRole('slider')).toHaveCount(0);
});

const LONG = Array.from({ length: 12 }, (_, i) => `line ${String(i + 1)}`).join('\n');

/** Builds that failed, and what stands above the tabs of each. */
const failures: Record<string, { failures: StepFailure[]; lists: string[] }> = {
  'one step': {
    failures: [{ software: 'fruit', step: 'compile', reason: 'fruit.c:12: error: no ladder' }],
    lists: ['failed fruit compile fruit.c:12: error: no ladder'],
  },
  'several steps, of which one gave no reason': {
    failures: [
      { software: 'water', step: 'fetch', reason: 'the well is dry' },
      { software: 'stone', step: 'install', reason: null },
    ],
    lists: ['failed water fetch the well is dry', 'failed stone install reason not recorded'],
  },
  'no step': { failures: [], lists: [] },
};
for (const [name, { failures: of, lists }] of Object.entries(failures)) {
  test(`shows the failed steps of a build above all else of it: ${name}`, async ({ page, souschef }) => {
    gives(souschef, {}, { state: 'failed', failures: of });

    await page.goto(HERE);

    await expect(timeline(page)).toBeVisible();
    await expect(panel(page, 'Failed')).toContainText('Build');
    expect(await lines(rows(page.getByRole('main'), 'Failed steps'))).toEqual(lists);
    const none = page.getByText('No failed step was recorded.');
    await expect(none).toHaveCount(of.length === 0 ? 1 : 0);
    const steps = of.length === 0 ? none : page.getByRole('list', { name: 'Failed steps', exact: true });
    const [failed, first] = await Promise.all([steps.boundingBox(), tabs(page).first().boundingBox()]);
    expect(failed && failed.y + failed.height, 'they end above the tabs').toBeLessThanOrEqual(first?.y ?? 0);
  });
}

test('shows the whole of a long reason on demand', async ({ page, souschef }) => {
  gives(souschef, {}, { state: 'failed', failures: [{ software: 'fruit', step: 'compile', reason: LONG }] });
  const failed = rows(page.getByRole('main'), 'Failed steps');
  await page.goto(HERE);
  await expect(failed).toContainText('line 8');
  await expect(failed).not.toContainText('line 9');

  await failed.getByRole('button', { name: 'Show the whole reason' }).click();

  await expect(failed).toContainText('line 12');
});

test('says that a build cannot be read, and shows it once it can', async ({ page, souschef }) => {
  gives(souschef, {}, { state: 'failed', failures: [{ software: 'fruit', step: 'compile', reason: 'no ladder' }] });
  souschef.fails(DETAIL, 503);
  await page.goto(HERE);
  await expect(page.getByText('This build cannot be read.')).toBeVisible();
  await expect(rows(page.getByRole('main'), 'Failed steps'), 'the run itself tells of them').toHaveCount(1);

  souschef.answers({ [DETAIL]: detail() });
  souschef.send('status', status({ history: 2 }));

  await expect(pieces(page)).toHaveCount(1);
  await expect(page.getByText('This build cannot be read.')).toBeHidden();
});

test('asks nothing again of a build that is over while other parts of its run begin', async ({ page, souschef }) => {
  const goesOn = (others: string[]): void => {
    const more = others.map((machine) => build({ part: `${machine}.compile`, machine }));
    souschef.send(TOPIC, run({ builds: [build({ state: 'passed', durationMs: 200_000 }), ...more] }));
  };
  const asked = (): string[] =>
    souschef.asked().filter((request) => [`GET ${DETAIL}`, `GET ${NEEDS}`].includes(request));
  souschef.answers({ [DETAIL]: detail(), [NEEDS]: { software: [], needs: [] } });
  goesOn([]);
  await page.goto(livePage(JOB, '7', PART, 'why'));
  await expect(panel(page, 'Dependencies')).toBeVisible();
  const before = asked();

  for (const others of [['pear'], ['pear', 'plum'], ['pear', 'plum', 'fig']]) {
    goesOn(others);
    await expect(page.getByRole('main')).toContainText(others.at(-1) ?? '');
  }

  expect(asked()).toEqual(before);
});

const openTab = (page: Page): Locator =>
  page.getByRole('navigation', { name: 'Build', exact: true }).locator('a[aria-current="true"]');

test('shows one thing of a build at a time, each at an address of its own', async ({ page, souschef }) => {
  const warnings = [
    { text: 'one', count: 1 },
    { text: 'two', count: 9 },
  ];
  gives(souschef, {}, { warnings });
  await page.goto(HERE);
  await expect(openTab(page)).toHaveText('Timeline');
  await expect(tabs(page).filter({ hasText: 'Warnings' }), 'the different ones are counted').toHaveText('Warnings 2');

  for (const [name, at, shows] of [
    ['Build caches', 'caches', 'Outputs made again'],
    ['Software', 'software', 'Software'],
    ['Warnings', 'warnings', 'Warnings'],
  ] as const) {
    await tabs(page).filter({ hasText: name }).click();
    await expect(page).toHaveURL(runPage(JOB, '7', PART, at));
    await expect(openTab(page)).toContainText(name);
    await expect(panel(page, shows)).toBeVisible();
    await expect(timeline(page)).toHaveCount(0);
  }
});

/** What builds found in the caches, and what is said of it. */
const lookups: Record<string, { of: Lookups; says: string[] }> = {
  'nearly all': { of: { wanted: 1219, found: 1201 }, says: ['98 %', '1,201 of 1,219 outputs', '18 not found'] },
  all: { of: { wanted: 12, found: 12 }, says: ['100 %', '12 of 12 outputs', '0 not found'] },
  'nothing, as it looked for nothing': { of: { wanted: 0, found: 0 }, says: ['It looked for no output.'] },
};
for (const [name, { of, says }] of Object.entries(lookups)) {
  test(`shows what a build found in the build caches: ${name}`, async ({ page, souschef }) => {
    gives(souschef, {}, { lookups: of });

    await page.goto(runPage(JOB, '7', PART, 'caches'));

    for (const text of says) await expect(panel(page, 'Found in the build caches')).toContainText(text);
  });
}

test('lists the outputs that a build made again by their software, the most first', async ({ page, souschef }) => {
  const outputs = [
    { software: 'fruit', step: 'package' },
    { software: 'water', step: 'create_spdx' },
    { software: 'water', step: 'package_qa' },
  ];
  gives(souschef, { outputs });
  const again = panel(page, 'Outputs made again');
  const software = again.getByRole('list', { name: 'Outputs made again' }).getByRole('button');
  await page.goto(runPage(JOB, '7', PART, 'caches'));
  await expect.poll(() => lines(software)).toEqual(['water 2', 'fruit 1']);

  await software.first().click();

  await expect(software.first()).toHaveAttribute('aria-expanded', 'true');
  await expect(again).toContainText('create spdx, package qa');

  await software.last().click();

  await expect(software.first(), 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  await expect(again).not.toContainText('create spdx');
});

test('shows the software of each image with its version and its size', async ({ page, souschef }) => {
  const images = [
    buildImage({
      software: [
        { name: 'libfruit', software: 'fruit', version: '1.0-r0', bytes: 2 ** 20 },
        { name: 'water', software: 'water', version: '2.1', bytes: null },
      ],
    }),
    buildImage({ name: 'debug-image', software: [{ name: 'stone', software: 'stone', version: '3', bytes: 1024 }] }),
  ];
  gives(souschef, { images });

  await page.goto(runPage(JOB, '7', PART, 'software'));

  const first = panel(page, 'Software in orchard-image');
  await expect
    .poll(() => lines(rows(first, 'Software in orchard-image')))
    .toEqual(['libfruit 1.0-r0 1 MiB', 'water 2.1 not recorded']);
  const second = panel(page, 'Software in debug-image');
  expect(await lines(rows(second, 'Software in debug-image'))).toEqual(['stone 3 1 KiB']);
});

/** Panels with a long list, which shows its first rows until all are asked for. */
const LONG_LISTS: Record<
  string,
  { tab: string; title: string; list?: string; few: number; first: string; of: Partial<BuildDetail> }
> = {
  'the pieces on the timeline': {
    tab: '',
    title: 'Timeline',
    list: 'Steps by software',
    few: 24,
    first: 'piece-29',
    of: {
      steps: Array.from({ length: 30 }, (_, i) =>
        step({ software: `piece-${String(i)}`, start: at('09:00:00') + i, ms: 60_000 + i * 1000 }),
      ),
    },
  },
  'the software made again': {
    tab: 'why',
    title: 'Made again',
    few: 12,
    first: 'piece-0',
    of: {
      rebuilt: Array.from({ length: 30 }, (_, i) => ({
        software: `piece-${String(i)}`,
        ms: 60_000,
        causes: null,
        notHeld: false,
      })),
    },
  },
  'the outputs made again': {
    tab: 'caches',
    title: 'Outputs made again',
    few: 12,
    first: 'piece-0',
    of: { outputs: Array.from({ length: 30 }, (_, i) => ({ software: `piece-${String(i)}`, step: 'package' })) },
  },
  'the software in an image': {
    tab: 'software',
    title: 'Software in orchard-image',
    few: 18,
    first: 'piece-0',
    of: {
      images: [
        buildImage({
          software: Array.from({ length: 30 }, (_, i) => ({
            name: `piece-${String(i)}`,
            software: 'piece',
            version: '1',
            bytes: 1,
          })),
        }),
      ],
    },
  },
  'what changed in an image': {
    tab: 'software',
    title: 'What changed in orchard-image',
    few: 18,
    first: 'piece-0',
    of: {
      images: [
        buildImage({
          since: { job: JOB, run: '6', part: PART },
          changes: Array.from({ length: 30 }, (_, i) => ({ name: `piece-${String(i)}`, was: '1', now: '2' })),
        }),
      ],
    },
  },
};
for (const [name, { tab, title, list = title, few, first, of }] of Object.entries(LONG_LISTS)) {
  test(`shows the first rows of a long list, and all on demand: ${name}`, async ({ page, souschef }) => {
    const shown = rows(panel(page, title), list);
    const rest = panel(page, title).getByText(`and ${String(30 - few)} more`, { exact: true });
    gives(souschef, of);
    souschef.answers({ [NEEDS]: { software: [], needs: [] } });
    await page.goto(runPage(JOB, '7', PART, tab || undefined));
    await expect(shown).toHaveCount(few);
    await expect(shown.first()).toContainText(first);
    await expect(rest).toBeVisible();

    await panel(page, title).getByRole('button', { name: 'More', exact: true }).click();

    await expect(shown).toHaveCount(30);
    await expect(rest).toBeHidden();

    await panel(page, title).getByRole('button', { name: 'Less', exact: true }).click();

    await expect(shown).toHaveCount(few);
  });
}

/** Panels that can be empty, what each says then, and the builds that have nothing and that recorded nothing. */
const EMPTY: Record<
  string,
  {
    tab?: string;
    title: string;
    says: string;
    nothing: Parameters<typeof baked>;
    unrecorded: Parameters<typeof baked>;
  }
> = {
  steps: { title: 'Timeline', says: 'No step ran.', nothing: [{ steps: [] }], unrecorded: [{ steps: null }] },
  'outputs made again': {
    tab: 'caches',
    title: 'Outputs made again',
    says: 'No output was made again.',
    nothing: [{ outputs: [] }],
    unrecorded: [{ outputs: null }],
  },
  warnings: {
    tab: 'warnings',
    title: 'Warnings',
    says: 'None.',
    nothing: [{}, { warnings: [] }],
    unrecorded: [{}, { warnings: null }],
  },
};
for (const [name, { tab, title, says, nothing, unrecorded }] of Object.entries(EMPTY)) {
  test(`tells a build without ${name} from one of which they are not known`, async ({ page, souschef }) => {
    const shown = panel(page, title);
    gives(souschef, ...nothing);
    await page.goto(runPage(JOB, '7', PART, tab));
    await expect(shown).toContainText(says);
    await expect(tabs(page).last()).toHaveText('Warnings');

    gives(souschef, ...unrecorded);
    souschef.send('status', status({ history: 2 }));

    await expect(shown).toContainText('Not recorded');
    await expect(shown).not.toContainText(says);
  });
}

test('finds software in an image by a part of its name', async ({ page, souschef }) => {
  const named = (name: string): { name: string; software: string; version: string; bytes: number } => ({
    name,
    software: name,
    version: '1',
    bytes: 1024,
  });
  const stones = Array.from({ length: 20 }, (_, i) => named(`stone-${String(i)}`));
  gives(souschef, { images: [buildImage({ software: [named('libfruit'), named('Fruit-doc'), ...stones] })] });
  const software = panel(page, 'Software in orchard-image');
  const find = software.getByRole('textbox', { name: 'Find software' });
  await page.goto(runPage(JOB, '7', PART, 'software'));

  await find.fill('fruit');
  await expect(rows(software, 'Software in orchard-image')).toHaveText([/libfruit/, /Fruit-doc/]);

  await find.fill('stone');
  await expect(software).toContainText('and 2 more');

  await find.fill('pear');
  await expect(software).toContainText('No software of that name.');
});

const BEFORE = { job: JOB, run: '6', part: PART };
/** Images, and what is said of how each differs from the one before it. */
const differences: Record<string, { of: Partial<BuildImage>; says: string[]; lists?: string[] }> = {
  'software was added, removed and changed': {
    of: {
      since: BEFORE,
      changes: [
        { name: 'fruit', was: '1.2', now: '1.3' },
        { name: 'stone', was: '1.0', now: null },
        { name: 'water', was: null, now: '2.0' },
      ],
    },
    says: ['3 since orchard #6'],
    lists: ['fruit 1.2 to 1.3', 'stone removed 1.0', 'water added 2.0'],
  },
  'the one before is in the same run': {
    of: { since: { ...BEFORE, run: '7', part: 'apple.second' }, changes: [{ name: 'fruit', was: '1', now: '2' }] },
    says: ['1 since Build 2 of this run'],
    lists: ['fruit 1 to 2'],
  },
  'nothing changed': { of: { since: BEFORE, changes: [] }, says: ['since orchard #6', 'Nothing.'] },
  'there is none before it': { of: {}, says: ['There is no image before it to compare with.'] },
  'one of the two did not record its software': {
    of: { since: BEFORE, changes: null },
    says: ['since orchard #6', 'What changed is not recorded.'],
  },
};
for (const [name, { of, says, lists = [] }] of Object.entries(differences)) {
  test(`shows how an image differs from the one before it: ${name}`, async ({ page, souschef }) => {
    const over = { startedAt: at('09:00:00'), durationMs: 200_000, state: 'passed' } as const;
    const second = build({ ...over, part: 'apple.second', startedAt: at('09:10:00') });
    gives(souschef, { images: [buildImage(of)] });
    souschef.answers({ [getGetRunUrl(JOB, '7')]: ended({ builds: [build(over), second] }) });

    await page.goto(runPage(JOB, '7', PART, 'software'));

    const changed = panel(page, 'What changed in orchard-image');
    for (const text of says) await expect(changed).toContainText(text);
    expect(await lines(rows(changed, 'What changed in orchard-image'))).toEqual(lists);
  });
}

/** Builds whose software cannot be listed, and what is said in place of it. */
const without: Record<string, { images: BuildImage[]; title: string; says: string }> = {
  'it is not recorded': {
    images: [buildImage({ software: null })],
    title: 'Software in orchard-image',
    says: 'Not recorded',
  },
  'the image is empty': {
    images: [buildImage({ software: [] })],
    title: 'Software in orchard-image',
    says: 'There is no software in it.',
  },
  'the build made no image': { images: [], title: 'Software', says: 'This build made no image.' },
};
for (const [name, { images, title, says }] of Object.entries(without)) {
  test(`says why no software is listed: ${name}`, async ({ page, souschef }) => {
    gives(souschef, { images });

    await page.goto(runPage(JOB, '7', PART, 'software'));

    await expect(panel(page, title)).toContainText(says);
  });
}

test('lists each warning of a build whole and once, and how often it came', async ({ page, souschef }) => {
  const warnings = [
    { text: 'WARNING: fruit-1.0-r0 do_fetch: the ladder is old\n  take another', count: 4 },
    { text: 'WARNING: water-2.0-r0 do_fetch: the ladder is old', count: 1 },
  ];
  gives(souschef, {}, { warnings });

  await page.goto(runPage(JOB, '7', PART, 'warnings'));

  const listed = rows(panel(page, 'Warnings'), 'Warnings');
  await expect
    .poll(() => lines(listed))
    .toEqual([
      'WARNING: fruit-1.0-r0 do_fetch: the ladder is old take another 4 times',
      'WARNING: water-2.0-r0 do_fetch: the ladder is old',
    ]);
  const broken = await listed.first().evaluate((element) => (element as HTMLElement).innerText.includes('old\n'));
  expect(broken, 'the lines of a warning stay apart').toBe(true);
});

test('shows the warnings of a build that runs as they come in', async ({ page, souschef }) => {
  const one = { text: 'the ladder is old', count: 1 };
  souschef.send(TOPIC, run({ builds: [build({ warnings: [one] })] }));
  const listed = rows(panel(page, 'Warnings'), 'Warnings');
  await page.goto(livePage(JOB, '7', PART));
  await expect(tabs(page)).toHaveText(['Steps', 'Warnings 1']);
  await tabs(page).last().click();
  await expect.poll(() => lines(listed)).toEqual(['the ladder is old']);

  souschef.send(
    TOPIC,
    run({
      builds: [
        build({
          warnings: [
            { ...one, count: 2 },
            { text: 'no water', count: 1 },
          ],
        }),
      ],
    }),
  );

  await expect.poll(() => lines(listed)).toEqual(['the ladder is old 2 times', 'no water']);
  await expect(openTab(page)).toHaveText('Warnings 2');
  await expect(page).toHaveURL(livePage(JOB, '7', PART, 'warnings'));
});

test('says of a build that has ended that its changes are known once its run has', async ({ page, souschef }) => {
  const passed = build({ state: 'passed', startedAt: at('11:00:00'), durationMs: 200_000 });
  souschef.send(TOPIC, run({ builds: [passed] }));
  souschef.answers({ [DETAIL]: detail({ images: [buildImage()] }) });

  await page.goto(livePage(JOB, '7', PART, 'software'));

  await expect(rows(panel(page, 'Software in orchard-image'), 'Software in orchard-image')).toHaveCount(1);
  const changed = panel(page, 'What changed in orchard-image');
  await expect(changed).toContainText('Known once the run has finished');
  await expect(changed).not.toContainText('There is no image before it');
});
