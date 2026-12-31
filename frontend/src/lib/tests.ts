/** One list of tests per step, whichever source names them. */
import type { BuildItem, CellState, StepView, TestRow, TestRunItem } from './boundary';

/** One test of a step as the pages list it. */
export interface TestItem {
  id: string;
  suite: string;
  /** Null when the run printed no test names, only results per file. */
  name: string | null;
  tag: string | null;
  state: CellState;
  ms: number | null;
  t0: number | null;
  message: string | null;
  row: TestRow | null;
}

/** The tests of a step: the named ones, or one entry per result when the run printed only per-file results. */
export function listTests(step: StepView, now: number): TestItem[] {
  const p = step.pytest;
  if (!p) return [];
  if (p.tests.length) {
    return p.tests.map((t) => ({
      id: t.id,
      suite: t.suite,
      name: t.name,
      tag: t.tag,
      state: t.state,
      ms: t.state === 'running' ? (t.t0 ? now - t.t0 : null) : t.ms,
      t0: t.t0,
      message: t.message,
      row: t,
    }));
  }
  return p.files.flatMap((f) =>
    f.results.map((r, i) => ({
      suite: f.suite,
      name: null,
      tag: null,
      id: `${f.file} #${String(i + 1)}`,
      state: r,
      ms: null,
      t0: null,
      message: null,
      row: null,
    })),
  );
}

/** How many of the tests are in a state. */
export const count = (list: TestItem[], s: CellState): number => list.filter((t) => t.state === s).length;

/** How many tests the step will run: the suite's own number, or the list once the run ended. Never a guess. */
export function totalOf(step: StepView, list: TestItem[]): number | null {
  const selected = step.pytest?.selected;
  if (selected) return selected;
  return step.pytest?.counts ? list.length : null;
}

/** Whether a test run is of the same Jenkins run and board type as a build: it ran on that build's image. */
export const sameRun = (a: TestRunItem, b: BuildItem): boolean =>
  a.job === b.job && a.number === b.number && a.board === b.board;
