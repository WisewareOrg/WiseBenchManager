import { describe, expect, it } from 'vitest';
import { boardOf, derive } from './entities';
import { bakeStep, lane, pytestStep, stage, step, view } from '../../tests/support/views';
import type { BuildView, PlanStep } from './types';

const SESSION = '= test session starts =';

describe('the board an address names', () => {
  it('is none for the word the pages use when the board cannot be told', () => {
    expect(boardOf('unknown')).toBeNull();
    expect(boardOf('board-a')).toBe('board-a');
  });
});

describe('the build verdict', () => {
  const verdictOf = (steps = [bakeStep({})], stageOver = {}, viewOver: Partial<BuildView> = {}) =>
    derive(view([stage({ steps, ...stageOver })], viewOver)).builds.at(0)!.verdict;

  it('says it waits for a machine when the stage has neither an agent nor a step', () => {
    expect(verdictOf([], { agent: null, state: 'running' })).toBe('Waiting for the machine');
  });

  it('says it is getting ready when the stage has a machine but no BitBake step yet', () => {
    expect(verdictOf([step({ state: 'running' })], { state: 'running' })).toBe('Getting ready to build');
  });

  it('says where a stage stopped that never reached BitBake, with or without a step', () => {
    const failed = step({ command: 'checkout', state: 'failed' });

    expect(verdictOf([failed], { state: 'failed' })).toBe('Stopped at checkout');
    expect(verdictOf([], { state: 'failed' })).toBe('Stopped before its first step');
    expect(verdictOf([step({ command: 'unstash', state: 'passed' })], { state: 'aborted' })).toBe('Stopped at unstash');
  });

  it('gives the percentage of tasks done while BitBake runs them', () => {
    const running = bakeStep({ phase: 'running tasks', tasks: { done: 5, total: 10 } }, { state: 'running' });

    expect(verdictOf([running], { state: 'running' })).toBe('Building, 50% of tasks done');
  });

  it('says it restores from the cache while only setscene tasks are counted', () => {
    const running = bakeStep({ phase: 'setscene', setscene: { done: 1, total: 4 } }, { state: 'running' });

    expect(verdictOf([running], { state: 'running' })).toBe('Restoring from the cache');
  });

  it('names the phase before any task is counted', () => {
    const running = bakeStep({ phase: 'parsing recipes' }, { state: 'running' });

    expect(verdictOf([running], { state: 'running' })).toBe('BitBake is parsing recipes');
  });

  it('counts the tasks that failed, or the errors when no task is named', () => {
    const tasks = bakeStep({ failedTasks: ['a:do_x', 'b:do_y'] }, { state: 'failed' });
    const errors = bakeStep({ errorCount: 1 }, { state: 'failed' });

    expect(verdictOf([tasks])).toBe('BitBake: 2 tasks failed');
    expect(verdictOf([errors])).toBe('BitBake: 1 error');
  });

  it('says where an aborted build was stopped', () => {
    const aborted = bakeStep({}, { state: 'aborted', command: 'just build' });

    expect(verdictOf([aborted])).toBe('Stopped at just build');
  });

  it('says how much came from the cache when the lane knows', () => {
    const cache = { hitRate: 0.5, wanted: 2, reused: 1, missed: 1, push: null };

    expect(verdictOf([bakeStep({})], {}, { lanes: [lane({ cache })] })).toBe('Built, 50% from the cache');
    expect(verdictOf([bakeStep({})])).toBe('Built');
  });
});

describe('a build in its lane', () => {
  it('ends with its last work, which may be a cache push after BitBake', () => {
    const bake = bakeStep({}, { id: 1, lastAt: 5000 });
    const push = step({ id: 2, lastAt: 7000, cachePush: { scanned: 1, uploaded: 1, present: 0, failed: 0 } });

    const build = derive(view([stage({ steps: [bake, push], startedAt: 1000, waitedMs: 0 })])).builds.at(0)!;

    expect(build).toMatchObject({ endedAt: 7000, durationMs: 6000, stepIds: [1, 2] });
  });

  it('starts when the machine was got, after a wait', () => {
    const build = derive(
      view([stage({ steps: [bakeStep({})], startedAt: 0, firstStepAt: 30_000, waitedMs: 30_000 })]),
    ).builds.at(0)!;

    expect(build.startedAt).toBe(30_000);
  });

  it('has no end while it runs and no progress before tasks are counted', () => {
    const running = bakeStep({ phase: 'parsing recipes' }, { state: 'running' });

    const build = derive(view([stage({ state: 'running', steps: [running] })])).builds.at(0)!;

    expect(build).toMatchObject({ endedAt: null, durationMs: null, progress: null, tasks: null });
  });

  it('reports the tasks, their progress and how many run at once', () => {
    const running = bakeStep(
      {
        phase: 'running tasks',
        tasks: { done: 1, total: 4 },
        running: [{ recipe: 'r', task: 't', since: null }],
      },
      { state: 'running' },
    );

    const build = derive(view([stage({ state: 'running', steps: [running] })])).builds.at(0)!;

    expect(build).toMatchObject({ progress: 25, tasks: { done: 1, total: 4, running: 1 } });
  });
});

describe('the test run verdict', () => {
  const run = (texts: string[], over = {}) =>
    derive(view([stage({ steps: [pytestStep('pytest tests/host_suite -v', texts, over)] })])).tests.at(0)!;

  it('counts what is done of what is expected while it runs, and the failures so far', () => {
    const t = run([SESSION, 'collected 3 items', 'a.py::t1 FAILED', 'a.py::t2'], { state: 'running' });

    expect(t.verdict).toBe('Host suite tests, 1 of 3 done, 1 failed');
    expect(t.current).toMatchObject({ name: 'T2' });
    expect(t.progress).toBeCloseTo(33.3, 0);
  });

  it('puts a question mark where the total is not known', () => {
    const t = run([SESSION, 'a.py::t1'], { state: 'running' });

    expect(t.verdict).toBe('Host suite tests, 0 of ? done');
    expect(t.progress).toBeNull();
  });

  it('says it stopped, with what was done', () => {
    const t = run([SESSION, 'collected 3 items', 'a.py::t1 PASSED'], { state: 'aborted' });

    expect(t.verdict).toBe('Host suite tests stopped, 1 of 3 done');
  });

  it('says how many of the tests failed, by the final banner', () => {
    const t = run(
      [
        SESSION,
        'collected 3 items',
        'a.py::t1 FAILED',
        'a.py::t2 PASSED',
        'a.py::t3 ERROR',
        '= 1 failed, 1 error, 1 passed in 2s =',
      ],
      {
        state: 'failed',
      },
    );

    expect(t.verdict).toBe('2 of 3 host suite tests failed');
    expect(t.counts).toMatchObject({ passed: 1, failed: 2, done: 3, total: 3 });
  });

  it('counts the listed tests when the run has no banner, and the done ones when it has no total', () => {
    const t = run([SESSION, 'a.py::t1 FAILED', 'a.py::t2 SKIPPED (no board)'], { state: 'failed' });

    expect(t.verdict).toBe('1 of 2 host suite tests failed');
    expect(t.counts).toEqual({ passed: 0, failed: 1, skipped: 1, done: 2, total: null });
  });

  it('counts the skipped ones from the banner', () => {
    const t = run(
      [SESSION, 'collected 2 items', 'a.py::t1 PASSED', 'a.py::t2 SKIPPED', '= 1 passed, 1 skipped in 1s ='],
      {
        state: 'passed',
      },
    );

    expect(t.verdict).toBe('1 test passed');
    expect(t.counts).toMatchObject({ skipped: 1, passed: 1, total: 2 });
  });

  it('takes the end of the banner as the total of a run that selected nothing', () => {
    const t = run([SESSION, '= 2 passed in 1s ='], { state: 'passed' });

    expect(t.counts).toMatchObject({ passed: 2, done: 0, total: 0 });
  });

  it('names at most five of the failing tests', () => {
    const rows = Array.from({ length: 7 }, (_, i) => `a.py::t${String(i)} FAILED`);

    const t = run([SESSION, ...rows, '= 7 failed in 1s ='], { state: 'failed' });

    expect(t.failing.map((f) => f.id)).toEqual(['a.py::t0', 'a.py::t1', 'a.py::t2', 'a.py::t3', 'a.py::t4']);
  });

  it('names the failures a run printed without test names', () => {
    const t = run([SESSION, 'a.py F', '= FAILURES =', '___ mod.test_a_b[TST9] ___', 'E   boom', '= 1 failed in 1s ='], {
      state: 'failed',
    });

    expect(t.failing).toEqual([{ id: 'mod.test_a_b[TST9]', name: 'A b', tag: 'TST9' }]);
  });
});

describe('the directory of a test run', () => {
  const dirOf = (command: string) =>
    derive(view([stage({ steps: [pytestStep(command, [SESSION, '= 1 passed in 1s ='])] })])).tests.at(0)!.dir;

  it('is the last part of the directory pytest was pointed at, without a trailing slash', () => {
    expect(dirOf('ssh b -- pytest -v tests/board_suite/')).toBe('board_suite');
  });

  it('is tests when pytest was pointed at nothing, or the command does not say pytest', () => {
    expect(dirOf('pytest')).toBe('tests');
    expect(dirOf('pytest -v -x')).toBe('tests');
    expect(dirOf('./run-checks')).toBe('tests');
  });
});

describe('a test run in its stage', () => {
  it('waits for the machine only when it is the first work of the stage', () => {
    const only = stage({ waitedMs: 30_000, firstStepAt: 31_000, steps: [pytestStep('pytest tests/a', [SESSION])] });
    const after = stage({
      waitedMs: 30_000,
      steps: [bakeStep({}), pytestStep('pytest tests/a', [SESSION], { id: 2 })],
    });

    expect(derive(view([only])).tests.at(0)!.waitedMs).toBe(30_000);
    expect(derive(view([after])).tests.at(0)!.waitedMs).toBe(0);
  });

  it('has a duration only when it both began and ended', () => {
    const done = pytestStep('pytest tests/a', [SESSION], { startedAt: 1000, endedAt: 4000 });
    const open = pytestStep('pytest tests/b', [SESSION], { id: 2, startedAt: 1000, endedAt: null });

    const d = derive(view([stage({ steps: [done, open] })]));

    expect(d.tests.map((t) => t.durationMs)).toEqual([3000, null]);
  });
});

describe('a stage that held neither BitBake nor pytest', () => {
  const planned = (kind: PlanStep['kind']) => ({
    lanes: [{ lane: 'a', steps: [{ id: 's', kind, label: 'Step', runsOn: null, after: [] }] }],
  });

  it('is a build when the plan says its next step is one, or when it is the first of its lane', () => {
    const build = derive(view([stage({ steps: [step()] })], { plan: planned('build') }));
    const first = derive(view([stage({ steps: [step()] })]));

    expect(build.builds).toHaveLength(1);
    expect(first.builds).toHaveLength(1);
  });

  it('is a test run when the plan says so, named for its stage and slugged for its address', () => {
    const t = derive(
      view([stage({ name: 'Board (a)', steps: [step({ command: 'unstash', state: 'running' })], state: 'running' })], {
        plan: planned('test'),
      }),
    ).tests.at(0)!;

    expect(t).toMatchObject({
      label: 'Step',
      dir: 'board_a',
      stepId: null,
      state: 'running',
      stoppedAt: null,
      verdict: 'Getting ready: unstash',
    });
  });

  it('says only that it is getting ready when it has no step, and slugs an unnameable stage as stage', () => {
    const t = derive(view([stage({ name: '!!!', steps: [], state: 'running' })], { plan: planned('test') })).tests.at(
      0,
    )!;

    expect(t).toMatchObject({ dir: 'stage', verdict: 'Getting ready' });
  });

  it('is a failed test run when it stopped, whatever it ended as but running or aborted', () => {
    const states = ['aborted', 'failed', 'passed'] as const;

    const got = states.map(
      (s) => derive(view([stage({ state: s, steps: [] })], { plan: planned('test') })).tests.at(0)!.state,
    );

    expect(got).toEqual(['aborted', 'failed', 'failed']);
  });

  it('is a test run when it is not its lane first and the plan names no step', () => {
    const first = stage({ id: 1, steps: [bakeStep({})] });
    const second = stage({ id: 2, name: 'board (a)', steps: [step({ id: 9 })] });

    const d = derive(view([first, second]));

    expect(d.builds).toHaveLength(1);
    expect(d.tests.map((t) => t.stepId)).toEqual([null]);
  });

  it('adds nothing while a later stage still waits for its machine', () => {
    const first = stage({ id: 1, steps: [bakeStep({})] });
    const waiting = stage({ id: 2, agent: null, state: 'running', steps: [] });

    const d = derive(view([first, waiting]));

    expect(d.tests).toEqual([]);
    expect(d.builds).toHaveLength(1);
  });
});

describe('naming and linking the items of a run', () => {
  const steps = (...kinds: Array<'build' | 'test'>) => ({
    lanes: [
      {
        lane: 'a',
        steps: kinds.map((kind, i) => ({
          id: `s${String(i)}`,
          kind,
          label: `Part ${String(i)}`,
          runsOn: 'x',
          after: [],
        })),
      },
    ],
  });

  it('puts an item the plan did not declare after the declared ones', () => {
    const t = (id: number, dir: string) => pytestStep(`pytest tests/${dir}`, [SESSION], { id, startedAt: id });
    const d = derive(view([stage({ steps: [bakeStep({}), t(2, 'x'), t(3, 'y')] })], { plan: steps('build', 'test') }));

    expect(d.tests.map((x) => [x.label, x.order])).toEqual([
      ['Part 1', 1],
      ['Y tests', 102],
    ]);
  });

  it('links a test run to the build of its board and lists the other items of the run as siblings', () => {
    const a = stage({ id: 1, lane: 'a', steps: [bakeStep({})] });
    const t = stage({ id: 2, lane: 'a', steps: [pytestStep('pytest tests/host', [SESSION], { id: 5 })] });
    const b = stage({ id: 3, lane: 'b', steps: [bakeStep({}, { id: 6 })] });
    const u = stage({ id: 4, lane: 'c', steps: [pytestStep('pytest tests/lone', [SESSION], { id: 7 })] });

    const d = derive(view([a, t, b, u]));

    expect(d.tests.map((x) => x.build)).toEqual(['j#1:a', null]);
    expect(d.builds.find((x) => x.board === 'a')).toMatchObject({ tests: ['host'] });
    expect(d.builds.find((x) => x.board === 'a')?.siblings).toEqual([
      { kind: 'build', key: 'b', board: 'b' },
      { kind: 'test', key: 'c/lone', board: 'c' },
    ]);
  });

  it('addresses an item whose board cannot be told as unknown', () => {
    const d = derive(
      view([
        stage({ id: 1, lane: 'a', steps: [bakeStep({})] }),
        stage({ id: 2, lane: null, steps: [bakeStep({}, { id: 8 })] }),
      ]),
    );

    expect(d.builds.find((x) => x.board === 'a')?.siblings).toEqual([{ kind: 'build', key: 'unknown', board: null }]);
  });
});

describe('what is still to come', () => {
  const plan = (steps: PlanStep[]) => ({ lanes: [{ lane: 'a', steps }] });
  const declared = (id: string, label: string, over: Partial<PlanStep> = {}): PlanStep => ({
    id,
    kind: 'test',
    label,
    runsOn: null,
    after: [],
    ...over,
  });

  it('waits for every declared step a part follows that has not ended, naming them in order', () => {
    const p = plan([
      declared('build', 'Build', { kind: 'build' }),
      declared('host', 'Host tests', { after: ['build'] }),
      declared('board', 'Board tests', { after: ['build', 'host', 'ghost', 'board'] }),
    ]);

    const d = derive(
      view([stage({ state: 'running', steps: [bakeStep({}, { state: 'running' })] })], { state: 'running', plan: p }),
    );

    expect(d.coming.map((c) => [c.step, c.reason, c.holder])).toEqual([
      ['host', 'Waits for its build', { kind: 'after', text: 'after the build' }],
      ['board', 'Waits for its build and host tests', { kind: 'after', text: 'after the host tests' }],
    ]);
  });

  it('waits for its turn when it follows nothing, or for a machine when the plan names the label', () => {
    const p = plan([declared('a1', 'First', { runsOn: 'rig' }), declared('a2', 'Second')]);

    const d = derive(view([], { state: 'running', plan: p }));

    expect(d.coming.map((c) => [c.reason, c.holder.kind])).toEqual([
      ['Waits for a machine labelled rig', 'turn'],
      ['Waits for its turn', 'turn'],
    ]);
  });
});

describe('items with times unknown', () => {
  const declared = (kind: 'build' | 'test', label: string): PlanStep => ({
    id: label,
    kind,
    label,
    runsOn: null,
    after: [],
  });

  it('says stopped with a question mark for the total when the run counted none', () => {
    const t = derive(
      view([stage({ steps: [pytestStep('pytest tests/host_suite', [SESSION, 'a.py::t1'], { state: 'aborted' })] })]),
    ).tests.at(0)!;

    expect(t.verdict).toBe('Host suite tests stopped, 0 of ? done');
  });

  it('ends a build at the stage end when its steps wrote no time', () => {
    const build = derive(
      view([stage({ startedAt: 1000, endedAt: 6000, steps: [bakeStep({}, { lastAt: null })] })]),
    ).builds.at(0)!;

    expect(build).toMatchObject({ endedAt: 6000, durationMs: 5000 });
  });

  it('gives a stopped test run no duration without an end or a start', () => {
    const plan = { lanes: [{ lane: 'a', steps: [declared('test', 'T')] }] };
    const noEnd = derive(view([stage({ endedAt: null, steps: [] })], { plan })).tests.at(0)!;
    const noStart = derive(view([stage({ startedAt: null, endedAt: 5000, steps: [] })], { plan })).tests.at(0)!;

    expect([noEnd.durationMs, noStart.durationMs]).toEqual([null, null]);
  });

  it('orders the items of a lane by their stage when none has a start time', () => {
    const plan = { lanes: [{ lane: 'a', steps: [declared('test', 'First'), declared('test', 'Second')] }] };
    const t = (id: number) => pytestStep(`pytest tests/s${String(id)}`, [SESSION], { id, startedAt: null });

    const d = derive(
      view([stage({ id: 2, startedAt: null, steps: [t(5)] }), stage({ id: 1, startedAt: null, steps: [t(4)] })], {
        plan,
      }),
    );

    expect(d.tests.map((x) => [x.stageId, x.label])).toEqual([
      [2, 'Second'],
      [1, 'First'],
    ]);
  });

  it('lists a test run of an unknown board as a sibling of a build', () => {
    const d = derive(
      view([
        stage({ id: 1, lane: 'a', steps: [bakeStep({})] }),
        stage({ id: 2, lane: null, steps: [pytestStep('pytest tests/lone', [SESSION], { id: 7 })] }),
      ]),
    );

    expect(d.builds.at(0)!.siblings).toEqual([{ kind: 'test', key: 'unknown/lone', board: null }]);
  });

  it('times a stopped test run from its start to its end', () => {
    const plan = { lanes: [{ lane: 'a', steps: [declared('test', 'T')] }] };

    const t = derive(view([stage({ startedAt: 1000, endedAt: 5000, steps: [] })], { plan })).tests.at(0)!;

    expect(t.durationMs).toBe(4000);
  });

  it('ends a build that wrote no time at the stage end, however many steps it has', () => {
    const push = step({ id: 2, lastAt: null, cachePush: { scanned: 1, uploaded: 1, present: 0, failed: 0 } });

    const build = derive(
      view([stage({ startedAt: 1000, endedAt: 6000, steps: [bakeStep({}, { lastAt: null }), push] })]),
    ).builds.at(0)!;

    expect(build.endedAt).toBe(6000);
  });
});
