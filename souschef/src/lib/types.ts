/** What the server answers, as the pages read it. The Go server's types of the same names are the other half. */

/** How far something has got. */
interface Count {
  done: number;
  total: number;
}

/** What a push of new objects to the cache reported. */
interface CachePush {
  scanned: number;
  uploaded: number;
  present: number;
  failed: number;
}

/** Where a BitBake call stands, as far as its console says. */
interface BitbakeProgress {
  phase: 'starting' | 'parsing recipes' | 'initialising tasks' | 'setscene' | 'running tasks' | 'finished';
  parse: { files: number; cached: number; parsed: number } | null;
  sstate: { wanted: number; local: number; mirrors: number; missed: number; current: number } | null;
  setscene: Count | null;
  tasks: Count | null;
  summary: { attempted: number; notRerun: number; failed: number } | null;
  running: Array<{ recipe: string; task: string; since: number | null }>;
  failedTasks: string[];
  /** The first few warnings and errors; the counts are of all. */
  warnings: string[];
  errors: string[];
  warningCount: number;
  errorCount: number;
}

/** How one test ended, or `running` while it has not. */
export type Outcome = 'passed' | 'failed' | 'skipped' | 'error' | 'xfailed' | 'xpassed' | 'running';

/** A failure in brief: the test's docstring, the line that failed and where. */
export interface FailureSummary {
  doc: string | null;
  call: string | null;
  at: string | null;
  lines: number;
}

/** One test of a run that names its tests. */
export interface TestRow {
  id: string;
  outcome: Outcome;
  t0: number | null;
  ms: number | null;
  /** The failure's message, or the reason for a skip. */
  message: string | null;
  summary: FailureSummary | null;
  /** The last run of the same suite on the same board before this one that ran the test. */
  earlier: { job: string; number: number; failed: boolean } | null;
}

/** What a pytest session has shown so far. */
export interface PytestRun {
  deselected: number;
  /** How many tests the session will run; zero until it says. */
  selected: number;
  tests: TestRow[];
  /** Results per file, from a run that does not name its tests. */
  files: Array<{ file: string; results: Outcome[] }>;
  /** Failures that no listed test claims. */
  unnamed: Array<{ name: string; message: string | null; summary: FailureSummary | null }>;
  /** The closing line's counts; null while there is none. */
  counts: Record<string, number> | null;
}

/** `notreached` is a stage that never got an agent or a step, because an earlier one failed or it is still to come. */
export type RunState = 'running' | 'passed' | 'failed' | 'unstable' | 'aborted' | 'skipped' | 'notreached' | 'unknown';

/** One step of a run. */
export interface StepView {
  /** The pipeline node id; stable for the life of the run. */
  id: number;
  command: string;
  lineCount: number;
  startedAt: number | null;
  endedAt: number | null;
  /** Time of the step's last output line, running or not. */
  lastAt: number | null;
  state: RunState;
  bitbake: BitbakeProgress | null;
  pytest: PytestRun | null;
}

/** A file a run archived. */
export interface Artifact {
  name: string;
  path: string;
  size: number | null;
}

/** What a build wanted from the cache, over all its BitBake calls. */
interface CacheUse {
  hitRate: number | null;
  wanted: number;
  reused: number;
  missed: number;
  push: CachePush | null;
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

/** What bakery reports. */
interface CacheData {
  /** Null when the account may not read it. */
  instance: { gc_enabled: boolean; gc_interval: string; gc_grace_period: string } | null;
  projects: Array<{
    slug: string;
    usage: Array<{
      kind: string;
      objects_count: number | null;
      logical_bytes: number | null;
      measured_at: string | null;
      quota_bytes: number | null;
      retention_window: string | null;
    }> | null;
    backends: Array<{ kind: string; enabled: boolean }> | null;
  }>;
  /** How many runs of the collector are recorded. */
  collections: number;
}

/** Bakery's health with the data last read from it, and the address of its own page. */
export interface CacheSnapshot {
  health: Health;
  data: CacheData | null;
  link: string | null;
}

/** One image stage for one board type in one Jenkins run: its BitBake steps, cache push and archived image. */
export interface BuildItem {
  job: string;
  number: number;
  /** The board type; null when it cannot be told. */
  board: string | null;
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
  cache: CacheUse | null;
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
}

/** A declared step that has not started. It is known from the plan, never guessed. */
export interface ComingItem {
  job: string;
  number: number;
  board: string;
  step: string;
  kind: 'build' | 'test';
  label: string;
  order: number;
  runsOn: string | null;
  startedAt: number;
  /** Words: what it waits for, for lists that have no machine to name. */
  reason: string;
  /** What holds it now: a step above, its own turn (the machine is named by whoever shows it), or a failure. */
  holder: { kind: 'after' | 'turn' | 'skipped'; text: string };
}

/** Whether a build and a test run are of the same Jenkins run and board type: the test ran on that build's image. */
export const sameRun = (a: BuildItem | TestRunItem, b: BuildItem | TestRunItem): boolean =>
  a.job === b.job && a.number === b.number && a.board === b.board;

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
