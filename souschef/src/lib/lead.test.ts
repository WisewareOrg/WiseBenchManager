import { describe, expect, it } from 'vitest';
import {
  benchLead,
  buildsLead,
  cachesLead,
  newestBuilds,
  newestTests,
  overviewLead,
  testRunLead,
  testsLead,
} from './lead';
import { buildItem, failedItem, sayText, snapshot, testItem } from '../../tests/support/views';
import type { AgentView } from './boundary';

const agent = (over: Partial<AgentView> = {}): AgentView => ({
  name: 'rig7',
  labels: [],
  state: 'idle',
  offlineReason: null,
  running: null,
  ...over,
});
const down = { ok: false, error: 'Jenkins is unreachable', at: 5000 };
const all = () => true;

describe('the newest finished run of each target and suite', () => {
  it('is the newest of each suite, and an older failure that was run again is not in it', () => {
    const older = failedItem(1, 3, { number: 1, startedAt: 1000 });
    const newer = testItem({ number: 2, startedAt: 2000 });

    expect(newestTests(snapshot({ tests: [older, newer] }))).toEqual([newer]);
  });

  it('tells a suite by its directory, not its label, and a repeat of a suite counts as the suite', () => {
    const older = failedItem(1, 3, { number: 1, startedAt: 1000, label: 'Old name', dir: 'unit' });
    const newer = testItem({ number: 1, startedAt: 2000, label: 'New name', dir: 'unit~2' });

    expect(newestTests(snapshot({ tests: [older, newer] }))).toEqual([newer]);
  });

  it('keeps one per board and per suite', () => {
    const a = testItem({ board: 'widget', dir: 'unit' });
    const b = testItem({ board: 'gadget', dir: 'unit' });
    const c = testItem({ board: 'widget', dir: 'soak' });

    expect(newestTests(snapshot({ tests: [a, b, c] }))).toHaveLength(3);
  });

  it('leaves out a run that is going, one that was stopped, and one whose board is not known', () => {
    const tests = [
      testItem({ state: 'running' }),
      testItem({ state: 'aborted', dir: 'b' }),
      testItem({ board: null, dir: 'c' }),
    ];

    expect(newestTests(snapshot({ tests }))).toEqual([]);
  });

  it('is the newest build of each board, the one labelled Build when there is one', () => {
    const early = buildItem({ number: 1, startedAt: 1000 });
    const late = buildItem({ number: 2, startedAt: 2000 });
    const other = buildItem({ number: 3, startedAt: 3000, label: 'Package' });

    expect(newestBuilds(snapshot({ builds: [early, late, other] }))).toEqual([late]);
  });

  it('falls back to any finished build of a board with none labelled Build, and skips unfinished boards', () => {
    const only = buildItem({ label: 'Package' });
    const running = buildItem({ board: 'gadget', state: 'running' });
    const unknown = buildItem({ board: null });

    expect(newestBuilds(snapshot({ builds: [only, running, unknown] }))).toEqual([only]);
  });

  it('counts a build not yet started as the newest', () => {
    const early = buildItem({ number: 1, startedAt: 1000 });
    const waiting = buildItem({ number: 2, startedAt: null });

    expect(newestBuilds(snapshot({ builds: [early, waiting] }))).toEqual([waiting]);
  });
});

describe('the Bench lead', () => {
  it('says that nothing is wrong, in the colour of fine, when everything passes', () => {
    const core = snapshot({ builds: [buildItem()], tests: [testItem()] });

    expect(benchLead(core)).toMatchObject({ tone: 'ok', title: 'Nothing is wrong' });
  });

  it('names a board that has built but has no finished tests', () => {
    const core = snapshot({ builds: [buildItem()] });

    const lead = benchLead(core);

    expect(lead.tone).toBe('ok');
    expect(sayText(lead.sub)).toContain('widget has no finished tests yet');
  });

  it('says nothing has finished when nothing has', () => {
    expect(benchLead(snapshot())).toMatchObject({ tone: 'off', title: 'Nothing has finished yet' });
  });

  it('puts a machine that is offline first, before a failing run', () => {
    const core = snapshot({
      agents: [agent({ state: 'offline', offlineReason: 'cable out' })],
      tests: [failedItem(1, 3)],
    });

    const lead = benchLead(core);

    expect(lead.title).toBe('2 things are wrong');
    expect(lead.lines.map((l) => l.title)).toEqual(['rig7 is offline', 'widget fails 1 of 3 unit tests']);
    expect(sayText(lead.lines.at(0)!.sub)).toContain('cable out');
  });

  it('gives an offline machine alone as the lead itself, saying when Jenkins gives no reason', () => {
    const lead = benchLead(snapshot({ agents: [agent({ state: 'offline' })] }));

    expect(lead).toMatchObject({ tone: 'fail', title: 'rig7 is offline', lines: [] });
    expect(sayText(lead.sub)).toContain('Jenkins gives no reason.');
  });

  it('counts a build that failed among the things wrong', () => {
    const lead = benchLead(snapshot({ builds: [buildItem({ state: 'failed', verdict: 'BitBake: 1 error' })] }));

    expect(lead).toMatchObject({ tone: 'fail', title: 'widget does not build' });
  });

  it('gives a single failure its own title, its failing tests as links and the rest as a count', () => {
    const failing = failedItem(8, 20, { job: 'pipe', number: 4, endedAt: 3000 });

    const lead = benchLead(snapshot({ tests: [failing] }));

    expect(lead).toMatchObject({ tone: 'fail', title: 'widget fails 8 of 20 unit tests', more: 2 });
    expect(lead.chips).toHaveLength(6);
    expect(lead.chips.at(0)).toEqual({ name: 'Test 0', tag: null, href: '/tests/pipe/4/widget/unit/t/t0' });
  });

  it('lists each of several failures on a line of its own', () => {
    const lead = benchLead(snapshot({ tests: [failedItem(1, 3), failedItem(2, 5, { board: 'gadget' })] }));

    expect(lead.title).toBe('2 things are wrong');
    expect(lead.lines.map((l) => l.title).sort()).toEqual([
      'gadget fails 2 of 5 unit tests',
      'widget fails 1 of 3 unit tests',
    ]);
    expect(lead.chips).toEqual([]);
  });

  it('says a stopped test run stopped, rather than counting its tests', () => {
    const lead = benchLead(snapshot({ tests: [failedItem(0, 0, { stoppedAt: 'Stopped at unstash' })] }));

    expect(lead.title).toBe('widget: stopped at unstash');
  });

  it('names a run that is being tested again', () => {
    const failing = failedItem(1, 3);
    const rerun = testItem({
      number: 2,
      state: 'running',
      counts: { passed: 1, failed: 0, skipped: 0, done: 1, total: 3 },
    });

    const lead = benchLead(snapshot({ tests: [failing, rerun] }));

    expect(sayText(lead.sub)).toContain('Being tested again now: 1 of 3 done, none failed so far.');
  });

  it('says how a rerun without a known total and with failures stands', () => {
    const failing = failedItem(1, 3);
    const rerun = testItem({
      number: 2,
      state: 'running',
      counts: { passed: 0, failed: 2, skipped: 0, done: 2, total: null },
    });

    const lead = benchLead(snapshot({ tests: [failing, rerun] }));

    expect(sayText(lead.sub)).toContain('2 of ? done, 2 failed so far.');
  });

  it('never counts a stopped run as wrong, or as the newest finished one', () => {
    const failing = failedItem(1, 3, { number: 1, startedAt: 1000 });
    const stopped = testItem({ number: 2, startedAt: 2000, state: 'aborted' });

    expect(benchLead(snapshot({ tests: [failing, stopped] })).title).toBe('widget fails 1 of 3 unit tests');
    expect(benchLead(snapshot({ tests: [stopped] })).title).toBe('Nothing has finished yet');
  });
});

describe('a lead when a source cannot be read', () => {
  it('is never the colour of fine: it says Jenkins is not answering, and when it last did', () => {
    const lead = benchLead(snapshot({ jenkins: down, builds: [buildItem()], tests: [testItem()] }));

    expect(lead.tone).toBe('off');
    expect(lead.title).toBe('Jenkins is not answering');
    expect(sayText(lead.sub)).toContain('The last answer came at');
  });

  it('says only that it is not answering when it never answered', () => {
    const lead = benchLead(snapshot({ jenkins: { ok: false, error: 'x', at: null }, tests: [testItem()] }));

    expect(sayText(lead.sub)).not.toContain('The last answer');
  });

  it('keeps the red of a failure that still stands', () => {
    const lead = benchLead(snapshot({ jenkins: down, tests: [failedItem(1, 3)] }));

    expect(lead.tone).toBe('fail');
  });

  it('says on the Builds and Tests pages that it cannot be known', () => {
    const core = snapshot({ jenkins: down, builds: [buildItem()], tests: [testItem()] });

    expect(buildsLead(core, null)).toMatchObject({ tone: 'off', title: 'Jenkins is not answering' });
    expect(testsLead(core, all)).toMatchObject({ tone: 'off', title: 'Jenkins is not answering' });
  });
});

describe('the Builds lead', () => {
  it('names the build that took longest when they all work', () => {
    const quick = buildItem({ board: 'widget', durationMs: 60_000, number: 1 });
    const slow = buildItem({ board: 'gadget', durationMs: 3_725_000, number: 2, verdict: 'Built, 50% from the cache' });

    const lead = buildsLead(snapshot({ builds: [quick, slow] }), null);

    expect(lead).toMatchObject({ tone: 'ok', title: 'Every target builds' });
    expect(sayText(lead.sub)).toBe('Of the newest builds, pipe #2 took longest: 1 h 2 m, built, 50% from the cache.');
  });

  it('names the target when only one is shown', () => {
    const lead = buildsLead(snapshot({ builds: [buildItem(), buildItem({ board: 'gadget' })] }), 'widget');

    expect(lead.title).toBe('widget builds');
  });

  it('says one target does not build, or how many do not', () => {
    const bad = (board: string) => buildItem({ board, state: 'failed', verdict: 'BitBake: 1 error' });

    expect(buildsLead(snapshot({ builds: [bad('widget')] }), null).title).toBe('widget does not build');
    expect(buildsLead(snapshot({ builds: [bad('widget'), bad('gadget')] }), null).title).toBe('2 targets do not build');
  });

  it('says no build has finished when none has', () => {
    expect(buildsLead(snapshot(), null)).toMatchObject({ tone: 'off', title: 'No build has finished yet' });
  });
});

describe('the Tests lead', () => {
  it('says everything passes, for one suite or for all', () => {
    const one = testsLead(snapshot({ tests: [testItem()] }), all);
    const several = testsLead(snapshot({ tests: [testItem(), testItem({ dir: 'soak' })] }), all);

    expect([one.title, sayText(one.sub)]).toEqual(['Everything passes', 'The newest run of this suite passed.']);
    expect(sayText(several.sub)).toBe('The newest run of all 2 suites passed.');
  });

  it('gives one failing suite as the lead and several as lines', () => {
    const one = testsLead(snapshot({ tests: [failedItem(1, 3)] }), all);
    const several = testsLead(snapshot({ tests: [failedItem(1, 3), failedItem(1, 3, { dir: 'soak' })] }), all);

    expect(one.title).toBe('widget fails 1 of 3 unit tests');
    expect(several).toMatchObject({ title: '2 suites fail' });
    expect(several.lines).toHaveLength(2);
  });

  it('judges only the runs the filter lets through', () => {
    const core = snapshot({ tests: [failedItem(1, 3), testItem({ board: 'gadget' })] });

    expect(testsLead(core, (t) => t.board === 'gadget').title).toBe('Everything passes');
  });

  it('says no run has finished when none has', () => {
    expect(testsLead(snapshot(), all)).toMatchObject({ tone: 'off', title: 'No test run has finished yet' });
  });
});

describe('the lead of a test run', () => {
  it('says how many failed and which, naming at most six', () => {
    const lead = testRunLead(failedItem(7, 30));

    expect(lead).toMatchObject({ tone: 'fail', title: '7 of 30 unit tests failed', more: 1 });
    expect(lead?.chips).toHaveLength(6);
  });

  it('says where a run stopped that never reached its tests', () => {
    expect(testRunLead(failedItem(0, 0, { stoppedAt: 'Stopped at unstash' }))).toMatchObject({
      tone: 'fail',
      title: 'Stopped at unstash',
    });
  });

  it('says a stopped run stopped, with how far it got, and a total it does not know as a question mark', () => {
    const run = testItem({ state: 'aborted', counts: { passed: 1, failed: 0, skipped: 0, done: 1, total: null } });

    expect(testRunLead(run)).toMatchObject({ tone: 'off', title: 'Stopped, 1 of ? done' });
    expect(testRunLead({ ...run, counts: { ...run.counts, total: 4 } })?.title).toBe('Stopped, 1 of 4 done');
  });

  it('is none for a run that is going or passed', () => {
    expect(testRunLead(testItem({ state: 'running' }))).toBeNull();
    expect(testRunLead(testItem())).toBeNull();
  });
});

describe('the lead of a build', () => {
  const facts = (over: Partial<{ compiled: number; earlierCompiled: number[]; inBitbake: string }> = {}) => ({
    compiled: 0,
    earlierCompiled: [],
    inBitbake: '12 m 03 s',
    ...over,
  });
  const text = (say: ReadonlyArray<string | { text: string }>) =>
    say.map((s) => (typeof s === 'string' ? s : s.text)).join('');

  it('says nothing had to be compiled, with the time in BitBake on the right', () => {
    expect(overviewLead(buildItem(), [], facts())).toMatchObject({
      tone: 'ok',
      title: 'Nothing had to be compiled',
      right: { figure: '12 m 03 s', words: 'in BitBake' },
    });
  });

  it('says its image fails tests, which, how many recipes it compiled, and counts the failures beyond six', () => {
    const lead = overviewLead(
      buildItem(),
      [failedItem(8, 20), failedItem(1, 4, { label: 'Soak tests' })],
      facts({ compiled: 1 }),
    );

    expect(lead.tone).toBe('fail');
    expect(lead.title).toBe('Its image fails 8 of 20 unit tests and 1 of 4 soak tests');
    expect(text(lead.sub)).toBe('The build itself worked. 1 recipe compiled.');
    expect([lead.chips.length, lead.more]).toEqual([6, 3]);
  });

  it('does not blame the image for a test run that stopped before its tests', () => {
    const lead = overviewLead(buildItem(), [failedItem(0, 0, { stoppedAt: 'Stopped at unstash' })], facts());

    expect(lead.title).toBe('Nothing had to be compiled');
  });

  it('says how many recipes had to be compiled, and nothing of usual when it is not far more', () => {
    const lead = overviewLead(buildItem(), [], facts({ compiled: 12, earlierCompiled: [10, 8, 9] }));

    expect(lead).toMatchObject({ tone: 'work', title: '12 recipes had to be compiled', sub: [] });
  });

  it('says far more than usual: over ten, over three times the median of at least two earlier builds', () => {
    const lead = overviewLead(buildItem(), [], facts({ compiled: 40, earlierCompiled: [3, 5, 4] }));

    expect(text(lead.sub)).toBe('Far more than usual: the 3 builds before it compiled 3, 5 and 4.');
  });

  it.each([
    ['ten or fewer', 10, [1, 1]],
    ['exactly three times the median', 12, [4, 4]],
  ])('does not call %s recipes far more than usual', (_name, compiled, earlierCompiled) => {
    const lead = overviewLead(buildItem(), [], facts({ compiled, earlierCompiled }));

    expect(text(lead.sub)).toBe('');
  });

  it('says that no usual can be told when fewer than two earlier builds are held, and claims nothing', () => {
    const none = overviewLead(buildItem(), [], facts({ compiled: 40 }));
    const one = overviewLead(buildItem(), [], facts({ compiled: 40, earlierCompiled: [2] }));
    const unnamed = overviewLead(buildItem({ board: null }), [], facts({ compiled: 40 }));

    expect(text(none.sub)).toBe('No earlier build is held for widget, so there is no usual to compare with.');
    expect(text(one.sub)).toBe('Only one earlier build is held for widget, so there is no usual to compare with.');
    expect(text(unnamed.sub)).toContain('held for this target');
    expect(none.title).toBe('40 recipes had to be compiled');
  });
});

describe('the Caches lead', () => {
  const cached = (board: string, hitRate: number, missed: number, number = 1) =>
    buildItem({ board, number, cache: { hitRate, wanted: 100, reused: 100 - missed, missed, push: null } });

  it('names the build that missed most when one found less than nine tenths', () => {
    const core = snapshot({ builds: [cached('widget', 0.97, 3), cached('gadget', 0.6, 40, 2)] });

    const lead = cachesLead(core, core.bakery);

    expect(lead).toMatchObject({
      tone: 'work',
      title: '40 objects had to be built for gadget',
      right: { figure: '40.0%', words: 'missing' },
    });
    expect(sayText(lead.sub)).toBe(
      'The cache had only 60.0% of what pipe #2 wanted. The other builds found 97.0% or more.',
    );
  });

  it('names the only build alone when there is just one', () => {
    const core = snapshot({ builds: [cached('widget', 0.5, 50)] });

    expect(sayText(cachesLead(core, core.bakery).sub)).not.toContain('other builds');
  });

  it('is fine at exactly nine tenths and says the lowest share found', () => {
    const core = snapshot({ builds: [cached('widget', 0.9, 10), cached('gadget', 0.95, 5, 2)] });

    expect(cachesLead(core, core.bakery)).toMatchObject({
      tone: 'ok',
      title: 'The newest builds found 90.0% or more in the cache',
    });
  });

  it('says no build has reported its cache use when none has', () => {
    const core = snapshot({ builds: [buildItem()] });

    expect(cachesLead(core, core.bakery)).toMatchObject({
      tone: 'off',
      title: 'No build has reported its cache use yet',
    });
  });

  it('is never fine when bakery is not set up, not answering, or both it and Jenkins are not', () => {
    const core = snapshot({ builds: [cached('widget', 0.95, 5)] });

    expect(cachesLead(core, null)).toMatchObject({ tone: 'off', title: 'Bakery is not set up' });
    expect(cachesLead(core, down)).toMatchObject({ tone: 'off', title: 'Bakery is not answering' });
    expect(cachesLead({ ...core, jenkins: down }, down).title).toMatch(/Jenkins.*Bakery/);
    expect(cachesLead({ ...core, jenkins: down }, null).title).toContain('Bakery');
  });

  it('keeps the work colour of a low hit rate though bakery cannot be read', () => {
    const core = snapshot({ builds: [cached('widget', 0.5, 50)] });

    expect(cachesLead(core, null).tone).toBe('work');
  });
});

describe('runs whose times or totals are not known', () => {
  it('takes a test run with no start time as the newest of its suite, in either order', () => {
    const waiting = failedItem(1, 3, { number: 2, startedAt: null });
    const older = testItem({ number: 1, startedAt: 1000 });

    expect(newestTests(snapshot({ tests: [waiting, older] }))).toEqual([waiting]);
    expect(newestTests(snapshot({ tests: [older, waiting] }))).toEqual([waiting]);
  });

  it('says just now for a suite that has no end time on the Tests page too', () => {
    const lead = testsLead(snapshot({ tests: [failedItem(1, 3, { endedAt: null })] }), all);

    expect(sayText(lead.sub)).toContain('ended just now.');
  });

  const text = (say: ReadonlyArray<string | { text: string }>) =>
    say.map((s) => (typeof s === 'string' ? s : s.text)).join('');

  it('takes a build not yet started as the newest of its board, and keeps one of several', () => {
    const early = buildItem({ number: 1, startedAt: 1000 });
    const waiting = buildItem({ number: 2, startedAt: null });
    const alsoWaiting = buildItem({ number: 3, startedAt: null });

    expect(newestBuilds(snapshot({ builds: [early, waiting] }))).toEqual([waiting]);
    expect(newestBuilds(snapshot({ builds: [waiting, alsoWaiting] }))).toHaveLength(1);
  });

  it('says just now for a run that has no end time', () => {
    const lead = benchLead(snapshot({ tests: [failedItem(1, 3, { endedAt: null })] }));

    expect(text(lead.sub)).toContain('ended just now.');
  });

  it('counts the tests done when pytest planned none', () => {
    const run = failedItem(2, 5, { counts: { passed: 3, failed: 2, skipped: 0, done: 5, total: null } });

    expect(testRunLead(run)?.title).toBe('2 of 5 unit tests failed');
    expect(benchLead(snapshot({ tests: [run] })).title).toBe('widget fails 2 of 5 unit tests');
  });

  it('times a build that never ended as zero', () => {
    const lead = buildsLead(
      snapshot({ builds: [buildItem({ durationMs: null }), buildItem({ board: 'gadget', durationMs: null })] }),
      null,
    );

    expect(lead.title).toBe('Every target builds');
  });

  it('names an unfinished-end build failure without a time', () => {
    const lead = benchLead(snapshot({ builds: [buildItem({ state: 'failed', endedAt: null })] }));

    expect(text(lead.sub)).toMatch(/, pipe #1\.$/);
  });
});
