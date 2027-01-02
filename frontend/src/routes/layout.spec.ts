import { getGetBuildsUrl, getGetProjectsUrl } from '../lib/boundary';
import { buildsPage } from '../../tests/support/addresses';
import { lines, panel, PHONE } from '../../tests/support/reading';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { at, build, buildRow, cache, now, project, run, status } from '../../tests/support/views';

const LOST = 'Souschef has not answered since 12:00. What is shown may be out of date.';

for (const [width, viewport] of Object.entries({
  desktop: { width: 1440, height: 900 },
  phone: PHONE,
})) {
  test(`signs out at ${width} width`, async ({ page, souschef }) => {
    await page.setViewportSize(viewport);
    await page.goto('/');

    if (width === 'phone') await page.getByRole('button', { name: 'Menu', exact: true }).click();
    await page.getByRole('button', { name: 'Sign out' }).click();

    await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
    expect(souschef.asked()).toContain('POST /auth/logout');
  });
}

test('takes up a project that is new, and keeps those it has while they cannot be read', async ({ page, souschef }) => {
  const only = page.getByRole('link', { name: 'Builds', exact: true });
  souschef.answers({ [getGetProjectsUrl()]: [project()] });
  await page.goto('/');
  await expect(only).toHaveAttribute('href', buildsPage(project().project, 'apple'));
  const asked = souschef.asked().length;

  souschef.fails(getGetProjectsUrl(), 503);
  souschef.send('status', status({ history: 2 }));
  await expect.poll(() => souschef.asked().length).toBeGreaterThan(asked);
  await expect(only).toHaveAttribute('href', buildsPage(project().project, 'apple'));

  souschef.answers({ [getGetProjectsUrl()]: [project(), project({ project: 'meadow', name: 'meadow' })] });
  souschef.send('status', status({ history: 3 }));
  await page.getByRole('button', { name: 'Builds', exact: true }).click();
  await expect(page.getByRole('link', { name: 'meadow', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'orchard', exact: true })).toBeVisible();
});

test('keeps the newer projects when the answer to an older question comes later', async ({ page, souschef }) => {
  const meadow = project({ project: 'meadow', name: 'meadow' });
  const only = page.getByRole('link', { name: 'Builds', exact: true });
  const answerLate = souschef.holds(getGetProjectsUrl());
  await page.goto('/');
  await expect.poll(() => souschef.asked()).toContain(`GET ${getGetProjectsUrl()}`);
  souschef.answers({ [getGetProjectsUrl()]: [meadow] });
  souschef.send('status', status({ history: 2 }));
  await expect(only).toHaveAttribute('href', buildsPage('meadow', 'apple'));

  const late = page.waitForEvent('requestfinished', (request) => request.url().endsWith(getGetProjectsUrl()));
  answerLate([project()]);
  await late;
  await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));

  await expect(only).toHaveAttribute('href', buildsPage('meadow', 'apple'));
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
  'is refused, and then nobody answers': {
    lose: (souschef) => {
      souschef.fails(getGetProjectsUrl(), 'no answer');
      souschef.refuse(502);
    },
    met: (souschef) => souschef.turnedAway() > 0,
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
  await page.clock.setSystemTime(at('12:00:00'));
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  await expect(page.getByText(LOST)).toBeHidden();

  await page.clock.fastForward(16_000);
  await expect(page.getByText(LOST)).toBeVisible();

  souschef.send('beat', at('12:00:16'));
  await expect(page.getByText(LOST)).toBeHidden();
});

test('asks again for what could not be read once the server answers, though the past is the same', async ({
  page,
  souschef,
}) => {
  const builds = getGetBuildsUrl(project().project, 'apple', '0');
  const unread = page.getByText(/^These (builds|figures) cannot be read\.$/);
  souschef.fails(getGetProjectsUrl(), 503);
  souschef.fails(builds, 503);
  await page.goto(buildsPage(project().project, 'apple'));
  await expect(unread, 'the builds, and their times for want of the project').toHaveCount(2);
  souschef.drop();
  await expect(page.getByText(LOST)).toBeVisible();

  souschef.answers({ [getGetProjectsUrl()]: [project()], [builds]: { rows: [buildRow()], next: null } });
  souschef.resume();

  await expect(page.getByText(LOST)).toBeHidden({ timeout: 15_000 });
  await expect(panel(page, 'Builds, run by run').getByRole('link', { name: 'orchard #1' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Builds', exact: true })).toBeVisible();
  await expect(unread).toHaveCount(0);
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

  await expect(page.getByRole('link', { name: 'Builds', exact: true })).toBeAttached();
  expect(streams()).toBe(1);
});

test('makes way for the sign-in when the sign-in has ended', async ({ page, souschef }) => {
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();

  souschef.refuse(401);

  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
});

/** What Souschef says of itself, and the statement that then stands on the open page. */
const statements: Record<string, { of: Parameters<typeof status>[0]; says: string }> = {
  'Jenkins is lost': {
    of: { jenkins: { ok: false, error: 'Jenkins did not answer in time', at: at('11:32:00') } },
    says: 'Jenkins has not answered since 11:32. What is shown may be out of date.',
  },
  'Jenkins has never answered': {
    of: { jenkins: { ok: false, error: 'Jenkins has not answered yet', at: null } },
    says: 'Jenkins has not answered yet.',
  },
  'figures are not kept': {
    of: { keeping: { ok: false, error: 'the storage is full' } },
    says: 'Figures cannot be kept: the storage is full.',
  },
};
for (const [name, { of, says }] of Object.entries(statements)) {
  test(`says so while ${name}, and keeps what it shows`, async ({ page, souschef }) => {
    const shown = page.getByRole('heading', { name: 'orchard #7', exact: true });
    souschef.send('now', now({ runs: [run()] }));
    await page.goto('/');
    await expect(shown).toBeVisible();
    await expect(page.getByRole('status')).toHaveText('');

    souschef.send('status', status(of));
    await expect(page.getByRole('status')).toHaveText(says);
    await expect(shown).toBeVisible();

    souschef.send('status', status());
    await expect(page.getByRole('status')).toHaveText('');
  });
}

test('says of one cache alone that it may be out of date', async ({ page, souschef }) => {
  const caches = panel(page, 'Build caches').getByRole('listitem');
  const other = cache({ kind: 'downloads', bytes: 2 ** 30 });
  const well = ['1.0 GiB Downloads orchard no limit set', '8.7 GiB Shared state orchard no limit set'];
  souschef.send('now', now({ caches: [other, cache()] }));
  await page.goto('/');
  await expect.poll(() => lines(caches)).toEqual(well);

  souschef.send('now', now({ caches: [other, cache({ stale: true, at: at('11:32:00') })] }));
  await expect.poll(() => lines(caches)).toEqual([well[0], `${well[1]} Not read since 11:32, may be out of date`]);
  await expect(page.getByRole('status')).toHaveText('');

  souschef.send('now', now({ caches: [other, cache()] }));
  await expect.poll(() => lines(caches)).toEqual(well);
});

/** A run that started at 11:00, with a step that started at 11:41:40. */
const GOES_ON = run({
  builds: [build({ working: [{ software: 'kernel', step: 'compile', since: at('11:41:40') }] })],
});
/** What the page no longer hears of, and what it says of that run ten seconds after noon by the server's clock. */
const stands: Record<string, { lose: (souschef: Souschef) => void; says: string; step: string }> = {
  'Jenkins does not answer': {
    lose: (souschef) => {
      souschef.send('status', status({ jenkins: { ok: false, error: 'down', at: at('11:58:00') } }));
    },
    says: 'running 58 m 00 s',
    step: '16 m 20 s',
  },
  'Souschef does not answer': {
    lose: (souschef) => {
      souschef.drop();
    },
    says: 'running 1 h 00 m',
    step: '18 m 20 s',
  },
  'the run cannot be read': {
    lose: (souschef) => {
      souschef.send('now', now({ runs: [GOES_ON], unread: [{ job: GOES_ON.job, run: GOES_ON.run, error: 'down' }] }));
    },
    says: 'Cannot be read: down',
    step: '18 m 20 s',
  },
};
for (const [name, { lose, says, step }] of Object.entries(stands)) {
  test(`counts no time on that nobody has read, while ${name}`, async ({ page, souschef }) => {
    const shown = panel(page, 'orchard #7');
    await page.clock.setFixedTime(at('13:00:00'));
    souschef.send('now', now({ runs: [GOES_ON] }));
    await page.goto('/');
    await expect(shown).toBeVisible();
    souschef.send('beat', at('12:00:00'));
    await expect(shown, "by the server's clock, not the browser's").toContainText('running 1 h 00 m');

    lose(souschef);
    await expect(shown.locator('.pulse'), 'nothing moves').toHaveCSS('animation-name', 'none');
    await page.clock.setFixedTime(at('13:00:10'));

    await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 1500)));
    await expect(shown).toContainText(says);
    await expect(shown).toContainText(step);
  });
}

test('leaves the stream of a page with the page', async ({ page, souschef }) => {
  souschef.answers({
    [getGetProjectsUrl()]: [project()],
    [getGetBuildsUrl(project().project, 'apple', '0')]: { rows: [buildRow()], next: null },
  });
  souschef.send('now', now());
  await page.goto('/');
  await expect.poll(() => souschef.watching()).toEqual(['/api/live?t=status&t=now']);

  await page.getByRole('link', { name: 'Builds', exact: true }).click();
  await expect.poll(() => souschef.watching()).toEqual(['/api/live?t=status']);

  await page.goBack();
  await expect.poll(() => souschef.watching()).toEqual(['/api/live?t=status&t=now']);
});
