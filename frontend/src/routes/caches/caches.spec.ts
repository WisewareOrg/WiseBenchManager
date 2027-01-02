import type { Locator, Page } from '@playwright/test';
import {
  type BuildRow,
  getGetBuildsUrl,
  getGetProjectsUrl,
  getGetRebuiltUrl,
  type MadeAgain,
  type SoftwareMadeAgain,
} from '../../lib/boundary';
import { cachesPage, runPage } from '../../../tests/support/addresses';
import { lines } from '../../../tests/support/reading';
import { expect, type Souschef, test } from '../../../tests/support/souschef';
import { at, buildRow, madeAgain, project, status } from '../../../tests/support/views';

const IMAGE = { name: 'orchard-image', image: true };
const TOOLS = { name: 'tools', image: false };
const ORCHARD = project({ machines: [{ machine: 'apple', products: [IMAGE] }] });
const HERE = cachesPage(ORCHARD.project, 'apple');
const againFor = (machine: string): string => getGetRebuiltUrl(ORCHARD.project, machine);
const AGAIN = againFor('apple');
const buildsOf = (machine: string, before = '0'): string => getGetBuildsUrl(ORCHARD.project, machine, before);

const again = (page: Page): Locator => page.getByRole('region', { name: 'What is made again', exact: true });
const found = (page: Page): Locator => page.getByRole('region', { name: 'What each build found', exact: true });
const software = (page: Page): Locator => again(page).getByRole('list', { name: 'Software' }).getByRole('listitem');
const builds = (page: Page): Locator => found(page).getByRole('list', { name: 'Builds' }).getByRole('listitem');
/** A build of the image, by its number, that found so many of the outputs it looked for. */
const row = (number: number, lookups: BuildRow['lookups'], over: Partial<BuildRow> = {}): BuildRow =>
  buildRow({ run: String(number), number, products: [IMAGE], lookups, ...over });
const piece = (name: string, ms: number, runs: number): SoftwareMadeAgain => ({ software: name, ms, runs });
/** Answers for both panels. */
const gives = (souschef: Souschef, rows: BuildRow[], made: MadeAgain = madeAgain()): void => {
  souschef.answers({ [AGAIN]: made, [buildsOf('apple')]: { rows, next: null } });
};

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

test('shows what is made again as given, with its time in an average run and the runs that made it', async ({
  page,
  souschef,
}) => {
  const made = [piece('fruit', 299_000, 7), piece('water', 62_000, 1), piece('stone', 1000, 20), piece('leaf', 999, 3)];
  gives(souschef, [], { runs: 20, software: made });

  await page.goto(HERE);

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Caches apple');
  await expect(again(page)).toContainText('newest runs count most');
  await expect(again(page)).not.toContainText('all machines');
  await expect
    .poll(() => lines(software(page)))
    .toEqual([
      'fruit 4 m 59 s 7 of 20 runs',
      'water 1 m 02 s 1 of 20 runs',
      'stone 1 s 20 of 20 runs',
      'leaf under 1 s 3 of 20 runs',
    ]);
});

test('shows the twelve pieces that cost the most, and all of them on demand', async ({ page, souschef }) => {
  const made = Array.from({ length: 15 }, (_, i) => piece(`piece-${String(i)}`, 60_000 - i, 1));
  gives(souschef, [], { runs: 1, software: made });
  await page.goto(HERE);
  await expect(software(page)).toHaveCount(12);
  expect((await lines(software(page)))[0]).toBe('piece-0 1 m 00 s 1 of 1 run');
  await expect(again(page)).toContainText('and 3 more');

  await again(page).getByRole('button', { name: 'More', exact: true }).click();
  await expect(software(page)).toHaveCount(15);
  await expect(again(page)).not.toContainText('and 3 more');

  await again(page).getByRole('button', { name: 'Less', exact: true }).click();
  await expect(software(page)).toHaveCount(12);
});

/** Projects that made nothing again, by how many of their runs count, and what is said of each. */
const nothing: Record<string, { runs: number; says: string }> = {
  'no run made any again': { runs: 3, says: 'No software was made again.' },
  'there is no run with a build': { runs: 0, says: 'No build yet.' },
};
for (const [name, { runs, says }] of Object.entries(nothing)) {
  test(`says why no software is listed, which is not that it is not recorded: ${name}`, async ({ page, souschef }) => {
    gives(souschef, [], { runs, software: [] });

    await page.goto(HERE);

    await expect(again(page)).toContainText(says);
    await expect(again(page)).not.toContainText('Not recorded');
    await expect(found(page)).toContainText('No build yet.');
  });
}

test('shows what share each build found of what it looked for, and more builds on demand', async ({
  page,
  souschef,
}) => {
  souschef.answers({
    [AGAIN]: madeAgain(),
    [buildsOf('apple')]: {
      rows: [
        row(7, { wanted: 2000, found: 1999 }),
        row(6, { wanted: 1000, found: 1000 }, { state: 'failed' }),
        row(5, { wanted: 1000, found: 250 }, { part: null }),
        row(4, { wanted: 1000, found: 250 }, { products: [TOOLS] }),
        row(3, { wanted: 1000, found: 0 }),
        row(2, { wanted: 0, found: 0 }),
      ],
      next: 'older',
    },
    [buildsOf('apple', 'older')]: { rows: [row(1, null)], next: null },
  });
  const more = found(page).getByRole('button', { name: 'More', exact: true });
  const shown = [
    '1 of 2,000 outputs not found orchard #7 99 % 14 Jan 2030, 09:00',
    '0 of 1,000 outputs not found orchard #6 100 % 14 Jan 2030, 09:00',
    '1,000 of 1,000 outputs not found orchard #3 0 % 14 Jan 2030, 09:00',
    'orchard #2 not recorded 14 Jan 2030, 09:00',
  ];
  await page.goto(HERE);
  await expect.poll(() => lines(builds(page))).toEqual(shown);
  await expect(found(page).getByRole('list', { name: 'Key' }).getByRole('listitem')).toHaveText(['found', 'not found']);
  await expect(builds(page).first().getByRole('link')).toHaveAttribute(
    'href',
    runPage('orchard', '7', 'apple.compile', 'caches'),
  );
  const width = async (i: number): Promise<number> =>
    (await builds(page).nth(i).getByRole('img').boundingBox())?.width ?? 0;
  expect((await width(0)) / (await width(1)), 'twice as many looked for make a bar twice as long').toBeCloseTo(2, 1);

  await more.click();

  await expect.poll(() => lines(builds(page))).toEqual([...shown, 'orchard #1 not recorded 14 Jan 2030, 09:00']);
  await expect(more).toBeHidden();
});

test('shows the builds of one product at a time', async ({ page, souschef }) => {
  const machines = [
    { machine: 'apple', products: [TOOLS, IMAGE] },
    { machine: 'pear', products: [IMAGE] },
  ];
  const lookups = { wanted: 10, found: 5 };
  souschef.answers({
    [getGetProjectsUrl()]: [project({ machines })],
    [AGAIN]: madeAgain(),
    [buildsOf('apple')]: {
      rows: [row(3, lookups, { products: [TOOLS] }), row(2, lookups, { products: [IMAGE, TOOLS] }), row(1, lookups)],
      next: null,
    },
  });
  const product = found(page).getByRole('group', { name: 'Product', exact: true }).getByRole('button');
  await page.goto(HERE);
  await expect(product).toHaveText([TOOLS.name, IMAGE.name]);
  await expect(product.last(), 'the first image is shown at first').toHaveAttribute('aria-pressed', 'true');
  await expect(builds(page)).toHaveText([/orchard #2/, /orchard #1/]);

  await product.first().click();
  await expect(product.first()).toHaveAttribute('aria-pressed', 'true');
  await expect(product.last()).toHaveAttribute('aria-pressed', 'false');
  await expect(builds(page)).toHaveText([/orchard #3/, /orchard #2/]);
});

test('shows what is made again and the builds of its own kind of machine, with no way to the other on the page', async ({
  page,
  souschef,
}) => {
  const lookups = { wanted: 10, found: 5 };
  const machines = ['apple', 'pear'].map((machine) => ({ machine, products: [IMAGE] }));
  souschef.answers({
    [getGetProjectsUrl()]: [project({ machines })],
    [AGAIN]: { runs: 3, software: [piece('fruit', 60_000, 1)] },
    [againFor('pear')]: { runs: 2, software: [piece('water', 5000, 2)] },
    [buildsOf('apple')]: { rows: [row(1, lookups)], next: null },
    [buildsOf('pear')]: { rows: [row(2, lookups)], next: null },
  });

  await page.goto(cachesPage(ORCHARD.project, 'pear'));

  await expect.poll(() => lines(software(page))).toEqual(['water 5 s 2 of 2 runs']);
  await expect(builds(page)).toHaveText([/orchard #2/]);
  await expect(found(page).getByRole('group'), 'nothing to choose from').toHaveCount(0);

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'apple', exact: true }).click();

  await expect.poll(() => lines(software(page))).toEqual(['fruit 1 m 00 s 1 of 3 runs']);
  await expect(builds(page)).toHaveText([/orchard #1/]);
});

test('does not say that there is no build while there are older ones to look at', async ({ page, souschef }) => {
  souschef.answers({
    [AGAIN]: madeAgain(),
    [buildsOf('apple')]: { rows: [row(2, null, { products: [TOOLS] })], next: 'older' },
    [buildsOf('apple', 'older')]: { rows: [row(1, null)], next: null },
  });
  const more = found(page).getByRole('button', { name: 'More', exact: true });
  await page.goto(HERE);
  await expect(more).toBeVisible();
  await expect(found(page)).not.toContainText('No build yet.');

  await more.click();

  await expect(builds(page)).toHaveText([/orchard #1/]);
});

/** The question behind each panel, and the other panel, which does not need its answer. */
const questions: Record<string, { address: string; lacks: (page: Page) => Locator; other: (page: Page) => Locator }> = {
  'what is made again': { address: AGAIN, lacks: again, other: builds },
  'what each build found': { address: buildsOf('apple'), lacks: found, other: software },
  'the project': { address: getGetProjectsUrl(), lacks: found, other: software },
};
for (const [name, { address, lacks, other }] of Object.entries(questions)) {
  test(`says which figures cannot be read, and shows them once they can: ${name}`, async ({ page, souschef }) => {
    const unread = page.getByText('These figures cannot be read.');
    gives(souschef, [row(1, null)]);
    souschef.fails(address, 503);
    await page.goto(HERE);
    await expect(lacks(page)).toContainText('These figures cannot be read.');
    await expect(other(page)).toHaveCount(1);
    await expect(unread).toHaveCount(1);

    gives(souschef, [row(1, null)]);
    souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
    souschef.send('status', status({ history: 2 }));

    await expect(unread).toBeHidden();
    await expect(software(page)).toHaveCount(1);
    await expect(builds(page)).toHaveCount(1);
  });
}

test('shows what a build found and made again that ends while someone looks', async ({ page, souschef }) => {
  gives(souschef, [row(1, null)], { runs: 1, software: [piece('fruit', 60_000, 1)] });
  await page.goto(HERE);
  await expect(builds(page)).toHaveText([/orchard #1/]);

  gives(souschef, [row(2, null), row(1, null)], { runs: 2, software: [piece('fruit', 90_000, 2)] });
  souschef.send('status', status({ history: 2 }));

  await expect(builds(page)).toHaveText([/orchard #2/, /orchard #1/]);
  await expect.poll(() => lines(software(page))).toEqual(['fruit 1 m 30 s 2 of 2 runs']);
});
