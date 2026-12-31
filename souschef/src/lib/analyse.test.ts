import { describe, expect, it } from 'vitest';
import {
  Analyser,
  analyseStep,
  applyJunit,
  junitFailureText,
  readPlan,
  type JenkinsBuild,
  type JunitReport,
  type Meta,
  type WorkflowStage,
} from './analyse';
import { ConsoleModel, type StepLog } from './parse/console';
import type { LogEvent } from './parse/html';
import { parsePytest } from './parse/pytest';
import { pytestStep, revision, step } from '../../tests/support/views';

const SESSION = '= test session starts =';
const NOTE_TASK = 'NOTE: Running task 1 of 4 (/x.bb:do_fetch)';
const SUMMARY_OK = "NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and all succeeded.";
const SUMMARY_BAD = "NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and 1 task failed.";

const logStep = (lines: Array<string | [number, string]>, over: Partial<StepLog> = {}): StepLog => ({
  id: 7,
  tool: 'sh',
  command: 'run',
  failed: false,
  lines: lines.map((l) => (typeof l === 'string' ? { t: null, text: l } : { t: l[0], text: l[1] })),
  ...over,
});

describe('one step read in full', () => {
  it.each([
    ['not aborted, closed, no summary', [NOTE_TASK], false, false, 'unknown'],
    ['open and still working', [NOTE_TASK], true, false, 'running'],
    ['aborted before its summary', [NOTE_TASK], false, true, 'aborted'],
    ['closed with a clean summary', [NOTE_TASK, SUMMARY_OK], false, false, 'passed'],
    ['closed with failures in the summary', [NOTE_TASK, SUMMARY_BAD], false, false, 'failed'],
    ['a failed task', [NOTE_TASK, 'NOTE: recipe a-1-r0: task do_x: Failed'], true, false, 'failed'],
    ['an error once it is closed', [NOTE_TASK, 'ERROR: boom'], false, false, 'failed'],
    ['an error while it is open', [NOTE_TASK, 'ERROR: boom'], true, false, 'running'],
    ['a summary though the run was aborted', [NOTE_TASK, SUMMARY_OK], false, true, 'passed'],
  ] as const)('reads a BitBake step with %s as %s', (_name, lines, open, aborted, state) => {
    expect(analyseStep(logStep([...lines]), open, aborted).state).toBe(state);
  });

  it('reads a BitBake step whose exit code failed as failed', () => {
    expect(analyseStep(logStep([NOTE_TASK, SUMMARY_OK], { failed: true }), false, false).state).toBe('failed');
  });

  it.each([
    ['aborted before its banner', [SESSION, 'a.py::t PASSED'], false, true, false, 'aborted'],
    ['a failure with a banner', [SESSION, 'a.py::t FAILED', '= 1 failed in 1s ='], false, false, false, 'failed'],
    ['a pass with a banner', [SESSION, 'a.py::t PASSED', '= 1 passed in 1s ='], false, false, false, 'passed'],
    ['an exit code and no banner', [SESSION, 'a.py::t PASSED'], false, false, true, 'failed'],
    ['no banner while open', [SESSION, 'a.py::t PASSED'], true, false, false, 'running'],
    ['a failed test and no banner', [SESSION, 'a.py::t FAILED'], false, false, false, 'failed'],
    ['no banner, closed', [SESSION, 'a.py::t PASSED'], false, false, false, 'unknown'],
  ] as const)('reads a pytest step with %s as %s', (_name, lines, open, aborted, failed, state) => {
    expect(analyseStep(logStep([...lines], { failed }), open, aborted).state).toBe(state);
  });

  it.each([
    ['open', true, false, false, 'running'],
    ['closed and clean', false, false, false, 'passed'],
    ['failed', false, false, true, 'failed'],
    ['failed in an aborted run', false, true, true, 'aborted'],
  ] as const)('reads a step that is neither as %s', (_name, open, aborted, failed, state) => {
    expect(analyseStep(logStep(['hello'], { failed }), open, aborted).state).toBe(state);
  });

  it('gives the times of its lines, the last lines of a step that is neither and the cache push it reported', () => {
    const lines: Array<[number, string]> = [
      [1000, 'one'],
      [2000, 'sstate push to b: scanned 1; uploaded 1 (1 B); already present 0; failed 0'],
      ...Array.from({ length: 14 }, (_, i): [number, string] => [3000 + i, `l${String(i)}`]),
    ];

    const v = analyseStep(logStep(lines), false, false);

    expect(v).toMatchObject({
      kind: 'other',
      startedAt: 1000,
      endedAt: 3013,
      lastAt: 3013,
      lineCount: 16,
      cachePush: { scanned: 1, uploaded: 1, present: 0, failed: 0 },
    });
    expect(v.tail).toHaveLength(12);
  });

  it('has no end time while open, and no times at all for lines without any', () => {
    expect(analyseStep(logStep([[1000, 'a']]), true, false)).toMatchObject({ startedAt: 1000, endedAt: null });
    expect(analyseStep(logStep(['a']), false, false)).toMatchObject({ startedAt: null, endedAt: null, lastAt: null });
  });
});

describe('the compact form of a step the Analyser keeps', () => {
  const longText = 'x'.repeat(250);

  it('cuts warnings, errors and test output down and flags that more exists', () => {
    const lines = [
      ...Array.from({ length: 5 }, (_, i) => `WARNING: w${String(i)} ${longText}`),
      ...Array.from({ length: 7 }, (_, i) => `ERROR: e${String(i)}`),
      NOTE_TASK,
    ];

    const v = new Analyser().step('j', 1, logStep(lines), false, false);

    expect(v.bitbake?.warnings).toHaveLength(3);
    expect(v.bitbake?.warnings.at(0)).toHaveLength(201);
    expect(v.bitbake?.warnings.at(0)?.endsWith('…')).toBe(true);
    expect(v.bitbake?.errors).toHaveLength(5);
    expect(v.bitbake?.errors.at(0)).toBe('ERROR: e0');
  });

  it('empties the output of each test and of each unnamed failure, flagging those that had some', () => {
    const lines = [
      SESSION,
      'a.py::t1 start',
      'printed',
      'FAILED',
      'a.py::t2 PASSED',
      '= FAILURES =',
      '___ mod.t9 ___',
      'E   boom',
      '= 1 failed in 1s =',
    ];

    const v = new Analyser().step('j', 1, logStep(lines), false, false);

    expect(v.pytest?.tests.map((t) => [t.output, t.more])).toEqual([
      [[], true],
      [[], false],
    ]);
    expect(v.pytest?.unnamed.map((u) => [u.lines, u.more])).toEqual([[[], true]]);
    expect(v.tail).toEqual([]);
  });

  it('returns the same view until the lines, the open state or the aborted state change, and forgets a build', () => {
    const analyser = new Analyser();
    const s = logStep(['a']);

    const first = analyser.step('j', 1, s, false, false);

    expect(analyser.step('j', 1, s, false, false)).toBe(first);
    expect(analyser.step('j', 1, s, true, false)).not.toBe(first);
    expect(analyser.step('j', 1, logStep(['a', 'b']), true, false)).not.toBe(first);
    const open = analyser.step('j', 1, s, true, false);
    expect(analyser.step('j', 1, s, true, true)).not.toBe(open);
    const kept = analyser.step('j', 1, s, true, true);
    analyser.forget('j', 2);
    expect(analyser.step('j', 1, s, true, true)).toBe(kept);
    analyser.forget('j', 1);
    expect(analyser.step('j', 1, s, true, true)).not.toBe(kept);
  });
});

describe('the plan line', () => {
  const lane = (steps: unknown[]) => JSON.stringify({ v: 2, lanes: [{ lane: 'a', steps }] });

  it('reads a step with no label from its id, and one with no list of predecessors from the step above', () => {
    const plan = readPlan(
      lane([
        { id: 'first_step', kind: 'build' },
        { id: 'next-one', kind: 'test', label: 'Own label', runs_on: 'rig' },
        { id: 'third', kind: 'odd', after: ['first_step', 7] },
        { kind: 'build' },
      ]),
    );

    expect(plan?.lanes.at(0)?.steps).toEqual([
      { id: 'first_step', kind: 'build', label: 'First step', runsOn: null, after: [] },
      { id: 'next-one', kind: 'test', label: 'Own label', runsOn: 'rig', after: ['first_step'] },
      { id: 'third', kind: 'other', label: 'Third', runsOn: null, after: ['first_step'] },
    ]);
  });

  it('ignores a lane without steps, a lane of another shape and a version 1 lane naming parts it does not know', () => {
    const text = JSON.stringify({
      lanes: [
        { lane: 'empty', steps: [] },
        { lane: 'x' },
        { board: 'b', parts: ['build', 'lunch'] },
        { board: 'ok', parts: ['build', 'host', 'board'] },
      ],
    });

    expect(readPlan(text)?.lanes.map((l) => l.lane)).toEqual(['ok']);
  });

  it('is nothing for a plan without lanes, or without any it can read', () => {
    expect(readPlan('{}')).toBeNull();
    expect(readPlan('{"lanes":[{"lane":"e","steps":[]}]}')).toBeNull();
  });
});

describe('a run as the page draws it', () => {
  const node = (id: number, enclosing: number | null, name: string, label: string | null = null): LogEvent => ({
    type: 'node',
    id,
    startId: label === null ? null : id,
    enclosingId: enclosing,
    label,
    name,
  });
  const say = (n: number, t: number | null, text: string): LogEvent => ({ type: 'line', node: n, t, text });
  const modelOf = (events: LogEvent[]): ConsoleModel => {
    const m = new ConsoleModel();
    m.apply(events);
    return m;
  };
  const build = (over: Partial<JenkinsBuild> = {}): JenkinsBuild => ({
    number: 4,
    result: 'SUCCESS',
    building: false,
    timestamp: 100,
    duration: 9000,
    actions: [],
    ...over,
  });
  const meta = (over: Partial<Meta> = {}, b: Partial<JenkinsBuild> = {}): Meta => ({
    build: build(b),
    stages: null,
    artifacts: [],
    junit: null,
    ...over,
  });
  const empty = new ConsoleModel();

  it.each([
    [{ result: 'SUCCESS' }, 'passed'],
    [{ result: 'FAILURE' }, 'failed'],
    [{ result: 'UNSTABLE' }, 'unstable'],
    [{ result: 'ABORTED' }, 'aborted'],
    [{ result: 'NOT_BUILT' }, 'skipped'],
    [{ result: null }, 'unknown'],
    [{ result: null, building: true }, 'running'],
  ] as const)('reads Jenkins result %j as %s', (b, state) => {
    expect(new Analyser().analyse('j', meta({}, b), empty).state).toBe(state);
  });

  it('reads the facts Jenkins gives: times, cause, parameters, commit and an estimate', () => {
    const b = build({
      estimatedDuration: 12000,
      actions: [
        { parameters: [{ name: 'param', value: 3 }] },
        { causes: [{ shortDescription: 'Started by user x' }], lastBuiltRevision: revision('deadbeef') },
      ],
    });

    const v = new Analyser().analyse('j', { ...meta(), build: b }, empty);

    expect(v).toMatchObject({
      job: 'j',
      number: 4,
      startedAt: 100,
      durationMs: 9000,
      estimatedMs: 12000,
      cause: 'Started by user x',
      params: { param: '3' },
      commit: 'deadbeef',
    });
  });

  it('has no duration while it runs, no estimate when Jenkins gives none or zero, and the console commit', () => {
    const m = modelOf([node(1, null, 'sh'), say(1, null, 'Checking out Revision 1234567890abcdef (origin/x)')]);

    const v = new Analyser().analyse('j', meta({}, { building: true, estimatedDuration: 0 }), m);

    expect(v).toMatchObject({ durationMs: null, estimatedMs: null, cause: null, commit: '1234567890abcdef' });
  });

  describe('its stages', () => {
    const plain = (stepLines: Array<[number | null, string]>, extra: LogEvent[] = []) =>
      modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        ...stepLines.map(([t, text]) => say(3, t, text)),
        ...extra,
      ]);
    const end: LogEvent = { type: 'node', id: 90, startId: 2, enclosingId: null, label: null, name: 'end' };
    const wf = (status: string, over: Partial<WorkflowStage> = {}): WorkflowStage => ({
      id: '2',
      name: 'image',
      status,
      startTimeMillis: 1000,
      durationMillis: 5000,
      ...over,
    });

    it.each([
      ['SUCCESS', 'passed'],
      ['FAILED', 'failed'],
      ['UNSTABLE', 'unstable'],
      ['ABORTED', 'aborted'],
      ['IN_PROGRESS', 'running'],
      ['PAUSED_PENDING_INPUT', 'running'],
      ['NOT_EXECUTED', 'skipped'],
      ['SOMETHING_NEW', 'unknown'],
    ] as const)('takes the state of a stage from Jenkins status %s: %s', (status, state) => {
      const v = new Analyser().analyse('j', meta({ stages: [wf(status)] }), plain([[1500, 'out']]));

      expect(v.stages.at(0)?.state).toBe(state);
    });

    it('finds the Jenkins stage by name when its id differs', () => {
      const v = new Analyser().analyse('j', meta({ stages: [wf('FAILED', { id: '99' })] }), plain([[1500, 'out']]));

      expect(v.stages.at(0)?.state).toBe('failed');
    });

    it('times a stage from Jenkins, and from the console without it', () => {
      const withWf = new Analyser().analyse('j', meta({ stages: [wf('SUCCESS')] }), plain([[1500, 'out']]));
      const without = new Analyser().analyse(
        'j',
        meta(),
        plain(
          [
            [1500, 'a'],
            [4500, 'b'],
          ],
          [end],
        ),
      );

      expect(withWf.stages.at(0)).toMatchObject({ startedAt: 1000, endedAt: 6000, durationMs: 5000 });
      expect(without.stages.at(0)).toMatchObject({ startedAt: 1500, endedAt: 4500, durationMs: 3000 });
    });

    it('counts the time before the first step as waiting for a machine when it was over twenty seconds', () => {
      const v = new Analyser().analyse(
        'j',
        meta({ stages: [wf('SUCCESS', { durationMillis: 40_000 })] }),
        plain([[31_000, 'out']]),
      );

      expect(v.stages.at(0)).toMatchObject({ waitedMs: 30_000, firstStepAt: 31_000, durationMs: 10_000 });
    });

    it('is not reached when the build is over and the stage did nothing, and running while the build runs', () => {
      const m = modelOf([node(2, null, '{ (image)', 'image')]);

      expect(new Analyser().analyse('j', meta(), m).stages.at(0)).toMatchObject({ state: 'notreached', endedAt: null });
      expect(new Analyser().analyse('j', meta({}, { building: true }), m).stages.at(0)?.state).toBe('running');
    });

    it('is skipped when the console says so, passed when its block closed, and running while it is open', () => {
      const skipped = modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        say(3, null, 'Running on b'),
        say(3, null, 'Stage "image" skipped due to when'),
      ]);
      const analyser = new Analyser();

      expect(analyser.analyse('j', meta({}, { building: true }), skipped).stages.at(0)?.state).toBe('skipped');
      expect(analyser.analyse('j', meta({}, { building: true }), plain([[1, 'x']], [end])).stages.at(0)?.state).toBe(
        'passed',
      );
      expect(analyser.analyse('j', meta({}, { building: true }), plain([[1, 'x']])).stages.at(0)?.state).toBe(
        'running',
      );
    });
  });

  describe('its lanes', () => {
    /** One branch with one stage; each list of lines is one `sh` step of it. */
    const branch = (name: string, base: number, ...steps: Array<Array<[number, string]>>): LogEvent[] => [
      node(base, 1, `{ (Branch: ${name})`, `Branch: ${name}`),
      node(base + 1, base, `{ (image (${name}))`, `image (${name})`),
      ...steps.flatMap((lines, i): LogEvent[] => [
        node(base + 2 + i, base + 1, 'sh'),
        ...(i === 0 ? [say(base + 2, null, 'Running on box')] : []),
        ...lines.map(([t, text]): LogEvent => say(base + 2 + i, t, text)),
      ]),
    ];
    const par = node(1, null, 'parallel', 'parallel');

    it('is one per board type, with the artifacts named for its machine when there are several', () => {
      const m = modelOf([par, ...branch('qemux86', 10, [[1, 'x']]), ...branch('beaglebone', 20, [[1, 'y']])]);
      const artifacts = [
        { name: 'qemux86-image.wic', path: 'out/qemux86-image.wic', size: 1 },
        { name: 'beaglebone-image.wic', path: 'out/beaglebone-image.wic', size: 2 },
      ];

      const v = new Analyser().analyse('j', meta({ artifacts }), m);

      expect(v.lanes.map((l) => [l.machine, l.artifacts.map((a) => a.name)])).toEqual([
        ['qemux86', ['qemux86-image.wic']],
        ['beaglebone', ['beaglebone-image.wic']],
      ]);
    });

    it('gives a file naming two machines, one the start of the other, only to the longer', () => {
      const m = modelOf([par, ...branch('board4', 10, [[1, 'x']]), ...branch('board4-64', 20, [[1, 'y']])]);
      const artifacts = [
        { name: 'board4-image.wic', path: 'out/board4-image.wic', size: 1 },
        { name: 'board4-64-image.wic', path: 'out/board4-64-image.wic', size: 2 },
        { name: 'notes.txt', path: 'out/board4-64/notes.txt', size: 3 },
      ];

      const v = new Analyser().analyse('j', meta({ artifacts }), m);

      expect(v.lanes.map((l) => [l.machine, l.artifacts.map((a) => a.name)])).toEqual([
        ['board4', ['board4-image.wic']],
        ['board4-64', ['board4-64-image.wic', 'notes.txt']],
      ]);
    });

    it('gives a lane whose machine is not known every artifact, though others are named for theirs', () => {
      const other = [node(30, null, '{ (board)', 'board'), node(31, 30, 'sh'), say(31, null, 'x')];
      const m = modelOf([par, ...branch('qemux86', 10, [[1, 'x']]), ...branch('beaglebone', 20, [[1, 'y']]), ...other]);
      const artifacts = [
        { name: 'qemux86-image.wic', path: 'out/qemux86-image.wic', size: 1 },
        { name: 'beaglebone-image.wic', path: 'out/beaglebone-image.wic', size: 2 },
      ];

      const v = new Analyser().analyse('j', meta({ artifacts }), m);

      expect(v.lanes.map((l) => [l.machine, l.artifacts.length])).toEqual([
        ['qemux86', 1],
        ['beaglebone', 1],
        [null, 2],
      ]);
    });

    it('holds every artifact when it is the only lane, and when its machine is not known', () => {
      const one = modelOf([par, ...branch('a', 10, [[1, 'x']])]);
      const artifacts = [{ name: 'f', path: 'f', size: null }];

      const v = new Analyser().analyse('j', meta({ artifacts }), one);

      expect(v.lanes.map((l) => l.artifacts.length)).toEqual([1]);
    });

    it('takes the only known lane for a stage that has none, and none when several are known', () => {
      const other = [node(30, null, '{ (board)', 'board'), node(31, 30, 'sh'), say(31, null, 'x')];
      const m = modelOf([par, ...branch('a', 10, [[1, 'x']]), ...other]);

      const v = new Analyser().analyse('j', meta(), m);

      expect(v.stages.map((s) => s.lane)).toEqual(['a', 'a']);
    });

    it('names the lane after the machine BitBake reported when no branch does', () => {
      const m = modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        say(3, null, 'MACHINE = "qemu"'),
        say(3, null, NOTE_TASK),
      ]);

      const v = new Analyser().analyse('j', meta(), m);

      expect(v.lanes.map((l) => l.machine)).toEqual(['qemu']);
    });

    it('adds up what the lane did: tests, cache, time and agents', () => {
      const bake: Array<[number, string]> = [
        [1000, 'Sstate summary: Wanted 10 Local 6 Mirrors 2 Missed 2 Current 0 (80% match, 80% complete)'],
        [2000, SUMMARY_OK],
      ];
      const tests: Array<[number, string]> = [
        [3000, SESSION],
        [3100, 'collected 2 items'],
        [3200, 'a.py::t PASSED'],
        [3300, 'a.py::u SKIPPED'],
        [3400, '= 1 passed, 1 skipped in 1s ='],
      ];
      const m = modelOf([
        par,
        ...branch('a', 10, bake, tests),
        { type: 'node', id: 90, startId: 11, enclosingId: null, label: null, name: 'end' },
      ]);

      const lane = new Analyser().analyse('j', meta({}, { building: true }), m).lanes.at(0);

      expect(lane).toMatchObject({
        machine: 'a',
        cache: { hitRate: 0.8, wanted: 10, reused: 8, missed: 2 },
        tests: { passed: 1, failed: 0, skipped: 1, planned: 2 },
        agents: [{ stage: 'image (a)', agent: 'box' }],
      });
    });
  });

  describe('the verdict of a finished parallel run', () => {
    const branchRun = (lines: Array<[number, string]>, failed = false) =>
      modelOf([
        node(1, null, 'parallel', 'parallel'),
        node(10, 1, '{ (Branch: a)', 'Branch: a'),
        node(11, 10, '{ (image (a))', 'image (a)'),
        node(12, 11, 'sh'),
        say(12, null, 'Running on box'),
        ...lines.map(([t, text]): LogEvent => say(12, t, text)),
        ...(failed ? [say(12, null, 'ERROR: script returned exit code 1')] : []),
      ]);

    it('fails a stage whose step failed, and aborts one whose step was aborted', () => {
      const failed = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), branchRun([[1, 'x']], true));
      const aborted = new Analyser().analyse('j', meta({}, { result: 'ABORTED' }), branchRun([[1, 'x']], true));

      expect(failed.stages.at(0)?.state).toBe('failed');
      expect(aborted.stages.at(0)?.state).toBe('aborted');
    });

    it('reads a step without its final banner, in a build that ended, as unknown', () => {
      const m = branchRun([
        [1, SESSION],
        [2, 'a.py::t PASSED'],
      ]);

      const v = new Analyser().analyse('j', meta({}, { result: 'SUCCESS' }), m);

      expect(v.stages.at(0)?.steps.map((s) => s.state)).toEqual(['unknown']);
    });

    it('blames the step that records when the stage failed with nothing else failing', () => {
      const m = modelOf([
        node(1, null, 'parallel', 'parallel'),
        node(10, 1, '{ (Branch: a)', 'Branch: a'),
        node(11, 10, '{ (image (a))', 'image (a)'),
        node(12, 11, 'sh'),
        node(13, 11, 'archiveArtifacts'),
        say(12, null, 'Running on box'),
        say(12, 1, 'ERROR: script returned exit code 1'),
        say(13, 2, 'archiving'),
      ]);
      const stage = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m).stages.at(0);

      expect(stage?.state).toBe('failed');
    });
  });

  describe('what failed', () => {
    it('lists the failed tests with their messages, the failures nothing claimed and the BitBake errors', () => {
      const m = modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        node(4, 2, 'sh'),
        say(3, 1, 'ERROR: bb broke'),
        say(3, 2, NOTE_TASK),
        say(4, 3, SESSION),
        say(4, 4, 'a.py::t FAILED'),
        say(4, 5, '= FAILURES ='),
        say(4, 6, '___ mod.u ___'),
        say(4, 7, 'E   boom'),
        say(4, 8, '= short test summary info ='),
        say(4, 9, 'FAILED a.py::t - nope'),
        say(4, 10, 'FAILED a.py::mod.u - no'),
        say(4, 11, '= 2 failed in 1s ='),
      ]);

      const v = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m);

      expect(v.failureLines).toEqual(['ERROR: bb broke', 'a.py::t - nope', 'mod.u']);
    });

    it('names a failure nothing claimed without a message when the run gave none', () => {
      const m = modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        say(3, 1, SESSION),
        say(3, 2, 'a.py F'),
        say(3, 3, '= FAILURES ='),
        say(3, 4, '___ mod.u ___'),
        say(3, 5, '= 1 failed in 1s ='),
      ]);

      const v = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m);

      expect(v.failureLines).toEqual(['mod.u']);
    });

    it('names a failure nothing claimed with the message of the short summary', () => {
      const m = modelOf([
        node(2, null, '{ (image)', 'image'),
        node(3, 2, 'sh'),
        say(3, 1, SESSION),
        say(3, 2, 'a.py F'),
        say(3, 3, '= FAILURES ='),
        say(3, 4, '___ TestX.test_u ___'),
        say(3, 5, '= short test summary info ='),
        say(3, 6, 'FAILED a.py::TestX::test_u - nope'),
        say(3, 7, '= 1 failed in 1s ='),
      ]);

      const v = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m);

      expect(v.failureLines).toEqual(['TestX.test_u - nope']);
    });

    it('falls back to the error lines of the console outside any step', () => {
      const m = modelOf([say(99, null, 'ERROR: pipeline broke'), say(99, null, 'fine')]);

      const v = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m);

      expect(v.failureLines).toEqual(['ERROR: pipeline broke']);
    });

    it('lists none for a run that did not fail, and the first thirty for one that did', () => {
      const lines = Array.from({ length: 40 }, (_, i): LogEvent => say(99, null, `ERROR: e${String(i)}`));

      const failed = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), modelOf(lines));
      const passed = new Analyser().analyse('j', meta(), modelOf(lines));

      expect(failed.failureLines).toHaveLength(30);
      expect(passed.failureLines).toEqual([]);
    });
  });

  it('counts the warnings and errors by the step with the most', () => {
    const m = modelOf([
      node(2, null, '{ (image)', 'image'),
      node(3, 2, 'sh'),
      say(3, null, NOTE_TASK),
      say(3, null, 'WARNING: a'),
      say(3, null, 'WARNING: b'),
      say(3, null, 'ERROR: c'),
    ]);

    const v = new Analyser().analyse('j', meta({}, { result: 'FAILURE' }), m);

    expect([v.warnings, v.errors]).toEqual([2, 1]);
  });

  it('summarises the test report: total, failed, skipped', () => {
    const junitCase = (status: string) => ({
      className: 'a',
      name: status,
      status,
      duration: 1,
      errorDetails: null,
      errorStackTrace: null,
      stdout: null,
      stderr: null,
    });
    const junit: JunitReport = {
      suites: [{ cases: ['PASSED', 'FIXED', 'SKIPPED', 'FAILED', 'REGRESSION'].map((s) => junitCase(s)) }],
    };

    const v = new Analyser().analyse('j', meta({ junit }), empty);

    expect(v.junit).toEqual({ total: 5, failed: 2, skipped: 1 });
  });
});

describe('the test report applied to a step', () => {
  const c = (over: Partial<JunitReport['suites'][number]['cases'][number]>) => ({
    className: 'tests.host',
    name: 'test_a',
    status: 'PASSED',
    duration: 0.5,
    errorDetails: null,
    errorStackTrace: null,
    stdout: null,
    stderr: null,
    ...over,
  });
  const report = (...cases: Array<ReturnType<typeof c>>): JunitReport => ({ suites: [{ cases }] });
  const finished = (texts: string[]) =>
    pytestStep('pytest tests/host', [SESSION, ...texts, '= 1 passed in 1s ='], { state: 'passed' });

  it('leaves a step alone when there is no report, no banner, no tests, or no case it can place', () => {
    const done = finished(['tests/host.py::test_a PASSED']);
    const running = pytestStep('pytest tests/host', [SESSION, 'tests/host.py::test_a PASSED']);
    const nothing = pytestStep('pytest tests/host', [SESSION, '= 0 passed in 1s ='], {});

    expect(applyJunit(done, null)).toBe(done);
    expect(applyJunit(running, report(c({})))).toBe(running);
    expect(applyJunit(step(), report(c({})))).toEqual(step());
    expect(applyJunit(nothing, report(c({})))).toBe(nothing);
    expect(applyJunit(done, report(c({ className: 'elsewhere' })))).toBe(done);
  });

  it('takes names, results and times from the report and keeps the output of a test the console saw', () => {
    const s = finished(['tests/host.py::test_a PASSED']);
    const mapped = applyJunit(s, report(c({ duration: 1.5 })));

    expect(mapped.pytest?.tests.map((t) => [t.id, t.outcome, t.ms])).toEqual([
      ['tests/host.py::test_a', 'passed', 1500],
    ]);
  });

  it('adds a case the console lost, first, with the failure text of the report', () => {
    const s = finished(['tests/host.py::test_b PASSED']);
    const lost = c({ name: 'test_a', status: 'FAILED', errorDetails: 'AssertionError: no\nmore', stdout: 'out' });

    const mapped = applyJunit(s, report(c({ name: 'test_b' }), lost));

    expect(mapped.pytest?.tests.map((t) => t.id)).toEqual(['tests/host.py::test_a', 'tests/host.py::test_b']);
    expect(mapped.pytest?.tests.at(0)).toMatchObject({ outcome: 'failed', message: 'AssertionError: no', more: true });
  });

  it('keeps the console order of the tests it saw, after those only the report has', () => {
    const s = finished(['tests/host.py::test_a PASSED', 'tests/host.py::test_b PASSED']);

    const mapped = applyJunit(
      s,
      report(c({ name: 'test_b' }), c({ name: 'test_a' }), c({ name: 'test_c', status: 'SKIPPED' })),
    );

    expect(mapped.pytest?.tests.map((t) => [t.id.split('::')[1], t.outcome])).toEqual([
      ['test_c', 'skipped'],
      ['test_a', 'passed'],
      ['test_b', 'passed'],
    ]);
  });

  it('takes a class into the id and the first of a case that occurs twice', () => {
    const s = finished(['tests/host.py::TestX::test_a PASSED']);

    const mapped = applyJunit(
      s,
      report(c({ className: 'tests.host.TestX' }), c({ className: 'tests.host.TestX', status: 'FAILED' })),
    );

    expect(mapped.pytest?.tests.map((t) => [t.id, t.outcome])).toEqual([['tests/host.py::TestX::test_a', 'passed']]);
  });

  it('uses the stack trace when the report gives no details, and the console message when the console had one', () => {
    const s = pytestStep(
      'pytest tests/host',
      [
        SESSION,
        'tests/host.py::test_a FAILED',
        '= short test summary info =',
        'FAILED tests/host.py::test_a - console says',
        '= 1 failed in 1s =',
      ],
      { state: 'failed' },
    );
    const lost = c({ name: 'test_z', status: 'FAILED', errorStackTrace: 'Trace\nline' });

    const mapped = applyJunit(s, report(c({ name: 'test_a', status: 'FAILED', errorDetails: 'report says' }), lost));

    expect(mapped.pytest?.tests.map((t) => [t.id.split('::')[1], t.message])).toEqual([
      ['test_z', 'Trace'],
      ['test_a', 'console says'],
    ]);
  });

  it('gives the message of the report to a test whose console row had none', () => {
    const s = finished(['tests/host.py::test_a FAILED']);

    const mapped = applyJunit(s, report(c({ status: 'FAILED', errorDetails: 'from report' })));

    expect(mapped.pytest?.tests.at(0)?.message).toBe('from report');
  });

  it('gives a case of a module-level function the failure section named by the function alone', () => {
    const run = parsePytest([
      { t: 1, text: SESSION },
      { t: 2, text: 'tests/host.py F' },
      { t: 3, text: '= FAILURES =' },
      { t: 4, text: '___ test_a ___' },
      { t: 5, text: 'E   boom' },
      { t: 6, text: '= 1 failed in 1s =' },
    ]);

    const mapped = applyJunit(step({ kind: 'pytest', pytest: run }), report(c({ status: 'FAILED' })));

    expect(mapped.pytest?.tests.at(0)?.failure).toEqual(['E   boom']);
  });

  it('matches the files of a run that printed only dots against the report', () => {
    const run = parsePytest([
      { t: 1, text: SESSION },
      { t: 2, text: 'tests/host.py .' },
      { t: 3, text: '= 1 passed in 1s =' },
    ]);
    const s = step({ kind: 'pytest', pytest: run });

    const mapped = applyJunit(s, report(c({})));

    expect(mapped.pytest).toMatchObject({ files: [], unnamed: [] });
    expect(mapped.pytest?.tests.map((t) => t.id)).toEqual(['tests/host.py::test_a']);
  });

  it('gives a case the failure section a run printed without test names', () => {
    const run = parsePytest([
      { t: 1, text: SESSION },
      { t: 2, text: 'tests/host.py F' },
      { t: 3, text: '= FAILURES =' },
      { t: 4, text: '___ TestX.test_a ___' },
      { t: 5, text: 'E   boom' },
      { t: 6, text: '= short test summary info =' },
      { t: 7, text: 'FAILED tests/host.py::TestX::test_a - boom' },
      { t: 8, text: '= 1 failed in 1s =' },
    ]);
    const s = step({ kind: 'pytest', pytest: run });

    const mapped = applyJunit(s, report(c({ className: 'tests.host.TestX', status: 'FAILED' })));

    expect(mapped.pytest?.tests.at(0)).toMatchObject({ failure: ['E   boom'], message: 'boom' });
  });
});

describe('the failure text of a test in the report', () => {
  const failing = (over = {}): JunitReport => ({
    suites: [
      {
        cases: [
          {
            className: 'tests.host.TestX',
            name: 'test_a',
            status: 'FAILED',
            duration: 1,
            errorDetails: 'short',
            errorStackTrace: 'trace\nmore',
            stdout: null,
            stderr: null,
            ...over,
          },
        ],
      },
    ],
  });

  it('is the stack trace by lines, or the details when there is none', () => {
    expect(junitFailureText(failing(), 'tests/host.py::TestX::test_a')).toEqual(['trace', 'more']);
    expect(junitFailureText(failing({ errorStackTrace: null }), 'tests/host.py::TestX::test_a')).toEqual(['short']);
  });

  it('is nothing for a test the report does not name, or one without a failure text', () => {
    expect(junitFailureText(failing(), 'tests/host.py::TestX::test_other')).toBeNull();
    expect(
      junitFailureText(failing({ errorStackTrace: null, errorDetails: null }), 'tests/host.py::TestX::test_a'),
    ).toBeNull();
  });
});
