import { describe, expect, it } from 'vitest';
import { Analyser, applyJunit, type JunitReport } from './analyse';
import { ConsoleModel } from './parse/console';
import type { LogEvent } from './parse/html';
import { derive } from './entities';
import { parsePytest } from './parse/pytest';
import type { BitbakeProgress } from './parse/bitbake';
import type { BuildView, StageView, StepView } from './types';

const progress = (over: Partial<BitbakeProgress>): BitbakeProgress => ({
  phase: 'starting',
  machine: null,
  parse: null,
  sstate: null,
  setscene: null,
  tasks: null,
  summary: null,
  running: [],
  failedTasks: [],
  warnings: [],
  errors: [],
  warningCount: 0,
  errorCount: 0,
  cachePush: null,
  ...over,
});
const step = (over: Partial<StepView>): StepView => ({
  id: 1,
  tool: 'sh',
  command: 'x',
  kind: 'other',
  lineCount: 1,
  startedAt: 1000,
  endedAt: 2000,
  lastAt: 2000,
  state: 'passed',
  bitbake: null,
  pytest: null,
  tail: [],
  cachePush: null,
  ...over,
});
const stage = (over: Partial<StageView>): StageView => ({
  id: 1,
  name: 'image (a)',
  lane: 'a',
  agent: 'builder',
  commit: null,
  commitMessage: null,
  state: 'passed',
  startedAt: 0,
  firstStepAt: 1000,
  waitedMs: 0,
  endedAt: 9000,
  durationMs: 9000,
  steps: [],
  ...over,
});
const view = (stages: StageView[]): BuildView => ({
  job: 'j',
  number: 1,
  state: 'failed',
  startedAt: 0,
  durationMs: 1,
  estimatedMs: null,
  cause: null,
  params: {},
  commit: 'abc',
  commitMessage: 'm',
  lanes: [],
  stages,
  artifacts: [],
  junit: null,
  warnings: 0,
  errors: 0,
  failureLines: [],
  plan: null,
});

describe('builds and test runs from a Jenkins run', () => {
  it('keeps a build passed when only its host tests failed, and gives the board stage that never started no row', () => {
    const run = parsePytest([
      { t: 1, text: '= test session starts =' },
      { t: 1, text: 'collected 1 items' },
      { t: 1, text: 't.py::a FAILED [100%]' },
      { t: 2, text: '= 1 failed in 1s =' },
    ]);
    const bake = step({
      id: 2,
      kind: 'bitbake',
      command: 'just build',
      bitbake: progress({ phase: 'finished', summary: { attempted: 2, notRerun: 1, failed: 0 } }),
    });
    const tests = step({
      id: 3,
      kind: 'pytest',
      command: 'mise exec -- uv run --locked pytest tests/host_suite -v',
      state: 'failed',
      pytest: run,
    });
    const d = derive(
      view([stage({ steps: [bake, tests] }), stage({ id: 9, name: 'board (a)', agent: null, state: 'notreached' })]),
    );
    expect(d.builds.map((b) => [b.board, b.state])).toEqual([['a', 'passed']]);
    expect(d.tests.map((t) => [t.label, t.dir, t.state])).toEqual([['Host suite tests', 'host_suite', 'failed']]);
    expect(d.tests.at(0)!.build).toBe('j#1:a');
  });

  it('a board stage stopped before pytest is a failed test run; one stopped before BitBake is a failed build', () => {
    const d = derive(
      view([
        stage({ id: 1, state: 'failed', steps: [step({ id: 5, command: 'checkout', state: 'failed' })] }),
        stage({
          id: 2,
          name: 'board (a)',
          agent: 'bench',
          state: 'failed',
          steps: [step({ id: 6, tool: 'unstash', command: 'unstash', state: 'failed' })],
        }),
      ]),
    );
    expect(d.builds[0]).toMatchObject({ state: 'failed', stoppedAt: 'Stopped at checkout' });
    expect(d.tests[0]).toMatchObject({
      label: 'Board',
      state: 'failed',
      stoppedAt: 'Stopped at unstash',
      stepId: null,
    });
  });

  it('numbers a suite that runs twice in one run', () => {
    const t = (id: number) =>
      step({
        id,
        kind: 'pytest',
        command: 'pytest tests/target_suite -v',
        pytest: parsePytest([
          { t: 1, text: '= test session starts =' },
          { t: 1, text: '= 1 passed in 1s =' },
        ]),
      });
    const d = derive(view([stage({ agent: 'bench', steps: [t(1), t(2)] })]));
    expect(d.tests.map((x) => x.dir)).toEqual(['target_suite', 'target_suite~2']);
  });
});

describe('a suite that printed no test names', () => {
  it('gets its tests, results and times from the test report', () => {
    const p = parsePytest([
      { t: 1, text: '= test session starts =' },
      { t: 1, text: 'collected 2 items' },
      { t: 1, text: 'tests/host_suite/test_a.py .F  [100%]' },
      { t: 2, text: '= 1 failed, 1 passed in 3s =' },
    ]);
    const report: JunitReport = {
      suites: [
        {
          cases: [
            {
              className: 'tests.host_suite.test_a.TestA',
              name: 'test_ok',
              status: 'PASSED',
              duration: 1.5,
              errorDetails: null,
              errorStackTrace: null,
              stdout: null,
              stderr: null,
            },
            {
              className: 'tests.host_suite.test_a.TestA',
              name: 'test_bad[x]',
              status: 'FAILED',
              duration: 0.2,
              errorDetails: 'AssertionError: no\nmore',
              errorStackTrace: null,
              stdout: null,
              stderr: null,
            },
          ],
        },
      ],
    };
    const mapped = applyJunit(step({ kind: 'pytest', pytest: p }), report).pytest!;
    expect(mapped.tests.map((t) => [t.id, t.outcome, t.ms])).toEqual([
      ['tests/host_suite/test_a.py::TestA::test_ok', 'passed', 1500],
      ['tests/host_suite/test_a.py::TestA::test_bad[x]', 'failed', 200],
    ]);
    expect(mapped.tests.at(1)!.message).toBe('AssertionError: no');
    expect(mapped.files).toEqual([]);
  });
});

describe('a finished suite takes its list from the test report', () => {
  it('restores a test the console lost, keeps the output of those it saw, and puts the lost one first', () => {
    const p = parsePytest([
      { t: 1, text: '= test session starts =' },
      { t: 1, text: 'collected 2 items' },
      { t: 1, text: 'tests/s/test_a.py::TestA::test_two PASSED [ 100%]' },
      { t: 2, text: '= 2 passed in 1s =' },
    ]);
    p.tests.at(0)!.output = ['printed'];
    p.tests.at(0)!.ms = 50;
    const report: JunitReport = {
      suites: [
        {
          cases: ['test_one', 'test_two'].map((name) => ({
            className: 'tests.s.test_a.TestA',
            name,
            status: 'PASSED',
            duration: 1,
            errorDetails: null,
            errorStackTrace: null,
            stdout: null,
            stderr: null,
          })),
        },
      ],
    };
    const mapped = applyJunit(step({ kind: 'pytest', pytest: p }), report).pytest!;
    expect(mapped.tests.map((t) => t.id.split('::').at(-1))).toEqual(['test_one', 'test_two']);
    expect(mapped.tests.at(1)!.output).toEqual(['printed']);
    expect(mapped.tests.map((t) => t.ms)).toEqual([1000, 1000]);
    expect(mapped.summary?.counts).toEqual({ passed: 2 });
  });
});

describe('one test report holding the same tests once per parallel branch', () => {
  it('lists each test once', () => {
    const p = parsePytest([
      { t: 1, text: '= test session starts =' },
      { t: 1, text: 'collected 1 item' },
      { t: 1, text: 'tests/s/test_a.py::TestA::test_one PASSED [ 100%]' },
      { t: 2, text: '= 1 passed in 1s =' },
    ]);
    const twice = [1, 2].map(() => ({
      className: 'tests.s.test_a.TestA',
      name: 'test_one',
      status: 'PASSED',
      duration: 1,
      errorDetails: null,
      errorStackTrace: null,
      stdout: null,
      stderr: null,
    }));
    const mapped = applyJunit(step({ kind: 'pytest', pytest: p }), { suites: [{ cases: twice }] }).pytest!;
    expect(mapped.tests.map((t) => t.id)).toEqual(['tests/s/test_a.py::TestA::test_one']);
  });
});

describe('parallel branches, where the stage summary credits the wrong stage', () => {
  const node = (
    id: number,
    enclosingId: number | null,
    name: string,
    label: string | null = null,
    block = false,
    startId: number | null = null,
  ): LogEvent => ({
    type: 'node',
    id,
    startId: block ? id : startId,
    enclosingId,
    label,
    name,
  });
  const line = (n: number, t: number, text: string): LogEvent => ({ type: 'line', node: n, t, text });
  const base: LogEvent[] = [
    node(2, null, 'parallel', null, true),
    node(3, 2, '{ (Branch: a)', 'Branch: a', true),
    node(4, 2, '{ (Branch: b)', 'Branch: b', true),
    node(5, 3, '{ (image (a))', 'image (a)', true),
    node(6, 4, '{ (image (b))', 'image (b)', true),
    node(7, 5, 'node', null, true),
    node(8, 7, 'sh'),
    line(7, 1000, 'Running on builder in /ws'),
    line(8, 2000, '+ just build'),
    line(8, 3000, 'NOTE: Running task 5 of 10 (/x/foo_1.bb:do_compile)'),
  ];
  const meta = {
    build: { number: 6, result: null, building: true, timestamp: 0, duration: 0, actions: [] },
    // What Jenkins says: branch a finished after 7 ms and b is the one running.
    stages: [
      { id: '5', name: 'image (a)', status: 'SUCCESS', startTimeMillis: 100, durationMillis: 7 },
      { id: '6', name: 'image (b)', status: 'IN_PROGRESS', startTimeMillis: 107, durationMillis: 5000 },
    ],
    artifacts: [],
    junit: null,
  };
  const analyse = (events: LogEvent[]) => {
    const model = new ConsoleModel();
    model.apply(events);
    return new Analyser().analyse('j', meta, model);
  };

  it('keeps the stage on the machine running and the one waiting for a machine running, not finished', () => {
    const v = analyse(base);
    expect(v.stages.map((s) => [s.name, s.state, s.agent])).toEqual([
      ['image (a)', 'running', 'builder'],
      ['image (b)', 'running', null],
    ]);
    const d = derive(v);
    expect(d.builds.map((b) => [b.board, b.state, b.agent, b.verdict])).toEqual([
      ['a', 'running', 'builder', expect.stringContaining('')],
      ['b', 'running', null, 'Waiting for the machine'],
    ]);
  });

  it('finishes a stage only when its own block closes', () => {
    const v = analyse([...base, node(20, 5, '}', null, false, 5)]);
    expect(v.stages.map((s) => [s.name, s.state])).toEqual([
      ['image (a)', 'passed'],
      ['image (b)', 'running'],
    ]);
    expect(v.stages.at(0)!.endedAt).toBe(3000);
  });

  it('fails a stage whose step reported an exit code', () => {
    const v = analyse([...base, line(8, 3500, 'ERROR: script returned exit code 1'), node(20, 5, '}', null, false, 5)]);
    expect(v.stages.at(0)!.state).toBe('failed');
  });
});

describe('what is still to come', () => {
  const withPlan = (stages: StageView[], plan: BuildView['plan'], state: BuildView['state'] = 'running') => ({
    ...view(stages),
    state,
    plan,
  });
  const steps = [
    { id: 'build', kind: 'build' as const, label: 'Build', runsOn: 'builder', after: [] },
    { id: 'host', kind: 'test' as const, label: 'Host tests', runsOn: 'builder', after: ['build'] },
    { id: 'board', kind: 'test' as const, label: 'Board tests', runsOn: 'board-a', after: ['host'] },
  ];
  const plan = {
    lanes: [
      { lane: 'a', steps },
      { lane: 'b', steps },
    ],
  };
  const bake = step({
    id: 2,
    kind: 'bitbake',
    command: 'just build',
    state: 'running',
    bitbake: progress({ phase: 'running tasks', running: [], tasks: { done: 1, total: 4 } }),
  });

  it('lists the declared parts that have not started, and what each waits for', () => {
    const d = derive(
      withPlan(
        [
          stage({ lane: 'a', steps: [bake], state: 'running' }),
          stage({ id: 2, lane: 'b', agent: null, state: 'running', steps: [] }),
        ],
        plan,
      ),
    );
    expect(d.coming.map((c) => [c.board, c.step, c.holder.text])).toEqual([
      ['a', 'host', 'after the build'],
      ['a', 'board', 'after the host tests'],
      ['b', 'host', 'after the build'],
      ['b', 'board', 'after the host tests'],
    ]);
    expect(d.builds.find((b) => b.board === 'b')?.verdict).toBe('Waiting for the machine');
  });

  it('says the board when only the board is missing, and that nothing will follow a failure', () => {
    const done = step({
      id: 2,
      kind: 'bitbake',
      state: 'passed',
      bitbake: progress({ phase: 'finished', failedTasks: [], errorCount: 0, running: [] }),
    });
    const host = step({
      id: 3,
      kind: 'pytest',
      command: 'pytest tests/host_suite',
      state: 'passed',
      pytest: parsePytest([
        { t: 1, text: '= test session starts =' },
        { t: 1, text: '= 1 passed in 1s =' },
      ]),
    });
    const ok = derive(withPlan([stage({ lane: 'a', steps: [done, host] })], { lanes: [plan.lanes.at(0)!] }));
    expect(ok.coming.map((c) => [c.step, c.reason, c.holder.kind])).toEqual([
      ['board', 'Waits for a machine labelled board-a', 'turn'],
    ]);
    const failed = derive(
      withPlan([stage({ lane: 'a', steps: [{ ...done, state: 'failed' }] })], { lanes: [plan.lanes.at(0)!] }),
    );
    // Parts of that board type after the failure are named as not going to run; a part of another board type is unaffected.
    expect(failed.coming.map((c) => [c.step, c.holder])).toEqual([
      ['host', { kind: 'skipped', text: 'will not run, the build failed' }],
      ['board', { kind: 'skipped', text: 'will not run, the build failed' }],
    ]);
  });

  it('adds nothing for a run that declared no plan, or one that is over', () => {
    expect(derive(withPlan([stage({ steps: [bake] })], null)).coming).toEqual([]);
    expect(derive(withPlan([stage({ steps: [bake] })], plan, 'failed')).coming).toEqual([]);
  });
});
