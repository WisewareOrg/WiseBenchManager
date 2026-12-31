import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { readPlan } from '../analyse';
import { ConsoleModel, type Saved } from './console';
import { HtmlLogParser, type LogEvent } from './html';

const fixture = readFileSync(new URL('../../../tests/fixtures/progressive-html.txt', import.meta.url), 'utf8');

describe('console model (real chunk of a parallel pipeline)', () => {
  const model = new ConsoleModel();
  model.apply(new HtmlLogParser().feed(fixture));
  const stages = model.stages();

  it('lists the stage, not the parallel branch that holds it', () => {
    expect(stages.map((s) => s.name)).toEqual(['image (raspberrypi0-wifi)']);
    expect(stages.at(0)!.branch).toBe('raspberrypi0-wifi');
    expect(stages.at(0)!.agent).toBe('build-agent');
  });

  it('gives the stage its steps with the lines each wrote', () => {
    expect(
      stages
        .at(0)!
        .steps.map((s) => s.tool)
        .slice(0, 3),
    ).toEqual(['checkout', 'sh', 'sh']);
    expect(stages.at(0)!.steps.at(1)!.command).toBe('mise exec -- uv sync --locked');
    expect(
      stages
        .at(0)!
        .steps.at(0)!
        .lines.some((l) => l.text.startsWith('Commit message:')),
    ).toBe(true);
  });

  it('reads the commit and message', () => {
    expect(model.commit).toBe('60bf9548241ba8b24584db916b8d50ac4a9d47f3');
    expect(model.commitMessage).toContain('tests describe kas');
    expect(model.verdict).toBeNull();
  });

  it('survives being saved and loaded', () => {
    const again = ConsoleModel.load(JSON.parse(JSON.stringify(model.save())) as Saved);
    expect(again.stages()).toEqual(stages);
    expect(again.commit).toBe(model.commit);
  });
});

describe('parallel branches', () => {
  const node = (
    id: number,
    enclosingId: number | null,
    name: string,
    label: string | null = null,
    block = false,
  ): LogEvent => ({
    type: 'node',
    id,
    startId: block ? id : null,
    enclosingId,
    label,
    name,
  });
  const line = (n: number, text: string): LogEvent => ({ type: 'line', node: n, t: null, text });
  const model = new ConsoleModel();
  model.apply([
    node(2, null, 'parallel', null, true),
    node(3, 2, '{ (Branch: a)', 'Branch: a', true),
    node(4, 2, '{ (Branch: b)', 'Branch: b', true),
    node(5, 3, '{ (image (a))', 'image (a)', true),
    node(6, 4, '{ (image (b))', 'image (b)', true),
    node(7, 5, 'sh'),
    node(8, 6, 'sh'),
    node(9, 5, 'sh'),
    line(7, '+ git rev-parse HEAD'),
    line(7, '+ mise exec -- uv run pytest tests -v'),
    line(8, '+ echo b'),
    line(8, 'b output'),
    line(9, 'a later'),
  ]);

  it('keeps interleaved output with its own branch and names no stage after the branch', () => {
    const stages = model.stages();
    expect(stages.map((s) => [s.name, s.branch])).toEqual([
      ['image (a)', 'a'],
      ['image (b)', 'b'],
    ]);
    expect(stages.at(0)!.steps.map((s) => s.lines.map((l) => l.text))).toEqual([
      ['+ git rev-parse HEAD', '+ mise exec -- uv run pytest tests -v'],
      ['a later'],
    ]);
    expect(
      stages
        .at(1)!
        .steps.at(0)!
        .lines.map((l) => l.text),
    ).toEqual(['+ echo b', 'b output']);
  });

  it('labels a shell step by the command that does the work, not the substitutions before it', () => {
    expect(model.stages().at(0)!.steps.at(0)!.command).toBe('mise exec -- uv run pytest tests -v');
  });
});

describe('the plan line', () => {
  it('is read from the console once, and anything that is not the expected shape is ignored', () => {
    const model = new ConsoleModel();
    model.apply([
      { type: 'node', id: 2, startId: null, enclosingId: null, label: null, name: 'echo' },
      {
        type: 'line',
        node: 2,
        t: 1,
        text: 'bench-plan {"v":1,"lanes":[{"board":"a","parts":["build","host","board"]}]}',
      },
      { type: 'line', node: 2, t: 2, text: 'bench-plan {"v":1,"lanes":[]}' },
    ]);
    expect(readPlan(model.plan)?.lanes.map((l) => [l.lane, l.steps.map((x) => x.id)])).toEqual([
      ['a', ['build', 'host', 'board']],
    ]);
    expect(readPlan('{"lanes":[{"board":"a","parts":["lunch"]}]}')).toBeNull();
    expect(readPlan('{"v":2,"lanes":[{"lane":"a","steps":[{"kind":"build"}]}]}')).toBeNull();
    expect(readPlan('not json')).toBeNull();
    expect(readPlan(null)).toBeNull();
  });
});

describe('console model (what the lines announce)', () => {
  const open = (id: number, enclosingId: number | null, name: string, label: string | null = null): LogEvent => ({
    type: 'node',
    id,
    startId: label === null ? null : id,
    enclosingId,
    label,
    name,
  });
  const said = (node: number | null, text: string, t: number | null = null): LogEvent => ({
    type: 'line',
    node,
    t,
    text,
  });
  const stageIn = (...events: LogEvent[]): ConsoleModel => {
    const m = new ConsoleModel();
    m.apply([open(2, null, '{ (image)', 'image'), open(3, 2, 'sh'), ...events]);
    return m;
  };

  it('keeps the first commit, commit message and plan and ignores the later ones', () => {
    const m = stageIn(
      said(3, 'Checking out Revision 1234567890abcdef (origin/main)'),
      said(3, 'Checking out Revision fedcba0987654321 (origin/other)'),
      said(3, 'Commit message: "first"'),
      said(3, 'Commit message: "second"'),
      said(3, 'bench-plan {"v":2}'),
      said(3, 'bench-plan {"v":3}'),
    );

    expect([m.commit, m.ref, m.commitMessage, m.plan]).toEqual([
      '1234567890abcdef',
      'origin/main',
      'first',
      '{"v":2}',
    ]);
  });

  it('reads the verdict, a skipped stage and a failed step from their lines', () => {
    const m = stageIn(
      said(3, 'Finished: FAILURE'),
      said(3, 'Stage "deploy" skipped due to earlier failure(s)'),
      said(3, 'ERROR: script returned exit code 2'),
    );

    expect(m.verdict).toBe('FAILURE');
    expect(m.stages().map((s) => [s.skipped, s.steps.map((x) => x.failed)])).toEqual([[false, [true]]]);
  });

  it('marks a stage skipped when a line names it', () => {
    const m = stageIn(said(null, 'Stage "image" skipped due to when conditional'));

    expect(m.stages().map((s) => s.skipped)).toEqual([true]);
  });

  it('gives a stage the agent named inside it', () => {
    const m = stageIn(said(3, 'Running on bench-1 in /ws'));

    expect(m.stages().map((s) => s.agent)).toEqual(['bench-1']);
  });

  it('gives a stage the agent of the node block that encloses it, however deep, and none when no block names one', () => {
    const m = new ConsoleModel();
    m.apply([
      open(2, null, 'node', 'block'),
      open(3, 2, '{ (outer)', 'outer'),
      open(4, 3, '{ (image)', 'image'),
      said(2, 'Running on bench-2 in /ws'),
      open(5, null, '{ (lonely)', 'lonely'),
      open(6, 99, '{ (orphan)', 'orphan'),
    ]);

    expect(m.stages().map((s) => [s.name, s.agent])).toEqual([
      ['outer', 'bench-2'],
      ['image', 'bench-2'],
      ['lonely', null],
      ['orphan', null],
    ]);
  });

  it('ignores a running-on line that no node wrote', () => {
    const m = stageIn(said(null, 'Running on bench-1 in /ws'));

    expect(m.stages().map((s) => s.agent)).toEqual([null]);
  });

  it('ends a stage when its block closes, and the whole model when it is complete', () => {
    const m = stageIn({ type: 'node', id: 90, startId: 2, enclosingId: null, label: null, name: 'end' });
    const open2 = stageIn();

    expect(m.stages().map((s) => s.ended)).toEqual([true]);
    expect(open2.stages().map((s) => s.ended)).toEqual([false]);
    open2.complete = true;
    expect(open2.stages().map((s) => s.ended)).toEqual([true]);
  });

  it('ignores a node it has already seen', () => {
    const m = stageIn(open(3, 2, 'echo'));

    expect(m.stages().map((s) => s.steps.map((x) => x.tool))).toEqual([['sh']]);
  });

  it('holds the lines of an unknown or absent node outside every step', () => {
    const m = stageIn(said(null, 'before'), said(77, 'stray'), said(3, 'inside'));

    expect(m.linesOf().map((l) => l.text)).toEqual(['before', 'stray', 'inside']);
    expect(m.linesOf(3).map((l) => l.text)).toEqual(['inside']);
    expect(m.linesOf(404)).toEqual([]);
  });

  it('times a stage by its own output lines and by none when it wrote none', () => {
    const m = stageIn(said(3, 'b', 20), said(3, 'a', 10), said(3, 'c', 15));
    m.apply([open(8, null, '{ (quiet)', 'quiet')]);

    expect(m.stages().map((s) => [s.name, s.firstAt, s.lastAt])).toEqual([
      ['image', 10, 20],
      ['quiet', null, null],
    ]);
  });

  it('names a shell step by its tool when it echoed no command, and drops the context step', () => {
    const m = stageIn(said(3, 'plain output'), open(4, 2, 'getContext'), open(5, 2, 'echo'));

    expect(m.stages().map((s) => s.steps.map((x) => [x.tool, x.command]))).toEqual([
      [
        ['sh', 'sh'],
        ['echo', 'echo'],
      ],
    ]);
  });

  it('loads a model stored before the optional parts were kept', () => {
    const saved = stageIn(said(3, 'x', 5), said(3, 'untimed')).save();
    const old: Saved = {
      nodes: saved.nodes,
      outside: saved.outside,
      agents: saved.agents,
      skipped: saved.skipped,
      commit: null,
      ref: null,
      commitMessage: null,
      verdict: null,
    };

    const m = ConsoleModel.load(old);

    expect(m.plan).toBeNull();
    expect(m.stages().map((s) => [s.ended, s.steps.some((x) => x.failed)])).toEqual([[false, false]]);
  });
});

describe('what each stage checked out', () => {
  const open = (id: number, enclosingId: number | null, name: string, label: string | null = null): LogEvent => ({
    type: 'node',
    id,
    startId: label === null ? null : id,
    enclosingId,
    label,
    name,
  });
  const said = (node: number | null, text: string): LogEvent => ({ type: 'line', node, t: null, text });
  const checkout = (sha: string, ref = 'origin/main') => `Checking out Revision ${sha} (${ref})`;
  const A = '1111111111111111';
  const B = '2222222222222222';
  const modelOf = (...events: LogEvent[]): ConsoleModel => {
    const m = new ConsoleModel();
    m.apply(events);
    return m;
  };

  it('gives a stage the commit and message of the checkout made inside it', () => {
    const m = modelOf(
      open(2, null, '{ (image)', 'image'),
      open(3, 2, 'checkout'),
      said(3, checkout(A)),
      said(3, 'Commit message: "fix the thing"'),
    );

    expect(m.stages().map((s) => s.revision)).toEqual([{ commit: A, message: 'fix the thing' }]);
  });

  it('keeps the build commit from the first checkout, and each stage its own', () => {
    const m = modelOf(
      open(2, null, '{ (one)', 'one'),
      open(3, 2, 'checkout'),
      open(4, null, '{ (two)', 'two'),
      open(5, 4, 'checkout'),
      said(3, checkout(A, 'origin/one')),
      said(5, checkout(B, 'origin/two')),
    );

    expect([m.commit, m.ref]).toEqual([A, 'origin/one']);
    expect(m.stages().map((s) => s.revision?.commit)).toEqual([A, B]);
  });

  it('ignores a checkout and a commit message that no node wrote, as the pipeline script is read before any stage', () => {
    const m = modelOf(said(null, checkout(A)), said(null, 'Commit message: "script"'));

    expect([m.commit, m.commitMessage]).toEqual([null, null]);
  });

  it('keeps the first commit message for the build, and gives a stage with none no message', () => {
    const m = modelOf(
      open(2, null, '{ (image)', 'image'),
      open(3, 2, 'checkout'),
      said(3, 'Commit message: "first"'),
      said(3, 'Commit message: "second"'),
    );

    expect(m.commitMessage).toBe('first');
    expect(m.stages().map((s) => s.revision)).toEqual([null]);
  });

  it('gives a stage the checkout of the node block around it, however far up', () => {
    const m = modelOf(
      open(10, null, 'node', 'node block'),
      open(11, 10, 'checkout'),
      open(12, 10, '{ (outer)', 'outer'),
      open(13, 12, '{ (inner)', 'inner'),
      said(11, checkout(A)),
      said(11, 'Commit message: "from the block"'),
    );

    expect(m.stages().map((s) => [s.name, s.revision])).toEqual([
      ['outer', { commit: A, message: 'from the block' }],
      ['inner', { commit: A, message: 'from the block' }],
    ]);
  });

  it('keeps a checkout under the node that wrote it when nothing encloses it, and a stage with nothing around it has none', () => {
    const m = modelOf(
      open(2, null, 'checkout'),
      said(2, checkout(A)),
      open(5, null, '{ (alone)', 'alone'),
      open(6, 99, '{ (orphan)', 'orphan'),
    );

    expect(m.commit).toBe(A);
    expect(m.stages().map((s) => s.revision)).toEqual([null, null]);
  });

  it('finds the nearest block through steps that open no block', () => {
    const m = modelOf(
      open(10, null, 'node', 'node block'),
      open(11, 10, 'withEnv'),
      open(12, 11, 'sh'),
      open(13, 10, '{ (image)', 'image'),
      said(12, checkout(A)),
    );

    expect(m.stages().map((s) => s.revision?.commit)).toEqual([A]);
  });

  it('stops looking up through steps that enclose each other in a ring', () => {
    const ring = (id: number, enclosing: number): LogEvent => open(id, enclosing, 'sh');
    const m = modelOf(ring(2, 3), ring(3, 2), said(2, checkout(A)));

    expect(m.commit).toBe(A);
  });

  it('survives being saved and loaded, and loads a model stored before revisions were kept', () => {
    const m = modelOf(open(2, null, '{ (image)', 'image'), open(3, 2, 'checkout'), said(3, checkout(A)));
    const saved = m.save();

    const same = ConsoleModel.load(JSON.parse(JSON.stringify(saved)) as Saved);
    const old = Object.fromEntries(Object.entries(saved).filter(([key]) => key !== 'revisions')) as unknown as Saved;
    const older = ConsoleModel.load(old);

    expect(same.stages().map((s) => s.revision?.commit)).toEqual([A]);
    expect(older.stages().map((s) => s.revision)).toEqual([null]);
  });
});
