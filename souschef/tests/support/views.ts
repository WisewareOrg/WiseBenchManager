/** Builders for the view models, so a test states only what it is about. */
import type { Say } from '../../src/lib/lead';
import type { BuildItem, Snapshot, TestRunItem } from '../../src/lib/boundary';

/** A build of one board as the lists hold it. */
export const buildItem = (over: Partial<BuildItem> = {}): BuildItem => ({
  job: 'pipe',
  number: 1,
  board: 'widget',
  state: 'passed',
  stoppedAt: null,
  startedAt: 1000,
  waitedMs: 0,
  endedAt: 2000,
  durationMs: 1000,
  agent: 'builder',
  commit: null,
  commitMessage: null,
  verdict: 'Built',
  progress: null,
  tasks: null,
  cache: null,
  image: null,
  runRunning: false,
  label: 'Build',
  runsOn: null,
  order: 0,
  page: 'widget',
  stepIds: [],
  tests: [],
  ...over,
});

/** A test run of one board and suite as the lists hold it. */
export const testItem = (over: Partial<TestRunItem> = {}): TestRunItem => ({
  job: 'pipe',
  number: 1,
  board: 'widget',
  label: 'Unit tests',
  runsOn: null,
  order: 1,
  dir: 'unit',
  stepId: 3,
  state: 'passed',
  stoppedAt: null,
  runRunning: false,
  startedAt: 1000,
  waitedMs: 0,
  endedAt: 2000,
  durationMs: 1000,
  agent: 'builder',
  commit: null,
  commitMessage: null,
  verdict: '3 tests passed',
  progress: null,
  counts: { passed: 3, failed: 0, skipped: 0, done: 3, total: 3 },
  failing: [],
  cells: [],
  current: null,
  ...over,
});

/** A test run that failed `failed` of `total` tests, naming the failures. */
export const failedItem = (failed: number, total: number, over: Partial<TestRunItem> = {}): TestRunItem =>
  testItem({
    state: 'failed',
    verdict: `${String(failed)} of ${String(total)} failed`,
    counts: { passed: total - failed, failed, skipped: 0, done: total, total },
    failing: Array.from({ length: failed }, (_, i) => ({ id: `t${String(i)}`, name: `Test ${String(i)}`, tag: null })),
    ...over,
  });

/** What the pages are given as the core snapshot. */
export const snapshot = (over: Partial<Snapshot> = {}): Snapshot => ({
  jenkins: { ok: true, error: null, at: null },
  bakery: { ok: true, error: null, at: null },
  agents: [],
  queue: [],
  builds: [],
  tests: [],
  coming: [],
  unread: [],
  ...over,
});

/** A sentence of plain words and links as the text it reads as. */
export const sayText = (say: Say): string => say.map((part) => (typeof part === 'string' ? part : part.text)).join('');
