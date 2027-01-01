/** Why a build made its software again, on the page of the build. */
import type { Locator, Page } from '@playwright/test';
import {
  type Build,
  type BuildDetail,
  type Cause,
  getGetBuildUrl,
  getGetDependenciesUrl,
  getGetProjectsUrl,
  getGetRunUrl,
  type Graph,
  type ProductLayers,
  type Rebuilt,
} from '../lib/boundary';
import { livePage, runPage } from '../../tests/support/addresses';
import { lines } from '../../tests/support/reading';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { at, build, detail, ended, run, step } from '../../tests/support/views';

const JOB = 'group/orchard';
const PART = 'apple.compile';
const NEEDS = getGetDependenciesUrl(JOB, '7', PART);
const HERE = runPage(JOB, '7', PART, 'why');

const MINUTE = 60_000;
const SOIL: Cause = { software: 'soil', step: 'fetch', inputs: ['SRC_URI'] };
const JAM: Cause = { software: 'jam', step: 'configure', inputs: ['PACKAGECONFIG', 'PV'] };

/** A piece that was made again, as what it needs comes from other soil. */
const again = (software: string, minutes: number, over: Partial<Rebuilt> = {}): Rebuilt => ({
  software,
  ms: minutes * MINUTE,
  causes: [SOIL],
  notHeld: false,
  ...over,
});

/** What a build made again: jam, by a change of its own and one three steps back, and more for other reasons. */
const REBUILT = [
  again('jam', 120, { causes: [JAM, SOIL] }),
  again('nuts', 30, { causes: [], notHeld: true }),
  again('fruit', 10),
  again('pie', 5, { causes: [JAM, SOIL] }),
  again('soil', 1),
  again('water', 1),
  again('rope', 0.5, { causes: null }),
];

/** Dependencies, each as the piece and all that it needs: "jam: fruit water". */
function graph(...pieces: string[]): Graph {
  const needs = pieces.map((piece) => piece.split(/:? /));
  const software = [...new Set(needs.flat())].sort();
  return {
    software,
    needs: needs.flatMap(([piece = '', ...of]) => of.map((one) => [software.indexOf(piece), software.indexOf(one)])),
  };
}
const GRAPH = graph('pie: jam nuts stone', 'jam: fruit water', 'fruit: water', 'water: soil', 'rope');

/** Answers for a past run with one build. */
const gives = (souschef: Souschef, of: Partial<BuildDetail>, needs: Graph = GRAPH, over: Partial<Build> = {}): void => {
  const built = build({ state: 'passed', startedAt: at('09:00:00'), durationMs: 200_000, steps: null, ...over });
  souschef.answers({
    [getGetRunUrl(JOB, '7')]: ended({ state: built.state, builds: [built] }),
    [getGetBuildUrl(JOB, '7', PART)]: detail(of),
    [NEEDS]: needs,
  });
};

const panel = (page: Page, name: string): Locator => page.getByRole('region', { name, exact: true });
const offs = (page: Page): Locator => panel(page, 'What set it off').getByRole('listitem').getByRole('button');
const made = (page: Page): Locator => panel(page, 'Made again').getByRole('listitem').getByRole('button');
const nodes = (page: Page): Locator => page.getByRole('group', { name: /^Dependencies of / }).getByRole('button');
const node = (page: Page, name: string): Locator =>
  page.getByRole('group', { name: /^Dependencies of / }).getByRole('button', { name, exact: true });
const show = (page: Page, what: 'Causes' | 'Neighbours'): Promise<void> =>
  page.getByRole('group', { name: 'Show' }).getByRole('button', { name: what, exact: true }).click();

/** What the graph shows, column by column from the left, and by name in each. */
const columns = (page: Page): Promise<string[][]> =>
  nodes(page).evaluateAll((all) => {
    const found = new Map<number, string[]>();
    for (const one of all) {
      const left = Math.round(one.getBoundingClientRect().left);
      found.set(left, [...(found.get(left) ?? []), one.getAttribute('aria-label') ?? one.textContent.trim()]);
    }
    return [...found].sort(([a], [b]) => a - b).map(([, names]) => names.sort());
  });

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [] });
});

test('tells what set the work off, and how it came to the piece that took the longest', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });

  await page.goto(runPage(JOB, '7', PART));
  await page.getByRole('navigation', { name: 'Build' }).getByRole('link', { name: 'Why it was built' }).click();

  await expect
    .poll(() => lines(offs(page)))
    .toEqual([
      'SRC_URI 5 made again changed, an input of fetch in soil 2 h 17 m of steps',
      'PACKAGECONFIG, PV 2 made again changed, inputs of configure in jam 2 h 05 m of steps',
      'Gone from the caches 1 made again 30 m 00 s of steps',
      'Not known 1 made again 30 s of steps',
    ]);
  expect(await lines(made(page))).toEqual([
    'jam 2 h 00 m',
    'nuts 30 m 00 s',
    'fruit 10 m 00 s',
    'pie 5 m 00 s',
    'soil 1 m 00 s',
    'water 1 m 00 s',
    'rope 30 s',
  ]);
  await expect(panel(page, 'Why jam was made again')).toBeVisible();
  await expect
    .poll(() => columns(page))
    .toEqual([
      ['PACKAGECONFIG, PV', 'SRC_URI'],
      ['soil, made again'],
      ['water, made again'],
      ['fruit, made again'],
      ['jam, made again'],
      ['pie, made again'],
    ]);
  await expect(node(page, 'jam, made again')).toHaveAttribute('aria-pressed', 'true');
});

test('takes a change of the same inputs of the same step for one cause', async ({ page, souschef }) => {
  const flags = (software: string, name: string, of = 'compile'): Cause => ({ software, step: of, inputs: [name] });
  const rebuilt = [
    again('jam', 4, { causes: [flags('jam', 'CFLAGS')] }),
    again('fruit', 3, { causes: [flags('fruit', 'CFLAGS')] }),
    again('nuts', 2, { causes: [flags('nuts', 'CFLAGS', 'configure')] }),
    again('rope', 1, { causes: [flags('rope', 'LDFLAGS')] }),
  ];
  gives(souschef, { rebuilt });

  await page.goto(HERE);

  await expect
    .poll(() => lines(offs(page)))
    .toEqual([
      'CFLAGS 2 made again changed, an input of compile in 2 pieces 7 m 00 s of steps',
      'CFLAGS 1 made again changed, an input of configure in nuts 2 m 00 s of steps',
      'LDFLAGS 1 made again changed, an input of compile in rope 1 m 00 s of steps',
    ]);
});

/** Pieces to choose, and what the graph then shows of why they were made again. */
const reasons: Record<string, { piece: string; shows: string[][] }> = {
  'changed itself': {
    piece: 'soil',
    shows: [['SRC_URI'], ['soil, made again'], ['water, made again']],
  },
  'changed through what it needs, beside a need that was only gone from the caches': {
    piece: 'pie',
    shows: [
      ['PACKAGECONFIG, PV', 'SRC_URI'],
      ['soil, made again'],
      ['water, made again'],
      ['fruit, made again'],
      ['jam, made again'],
      ['pie, made again'],
    ],
  },
  'was gone from the caches, which set nothing else off': {
    piece: 'nuts',
    shows: [['Gone from the caches'], ['nuts, made again']],
  },
  'was made again for a reason that is not known': { piece: 'rope', shows: [['Not known'], ['rope, made again']] },
};
for (const [name, { piece, shows }] of Object.entries(reasons)) {
  test(`shows why a piece was made again that ${name}`, async ({ page, souschef }) => {
    gives(souschef, { rebuilt: REBUILT });
    await page.goto(HERE);

    await made(page).filter({ hasText: piece }).click();

    await expect(panel(page, `Why ${piece} was made again`)).toBeVisible();
    await expect.poll(() => columns(page)).toEqual(shows);
    await expect(made(page).filter({ hasText: piece })).toHaveAttribute('aria-pressed', 'true');
  });
}

test('finds a piece that was not made again, which nothing set off', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });
  await page.goto(HERE);
  await expect(made(page)).toHaveCount(7);

  await panel(page, 'Made again').getByRole('textbox', { name: 'Find software' }).fill('STO');
  await expect.poll(() => lines(made(page))).toEqual(['stone reused']);
  await made(page).click();

  await expect(page.getByText('It was taken from the build caches, so nothing set it off.')).toBeVisible();
  await expect(nodes(page)).toHaveCount(0);
});

test('keeps only what one cause set off while that is pressed', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });
  await page.goto(HERE);
  const own = offs(page).filter({ hasText: 'PACKAGECONFIG' });
  await expect(made(page)).toHaveCount(7);

  await own.click();

  await expect(own).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => lines(made(page))).toEqual(['jam 2 h 00 m', 'pie 5 m 00 s']);
  expect(await columns(page)).toEqual([['PACKAGECONFIG, PV'], ['jam, made again'], ['pie, made again']]);

  await offs(page).filter({ hasText: 'Gone from the caches' }).click();

  await expect(panel(page, 'Why nuts was made again'), 'jam was not gone from the caches').toBeVisible();
  await expect.poll(() => lines(made(page))).toEqual(['nuts 30 m 00 s']);

  await offs(page).filter({ hasText: 'Gone from the caches' }).click();

  await expect(made(page)).toHaveCount(7);
});

test('keeps to a cause that is pressed in the graph, whatever is chosen or sought', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });
  const card = offs(page).filter({ hasText: 'PACKAGECONFIG' });
  const find = panel(page, 'Made again').getByRole('textbox', { name: 'Find software' });
  await page.goto(HERE);

  await node(page, 'PACKAGECONFIG, PV').click();

  await expect(node(page, 'PACKAGECONFIG, PV')).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => lines(made(page))).toEqual(['jam 2 h 00 m', 'pie 5 m 00 s']);

  await made(page).filter({ hasText: 'pie' }).click();

  await expect(panel(page, 'Why pie was made again')).toBeVisible();
  await expect(card).toHaveAttribute('aria-pressed', 'true');

  await find.fill('stone');

  await expect(panel(page, 'Made again'), 'the cause did not set it off').toContainText('No software of that name.');

  await card.click();

  await expect.poll(() => lines(made(page))).toEqual(['stone reused']);
});

test('shows the first twelve pieces that were made again, and all of them on demand', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: Array.from({ length: 13 }, (_, i) => again(`seed-${String(i)}`, 1)) });
  await page.goto(HERE);
  await expect(made(page)).toHaveCount(12);

  await panel(page, 'Made again').getByRole('button', { name: 'More', exact: true }).click();
  await expect(made(page)).toHaveCount(13);

  await panel(page, 'Made again').getByRole('button', { name: 'Less', exact: true }).click();
  await expect(made(page)).toHaveCount(12);
});

test('shows a change in a piece that was itself taken from the caches', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: [again('jam', 120)] });

  await page.goto(HERE);

  await expect
    .poll(() => columns(page))
    .toEqual([['SRC_URI'], ['soil, reused'], ['water, reused'], ['jam, made again']]);
});

test('leads to the end of what a piece needs, and of what needs it', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });
  await page.goto(HERE);
  await show(page, 'Neighbours');

  for (const [piece, shows] of [
    ['jam', [['fruit, made again', 'water, made again'], ['jam, made again'], ['pie, made again']]],
    ['fruit', [['water, made again'], ['fruit, made again'], ['jam, made again']]],
    ['water', [['soil, made again'], ['water, made again'], ['fruit, made again', 'jam, made again']]],
    ['soil', [['soil, made again'], ['water, made again']]],
    ['water', [['soil, made again'], ['water, made again'], ['fruit, made again', 'jam, made again']]],
    ['jam', [['fruit, made again', 'water, made again'], ['jam, made again'], ['pie, made again']]],
    ['pie', [['jam, made again', 'nuts, made again', 'stone, reused'], ['pie, made again']]],
    ['stone', [['stone, reused'], ['pie, made again']]],
  ] as const) {
    await node(page, `${piece}, ${piece === 'stone' ? 'reused' : 'made again'}`).click();
    await expect(panel(page, `What ${piece} needs, and what needs it`)).toBeVisible();
    await expect.poll(() => columns(page)).toEqual(shows);
  }
});

test('shows a piece alone that needs nothing and that nothing needs', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: [again('rope', 1)] });
  await page.goto(HERE);

  await show(page, 'Neighbours');

  await expect(panel(page, 'What rope needs, and what needs it')).toBeVisible();
  await expect.poll(() => columns(page)).toEqual([['rope, made again']]);
});

const seeds = (count: number): string[] => Array.from({ length: count }, (_, i) => `seed-${String(i)}`);

/** Graphs with more pieces beside the chosen one than are shown at first. */
const crowds: Record<string, { needs: Graph; rebuilt: Rebuilt[]; show: 'Causes' | 'Neighbours'; few: number }> = {
  'what it needs': {
    needs: graph(`jam: ${seeds(24).join(' ')}`),
    rebuilt: [again('jam', 120)],
    show: 'Neighbours',
    few: 18,
  },
  'what needs it': {
    needs: graph('jam', ...seeds(24).map((seed) => `${seed}: jam`)),
    rebuilt: [again('jam', 120)],
    show: 'Neighbours',
    few: 18,
  },
  'what it made again': {
    needs: graph('soil', ...seeds(24).map((seed) => `${seed}: soil`)),
    rebuilt: [again('soil', 120), ...seeds(24).map((seed) => again(seed, 1))],
    show: 'Causes',
    few: 6,
  },
};
for (const [name, { needs, rebuilt, show: what, few }] of Object.entries(crowds)) {
  test(`shows some of many pieces beside the chosen one, and all on demand: ${name}`, async ({ page, souschef }) => {
    gives(souschef, { rebuilt }, needs);
    const shown = nodes(page).filter({ hasText: 'seed-' });
    await page.goto(HERE);
    await show(page, what);
    await expect(shown).toHaveCount(few);

    await page.getByRole('button', { name: `+${String(24 - few)} more`, exact: true }).click();

    await expect(shown).toHaveCount(24);
  });
}

const ROW = Array.from({ length: 9 }, (_, i) => `graft-${String(i + 1)}`);

/** Graphs with more between a cause and the chosen piece than can be read, and the shortest way through each. */
const mazes: Record<string, { needs: Graph; rebuilt: Rebuilt[]; shortest: string[][]; all: number }> = {
  'too many pieces': {
    needs: graph(`jam: soil ${seeds(45).join(' ')}`, ...seeds(45).map((seed) => `${seed}: soil`), 'pie: jam'),
    rebuilt: [again('jam', 120), ...[...seeds(45), 'pie', 'soil'].map((one) => again(one, 1))],
    shortest: [['SRC_URI'], ['soil, made again'], ['jam, made again'], ['pie, made again']],
    all: 48,
  },
  'too many in a row': {
    needs: graph(...ROW.slice(1).map((one, i) => `${one}: graft-${String(i + 1)}`), 'graft-9: graft-1'),
    rebuilt: ROW.map((one, i) => again(one, i + 1, { causes: [{ ...SOIL, software: 'graft-1' }] })).reverse(),
    shortest: [['SRC_URI'], ['graft-1, made again'], ['graft-9, made again']],
    all: 9,
  },
};
for (const [name, { needs, rebuilt, shortest, all }] of Object.entries(mazes)) {
  test(`shows the shortest way of each cause where all ways cannot be read: ${name}`, async ({ page, souschef }) => {
    gives(souschef, { rebuilt }, needs);
    await page.goto(HERE);
    await expect.poll(() => columns(page)).toEqual(shortest);

    await page.getByRole('button', { name: `All ${String(all)} pieces`, exact: true }).click();

    await expect(nodes(page).and(page.getByRole('button', { name: /, made again$/ }))).toHaveCount(all);

    await page.getByRole('button', { name: 'Only the shortest paths', exact: true }).click();

    await expect.poll(() => columns(page)).toEqual(shortest);
  });
}

test('tells the same in lines on a phone, where each piece can be pressed', async ({ page, souschef }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  gives(souschef, { rebuilt: REBUILT });
  const list = (name: string): Locator => page.getByRole('list', { name, exact: true }).getByRole('listitem');
  await page.goto(HERE);
  await expect
    .poll(() => lines(list('Causes of jam')))
    .toEqual(['SRC_URI → soil → water → jam', 'PACKAGECONFIG, PV → jam']);
  await expect(nodes(page)).toHaveCount(0);

  await list('Causes of jam').getByRole('button', { name: 'soil' }).click();

  await expect.poll(() => lines(list('Causes of soil'))).toEqual(['SRC_URI → soil']);

  await show(page, 'Neighbours');

  await expect.poll(() => lines(list('Needed by'))).toEqual(['water']);
  await expect(panel(page, 'What soil needs, and what needs it')).toContainText('Nothing');

  await list('Needed by').getByRole('button', { name: 'water' }).click();

  await expect.poll(() => lines(list('Needs'))).toEqual(['soil']);
  await expect.poll(async () => (await lines(list('Needed by'))).sort()).toEqual(['fruit', 'jam']);
});

test('keeps to a cause that is pressed in the lines on a phone', async ({ page, souschef }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  gives(souschef, { rebuilt: REBUILT });
  const causes = page.getByRole('list', { name: 'Causes of jam', exact: true });
  const own = causes.getByRole('button', { name: 'PACKAGECONFIG, PV', exact: true });
  await page.goto(HERE);
  await expect(causes.getByRole('listitem')).toHaveCount(2);

  await own.click();

  await expect(own).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => lines(causes.getByRole('listitem'))).toEqual(['PACKAGECONFIG, PV → jam']);
  expect(await lines(made(page))).toEqual(['jam 2 h 00 m', 'pie 5 m 00 s']);
});

test('is reached from a piece on the timeline that was made again', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT, steps: [step({ software: 'water' }), step({ software: 'stone', ms: 1000 })] });
  const timeline = panel(page, 'Timeline');
  const why = timeline.getByRole('link', { name: 'Why it was built' });
  await page.goto(runPage(JOB, '7', PART));
  await timeline.getByRole('button', { name: 'stone' }).click();
  await expect(timeline.getByRole('button', { name: 'stone' })).toHaveAttribute('aria-expanded', 'true');
  await expect(why).toHaveCount(0);

  await timeline.getByRole('button', { name: 'water' }).click();
  await why.click();

  await expect(panel(page, 'Why water was made again')).toBeVisible();
});

test('says so when nothing was made again, and still shows what needs what', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: [] }, graph('jam: fruit'));

  await page.goto(HERE);

  await expect(panel(page, 'What set it off')).toContainText(
    'Nothing was made again: every piece of software came from the build caches.',
  );
  await expect(panel(page, 'What fruit needs, and what needs it')).toBeVisible();
  await expect.poll(() => columns(page)).toEqual([['fruit, reused'], ['jam, reused']]);
});

test('shows the causes without the way between where the dependencies are not recorded', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: [again('jam', 120)] }, { software: null, needs: null });
  await page.goto(HERE);
  await expect.poll(() => columns(page)).toEqual([['SRC_URI'], ['jam, made again']]);

  await show(page, 'Neighbours');

  await expect(panel(page, 'What jam needs, and what needs it')).toContainText('Not recorded');
  await expect(nodes(page)).toHaveCount(0);
});

test('shows what set the work off although the dependencies cannot be read', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: REBUILT });
  souschef.fails(NEEDS, 503);

  await page.goto(HERE);

  await expect(page.getByText('The dependencies cannot be read.')).toBeVisible();
  await expect(offs(page)).toHaveCount(4);
});

test('shows what was made again where no step has a recorded time', async ({ page, souschef }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const rebuilt = [again('jam', 0, { causes: [JAM] }), again('pie', 0), again('stone', 0)];
  gives(souschef, { rebuilt: rebuilt.map((piece) => ({ ...piece, ms: null })) });
  const needs = page.getByRole('list', { name: 'Needs', exact: true }).getByRole('listitem');
  await page.goto(HERE);

  await expect
    .poll(() => lines(offs(page)))
    .toEqual([
      'PACKAGECONFIG, PV 1 made again changed, inputs of configure in jam',
      'SRC_URI 2 made again changed, an input of fetch in soil',
    ]);
  expect(await lines(made(page))).toEqual(['jam not recorded', 'pie not recorded', 'stone not recorded']);
  await expect(panel(page, 'Why jam was made again')).toContainText('time not recorded');

  await made(page).filter({ hasText: 'pie' }).click();
  await show(page, 'Neighbours');

  await expect.poll(() => lines(needs), 'what was made again comes first').toEqual(['jam', 'stone', 'nuts']);
});

test('shows what needs what where it is not recorded what was made again', async ({ page, souschef }) => {
  gives(souschef, { rebuilt: null });
  await page.goto(HERE);
  await expect(panel(page, 'What set it off')).toContainText('Not recorded');
  await expect(panel(page, 'Made again')).toContainText('Not recorded');

  await panel(page, 'Made again').getByRole('textbox', { name: 'Find software' }).fill('STO');
  await expect.poll(() => lines(made(page))).toEqual(['stone not recorded']);
  await made(page).click();

  await expect(panel(page, 'stone')).toContainText('Not recorded');

  await show(page, 'Neighbours');

  await expect.poll(() => columns(page)).toEqual([['stone'], ['pie']]);
  const key = panel(page, 'What stone needs, and what needs it').getByRole('list', { name: 'Key', exact: true });
  await expect(key.getByRole('listitem')).toHaveText(['not known whether made again']);
});

test('says that the causes come once the run has finished', async ({ page, souschef }) => {
  const built = build({ state: 'passed', durationMs: 200_000, steps: null });
  const layers = [{ product: 'basket', count: 19, since: null, changes: null }];
  souschef.send(`run:${JOB}/7`, run({ builds: [built] }));
  souschef.answers({
    [getGetBuildUrl(JOB, '7', PART)]: detail({ rebuilt: [again('jam', 120, { causes: null })], layers }),
    [NEEDS]: GRAPH,
  });

  await page.goto(livePage(JOB, '7', PART, 'why'));

  for (const name of ['Layers that changed', 'What set it off', 'Why jam was made again']) {
    await expect(panel(page, name)).toContainText('Known once the run has finished');
  }
  await expect(offs(page), 'a cause that comes later is not one that nobody knows').toHaveCount(0);

  await show(page, 'Neighbours');

  await expect
    .poll(() => columns(page))
    .toEqual([['fruit, reused', 'water, reused'], ['jam, made again'], ['pie, reused']]);
});

const revision = (digit: number): string => String(digit).repeat(40);
const BEFORE = { job: 'group/orchard', run: '6', part: PART };
const CHANGES = [
  { layer: 'meta-fruit', was: revision(1), now: revision(2) },
  { layer: 'meta-nuts', was: null, now: revision(3) },
  { layer: 'meta-rope', was: revision(4), now: null },
];
const layersOf = (product: string, over: Partial<ProductLayers> = {}): ProductLayers => ({
  product,
  count: 19,
  since: BEFORE,
  changes: CHANGES,
  ...over,
});

/** Layers of builds, what the panel lists for which products, and what else it says. */
const layered: Record<string, { layers: ProductLayers[]; lists: Record<string, string[]>; says: string[] }> = {
  'moved, added and dropped': {
    layers: [layersOf('basket')],
    lists: { basket: ['meta-fruit 1111111 to 2222222', 'meta-nuts added 3333333', 'meta-rope removed 4444444'] },
    says: ['since orchard #6, 3 of 19'],
  },
  'two products with the same answer, and one that was built at another time': {
    layers: [
      layersOf('basket'),
      layersOf('crate'),
      layersOf('sack', { since: { ...BEFORE, run: '4' }, changes: CHANGES.slice(1, 2) }),
    ],
    lists: {
      'basket, crate': ['meta-fruit 1111111 to 2222222', 'meta-nuts added 3333333', 'meta-rope removed 4444444'],
      sack: ['meta-nuts added 3333333'],
    },
    says: ['basket, crate since orchard #6, 3 of 19', 'sack since orchard #4, 1 of 19'],
  },
  'none that differs': { layers: [layersOf('basket', { changes: [] })], lists: {}, says: ['None.'] },
  'the first of its product': {
    layers: [layersOf('basket', { since: null, changes: null })],
    lists: {},
    says: ['There is no build before it to compare with.'],
  },
  'a build before it that did not record its own': {
    layers: [layersOf('basket', { changes: null })],
    lists: {},
    says: ['What changed is not recorded.'],
  },
  'none recorded': { layers: [layersOf('basket', { count: null, changes: null })], lists: {}, says: ['Not recorded'] },
};
for (const [name, { layers, lists, says }] of Object.entries(layered)) {
  test(`shows which layers differ from the build before: ${name}`, async ({ page, souschef }) => {
    gives(souschef, { layers });
    const changed = panel(page, 'Layers that changed');

    await page.goto(HERE);

    for (const text of says) await expect(changed).toContainText(text, { useInnerText: true });
    await expect(changed.getByRole('list')).toHaveCount(Object.keys(lists).length);
    for (const [products, rows] of Object.entries(lists)) {
      expect(await lines(changed.getByRole('list', { name: products, exact: true }).getByRole('listitem'))).toEqual(
        rows,
      );
    }
    if (!says.includes('None.')) await expect(changed).not.toContainText('None.');
  });
}
