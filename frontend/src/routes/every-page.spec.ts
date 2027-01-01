/** What holds for every page alike: each has a row in each of these tables. */
import { getGetBuildsUrl, getGetProjectsUrl } from '../lib/boundary';
import { buildsPage } from '../../tests/support/addresses';
import { expect, type Souschef, test } from '../../tests/support/souschef';
import { standingOut } from '../../tests/support/standing-out';
import {
  at,
  build,
  buildRow,
  cache,
  holder,
  images,
  now,
  project,
  result,
  run,
  status,
  testRun,
} from '../../tests/support/views';

const ORCHARD = project();

test.beforeEach(async ({ page, souschef }) => {
  await page.clock.setFixedTime(at('12:00:00'));
  souschef.answers({ [getGetProjectsUrl()]: [ORCHARD] });
});

const ended = { startedAt: at('11:00:00'), durationMs: 54_000 };
const waiting = { state: 'waiting', startedAt: null, holder: holder() } as const;

/** Each page with something of every kind in it, and all that may stand out there, from the top down. */
const loud: Record<string, { at: string; given: (souschef: Souschef) => void; out: string[] }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      const silent = { silent: true, lastOutputAt: at('11:24:00') };
      const failed = result({ name: 'test_dries[TST034]', order: 1, outcome: 'failed', ms: 62_000, reason: 'wet' });
      const broke = result({ name: 'test_holds', order: 2, outcome: 'error', ms: 5000, reason: 'the rig is gone' });
      const builds = [
        build({ ...ended, state: 'passed' }),
        build({ part: 'apple.second', label: 'Bundle', ...ended, state: 'failed' }),
        build({ part: 'apple.third', label: 'Tools', ...ended, state: 'stopped' }),
        build({ part: 'pear.compile', machine: 'pear', ...silent }),
        build({ part: 'pear.second', machine: 'pear', ...waiting }),
      ];
      const tests = [
        testRun({
          total: 9,
          results: [
            failed,
            broke,
            result({ order: 3 }),
            result({ name: 'test_climbs', order: 4, outcome: 'skipped', ms: null }),
            result({ name: 'test_lasts', order: 5, outcome: 'running', ms: null, startedAt: at('11:50:00') }),
          ],
        }),
        testRun({ part: 'apple.host', label: 'Host tests', ...ended, state: 'failed' }),
        testRun({ part: 'apple.soak', label: 'Soak tests', startedAt: null, state: 'notrun' }),
        testRun({ part: 'apple.lint', label: 'Lint', ...ended, state: 'unknown' }),
      ];
      souschef.send(
        'status',
        status({
          jenkins: { ok: false, error: 'Jenkins answered HTTP 500', at: at('11:58:00') },
          keeping: { ok: false, error: 'the storage is full' },
        }),
      );
      souschef.send(
        'now',
        now({
          runs: [run({ builds, tests })],
          unread: [{ job: 'group/meadow', run: '3', error: 'Jenkins answered HTTP 500' }],
          queued: [{ job: 'group/orchard', why: 'Waiting for big', since: at('11:32:00') }],
          caches: [
            cache({ stale: true, at: at('11:56:00') }),
            cache({ kind: 'downloads', bytes: 2 ** 30, left: 0 }),
            cache({ project: 'meadow', bytes: null, stale: true }),
          ],
          images: images({ bytes: null, knownBytes: 2 ** 30, count: 3, sizeUnknown: 1, stale: true }),
        }),
      );
    },
    out: [
      'Jenkins has not answered since 11:58. What is shown may be out of date.',
      'Figures cannot be kept: the storage is full.',
      'Bundle 54 s',
      'Host tests 54 s',
      'silent for 34 m',
      '2 failed',
      'Dries TST034, failed, 1 m 02 s',
      'Holds, error, 5 s',
      'Key',
      'Dries TST034 1 m 02 s wet',
      'Holds 5 s the rig is gone',
      'silent for 34 m',
      'Not read since 11:56, may be out of date',
      'Not read since 11:58, may be out of date',
    ],
  },
};
for (const [name, { at: address, given, out }] of Object.entries(loud)) {
  test(`lets exactly what failed, fell silent or may be wrong stand out: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);

    await expect.poll(() => standingOut(page)).toEqual(out);
  });
}

/** What a page would say if it took a figure that is missing for one. */
const MADE_UP = /\b0\b|100 %|none failed|null|NaN|undefined|Invalid|1970/;

/** Each page with a gap wherever there can be one, and what each of its panels then says. */
const gaps: Record<string, { at: string; given: (souschef: Souschef) => void; says: Record<string, string[]> }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      const mute = result({ name: 'test_dries', outcome: 'failed' });
      const untimed = result({ order: 2, ms: null });
      const unknown = { commit: null, startedAt: null, lastOutputAt: null, waits: null };
      const builds = [
        build({ ...unknown, part: '-.compile', machine: null, steps: null }),
        build({ ...unknown, state: 'passed' }),
      ];
      const tests = [
        testRun({ ...unknown, total: null, results: null }),
        testRun({ ...unknown, part: 'apple.host', label: 'Host tests', total: null, results: [mute, untimed] }),
        testRun({ ...waiting, part: 'apple.soak', label: 'Soak tests', holder: holder({ text: '' }) }),
      ];
      souschef.send(
        'now',
        now({
          runs: [run({ commit: null, builds, tests })],
          caches: [cache({ bytes: null, stale: true })],
          images: images({ bytes: null }),
        }),
      );
    },
    says: {
      'orchard #7': ['commit not recorded', 'Build not recorded', 'Soak tests for what is not recorded'],
      'Build Unknown machine, orchard #7': ['Not recorded', 'No step reported yet'],
      'Board tests apple, orchard #7': ['Not recorded'],
      'Host tests apple, orchard #7': ['2 done', 'Dries 41 s reason not recorded', 'Boots not recorded'],
      'Build caches': ['Not read'],
      'Kept images': ['Not recorded'],
    },
  },
  'what goes on, before Jenkins and bakery have answered once': {
    at: '/',
    given: (souschef) => {
      souschef.send('status', status({ jenkins: { ok: false, error: 'Jenkins has not answered yet', at: null } }));
      souschef.send('now', now({ caches: null, images: images({ bytes: null, stale: true }) }));
    },
    says: {
      'Running and waiting': ['Not read'],
      'Build caches': ['Not read'],
      'Kept images': ['Not recorded'],
    },
  },
};
for (const [name, { at: address, given, says }] of Object.entries(gaps)) {
  test(`says what is not recorded, and makes nothing up: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);

    for (const [title, words] of Object.entries(says)) {
      const panel = page.getByRole('region', { name: title, exact: true });
      for (const text of words) await expect(panel).toContainText(text, { useInnerText: true });
    }
    await expect(page.getByRole('main')).not.toContainText(MADE_UP, { useInnerText: true });
    await expect(page.getByRole('main')).not.toContainText('Nothing is running or waiting.');
  });
}

/** Each page, what it shows once it is there, and all that it asks for besides the projects of the menu. */
const asks: Record<string, { at: string; given: (souschef: Souschef) => void; shows: string; for: string[] }> = {
  'what goes on': {
    at: '/',
    given: (souschef) => {
      souschef.send('now', now());
    },
    shows: 'Nothing is running or waiting.',
    for: ['/api/live?t=status&t=now'],
  },
  'past builds': {
    at: buildsPage(ORCHARD.project, 'apple'),
    given: (souschef) => {
      souschef.answers({ [getGetBuildsUrl(ORCHARD.project, 'apple', '0')]: { rows: [buildRow()], next: null } });
    },
    shows: 'orchard #1',
    for: ['/api/live?t=status', getGetBuildsUrl(ORCHARD.project, 'apple', '0')],
  },
};
for (const [name, { at: address, given, shows, for: wanted }] of Object.entries(asks)) {
  test(`keeps what goes on and the past apart: ${name}`, async ({ page, souschef }) => {
    given(souschef);

    await page.goto(address);
    await expect(page.getByRole('main')).toContainText(shows);
    await expect.poll(() => souschef.asked()).toContain(`GET ${getGetProjectsUrl()}`);

    const asked = new Set(souschef.asked());
    expect([...asked].sort()).toEqual([getGetProjectsUrl(), ...wanted].map((one) => `GET ${one}`).sort());
  });
}
