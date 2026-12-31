/** Builders for the view models, so a test states only what it is about. */
import type { BitbakeProgress } from '../../src/lib/parse/bitbake';
import { parsePytest } from '../../src/lib/parse/pytest';
import type { BuildView, LaneView, StageView, StepView } from '../../src/lib/types';

export const progress = (over: Partial<BitbakeProgress> = {}): BitbakeProgress => ({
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

export const stage = (over: Partial<StageView> = {}): StageView => ({
  id: 1,
  name: 'image (a)',
  lane: 'a',
  agent: 'builder',
  state: 'passed',
  startedAt: 0,
  firstStepAt: 1000,
  waitedMs: 0,
  endedAt: 9000,
  durationMs: 9000,
  steps: [],
  ...over,
});

export const lane = (over: Partial<LaneView> = {}): LaneView => ({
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
