import type { Locator, Page } from '@playwright/test';
import {
  getGetBuildsUrl,
  getGetBuildUrl,
  getGetLatestUrl,
  getGetProjectsUrl,
  getGetRebuiltUrl,
  getGetRunUrl,
  getGetTestsUrl,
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
import { expect, type Souschef, test } from '../../tests/support/souschef';
import {
  at,
  build,
  cache,
  detail,
  ended,
  madeAgain,
  now,
  project,
  run,
  status,
  testRun,
} from '../../tests/support/views';

const JOB = 'group/orchard';
const machine = (name: string): { machine: string; products: [] } => ({ machine: name, products: [] });
const ORCHARD = project({ machines: [machine('apple'), machine('pear'), machine('-')] });
const MEADOW = project({ project: 'meadow', name: 'meadow', machines: [machine('clover')] });
const APPLES = buildsPage(ORCHARD.project, 'apple');
/** The menu where there is no bakery, so that the only way out is the one to Jenkins. */
const TOP = [
  'Souschef',
  'Fold the menu',
  'Live',
  'Insights',
  'Builds',
  'Tests',
  'Images',
  'Caches',
  'Jenkins',
  'Sign out',
];
const PHONE = { width: 390, height: 844 };

const menu = (page: Page): Locator => page.getByRole('navigation', { name: 'Main' });
const section = (page: Page, name: string): Locator => menu(page).getByRole('button', { name, exact: true });
const link = (page: Page, name: string): Locator => menu(page).getByRole('link', { name, exact: true });
const here = (page: Page): Locator => menu(page).locator('[aria-current="page"]');
/** All that can be pressed in the menu now, from the top down. */
const offered = (page: Page): Promise<string[]> =>
  menu(page)
    .locator('a:visible, button:visible')
    .evaluateAll((all) => all.map((one) => one.getAttribute('aria-label') ?? (one as HTMLElement).innerText.trim()));
/** The menu with something below one of its sections. */
const below = (name: string, ...inside: string[]): string[] =>
  TOP.flatMap((one) => (one === name ? [one, ...inside] : [one]));
/** Answers for the past builds of some projects, which hold none. */
const gives = (souschef: Souschef, ...projects: Array<ReturnType<typeof project>>): void => {
  souschef.answers({ [getGetProjectsUrl()]: projects });
  for (const { project: of, machines } of projects) {
    for (const { machine: kind } of machines) {
      souschef.answers({ [getGetBuildsUrl(of, kind, '0')]: { rows: [], next: null } });
    }
  }
};

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.send('now', now());
  gives(souschef, ORCHARD);
});

test('shows what is below a section once it is pressed, and stays on the page until a page is chosen', async ({
  page,
}) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Live');
  await expect.poll(() => offered(page)).toEqual(TOP);
  await expect(here(page)).toHaveText(['Live']);

  await section(page, 'Builds').click();
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'pear', 'Unknown machine'));
  await expect(section(page, 'Builds')).toHaveAttribute('aria-expanded', 'true');

  await section(page, 'Builds').click();
  await expect.poll(() => offered(page)).toEqual(TOP);
  await expect(section(page, 'Builds')).toHaveAttribute('aria-expanded', 'false');
  await expect(page).toHaveURL('/');

  await section(page, 'Builds').click();
  await link(page, 'apple').click();
  await expect(page).toHaveURL(APPLES);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Builds apple');
  await expect(here(page)).toHaveText(['apple']);
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'pear', 'Unknown machine'));
});

/** The sections with a page for each kind of machine, besides the builds. */
const others: Record<string, string> = {
  // eslint-disable-next-line @typescript-eslint/naming-convention -- the name of a section
  Insights: insightsPage(ORCHARD.project, 'apple'),
  // eslint-disable-next-line @typescript-eslint/naming-convention -- the name of a section
  Tests: testsPage(ORCHARD.project, 'apple'),
  // eslint-disable-next-line @typescript-eslint/naming-convention -- the name of a section
  Images: imagesPage(ORCHARD.project, 'apple'),
};
for (const [name, apples] of Object.entries(others)) {
  test(`shuts the section that was open when another is pressed: ${name}`, async ({ page }) => {
    await page.goto('/');
    await section(page, 'Builds').click();
    await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'pear', 'Unknown machine'));

    await section(page, name).click();

    await expect.poll(() => offered(page)).toEqual(below(name, 'apple', 'pear', 'Unknown machine'));
    await expect(section(page, 'Builds')).toHaveAttribute('aria-expanded', 'false');
    await expect(link(page, 'apple')).toHaveAttribute('href', apples);
  });
}

test('opens the section of the page one arrives at, and keeps it marked when it is shut', async ({ page }) => {
  await page.goto(APPLES);
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'pear', 'Unknown machine'));
  await expect(here(page)).toHaveText(['apple']);

  await section(page, 'Builds').click();

  await expect.poll(() => offered(page)).toEqual(TOP);
  await expect(here(page)).toHaveCount(1);
});

test('leads straight to the only page there is', async ({ page, souschef }) => {
  gives(souschef, MEADOW);
  await page.goto('/');

  await expect(link(page, 'Builds')).toHaveAttribute('href', buildsPage('meadow', 'clover'));
  await expect(section(page, 'Builds')).toHaveCount(0);
  await link(page, 'Builds').click();

  await expect(here(page)).toHaveText(['Builds']);
});

test('has each project below a section where there are several', async ({ page, souschef }) => {
  gives(souschef, ORCHARD, MEADOW);
  await page.goto('/');
  await section(page, 'Builds').click();
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'orchard', 'meadow'));
  await expect(link(page, 'meadow')).toHaveAttribute('href', buildsPage('meadow', 'clover'));

  await section(page, 'orchard').click();
  await expect
    .poll(() => offered(page))
    .toEqual(below('Builds', 'orchard', 'apple', 'pear', 'Unknown machine', 'meadow'));
  await section(page, 'orchard').click();
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'orchard', 'meadow'));

  await section(page, 'orchard').click();
  await link(page, 'pear').click();

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Builds pear, orchard');
  await expect
    .poll(() => offered(page))
    .toEqual(below('Builds', 'orchard', 'apple', 'pear', 'Unknown machine', 'meadow'));
  await page.reload();
  await expect
    .poll(() => offered(page))
    .toEqual(below('Builds', 'orchard', 'apple', 'pear', 'Unknown machine', 'meadow'));
});

test('has one page of the caches for each project, whatever its kinds of machine', async ({ page, souschef }) => {
  souschef.answers({ [getGetRebuiltUrl(ORCHARD.project)]: madeAgain(), [getGetRebuiltUrl('meadow')]: madeAgain() });
  const title = page.getByRole('heading', { level: 1 });
  await page.goto('/');
  await link(page, 'Caches').click();
  await expect(page).toHaveURL(cachesPage(ORCHARD.project, 'apple'));
  await expect(here(page)).toHaveText(['Caches']);
  await expect(title).toHaveText('Caches');
  await page.goto(cachesPage(ORCHARD.project, 'pear'));
  await expect(here(page), 'another kind of machine is the same page').toHaveText(['Caches']);

  gives(souschef, ORCHARD, MEADOW);
  await page.goto('/');
  await section(page, 'Caches').click();
  await expect.poll(() => offered(page)).toEqual(below('Caches', 'orchard', 'meadow'));
  await link(page, 'meadow').click();

  await expect(page).toHaveURL(cachesPage('meadow', 'clover'));
  await expect(here(page)).toHaveText(['meadow']);
  await expect(title).toHaveText('Caches meadow');
});

test('says so where there is nothing below a section yet', async ({ page, souschef }) => {
  gives(souschef);
  await page.goto('/');

  await section(page, 'Builds').click();

  await expect(menu(page)).toContainText('None yet');
});

test('has the opened past run below the kind of machine of the chosen part, a build or a test run', async ({
  page,
  souschef,
}) => {
  const builds = [build({ state: 'passed', startedAt: at('09:00:00'), durationMs: 1000 })];
  const tests = [
    testRun({ part: 'pear.check', machine: 'pear', state: 'passed', startedAt: at('09:10:00'), durationMs: 1000 }),
  ];
  const title = page.getByRole('heading', { level: 1 });
  souschef.answers({
    [getGetRunUrl(JOB, '7')]: ended({ builds, tests }),
    [getGetBuildUrl(JOB, '7', 'apple.compile')]: detail(),
    [getGetTestsUrl(ORCHARD.project, 'pear', '0')]: { rows: [], next: null },
    [getGetLatestUrl(ORCHARD.project, 'pear')]: [],
  });
  await page.goto(runPage(JOB, '7', 'apple.compile'));
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'orchard #7', 'pear', 'Unknown machine'));
  await expect(here(page)).toHaveText(['orchard #7']);
  await expect(title).toHaveText('Builds / orchard #7');

  await page
    .getByRole('main')
    .getByRole('link', { name: /Board tests/ })
    .click();
  await expect.poll(() => offered(page)).toEqual(below('Tests', 'apple', 'pear', 'orchard #7', 'Unknown machine'));
  await expect(title).toHaveText('Tests / orchard #7');
  await title.getByRole('link', { name: 'Tests' }).click();
  await expect(page).toHaveURL(testsPage(ORCHARD.project, 'pear'));
  await expect(here(page)).toHaveText(['pear']);
  await page.goBack();
  await expect(title).toHaveText('Tests / orchard #7');

  await page.goBack();
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'orchard #7', 'pear', 'Unknown machine'));
  await title.getByRole('link', { name: 'Builds' }).click();
  await expect(page).toHaveURL(APPLES);
  await expect.poll(() => offered(page)).toEqual(below('Builds', 'apple', 'pear', 'Unknown machine'));
});

test('tells nothing of an unfinished run in the menu', async ({ page, souschef }) => {
  souschef.send(`run:${JOB}/7`, run({ builds: [build()] }));

  await page.goto(livePage(JOB, '7'));

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Live / orchard #7');
  await expect.poll(() => offered(page)).toEqual(TOP);
  await expect(here(page)).toHaveText(['Live']);
  await page.getByRole('heading', { level: 1 }).getByRole('link', { name: 'Live' }).click();
  await expect(page).toHaveURL('/');
});

test('cuts a long name in the title and in the menu, but never the number', async ({ page, souschef }) => {
  const job = 'orchard/main%2Ffeature-with-a-very-long-name-indeed';
  const short = 'feature-with-a-very-long… #1234';
  const builds = [build({ state: 'passed', durationMs: 1000 })];
  souschef.answers({
    [getGetRunUrl(job, '1234')]: ended({ job, run: '1234', number: 1234, builds }),
    [getGetBuildUrl(job, '1234', 'apple.compile')]: detail(),
  });

  await page.goto(runPage(job, '1234'));

  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Builds / ${short}`);
  await expect(here(page)).toHaveText([short]);
  await expect(page.getByRole('main')).toContainText('orchard/main/feature-with-a-very-long-name-indeed #1234');
});

/** Ways to hide what a folded menu shows beside itself. */
const ways: Record<string, (page: Page) => Promise<void>> = {
  'Escape is pressed': (page) => page.keyboard.press('Escape'),
  'something else is pressed': (page) => page.getByRole('main').click({ position: { x: 600, y: 700 } }),
  'its section is pressed again': (page) => section(page, 'Builds').click(),
};
for (const [name, hides] of Object.entries(ways)) {
  test(`shows what is below a section beside the folded menu until ${name}`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/');
    await section(page, 'Fold the menu').click();
    await expect(section(page, 'Unfold the menu')).toBeVisible();
    const place = await page.getByRole('main').boundingBox();
    await section(page, 'Builds').press('Enter');
    await expect(link(page, 'apple')).toBeVisible();
    expect(await page.getByRole('main').boundingBox(), 'the page stays where it is').toEqual(place);

    await hides(page);

    await expect(link(page, 'apple')).toBeHidden();
  });
}

test('shows what is below a section of the folded menu while the pointer is there', async ({ page }) => {
  await page.goto('/');
  await section(page, 'Fold the menu').click();
  await expect(link(page, 'apple')).toBeHidden();

  await section(page, 'Builds').hover();
  await expect(link(page, 'apple')).toBeVisible();

  await page.mouse.move(1000, 700);
  await expect(link(page, 'apple')).toBeHidden();
});

test('is folded at first in a narrow window, and as one left it after that', async ({ page }) => {
  await page.setViewportSize({ width: 1000, height: 800 });
  await page.goto(APPLES);
  await expect(section(page, 'Unfold the menu')).toBeVisible();
  await expect(link(page, 'apple')).toBeHidden();

  await section(page, 'Unfold the menu').click();
  await expect(link(page, 'apple')).toBeVisible();
  await page.reload();
  await expect(section(page, 'Fold the menu')).toBeVisible();

  await section(page, 'Fold the menu').click();
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.reload();
  await expect(section(page, 'Unfold the menu')).toBeVisible();
});

/** Each page that shows a build cache. */
const shelves: Record<string, { at: string; width?: number }> = {
  'the live page': { at: '/' },
  'the page of the caches': { at: cachesPage(ORCHARD.project, 'apple') },
  'the build caches of a past build': { at: runPage(JOB, '7', 'apple.compile', 'caches') },
  'the live page on a phone': { at: '/', width: PHONE.width },
};
for (const [name, { at: address, width }] of Object.entries(shelves)) {
  test(`leads to both servers from ${name}`, async ({ context, page, souschef }) => {
    const links = { jenkins: 'https://ci.example/tools', bakery: 'https://bakery.example/' };
    await context.route(links.bakery, (route) => route.fulfill({ body: 'bakery' }));
    souschef.answers({
      [getGetRunUrl(JOB, '7')]: ended({ builds: [build({ state: 'passed', durationMs: 1000 })] }),
      [getGetBuildUrl(JOB, '7', 'apple.compile')]: detail(),
      [getGetRebuiltUrl(ORCHARD.project)]: madeAgain(),
    });
    souschef.send('status', status({ links }));
    souschef.send('now', now({ caches: [cache(), cache({ kind: 'downloads', bytes: null, stale: true })] }));
    await page.setViewportSize({ ...PHONE, width: width ?? 1440 });
    await page.goto(address);
    if (width) await page.getByRole('button', { name: 'Menu', exact: true }).click();

    await section(page, 'Links').click();

    await expect(link(page, 'Jenkins')).toHaveAttribute('href', links.jenkins);
    await expect(link(page, 'Jenkins')).toHaveAttribute('target', '_blank');
    const arrives = context.waitForEvent('page');
    await link(page, 'Bakery').click();
    await expect(await arrives).toHaveURL(links.bakery);
  });
}

test('leads straight to Jenkins where there is no bakery', async ({ page, souschef }) => {
  await page.goto('/');

  await expect(link(page, 'Jenkins')).toHaveAttribute('href', 'https://ci.example');
  await expect(link(page, 'Jenkins')).toHaveAttribute('target', '_blank');
  await expect(section(page, 'Links')).toHaveCount(0);
  await expect(link(page, 'Bakery')).toHaveCount(0);

  souschef.send('status', status({ links: { jenkins: 'https://ci.example', bakery: 'https://bakery.example' } }));
  await expect(section(page, 'Links')).toBeVisible();
  await expect(link(page, 'Jenkins')).toBeHidden();
});

/** Ways to leave the menu on a phone. */
const exits: Record<string, (page: Page) => Promise<void>> = {
  'a page is chosen': (page) => link(page, 'pear').click(),
  'Escape is pressed': (page) => page.keyboard.press('Escape'),
  'its button is pressed': (page) => page.getByRole('button', { name: 'Menu', exact: true }).click(),
};
for (const [name, leaves] of Object.entries(exits)) {
  test(`is behind a button on a phone, and goes once ${name}`, async ({ page }) => {
    const button = page.getByRole('button', { name: 'Menu', exact: true });
    await page.setViewportSize(PHONE);
    await page.goto(APPLES);
    await expect(button).toHaveAttribute('aria-expanded', 'false');
    await expect(menu(page)).toBeHidden();

    await button.click();
    await expect(button).toHaveAttribute('aria-expanded', 'true');
    await expect(link(page, 'pear')).toBeVisible();
    await expect(section(page, 'Sign out')).toBeVisible();

    await leaves(page);

    await expect(menu(page)).toBeHidden();
    await expect(button).toHaveAttribute('aria-expanded', 'false');
  });
}
