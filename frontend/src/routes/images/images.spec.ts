import type { Locator, Page } from '@playwright/test';
import {
  getGetImagesUrl,
  getGetImageUrl,
  getGetProjectsUrl,
  type ImageHistory,
  type ImageRow,
  type SoftwareHistory,
} from '../../lib/boundary';
import { imagesPage, runPage } from '../../../tests/support/addresses';
import { lines, panel, rows, told, unfold } from '../../../tests/support/reading';
import { expect, type Souschef, test } from '../../../tests/support/souschef';
import { commit, IMAGE, imageHistory, imageRow, pastImage, project, status } from '../../../tests/support/views';

const ORCHARD = project({ machines: [{ machine: 'apple', products: [IMAGE] }] });
const HERE = imagesPage(ORCHARD.project, 'apple');
const ROWS = getGetImagesUrl(ORCHARD.project, 'apple', '0');
const historyOf = (name: string): string => getGetImageUrl(ORCHARD.project, 'apple', name);
const MIB = 2 ** 20;
/** The title of the panel that is folded at first. */
const SOFTWARE = 'Software in the newest image';

const list = (page: Page): Locator => panel(page, 'Images, run by run');
/** Answers for one image: its rows, the newest first, and its history. */
const gives = (souschef: Souschef, all: ImageRow[], history: ImageHistory = imageHistory()): void => {
  souschef.answers({ [ROWS]: { rows: all, next: null }, [historyOf(IMAGE.name)]: history });
};
/** Images of these sizes in MiB, run 1 first; null is one whose size and software nobody recorded. */
const sized = (...sizes: Array<number | null>): ImageHistory['images'] =>
  sizes.map((mib, i) => pastImage({ run: String(i + 1), bytes: mib === null ? null : mib * MIB, sized: mib !== null }));
/** A piece of software with its size in MiB in each image; null where it has none. */
const piece = (software: string, version: string | null, ...sizes: Array<number | null>): SoftwareHistory => ({
  software,
  version,
  bytes: sizes.map((mib) => mib && mib * MIB),
});

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

test('shows the size of each image in the order of the builds, and how much it changed', async ({ page, souschef }) => {
  gives(souschef, [], { images: sized(300, 320, 300, null, 310, 310), software: [] });

  await page.goto(HERE);

  const sizes = panel(page, 'Size of each image');
  await expect(sizes.getByRole('group', { name: 'Image', exact: true }), 'nothing to choose from').toHaveCount(0);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Images apple');
  await expect(sizes).toContainText('newest 310 MiB, +10 MiB over 5 images');
  expect(await told(sizes, 'Size of each image')).toEqual([
    'orchard #1, 14 Jan 2030, 09:00, 300 MiB',
    'orchard #2, 14 Jan 2030, 09:00, 320 MiB, +20 MiB since the image before',
    'orchard #3, 14 Jan 2030, 09:00, 300 MiB, −20 MiB since the image before',
    'orchard #4, 14 Jan 2030, 09:00, not recorded',
    'orchard #5, 14 Jan 2030, 09:00, 310 MiB',
    'orchard #6, 14 Jan 2030, 09:00, 310 MiB, the same as the image before',
  ]);
  /** The bar of an image, or below it that of its change. */
  const boxOf = async (run: number, which: 1 | 2): Promise<{ y: number; height: number }> => {
    const bar = sizes
      .getByRole('img', { name: `orchard #${String(run)}, ` })
      .locator('rect')
      .nth(which);
    return (await bar.boundingBox()) ?? { y: NaN, height: NaN };
  };
  const [smaller, larger] = [await boxOf(1, 1), await boxOf(2, 1)];
  expect(smaller.height / larger.height, 'a bar is as high as the image is large').toBeCloseTo(300 / 320, 2);
  const [grown, shrunk] = [await boxOf(2, 2), await boxOf(3, 2)];
  expect(grown.y, 'growth goes up, and shrinking down').toBeLessThan(shrunk.y);
});

test('shows the software by its size in the newest image, and each piece from image to image', async ({
  page,
  souschef,
}) => {
  const software = [
    piece('fruit', '2.1', 100, 110, null, 130),
    piece('water', '1.0', 60, 55, null, 40),
    piece('stone', '3.0', 30, 30, null, 30),
    piece('leaf', '0.2', null, 5, null, 5),
    piece('moss', null, 4, null, null, null),
  ];
  gives(souschef, [], { images: sized(300, 310, null, 320), software });
  await page.goto(HERE);
  const shown = await unfold(page, SOFTWARE);
  const row = (name: string): Locator => shown.getByRole('button', { name: new RegExp(`^${name} `) });
  await expect(shown).toContainText('Over 3 images');
  expect(await lines(rows(shown, 'Software'))).toEqual([
    'fruit 2.1 130 MiB +30 MiB',
    'water 1.0 40 MiB −20 MiB',
    'stone 3.0 30 MiB the same',
    'leaf 0.2 5 MiB +5 MiB',
    'moss no longer in it −4 MiB',
  ]);

  await row('leaf').click();

  await expect(row('leaf')).toHaveAttribute('aria-expanded', 'true');
  expect(await told(shown, 'Size of leaf in each image')).toEqual([
    'orchard #1, 14 Jan 2030, 09:00, not in it',
    'orchard #2, 14 Jan 2030, 09:00, 5 MiB, +5 MiB since the image before',
    'orchard #3, 14 Jan 2030, 09:00, not recorded',
    'orchard #4, 14 Jan 2030, 09:00, 5 MiB',
  ]);

  await row('moss').click();

  await expect(row('leaf'), 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  expect(await told(shown, 'Size of moss in each image')).toEqual([
    'orchard #1, 14 Jan 2030, 09:00, 4 MiB',
    'orchard #2, 14 Jan 2030, 09:00, not in it, −4 MiB since the image before',
    'orchard #3, 14 Jan 2030, 09:00, not recorded',
    'orchard #4, 14 Jan 2030, 09:00, not in it',
  ]);
});

test('draws what takes the space as a map of the newest image, where a piece leads to the list', async ({
  page,
  souschef,
}) => {
  const name = (i: number): string => `piece-${String(i).padStart(2, '0')}`;
  const software = Array.from({ length: 33 }, (_, i) => piece(name(i + 1), '1.0', i === 0 ? 80 : 40 - i));
  gives(souschef, [], { images: sized(900), software: [...software, piece('moss', null, null)] });
  await page.goto(HERE);
  const map = panel(page, 'What takes the space');
  const tiles = map.getByRole('button', { name: /^piece-/ });
  const shown = panel(page, SOFTWARE);
  const pieces = rows(shown, 'Software');
  await expect(tiles).toHaveCount(30);
  await expect(map.getByRole('img', { name: 'and 3 more, 27 MiB' })).toBeVisible();
  const area = async (i: number): Promise<number> => {
    const box = await map.getByRole('button', { name: new RegExp(`^${name(i)}, `) }).boundingBox();
    return box ? box.width * box.height : 0;
  };
  expect((await area(1)) / (await area(21)), 'a piece four times as large has four times the area').toBeCloseTo(4, 0);

  await page.setViewportSize({ width: 1440, height: 300 });
  await map.getByRole('button', { name: 'piece-20, 21 MiB' }).click();

  await expect(shown.getByRole('button', { name: /^piece-20 / })).toHaveAttribute('aria-expanded', 'true');
  const sizes = shown.getByRole('group', { name: 'Size of piece-20 in each image', exact: true });
  await expect(sizes, 'the piece is brought into view').toBeInViewport({ ratio: 1 });
  await expect(pieces, 'the twelve largest and the chosen one').toHaveCount(13);
  await shown.getByRole('button', { name: /^piece-20 / }).click();
  await expect(pieces).toHaveCount(12);
  await expect(shown).toContainText('and 22 more');

  await shown.getByRole('button', { name: 'More', exact: true }).click();
  await expect(pieces).toHaveCount(34);
  await shown.getByRole('button', { name: 'Less', exact: true }).click();
  await expect(pieces).toHaveCount(12);

  const find = shown.getByRole('textbox', { name: 'Find software' });
  await find.fill('PIECE-3');
  await expect(pieces).toContainText(['piece-30', 'piece-31', 'piece-32', 'piece-33']);
  await expect(pieces).toHaveCount(4);
  await find.fill('pear');
  await expect(shown).toContainText('No software of that name.');

  await map.getByRole('button', { name: 'piece-20, 21 MiB' }).click();
  await expect(find, 'a chosen piece is never hidden by what was looked for').toHaveValue('');
  await expect(shown.getByRole('button', { name: /^piece-20 / })).toHaveAttribute('aria-expanded', 'true');
});

test('lists the images that differ from the one before, and all of them on demand', async ({ page, souschef }) => {
  const one = [{ software: 'stone', was: '1.0', now: '1.1', grew: 0 }];
  const unmeasured = [{ software: 'leaf', was: '1.0', now: '1.1', grew: null }];
  const row = (number: number, over: Partial<ImageRow>): ImageRow => imageRow({ run: String(number), number, ...over });
  souschef.answers({
    [ROWS]: {
      rows: [
        row(8, { grew: 0 }),
        row(7, { grew: 0, changes: one }),
        row(6, { name: 'bundle' }),
        row(5, { grew: null, sized: false, changes: unmeasured }),
        row(4, { bytes: null, grew: null, sized: false, changes: null }),
        row(3, { bytes: 280 * MIB, grew: -20 * MIB, changes: [...one, ...unmeasured] }),
      ],
      next: 'older',
    },
    [getGetImagesUrl(ORCHARD.project, 'apple', 'older')]: {
      rows: [row(2, {}), row(1, { grew: null, since: null, sized: false, changes: null })],
      next: null,
    },
    [historyOf(IMAGE.name)]: imageHistory(),
  });
  await page.goto(HERE);
  const images = rows(list(page), 'Images');
  const more = list(page).getByRole('button', { name: 'More', exact: true });
  const only = list(page).getByRole('button', { name: 'Changed only' });
  const differing = [
    'orchard #7 300 MiB the same 1 piece',
    'orchard #5 300 MiB not recorded 1 piece',
    'orchard #3 280 MiB −20 MiB 2 pieces',
  ];
  await expect.poll(() => lines(images)).toEqual(differing);
  await expect(only).toHaveAttribute('aria-pressed', 'true');
  await expect(list(page)).toContainText('1 left out: changes not recorded');

  await more.click();
  await expect.poll(() => lines(images)).toEqual([...differing, 'orchard #2 300 MiB +1 MiB none']);
  await expect(more).toBeHidden();

  await list(page).getByRole('button', { name: 'All', exact: true }).click();

  await expect
    .poll(() => lines(images))
    .toEqual([
      'orchard #8 300 MiB the same none',
      'orchard #7 300 MiB the same 1 piece',
      'orchard #5 300 MiB not recorded 1 piece',
      'orchard #4 not recorded not recorded not recorded',
      'orchard #3 280 MiB −20 MiB 2 pieces',
      'orchard #2 300 MiB +1 MiB none',
      'orchard #1 300 MiB first',
    ]);
  await expect(only).toHaveAttribute('aria-pressed', 'false');
  await expect(list(page)).not.toContainText('left out');
});

const CHANGES = [
  { software: 'water', was: '1.0', now: '0.9', grew: -20 * MIB },
  { software: 'fruit', was: '2.0', now: '2.1', grew: 12 * MIB },
  { software: 'stone', was: '3.0', now: '3.0', grew: 5 * MIB },
  { software: 'leaf', was: null, now: '0.2', grew: 640 * 1024 },
  { software: 'moss', was: '4.0', now: null, grew: -1024 },
  { software: 'bark', was: '1.0', now: '1.1', grew: 0 },
];
/** Images, and what each says of the one before once it is opened. */
const opened: Record<string, { of: Partial<ImageRow>; says: string[]; lists?: string[] }> = {
  'software differs': {
    of: { changes: CHANGES },
    says: ['Changed since orchard #1', 'commit 08d3b46', 'feat: a longer ladder'],
    lists: [
      'water 1.0 to 0.9 −20 MiB',
      'fruit 2.0 to 2.1 +12 MiB',
      'stone same version +5 MiB',
      'leaf added 0.2 +640 KiB',
      'moss removed 4.0 −1 KiB',
      'bark 1.0 to 1.1 the same',
    ],
  },
  'software differs and its sizes are not known': {
    of: { grew: null, sized: false, changes: [{ software: 'leaf', was: '0.1', now: '0.2', grew: null }] },
    says: ['Changed since orchard #1'],
    lists: ['leaf 0.1 to 0.2 not recorded'],
  },
  'only files of no software differ': {
    of: { commit: commit({ message: null }) },
    says: ['No software changed since orchard #1.', 'message not recorded'],
  },
  'there is none before it': {
    of: { grew: null, since: null, sized: false, changes: null, commit: null },
    says: ['There is no image before it to compare with.', 'commit not recorded'],
  },
  'nobody recorded what was in it': {
    of: { grew: null, sized: false, changes: null },
    says: ['What changed is not recorded.'],
  },
};
for (const [name, { of, says, lists = [] }] of Object.entries(opened)) {
  test(`opens an image to what changed since the one before, where ${name}`, async ({ page, souschef }) => {
    gives(souschef, [imageRow(of)]);
    await page.goto(HERE);
    await list(page).getByRole('button', { name: 'All', exact: true }).click();
    const row = list(page).getByRole('button', { name: /^orchard #2 / });
    await expect(row).toHaveAttribute('aria-expanded', 'false');

    await row.click();

    await expect(row).toHaveAttribute('aria-expanded', 'true');
    for (const text of says) await expect(list(page)).toContainText(text);
    expect(await lines(rows(list(page), 'What changed'))).toEqual(lists);
    await expect(list(page).getByRole('link', { name: 'Open the run' })).toHaveAttribute(
      'href',
      runPage('orchard', '2', 'apple.compile'),
    );
  });
}

test('shuts an opened image when another is pressed, or the same again', async ({ page, souschef }) => {
  gives(souschef, [imageRow({ run: '3', number: 3 }), imageRow({ changes: CHANGES })]);
  const other = list(page).getByRole('button', { name: /^orchard #3 / });
  const row = list(page).getByRole('button', { name: /^orchard #2 / });
  await page.goto(HERE);
  await other.click();
  await expect(other).toHaveAttribute('aria-expanded', 'true');

  await row.click();
  await expect(other, 'one row is open at a time').toHaveAttribute('aria-expanded', 'false');
  await expect(rows(list(page), 'What changed')).toHaveCount(CHANGES.length);

  await row.click();
  await expect(row).toHaveAttribute('aria-expanded', 'false');
  await expect(rows(list(page), 'What changed')).toHaveCount(0);
  await expect(list(page).getByRole('link', { name: 'Open the run' })).toHaveCount(0);
});

/** Images of which none is listed by what is chosen, and what is said in place of a list. */
const alike: Record<string, { all: ImageRow[]; next?: string; chosen?: string; says: string; never: string }> = {
  'none differs': { all: [imageRow({ grew: 0 })], says: 'No image differs from the one before it.', never: 'left out' },
  'none of the newest differs, and there are older ones': {
    all: [imageRow({ run: '3', number: 3, grew: 0 }), imageRow({ grew: 0 })],
    next: 'older',
    says: 'None of the newest 2 differs from the one before it.',
    never: 'No image differs',
  },
  'the newest does not differ, and there are older ones': {
    all: [imageRow({ grew: 0 })],
    next: 'older',
    says: 'The newest does not differ from the one before it.',
    never: 'No image differs',
  },
  'the newest are others, and there are older ones': {
    all: [imageRow({ name: 'bundle' })],
    next: 'older',
    says: 'None among the newest.',
    never: 'differ',
  },
  'the newest are others, there are older ones, and all are asked for': {
    all: [imageRow({ name: 'bundle' })],
    next: 'older',
    chosen: 'All',
    says: 'None among the newest.',
    never: 'differ',
  },
  'nobody knows whether one differs': {
    all: [imageRow({ grew: null, sized: false })],
    says: '1 left out: changes not recorded',
    never: 'No image differs',
  },
};
for (const [name, { all, next = null, chosen = 'Changed only', says, never }] of Object.entries(alike)) {
  test(`says why no image is listed: ${name}`, async ({ page, souschef }) => {
    souschef.answers({ [ROWS]: { rows: all, next }, [historyOf(IMAGE.name)]: imageHistory() });

    await page.goto(HERE);
    await list(page).getByRole('button', { name: chosen, exact: true }).click();

    await expect(list(page)).toContainText(says);
    await expect(list(page)).not.toContainText(never);
    await expect(rows(list(page), 'Images')).toHaveCount(0);
    await expect(list(page).getByRole('button', { name: 'More', exact: true })).toHaveCount(next === null ? 0 : 1);
  });
}

/** Two images and a product that is none; the first of them is shown at first. */
const TWO = project({
  machines: [
    {
      machine: 'apple',
      products: [{ name: 'bundle', image: true }, { name: 'tools', image: false }, IMAGE],
    },
  ],
});
/** The switch between several images. */
const choice = (page: Page, name?: string): Locator =>
  page.getByRole('group', { name: 'Image', exact: true }).getByRole('button', name === undefined ? {} : { name });

test('shows one of several images at a time', async ({ page, souschef }) => {
  souschef.answers({
    [getGetProjectsUrl()]: [TWO],
    [ROWS]: { rows: [imageRow(), imageRow({ run: '9', number: 9, name: 'bundle' })], next: null },
    [historyOf('bundle')]: { images: sized(10), software: [piece('bark', '1.0', 10)] },
  });
  const answerImage = souschef.holds(historyOf(IMAGE.name));
  const map = panel(page, 'What takes the space').getByRole('button', { name: / MiB$/ });
  const sizes = panel(page, 'Size of each image');
  await page.goto(HERE);
  const software = rows(await unfold(page, SOFTWARE), 'Software');
  await expect(choice(page)).toHaveText(['bundle', IMAGE.name]);
  await expect(choice(page, 'bundle')).toHaveAttribute('aria-pressed', 'true');
  await expect(rows(list(page), 'Images')).toHaveText([/orchard #9/]);
  await expect(software).toHaveText([/bark/]);

  await choice(page, IMAGE.name).click();

  await expect(choice(page, IMAGE.name)).toHaveAttribute('aria-pressed', 'true');
  await expect(choice(page, 'bundle')).toHaveAttribute('aria-pressed', 'false');
  await expect(rows(list(page), 'Images')).toHaveText([/orchard #2/]);
  await expect(sizes.getByRole('region', { name: 'Loading', exact: true })).toBeVisible();
  expect(await told(sizes, 'Size of each image'), 'the sizes of the other are gone at once').toEqual([]);
  await expect(map).toHaveCount(0);
  await expect(software).toHaveCount(0);

  answerImage({ images: sized(300), software: [piece('fruit', '1.0', 200)] });

  await expect(sizes).toContainText('newest 300 MiB');
  await expect(map).toHaveCount(1);
  await expect(map).toHaveAccessibleName('fruit, 200 MiB');
  await expect(software).toHaveText([/fruit/]);
});

/** Why there are no sizes of the chosen image, and what its panel says then. */
const sizeless: Record<string, { how: number; says: string; never: string }> = {
  'no build has made it yet': { how: 404, says: 'No image yet.', never: 'These images cannot be read.' },
  'its history cannot be read': { how: 503, says: 'These images cannot be read.', never: 'No image yet.' },
};
for (const [name, { how, says, never }] of Object.entries(sizeless)) {
  test(`says why there are no sizes of the chosen image, and lets one choose another: ${name}`, async ({
    page,
    souschef,
  }) => {
    gives(souschef, [imageRow()]);
    souschef.answers({ [getGetProjectsUrl()]: [TWO] });
    souschef.fails(historyOf('bundle'), how);
    await page.goto(HERE);
    await expect(panel(page, 'Size of each image')).toContainText(says);
    await expect(page.getByText(never)).toHaveCount(0);

    await choice(page, IMAGE.name).click();

    await expect(rows(list(page), 'Images')).toHaveText([/orchard #2/]);
    await expect(page.getByText(says)).toHaveCount(0);
  });
}

test('shows the software of the latest image that has sizes where the newest has none', async ({ page, souschef }) => {
  const software = [piece('fruit', '2.1', 100, 110, null), piece('moss', null, 4, null, null)];
  gives(souschef, [], { images: sized(300, 310, null), software });

  await page.goto(HERE);

  await expect(panel(page, 'Size of each image')).toContainText('newest not recorded');
  const map = panel(page, 'What takes the space');
  await expect(map).toContainText('as of orchard #2');
  await expect(map.getByRole('button', { name: 'fruit, 110 MiB' })).toBeVisible();
  const shown = await unfold(page, SOFTWARE);
  await expect(shown).toContainText('as of orchard #2');
  expect(await lines(rows(shown, 'Software'))).toEqual(['fruit 2.1 110 MiB +10 MiB', 'moss no longer in it −4 MiB']);
});

test('says that the software has no recorded sizes', async ({ page, souschef }) => {
  gives(souschef, [], { images: sized(null), software: [] });
  await page.goto(HERE);

  await expect(await unfold(page, SOFTWARE)).toContainText('Not recorded');
});

test('says that there is no image only once that is known', async ({ page, souschef }) => {
  const none = page.getByText('No image yet.');
  const answer = souschef.holdsAll(getGetProjectsUrl());
  souschef.answers({ [ROWS]: { rows: [], next: null } });
  const listed = page.waitForResponse((response) => response.url().endsWith(ROWS));
  await page.goto(HERE);
  await (await listed).finished();
  await expect(none).toBeHidden();

  answer([project({ machines: [{ machine: 'apple', products: [{ name: 'tools', image: false }] }] })]);

  await expect(none).toBeVisible();
});

test('says nothing of an image while only its name is known', async ({ page, souschef }) => {
  const answerProjects = souschef.holdsAll(getGetProjectsUrl());
  const answerHistory = souschef.holdsAll(historyOf(IMAGE.name));
  souschef.answers({ [ROWS]: { rows: [imageRow()], next: null } });
  const listed = page.waitForResponse((response) => response.url().endsWith(ROWS));
  await page.goto(HERE);
  await listed;

  answerProjects([ORCHARD]);
  await expect.poll(() => souschef.asked()).toContain(`GET ${historyOf(IMAGE.name)}`);
  await expect(page.getByText('No image yet.')).toBeHidden();

  answerHistory(imageHistory());
  await expect(rows(list(page), 'Images')).toHaveCount(1);
});

const sizesOf = (page: Page): Locator => panel(page, 'Size of each image');
/** What the page cannot read, what it is answered, and where it says so; the other panel stays. */
const unreadable: Record<
  string,
  { address: string; how?: 'no answer'; lacks: (page: Page) => Locator; left?: (page: Page) => Locator }
> = {
  'their project': { address: getGetProjectsUrl(), lacks: (page) => page.getByRole('main') },
  'their list': { address: ROWS, lacks: list, left: (page) => sizesOf(page).getByText('newest 300 MiB') },
  'their sizes': { address: historyOf(IMAGE.name), lacks: sizesOf, left: (page) => rows(list(page), 'Images') },
  'their sizes, while nobody answers': { address: historyOf(IMAGE.name), how: 'no answer', lacks: sizesOf },
};
for (const [name, { address, how = 503, lacks, left }] of Object.entries(unreadable)) {
  test(`says that the images cannot be read, and shows them once they can: ${name}`, async ({ page, souschef }) => {
    const unread = page.getByText('These images cannot be read.');
    gives(souschef, [imageRow()]);
    souschef.fails(address, how);
    await page.goto(HERE);
    await expect(lacks(page)).toContainText('These images cannot be read.');
    if (left) await expect(left(page), 'the other panel stays').toBeVisible();

    gives(souschef, [imageRow()]);
    souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
    souschef.send('status', status({ history: 2 }));

    await expect(rows(list(page), 'Images')).toContainText(['orchard #2']);
    await expect(unread).toBeHidden();
  });
}

test('shows an image that is made while someone looks', async ({ page, souschef }) => {
  gives(souschef, [imageRow()], { images: sized(299, 300), software: [] });
  await page.goto(HERE);
  await expect(rows(list(page), 'Images')).toContainText(['orchard #2']);

  gives(souschef, [imageRow({ run: '3', number: 3 }), imageRow()], { images: sized(299, 300, 301), software: [] });
  souschef.send('status', status({ history: 2 }));

  await expect(rows(list(page), 'Images')).toContainText(['orchard #3', 'orchard #2']);
  await expect(panel(page, 'Size of each image')).toContainText('newest 301 MiB, +2 MiB over 3 images');
});
