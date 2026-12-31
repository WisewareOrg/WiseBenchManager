/** Builders for the view models, so a test states only what it is about. */
import type { BitbakeProgress } from '../../src/lib/parse/bitbake';
import { parsePytest } from '../../src/lib/parse/pytest';
import type { Say } from '../../src/lib/lead';
import type { BuildItem, BuildView, LaneView, Snapshot, StageView, StepView, TestRunItem } from '../../src/lib/types';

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

/**
 *
 */
export const step = (over: Partial<StepView> = {}): StepView => ({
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

/**
 *
 */
export const stage = (over: Partial<StageView>): StageView => ({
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

/**
 *
 */
export const lane = (over: Partial<LaneView>): LaneView => ({
  machine: 'a',
  state: 'passed',
  startedAt: 0,
  durationMs: 1,
  stages: [],
  cache: null,
  tests: null,
  artifacts: [],
  agents: [],
  ...over,
});

/**
 *
 */
export const view = (stages: StageView[], over: Partial<BuildView> = {}): BuildView => ({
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
  ...over,
});

/** A pytest step whose console is the given lines, each stamped one second after the last. */
export const pytestStep = (command: string, texts: string[], over: Partial<StepView> = {}): StepView =>
  step({
    kind: 'pytest',
    command,
    pytest: parsePytest(texts.map((text, i) => ({ t: 1000 * (i + 1), text }))),
    ...over,
  });

/** A BitBake step with the progress given. */
export const bakeStep = (bitbake: Partial<BitbakeProgress>, over: Partial<StepView> = {}): StepView =>
  step({ kind: 'bitbake', command: 'just build', bitbake: progress(bitbake), ...over });

/** A build of one board as the lists hold it. */
export const buildItem = (over: Partial<BuildItem> = {}): BuildItem => ({
  job: 'pipe',
  number: 1,
  board: 'widget',
  stageId: 1,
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
  stepIds: [],
  tests: [],
  siblings: [],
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
  stageId: 2,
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
  build: null,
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
  now: 10_000,
  jenkins: { ok: true, error: null, at: null },
  bakery: { ok: true, error: null, at: null },
  agents: [],
  queue: [],
  builds: [],
  tests: [],
  coming: [],
  ...over,
});

/** What Jenkins calls the revision a build last built: its own field name, `SHA1`. */
export const revision = (sha: string): Record<'SHA1', string> => ({ ['SHA1']: sha });

/** A sentence of plain words and links as the text it reads as. */
export const sayText = (say: Say): string => say.map((part) => (typeof part === 'string' ? part : part.text)).join('');
