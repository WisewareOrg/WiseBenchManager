/** View models shared by the server (which builds them) and the pages (which render them). */
import type { BitbakeProgress } from './parse/bitbake';
import type { PytestRun } from './parse/pytest';

/** `notreached` is a stage that never got an agent or a step, because an earlier one failed or it is still to come. */
export type RunState =
  'queued' | 'running' | 'passed' | 'failed' | 'unstable' | 'aborted' | 'skipped' | 'notreached' | 'unknown';

/** Everything the run page needs to draw a step, with bulk text (test output, warnings) left out; see `StepDetail`. */
export interface StepView {
  /** The pipeline node id; stable for the life of the build. */
  id: number;
  tool: string;
  command: string;
  kind: 'bitbake' | 'pytest' | 'other';
  lineCount: number;
  startedAt: number | null;
  endedAt: number | null;
  /** Time of the step's last output line, running or not. */
  lastAt: number | null;
  state: RunState;
  bitbake: BitbakeProgress | null;
  pytest: PytestRun | null;
  /** Last lines of a step that is neither bitbake nor pytest. */
  tail: string[];
  /** What a cache-push step reported, if this is one. */
  cachePush: BitbakeProgress['cachePush'];
}

/** The same step with the bulk text included, fetched when someone opens it. */
export type StepDetail = StepView;

/** One stage of a run: where it ran, when, and the steps in it. */
export interface StageView {
  id: number;
  name: string;
  /** The board type this stage works on; null when it cannot be told. */
  lane: string | null;
  agent: string | null;
  /** What the stage checked out; null when its log does not say. */
  commit: string | null;
  commitMessage: string | null;
  state: RunState;
  /** When Jenkins started the stage; it may then wait for a machine. */
  startedAt: number | null;
  /** When the stage's first step began: the work starts here. */
  firstStepAt: number | null;
  /** Time between the two when over 20 s, else 0. */
  waitedMs: number;
  /** When it ended; null while running or not reached. */
  endedAt: number | null;
  durationMs: number | null;
  steps: StepView[];
}

/** A file a run archived. */
export interface Artifact {
  name: string;
  path: string;
  size: number | null;
}

/** A run's work for one board type. A run holds one lane per board type it covers. */
export interface LaneView {
  machine: string | null;
  state: RunState;
  startedAt: number | null;
  durationMs: number | null;
  stages: string[];
  /** Over all of the lane's BitBake calls: how much of what the build wanted came from the cache. */
  cache: {
    hitRate: number | null;
    wanted: number;
    reused: number;
    missed: number;
    push: BitbakeProgress['cachePush'];
  } | null;
  /** Summed over the lane's pytest steps; planned is the number the suites selected to run. */
  tests: { passed: number; failed: number; skipped: number; planned: number } | null;
  artifacts: Artifact[];
  /** Agents of the lane's stages, for finding the one that ran on a board. */
  agents: Array<{ stage: string; agent: string; state: RunState }>;
}

/** A Jenkins run as the run page draws it. */
export interface BuildView {
  job: string;
  number: number;
  state: RunState;
  startedAt: number;
  durationMs: number | null;
  estimatedMs: number | null;
  cause: string | null;
  params: Record<string, string>;
  commit: string | null;
  commitMessage: string | null;
  lanes: LaneView[];
  stages: StageView[];
  artifacts: Artifact[];
  junit: { total: number; failed: number; skipped: number } | null;
  warnings: number;
  errors: number;
  failureLines: string[];
  /** The plan the pipeline declared, or null when it declared none. */
  plan: Plan | null;
}

/** A Jenkins agent and what it is doing. */
export interface AgentView {
  name: string;
  labels: string[];
  state: 'busy' | 'idle' | 'offline';
  offlineReason: string | null;
  running: { job: string; number: number; display: string } | null;
}

/** A run waiting in the queue and why. */
export interface QueueItem {
  id: number;
  job: string;
  why: string;
  since: number;
  stuck: boolean;
}

/** Whether a source answers; the data shown may be older than `at` when it does not. */
export interface Health {
  ok: boolean;
  error: string | null;
  /** While not ok: when the data shown was last read successfully. Null while ok. */
  at: number | null;
}

/** Everything the pages show at one moment, as the server makes it. */
export interface Snapshot {
  /** Server time when this was made. */
  now: number;
  jenkins: Health;
  /** Null when no bakery is configured. */
  bakery: Health | null;
  agents: AgentView[];
  queue: QueueItem[];
  builds: BuildItem[];
  tests: TestRunItem[];
  /** Parts still to come of runs that are running. */
  coming: ComingItem[];
}

/** What the cache service reports. */
interface CacheData {
  instance: import('./server/bakery').Instance | null;
  projects: Array<{
    slug: string;
    name: string;
    usage: Array<import('./server/bakery').BackendUsage> | null;
    backends: Array<import('./server/bakery').BackendConfig> | null;
  }>;
  gcActivity: Array<import('./server/bakery').GcActivityRun> | null;
  gcRuns: Array<import('./server/bakery').GcRun> | null;
}

/** The cache service's health with the data last read from it. */
export interface CacheSnapshot {
  health: Health;
  data: CacheData | null;
}

/** One image stage for one board type in one Jenkins run: its BitBake steps, cache push and archived image. */
export interface BuildItem {
  job: string;
  number: number;
  /** The board type; null when it cannot be told. */
  board: string | null;
  stageId: number;
  state: RunState;
  /** "Stopped at checkout" when the stage stopped before BitBake started. */
  stoppedAt: string | null;
  startedAt: number | null;
  waitedMs: number;
  endedAt: number | null;
  durationMs: number | null;
  agent: string | null;
  commit: string | null;
  commitMessage: string | null;
  /** Words: where it is or how it ended. */
  verdict: string;
  /** 0 to 100 while BitBake counts tasks; else null. */
  progress: number | null;
  tasks: { done: number; total: number; running: number } | null;
  cache: LaneView['cache'];
  image: Artifact | null;
  /** The Jenkins run is still running, so this part belongs in the grouped list until the run ends. */
  runRunning: boolean;
  /** What the pipeline calls it, or "Build" when the run declared nothing. */
  label: string;
  /** The agent label the pipeline said it needs, when it was matched to a declared step. */
  runsOn: string | null;
  /** Position among the lane's declared steps; runs that declared none are ordered by when they started. */
  order: number;
  stepIds: number[];
  /** The test runs of the same Jenkins run and board type, which ran on this build's image. */
  tests: string[];
  /** The Jenkins run's other board types, as `board` strings. */
  siblings: Array<{ kind: 'build' | 'test'; key: string; board: string | null }>;
}

/** One pytest session against one image, on the builder (host) or on a board. */
export interface TestRunItem {
  job: string;
  number: number;
  board: string | null;
  /** What the pipeline calls it, or the suite's own name, humanised, when the run declared nothing. */
  label: string;
  runsOn: string | null;
  order: number;
  /** The directory pytest was pointed at; `~2` is appended when a run holds it twice. It addresses the page. */
  dir: string;
  stageId: number;
  /** Null when the stage stopped before pytest started. */
  stepId: number | null;
  state: RunState;
  stoppedAt: string | null;
  runRunning: boolean;
  startedAt: number | null;
  waitedMs: number;
  endedAt: number | null;
  durationMs: number | null;
  agent: string | null;
  commit: string | null;
  commitMessage: string | null;
  verdict: string;
  progress: number | null;
  counts: { passed: number; failed: number; skipped: number; done: number; total: number | null };
  failing: Array<{ id: string; name: string; tag: string | null }>;
  /** One entry per test in the order they ran: what the strip in a list draws, width being the time it took. */
  cells: Array<{ state: 'passed' | 'failed' | 'skipped' | 'running'; ms: number | null }>;
  current: { name: string; tag: string | null; startedAt: number | null } | null;
  /** The build whose image this ran; null when it is not known. */
  build: string | null;
}

/** What the pipeline declared about one step. Souschef reads these facts; it does not infer them from names. */
export interface PlanStep {
  id: string;
  kind: 'build' | 'test' | 'other';
  label: string;
  /** The Jenkins agent label the step needs, when the pipeline says. */
  runsOn: string | null;
  /** Ids of the steps it follows; the step above it when the pipeline says nothing. */
  after: string[];
}

/**
 * What the pipeline declared at its start: per lane (a board type, or whatever the project runs in parallel), its steps
 * in order.
 */
export interface Plan {
  lanes: Array<{ lane: string; steps: PlanStep[] }>;
}

/** A declared step that has not started. It is known from the plan, never guessed. */
export interface ComingItem {
  job: string;
  number: number;
  board: string;
  step: string;
  kind: PlanStep['kind'];
  label: string;
  order: number;
  runsOn: string | null;
  startedAt: number;
  /** Words: what it waits for, for lists that have no machine to name. */
  reason: string;
  /** What holds it now: a step above, its own turn (the machine is named by whoever shows it), or a failure. */
  holder: { kind: 'after' | 'turn' | 'skipped'; text: string };
}

/** The key one build or test run goes by, from its job, number and board type. */
export const itemKey = (job: string, number: number, board: string | null): string =>
  `${job}#${String(number)}:${board ?? 'unknown'}`;

/** What the test run page holds. */
export interface TestPage {
  run: TestRunItem;
  step: StepView | null;
  build: BuildItem | null;
  /** The Jenkins run's other builds and test runs, to link to. */
  others: Array<{
    kind: 'build' | 'test';
    label: string;
    board: string | null;
    dir: string | null;
    verdict: string;
    state: RunState;
  }>;
  jenkinsLink: string | null;
}

/** What the build page holds. */
export interface BuildPage {
  build: BuildItem;
  steps: StepView[];
  tests: TestRunItem[];
  /** Test runs of this image that have not started. */
  coming: ComingItem[];
  others: TestPage['others'];
  jenkinsLink: string | null;
}
