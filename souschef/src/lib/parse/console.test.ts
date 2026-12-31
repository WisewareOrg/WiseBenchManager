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
