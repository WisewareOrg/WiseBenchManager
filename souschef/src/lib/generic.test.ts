import { describe, expect, it } from 'vitest';
import { Analyser, readPlan, type Meta } from './analyse';
import { derive } from './entities';
import { ConsoleModel } from './parse/console';
import type { LogEvent } from './parse/html';
import { revision } from '../../tests/support/views';

// An invented project that shares no name with the one this was built for: other job, other lanes, no board at
// all, three test suites on two kinds of machine, and a step ("pack") the app has no notion of.
const PLAN = {
  v: 2,
  extra: 'ignored',
  lanes: ['apple', 'pear'].map((lane) => ({
    lane,
    colour: 'ignored',
    steps: [
      { id: 'compile', kind: 'build', label: 'Compile', runs_on: 'big', cost: 1 },
      { id: 'unit', kind: 'test', label: 'Unit checks', runs_on: 'big', after: ['compile'] },
      { id: 'pack', kind: 'other', label: 'Pack' },
      { id: 'soak', kind: 'test', label: 'Soak runs', runs_on: `rig-${lane}`, after: ['unit'] },
      { id: 'smoke', kind: 'test', label: 'Smoke', runs_on: `rig-${lane}`, after: ['soak'] },
    ],
  })),
};

const node = (
  id: number,
  enclosingId: number | null,
  name: string,
  label: string | null = null,
  block = false,
): LogEvent => ({ type: 'node', id, startId: block ? id : null, enclosingId, label, name });
const line = (n: number, t: number, text: string): LogEvent => ({ type: 'line', node: n, t, text });
const pytest = (dir: string, passed: number) => [
  `+ python -m pytest checks/${dir} -v`,
  '= test session starts =',
  `collected ${String(passed)} items`,
  ...Array.from({ length: passed }, (_, i) => `checks/${dir}/test_x.py::test_${String(i)} PASSED [100%]`),
  `= ${String(passed)} passed in 3s =`,
];

function run(plan: object | null) {
  const events: LogEvent[] = [node(1, null, 'echo')];
  if (plan) events.push(line(1, 0, `bench-plan ${JSON.stringify(plan)}`));
  events.push(
    node(2, null, 'parallel', null, true),
    node(3, 2, '{ (Branch: apple)', 'Branch: apple', true),
    node(4, 3, '{ (compile (apple))', 'compile (apple)', true),
    node(5, 4, 'node', null, true),
    node(6, 5, 'sh'),
    node(7, 5, 'sh'),
  );
  events.push(
    line(5, 1000, 'Running on bigbox in /w'),
    line(6, 2000, '+ bitbake orchard-image'),
    line(6, 2050, 'NOTE: Running task 1 of 4 (/x/foo.bb:do_fetch)'),
    line(6, 2100, "NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and all succeeded."),
  );
  events.push(...pytest('unit_checks', 3).map((t, i) => line(7, 3000 + i, t)));
  events.push(
    node(9, 3, '{ (soak (apple))', 'soak (apple)', true),
    node(10, 9, 'node', null, true),
    node(11, 10, 'sh'),
    line(10, 9000, 'Running on rig1 in /w'),
  );
  events.push(...pytest('soak_dir', 2).map((t, i) => line(11, 9001 + i, t)));
  const model = new ConsoleModel();
  model.apply(events);
  const meta: Meta = {
    build: { number: 3, result: null, building: true, timestamp: 0, duration: 0, actions: [] },
    stages: null,
    artifacts: [],
    junit: null,
  };
  return derive(new Analyser().analyse('orchard-ci', meta, model));
}

describe('a project with other names, suites and lanes', () => {
  it('reads its plan: its labels, its machine labels and what follows what, ignoring what it does not know', () => {
    const plan = readPlan(JSON.stringify(PLAN))!;
    expect(plan.lanes.map((l) => l.lane)).toEqual(['apple', 'pear']);
    expect(plan.lanes.at(0)!.steps.map((s) => [s.id, s.kind, s.label, s.runsOn, s.after])).toEqual([
      ['compile', 'build', 'Compile', 'big', []],
      ['unit', 'test', 'Unit checks', 'big', ['compile']],
      ['pack', 'other', 'Pack', null, ['unit']],
      ['soak', 'test', 'Soak runs', 'rig-apple', ['unit']],
      ['smoke', 'test', 'Smoke', 'rig-apple', ['soak']],
    ]);
  });

  it('shows what ran under the labels the pipeline gave, and what is still to come with what holds it', () => {
    const d = run(PLAN);
    expect(d.builds.map((b) => [b.board, b.label])).toEqual([['apple', 'Compile']]);
    expect(d.tests.map((t) => [t.board, t.label, t.dir, t.order])).toEqual([
      ['apple', 'Unit checks', 'unit_checks', 1],
      ['apple', 'Soak runs', 'soak_dir', 2],
    ]);
    expect(d.coming.map((c) => [c.board, c.label, c.holder.text, c.runsOn])).toEqual([
      // The soak runs have finished, so it is the smoke step's own turn.
      ['apple', 'Smoke', 'Waits for a machine labelled rig-apple', 'rig-apple'],
      ['pear', 'Compile', 'Waits for a machine labelled big', 'big'],
      ['pear', 'Unit checks', 'after the compile', 'big'],
      ['pear', 'Soak runs', 'after the unit checks', 'rig-pear'],
      ['pear', 'Smoke', 'after the soak runs', 'rig-pear'],
    ]);
  });

  it('shows a run that declared nothing under the names Jenkins and pytest gave it', () => {
    const d = run(null);
    expect(d.builds.map((b) => b.label)).toEqual(['Build']);
    expect(d.tests.map((t) => [t.label, t.dir])).toEqual([
      ['Unit checks tests', 'unit_checks'],
      ['Soak dir tests', 'soak_dir'],
    ]);
    expect(d.coming).toEqual([]);
    expect(d.tests.at(0)!.verdict).toBe('3 tests passed');
  });

  it('keeps a version 1 plan line displaying', () => {
    const plan = readPlan('{"v":1,"lanes":[{"board":"a","parts":["build","host","board"]}]}')!;
    expect(plan.lanes.at(0)!.steps.map((s) => [s.id, s.kind, s.label, s.after])).toEqual([
      ['build', 'build', 'Build', []],
      ['host', 'test', 'Host tests', ['build']],
      ['board', 'test', 'Board tests', ['host']],
    ]);
  });
});

describe('a pipeline whose steps are separate stages sharing one agent turn', () => {
  it('gives each stage the agent of the node block around it, and one item for each declared step', () => {
    const events: LogEvent[] = [
      node(1, null, 'echo'),
      line(1, 0, `bench-plan ${JSON.stringify(PLAN)}`),
      node(2, null, 'parallel', null, true),
      node(3, 2, '{ (Branch: apple)', 'Branch: apple', true),
      // One agent turn around two stages.
      node(4, 3, 'node', null, true),
      line(4, 1000, 'Running on bigbox in /w'),
      node(5, 4, '{ (Compile (apple))', 'Compile (apple)', true),
      node(6, 5, 'sh'),
      line(6, 2000, '+ bitbake orchard-image'),
      line(6, 2050, 'NOTE: Running task 1 of 4 (/x/foo.bb:do_fetch)'),
      line(6, 2100, "NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and all succeeded."),
      node(7, 4, '{ (Unit checks (apple))', 'Unit checks (apple)', true),
      node(8, 7, 'sh'),
      ...pytest('unit_checks', 3).map((t, i) => line(8, 3000 + i, t)),
      node(9, 3, '{ (Soak runs (apple))', 'Soak runs (apple)', true),
    ];
    const model = new ConsoleModel();
    model.apply(events);
    const meta: Meta = {
      build: { number: 3, result: null, building: true, timestamp: 0, duration: 0, actions: [] },
      stages: null,
      artifacts: [],
      junit: null,
    };
    const view = new Analyser().analyse('orchard-ci', meta, model);
    expect(view.stages.map((s) => [s.name, s.agent, s.lane])).toEqual([
      ['Compile (apple)', 'bigbox', 'apple'],
      ['Unit checks (apple)', 'bigbox', 'apple'],
      ['Soak runs (apple)', null, 'apple'],
    ]);
    const d = derive(view);
    expect(d.builds.map((b) => [b.label, b.agent])).toEqual([['Compile', 'bigbox']]);
    expect(d.tests.map((t) => [t.label, t.agent])).toEqual([['Unit checks', 'bigbox']]);
    expect(d.coming.filter((c) => c.board === 'apple').map((c) => [c.label, c.holder.text])).toEqual([
      ['Soak runs', 'Waits for a machine labelled rig-apple'],
      ['Smoke', 'after the soak runs'],
    ]);
  });
});

describe('a run stopped by hand', () => {
  const events: LogEvent[] = [
    node(1, null, 'echo'),
    node(2, null, 'parallel', null, true),
    node(3, 2, '{ (Branch: apple)', 'Branch: apple', true),
    node(4, 3, '{ (Unit checks (apple))', 'Unit checks (apple)', true),
    node(5, 4, 'node', null, true),
    node(6, 5, 'sh'),
    line(5, 1000, 'Running on bigbox in /w'),
    line(6, 2000, '+ python -m pytest checks/unit_checks -v'),
    line(6, 2001, '= test session starts ='),
    line(6, 2002, 'collected 4 items'),
    line(6, 2003, 'checks/unit_checks/test_x.py::test_0 PASSED [ 25%]'),
    line(6, 2004, 'Aborted by someone'),
    line(6, 2005, 'error: recipe failed with exit code 143'),
    line(6, 2006, 'checks/unit_checks/test_x.py::test_1 FAILED [ 50%]'),
  ];
  const view = (result: string) => {
    const model = new ConsoleModel();
    model.apply(events);
    const meta: Meta = {
      build: { number: 3, result, building: false, timestamp: 0, duration: 0, actions: [] },
      stages: null,
      artifacts: [],
      junit: null,
    };
    return derive(new Analyser().analyse('orchard-ci', meta, model));
  };

  it('reads the test run it interrupted as stopped, not failed', () => {
    const d = view('ABORTED');
    expect(d.tests.map((t) => t.state)).toEqual(['aborted']);
    expect(d.tests.at(0)!.verdict).toBe('Unit checks tests stopped, 2 of 4 done');
  });

  it('still reads the same output as failed when the run was not stopped', () => {
    expect(view('FAILURE').tests.map((t) => t.state)).toEqual(['failed']);
  });
});

describe('the commit of a build and of a test run', () => {
  const script = 'a'.repeat(40);
  const checkedOut = 'b'.repeat(40);
  const events: LogEvent[] = [
    { type: 'line', node: null, t: null, text: `Checking out Revision ${script} (refs/remotes/origin/main)` },
    node(1, null, 'echo'),
    node(2, null, 'parallel', null, true),
    node(3, 2, '{ (Branch: apple)', 'Branch: apple', true),
    node(4, 3, '{ (Compile (apple))', 'Compile (apple)', true),
    node(5, 4, 'node', null, true),
    line(5, 1000, 'Running on bigbox in /w'),
    node(6, 5, 'checkout'),
    line(6, 1001, `Checking out Revision ${checkedOut} (refs/remotes/origin/main)`),
    line(6, 1002, 'Commit message: "the one that was built"'),
    node(7, 5, 'sh'),
    line(7, 2000, '+ bitbake orchard-image'),
    line(7, 2050, 'NOTE: Running task 1 of 4 (/x/foo.bb:do_fetch)'),
    node(8, 3, '{ (Unit checks (apple))', 'Unit checks (apple)', true),
    node(9, 8, 'node', null, true),
    line(9, 3000, 'Running on bigbox in /w'),
    node(10, 9, 'checkout'),
    line(10, 3001, `Checking out Revision ${'c'.repeat(40)} (refs/remotes/origin/main)`),
    node(11, 9, 'sh'),
    ...pytest('unit_checks', 2).map((t, i) => line(11, 3010 + i, t)),
  ];

  it('is the one each stage checked out, not the one the pipeline script was read from', () => {
    const model = new ConsoleModel();
    model.apply(events);
    const meta: Meta = {
      build: {
        number: 5,
        result: null,
        building: true,
        timestamp: 0,
        duration: 0,
        actions: [{ lastBuiltRevision: revision(script) }],
      },
      stages: null,
      artifacts: [],
      junit: null,
    };
    const d = derive(new Analyser().analyse('orchard-ci', meta, model));
    expect(d.builds.map((b) => [b.commit, b.commitMessage])).toEqual([[checkedOut, 'the one that was built']]);
    expect(d.tests.map((t) => t.commit)).toEqual(['c'.repeat(40)]);
  });
});
