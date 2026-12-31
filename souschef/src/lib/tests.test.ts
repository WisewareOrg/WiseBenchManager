import { describe, expect, it } from 'vitest';
import { count, listTests, totalOf, unnamedFailures } from './tests';
import type { Outcome, PytestRun, StepView, TestRow } from './types';

const row = (id: string, outcome: Outcome, extra: Partial<TestRow> = {}): TestRow => ({
  id,
  outcome,
  t0: null,
  ms: null,
  message: null,
  summary: null,
  earlier: null,
  ...extra,
});

const run = (extra: Partial<PytestRun> = {}): PytestRun => ({
  deselected: 0,
  selected: 0,
  tests: [],
  files: [],
  counts: null,
  unnamed: [],
  ...extra,
});

const step = (pytest: PytestRun | null): StepView => ({
  id: 1,
  command: 'pytest tests/host_suite',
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

  it('draws each named test in the state its outcome gives', () => {
    const rows = ['passed', 'xpassed', 'failed', 'error', 'skipped', 'xfailed', 'running'].map((o) =>
      row(`test_a.py::test_${o}`, o as Outcome),
    );

    const states = listTests(step(run({ tests: rows })), 0).map((t) => t.state);

    expect(states).toEqual(['passed', 'passed', 'failed', 'failed', 'skipped', 'skipped', 'running']);
  });

  it('names the suite, name and tag of a test and carries its row and message', () => {
    const r = row('tests/test_a_b.py::test_c_d[TST001]', 'failed', { message: 'boom', t0: 5 });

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
    const files = [{ file: 'tests/test_a_b.py', results: ['passed', 'failed'] as Outcome[] }];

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

describe('unnamedFailures', () => {
  it('lists nothing for a step that ran no pytest', () => {
    expect(unnamedFailures(step(null))).toEqual([]);
  });

  it('names a failure without a test like a test, dropping the module prefix', () => {
    const unnamed = [{ name: 'mod.test_a_b[TST002]', message: 'boom', lines: [], summary: null }];

    const f = unnamedFailures(step(run({ unnamed }))).at(0)!;

    expect(f).toEqual({
      id: 'mod.test_a_b[TST002]',
      name: 'A b',
      tag: 'TST002',
      suite: 'X',
      message: 'boom',
      summary: null,
    });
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
