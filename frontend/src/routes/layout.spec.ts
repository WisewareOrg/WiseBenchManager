import { getGetBuildsUrl, getGetProjectsUrl } from '../lib/boundary';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { buildRow, project, status } from '../../tests/support/views';

const LOST = 'Souschef has not answered since 12:00. What is shown may be out of date.';

test.beforeEach(({ souschef }) => {
  souschef.answers({ [getGetProjectsUrl()]: [] });
});

for (const [width, viewport] of Object.entries({
  desktop: { width: 1440, height: 900 },
  phone: { width: 390, height: 844 },
})) {
  test(`signs out at ${width} width`, async ({ page, souschef }) => {
    await page.setViewportSize(viewport);
    await page.goto('/');

    await page.getByRole('button', { name: 'Sign out' }).click();

    await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
    expect(souschef.asked()).toContain('POST /auth/logout');
  });
}

test('leads to the past builds of each kind of machine', async ({ page, souschef }) => {
  const orchard = project({
    machines: [
      { machine: 'apple', products: [] },
      { machine: '-', products: [] },
    ],
  });
  const builds = page.getByRole('list', { name: 'Builds' }).getByRole('listitem');
  souschef.answers({
    [getGetProjectsUrl()]: [orchard],
    [getGetBuildsUrl(orchard.project, 'apple', '0')]: { rows: [buildRow({ run: '5', number: 5 })], next: null },
    [getGetBuildsUrl(orchard.project, '-', '0')]: { rows: [buildRow({ run: '6', number: 6 })], next: null },
  });
  await page.goto('/');

  await page.getByRole('link', { name: 'apple' }).click();
  await expect(builds).toContainText(['orchard #5']);

  await page.getByRole('link', { name: 'Unknown machine' }).click();
  await expect(builds).toContainText(['orchard #6']);
});

test('takes up a project that is new, and keeps those it has while they cannot be read', async ({ page, souschef }) => {
  const orchard = page.getByRole('link', { name: 'orchard' });
  const meadow = page.getByRole('link', { name: 'meadow' });
  souschef.answers({ [getGetProjectsUrl()]: [project()] });
  await page.goto('/');
  await expect(orchard).toBeVisible();
  const asked = souschef.asked().length;

  souschef.fails(getGetProjectsUrl(), 503);
  souschef.send('status', status({ history: 2 }));
  await expect.poll(() => souschef.asked().length).toBeGreaterThan(asked);
  await expect(orchard).toBeVisible();

  souschef.answers({ [getGetProjectsUrl()]: [project(), project({ project: 'meadow', name: 'meadow' })] });
  souschef.send('status', status({ history: 3 }));
  await expect(meadow).toBeVisible();
  await expect(orchard).toBeVisible();
});

/** How a stream is lost, and when the page has met that: a refused one it asks about once more. */
const troubles: Record<string, { lose: (souschef: Souschef) => void; met: (souschef: Souschef) => boolean }> = {
  'breaks off': {
    lose: (souschef) => {
      souschef.drop();
    },
    met: (souschef) => souschef.turnedAway() > 0,
  },
  'is refused': {
    lose: (souschef) => {
      souschef.refuse(502);
    },
    met: (souschef) => souschef.asked().includes(`HEAD ${getGetProjectsUrl()}`),
  },
};
for (const [name, { lose, met }] of Object.entries(troubles)) {
  test(`says so while the stream ${name}`, async ({ page, souschef }) => {
    await page.goto('/');
    await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
    await expect(page.getByText(LOST)).toBeHidden();

    lose(souschef);
    await expect.poll(() => met(souschef), { timeout: 15_000 }).toBe(true);
    await expect(page.getByText(LOST)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();

    souschef.resume();
    await expect(page.getByText(LOST)).toBeHidden({ timeout: 15_000 });
  });
}

test('says so while the stream is silent', async ({ page, souschef }) => {
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  await expect(page.getByText(LOST)).toBeHidden();

  await page.clock.fastForward(16_000);
  await expect(page.getByText(LOST)).toBeVisible();

  souschef.send('beat', 0);
  await expect(page.getByText(LOST)).toBeHidden();
});

test('keeps its stream while the tab is hidden', async ({ page, souschef }) => {
  const streams = (): number => souschef.asked().filter((request) => request.startsWith('GET /api/live')).length;
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  await expect.poll(streams).toBe(1);

  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { value: 'hidden' });
    Object.defineProperty(document, 'hidden', { value: true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  souschef.answers({ [getGetProjectsUrl()]: [project()] });
  souschef.send('status', status({ history: 2 }));

  await expect(page.getByRole('link', { name: 'orchard' })).toBeAttached();
  expect(streams()).toBe(1);
});

test('makes way for the sign-in when the sign-in has ended', async ({ page, souschef }) => {
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();

  souschef.refuse(401);

  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
});
