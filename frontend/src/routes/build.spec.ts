import type { Locator, Page } from '@playwright/test';
import {
  type Build,
  type BuildDetail,
  getGetBuildUrl,
  getGetProjectsUrl,
  getGetRunUrl,
  type StepFailure,
} from '../lib/boundary';
import { runPage } from '../../tests/support/addresses';
import { lines } from '../../tests/support/reading';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { at, build, detail, ended, status, step } from '../../tests/support/views';

const JOB = 'group/orchard';
const PART = 'apple.compile';
const DETAIL = getGetBuildUrl(JOB, '7', PART);
const HERE = runPage(JOB, '7', PART);

const panel = (page: Page, name: string): Locator => page.getByRole('region', { name, exact: true });
const rows = (within: Locator, list: string): Locator =>
  within.getByRole('list', { name: list, exact: true }).getByRole('listitem');
const timeline = (page: Page): Locator => panel(page, 'Timeline');
/** The pieces of software on the timeline. */
const pieces = (page: Page): Locator =>
  timeline(page).getByRole('list', { name: 'Steps by software' }).getByRole('button');
/** Answers for a past run with one build, which took 200 s from 9:00 on. */
const gives = (souschef: Souschef, of: Partial<BuildDetail>, over: Partial<Build> = {}): void => {
  const built = build({ state: 'passed', startedAt: at('09:00:00'), durationMs: 200_000, steps: null, ...over });
  souschef.answers({
    [getGetRunUrl(JOB, '7')]: ended({ state: built.state, builds: [built] }),
    [DETAIL]: detail(of),
  });
};

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [] });
});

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

  await pieces(page).nth(1).click();

  await expect(pieces(page).first(), 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  expect(await lines(rows(timeline(page), 'Steps of stone'))).toEqual(['package setscene from 2 s 1 s, stopped']);
});

test('shows the 24 pieces that took the longest, and all of them on demand', async ({ page, souschef }) => {
  const steps = Array.from({ length: 26 }, (_, i) =>
    step({ software: `piece-${String(i)}`, start: at('09:00:00') + i, ms: 60_000 + i * 1000 }),
  );
  gives(souschef, { steps });
  await page.goto(HERE);
  await expect(pieces(page)).toHaveCount(24);
  await expect(pieces(page).first()).toContainText('piece-25');

  await timeline(page).getByRole('button', { name: 'More', exact: true }).click();

  await expect(pieces(page)).toHaveCount(26);
  await expect(pieces(page).last()).toContainText('piece-0');
});

test('tells how much of the processor and the memory was in use at each moment', async ({ page, souschef }) => {
  const load = { bucketMs: 50_000, processor: [1, 0.456, 0, null], memory: [0.05, 0.5, 0.999, 0.2] };
  gives(souschef, { load });
  const moment = timeline(page).getByRole('slider', { name: 'Moment' });
  await page.goto(HERE);

  for (const [second, says] of [
    ['0', '0 s: processor 100 %, memory 5 %'],
    ['99', '1 m 39 s: processor 45 %, memory 50 %'],
    ['100', '1 m 40 s: processor 0 %, memory 99 %'],
    ['150', '2 m 30 s: processor not recorded, memory 20 %'],
    ['200', '3 m 20 s: processor not recorded, memory 20 %'],
  ] as const) {
    await moment.fill(second);
    await expect(moment).toHaveAttribute('aria-valuetext', says);
  }

  const graph = await timeline(page).getByRole('img', { name: 'Memory in use' }).boundingBox();
  if (!graph) throw new Error('the graph of the memory is not drawn');
  await page.mouse.move(graph.x + graph.width * 0.375, graph.y + graph.height / 2);

  await expect(moment).toHaveAttribute('aria-valuetext', '1 m 15 s: processor 45 %, memory 50 %');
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
    expect(await lines(rows(page.getByRole('main'), 'Failed steps'))).toEqual(lists);
    await expect(page.getByText('No failed step was recorded.')).toHaveCount(of.length === 0 ? 1 : 0);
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

test('tells a build without steps from one whose steps are not recorded', async ({ page, souschef }) => {
  gives(souschef, { steps: [] });
  await page.goto(HERE);
  await expect(timeline(page)).toContainText('No step ran.');

  gives(souschef, { steps: null });
  souschef.send('status', status({ history: 2 }));

  await expect(timeline(page)).toContainText('Not recorded');
  await expect(timeline(page)).not.toContainText('No step ran.');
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
