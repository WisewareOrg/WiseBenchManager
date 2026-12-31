import { describe, expect, it } from 'vitest';
import { count, listTests, sameRun, totalOf } from './tests';
import { buildItem, testItem } from '../../tests/support/views';
import type { CellState, Pytest, StepView, TestRow } from './boundary';

const row = (id: string, state: CellState, extra: Partial<TestRow> = {}): TestRow => ({
  id,
  suite: 'A b',
  name: 'C d',
  tag: null,
  state,
  t0: null,
  ms: null,
  message: null,
  summary: null,
  earlier: null,
  ...extra,
});

const run = (extra: Partial<Pytest> = {}): Pytest => ({
  deselected: 0,
  selected: 0,
  tests: [],
  files: [],
  counts: null,
  unnamed: [],
  ...extra,
});

const step = (pytest: Pytest | null): StepView => ({
  id: 1,
  name: 'Host suite',
  lineCount: 0,
  startedAt: null,
  endedAt: null,
  lastAt: null,
  state: 'running',
  bitbake: null,
  pytest,
});

describe('listTests', () => {
  it('lists nothing for a step that ran no pytest', () => {
    expect(listTests(step(null), 0)).toEqual([]);
  });

  it('carries what the server said of a test', () => {
    const r = row('tests/test_a_b.py::test_c_d[TST001]', 'failed', { tag: 'TST001', message: 'boom', t0: 5 });

    const item = listTests(step(run({ tests: [r] })), 0).at(0)!;

    expect(item).toMatchObject({
      id: r.id,
      suite: 'A b',
      name: 'C d',
      tag: 'TST001',
      message: 'boom',
      t0: 5,
      row: r,
    });
  });

  it('times a running test from its start until now, unknown when it has no start', () => {
    const started = row('t.py::test_a', 'running', { t0: 1_000 });
    const unstarted = row('t.py::test_b', 'running');

    const items = listTests(step(run({ tests: [started, unstarted] })), 4_000);
    const [a, b] = [items.at(0)!, items.at(1)!];

    expect(a.ms).toBe(3_000);
    expect(b.ms).toBeNull();
  });

  it('takes the time of a finished test from its row, null when the row has none', () => {
    const timed = row('t.py::test_a', 'passed', { ms: 120 });
    const untimed = row('t.py::test_b', 'passed');

    const items = listTests(step(run({ tests: [timed, untimed] })), 0);
    const [a, b] = [items.at(0)!, items.at(1)!];

    expect(a.ms).toBe(120);
    expect(b.ms).toBeNull();
  });

  it('lists one entry per result when the run printed only per-file results', () => {
    const files = [{ file: 'tests/test_a_b.py', suite: 'A b', results: ['passed', 'failed'] as CellState[] }];

    const items = listTests(step(run({ files })), 0);

    expect(items).toEqual([
      {
        suite: 'A b',
        name: null,
        tag: null,
        id: 'tests/test_a_b.py #1',
        state: 'passed',
        ms: null,
        t0: null,
        message: null,
        row: null,
      },
      expect.objectContaining({ id: 'tests/test_a_b.py #2', state: 'failed' }),
    ]);
  });
});

describe('count', () => {
  it('counts the tests in one state', () => {
    const items = listTests(
      step(run({ tests: [row('t.py::a', 'passed'), row('t.py::b', 'failed'), row('t.py::c', 'passed')] })),
      0,
    );

    expect(count(items, 'passed')).toBe(2);
    expect(count(items, 'skipped')).toBe(0);
  });
});

describe('totalOf', () => {
  it('is the number the suite selected', () => {
    expect(totalOf(step(run({ selected: 10 })), [])).toBe(10);
  });

  it('is the length of the list once the run ended and selected nothing', () => {
    const counts = { passed: 1 };
    const list = listTests(step(run({ tests: [row('t.py::a', 'passed')], counts })), 0);

    expect(totalOf(step(run({ counts })), list)).toBe(1);
  });

  it('is unknown while the run goes on and has selected nothing, and for a step without pytest', () => {
    expect(totalOf(step(run()), [])).toBeNull();
    expect(totalOf(step(null), [])).toBeNull();
  });
});

describe('sameRun', () => {
  it('holds for a build and a test run of one Jenkins run and board type', () => {
    expect(sameRun(testItem(), buildItem())).toBe(true);
    expect(sameRun(testItem({ job: 'other' }), buildItem())).toBe(false);
    expect(sameRun(testItem({ number: 2 }), buildItem())).toBe(false);
    expect(sameRun(testItem({ board: null }), buildItem())).toBe(false);
  });
});
