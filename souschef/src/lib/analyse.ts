/** Turns the console model plus Jenkins' own stage data into the view models. Pure, so it is tested on real logs. */
import { cacheHitRate, type BitbakeProgress } from './parse/bitbake';
import { consoleSource, type BitbakeSource } from './parse/bitbake-source';
import type { ConsoleModel, StageLog, StepLog } from './parse/console';
import {
  countOutcomes,
  isPytest,
  parsePytest,
  summariseFailure,
  type Outcome,
  type PytestRun,
  type TestRow,
} from './parse/pytest';
import type { Artifact, BuildView, LaneView, Plan, PlanStep, RunState, StageView, StepView } from './types';

/** A stage as Jenkins' workflow API reports it. */
export interface WorkflowStage {
  id: string;
  name: string;
  status: string;
  startTimeMillis: number;
  durationMillis: number;
}

/** A build as Jenkins reports it. */
export interface JenkinsBuild {
  number: number;
  result: string | null;
  building: boolean;
  timestamp: number;
  duration: number;
  estimatedDuration?: number;
  actions: Array<{
    parameters?: Array<{ name: string; value: unknown }>;
    causes?: Array<{ shortDescription: string }>;
    /** Jenkins' own field name, `SHA1`. */
    lastBuiltRevision?: Record<'SHA1', string>;
  }>;
}

/** The test report of a build: suites of cases. */
export interface JunitReport {
  suites: Array<{
    cases: Array<{
      className: string;
      name: string;
      status: string;
      duration: number;
      errorDetails: string | null;
      errorStackTrace: string | null;
      stdout: string | null;
      stderr: string | null;
    }>;
  }>;
}

/** One case of a test report. */
type JunitCase = JunitReport['suites'][number]['cases'][number];

/** What Jenkins itself says about a build; with the console model it is everything a view is made from. */
export interface Meta {
  build: JenkinsBuild;
  stages: WorkflowStage[] | null;
  artifacts: Artifact[];
  junit: JunitReport | null;
}

const TAIL = 12;
const WAIT_MS = 20000;
const BRIEF = 200;

/** The state a Jenkins result stands for. */
function resultState(result: string | null, building: boolean): RunState {
  if (building) return 'running';
  switch (result) {
    case 'SUCCESS':
      return 'passed';
    case 'FAILURE':
      return 'failed';
    case 'UNSTABLE':
      return 'unstable';
    case 'ABORTED':
      return 'aborted';
    case 'NOT_BUILT':
      return 'skipped';
    default:
      return 'unknown';
  }
}

function stageStatus(status: string): RunState {
  switch (status) {
    case 'SUCCESS':
      return 'passed';
    case 'FAILED':
      return 'failed';
    case 'UNSTABLE':
      return 'unstable';
    case 'ABORTED':
      return 'aborted';
    case 'IN_PROGRESS':
    case 'PAUSED_PENDING_INPUT':
      return 'running';
    case 'NOT_EXECUTED':
      return 'skipped';
    default:
      return 'unknown';
  }
}

/** The state of a BitBake step from its progress. */
function bitbakeState(bitbake: BitbakeProgress, step: StepLog, open: boolean, aborted: boolean): RunState {
  if (aborted && !open && !bitbake.summary) return 'aborted';
  const failed =
    bitbake.failedTasks.length > 0 || (bitbake.summary?.failed ?? 0) > 0 || (bitbake.errorCount > 0 && !open);
  if (failed || step.failed) return 'failed';
  if (open && bitbake.phase !== 'finished') return 'running';
  if (bitbake.summary) return 'passed';
  return open ? 'running' : 'unknown';
}

/** The state of a pytest step from its run. */
function pytestState(pytest: PytestRun, step: StepLog, open: boolean, aborted: boolean): RunState {
  if (aborted && !open && !pytest.summary) return 'aborted';
  const counts = countOutcomes(pytest);
  const failed = counts.failed + counts.error > 0;
  if (pytest.summary) return failed ? 'failed' : 'passed';
  if (step.failed) return 'failed';
  if (open) return 'running';
  return failed ? 'failed' : 'unknown';
}

/** The state of a step that is neither BitBake nor pytest: only its exit status tells. */
function otherState(step: StepLog, aborted: boolean): RunState {
  if (!step.failed) return 'passed';
  return aborted ? 'aborted' : 'failed';
}

/** One step read in full: this is what the detail view returns. */
export function analyseStep(
  step: StepLog,
  open: boolean,
  aborted: boolean,
  source: BitbakeSource = consoleSource,
): StepView {
  const lines = step.lines;
  const times = lines.map((l) => l.t).filter((t): t is number => t !== null);
  const base = {
    id: step.id,
    tool: step.tool,
    command: step.command,
    lineCount: lines.length,
    startedAt: times.at(0) ?? null,
    endedAt: open ? null : (times.at(-1) ?? null),
    lastAt: times.at(-1) ?? null,
  };

  if (source.recognises(lines)) {
    const bitbake = source.progress(lines);
    const state = bitbakeState(bitbake, step, open, aborted);
    return { ...base, kind: 'bitbake', state, bitbake, pytest: null, tail: [], cachePush: null };
  }
  if (isPytest(lines)) {
    const pytest = parsePytest(lines);
    const state = pytestState(pytest, step, open, aborted);
    return { ...base, kind: 'pytest', state, bitbake: null, pytest, tail: [], cachePush: null };
  }
  const state: RunState = open ? 'running' : otherState(step, aborted);
  return {
    ...base,
    kind: 'other',
    state,
    bitbake: null,
    pytest: null,
    tail: lines.slice(-TAIL).map((l) => l.text),
    cachePush: source.cachePush(lines),
  };
}

const brief = (s: string): string => (s.length > BRIEF ? `${s.slice(0, BRIEF)}…` : s);

/** The step without the bulk text: lists are cut short and flagged so the page can ask for the rest. */
function compactStep(step: StepView): StepView {
  const bitbake = step.bitbake && {
    ...step.bitbake,
    warnings: step.bitbake.warnings.slice(0, 3).map((s) => brief(s)),
    errors: step.bitbake.errors.slice(0, 5).map((s) => brief(s)),
  };
  const pytest = step.pytest && {
    ...step.pytest,
    tests: step.pytest.tests.map((t) => ({
      ...t,
      output: [],
      failure: [],
      more: t.output.length > 0 || t.failure.length > 0,
    })),
    unnamed: step.pytest.unnamed.map((u) => ({ ...u, lines: [], more: u.lines.length > 0 })),
  };
  return { ...step, bitbake, pytest, tail: step.tail.slice(-3) };
}

/** Keeps each step's compact view until its lines change, so a live build re-reads only the step that is writing. */
export class Analyser {
  private steps = new Map<string, { lines: number; open: boolean; aborted: boolean; view: StepView }>();

  step(job: string, number: number, step: StepLog, open: boolean, aborted: boolean): StepView {
    const key = `${job}#${String(number)}:${String(step.id)}`;
    const hit = this.steps.get(key);
    if (hit?.lines === step.lines.length && hit.open === open && hit.aborted === aborted) return hit.view;
    const view = compactStep(analyseStep(step, open, aborted));
    this.steps.set(key, { lines: step.lines.length, open, aborted, view });
    return view;
  }

  forget(job: string, number: number): void {
    const prefix = `${job}#${String(number)}:`;
    for (const key of this.steps.keys()) if (key.startsWith(prefix)) this.steps.delete(key);
  }

  analyse(job: string, meta: Meta, model: ConsoleModel): BuildView {
    const { build } = meta;
    const state = resultState(build.result, build.building);
    const wfById = new Map((meta.stages ?? []).map((s) => [s.id, s]));
    const wfByName = new Map((meta.stages ?? []).map((s) => [s.name, s]));
    const logStages = model.stages();
    const branched = logStages.some((x) => x.branch !== null);

    const stages: StageView[] = logStages.map((s: StageLog) =>
      this.stageView(job, meta, s, wfById.get(String(s.id)) ?? wfByName.get(s.name), branched),
    );

    // A stage with no branch and no BitBake output (a board stage of a plain run) takes the run's only other lane.
    const known = [...new Set(stages.map((s) => s.lane).filter((l): l is string => l !== null))];
    if (known.length === 1) for (const s of stages) s.lane ??= known.at(0)!;

    const lanes = laneViews(stages, meta.artifacts);
    const allSteps = stages.flatMap((s) => s.steps);
    // The revision Jenkins records for the run is the one the pipeline script was read from; a stage's own checkout can differ.
    const revision = model.commit ?? build.actions.find((a) => a.lastBuiltRevision)?.lastBuiltRevision?.SHA1 ?? null;
    const failureLines = state === 'failed' ? failureLinesOf(allSteps, model) : [];

    return {
      job,
      number: build.number,
      state,
      startedAt: build.timestamp,
      durationMs: build.building ? null : build.duration,
      estimatedMs: positive(build.estimatedDuration),
      cause: build.actions.flatMap((a) => a.causes ?? []).at(0)?.shortDescription ?? null,
      params: paramsOf(build),
      commit: revision,
      commitMessage: model.commitMessage,
      lanes,
      stages,
      artifacts: meta.artifacts,
      junit: meta.junit ? junitSummary(meta.junit) : null,
      warnings: allSteps.reduce((n, s) => Math.max(n, s.bitbake?.warningCount ?? 0), 0),
      errors: allSteps.reduce((n, s) => Math.max(n, s.bitbake?.errorCount ?? 0), 0),
      failureLines: failureLines.slice(0, 30),
      plan: readPlan(model.plan),
    };
  }

  /** One stage of the console, with Jenkins' summary of it when there is one. */
  private stageView(job: string, meta: Meta, s: StageLog, w: WorkflowStage | undefined, branched: boolean): StageView {
    const { build } = meta;
    const reached = s.agent !== null || s.steps.length > 0;
    const over = s.ended || !build.building;
    const initial = initialState(s, w, { reached, over, branched });
    const open = initial === 'running';
    const read = s.steps.map((step, j) =>
      applyJunit(
        this.step(job, build.number, step, open && j === s.steps.length - 1, build.result === 'ABORTED'),
        meta.junit,
      ),
    );
    const { state, steps } = settleSteps(read, initial, branched && reached && over);
    const bitbakeMachine = steps.find((x) => x.bitbake?.machine)?.bitbake?.machine ?? null;
    return {
      id: s.id,
      name: s.name,
      lane: s.branch ?? bitbakeMachine,
      agent: s.agent,
      commit: s.revision?.commit ?? null,
      commitMessage: s.revision?.message ?? null,
      state,
      ...stageTimes(s, w, steps, state, { reached, branched }),
      steps,
    };
  }
}

/** The build's parameters, each as text. */
function paramsOf(build: JenkinsBuild): Record<string, string> {
  return Object.fromEntries(build.actions.flatMap((a) => a.parameters ?? []).map((p) => [p.name, String(p.value)]));
}

/** The number when it is there and above zero. */
function positive(n: number | undefined): number | null {
  return n !== undefined && n > 0 ? n : null;
}

/** The earliest of the times that are known. */
function earliest(times: Array<number | null>): number | null {
  return (
    times
      .filter((t): t is number => t !== null)
      .sort((a, b) => a - b)
      .at(0) ?? null
  );
}

/**
 * A stage's state before its steps are read. Jenkins' stage summary credits parallel branches' work to whichever stage
 * started last, so in a run with branches a stage's state comes from the console: its block closing, and what its
 * steps did.
 */
function initialState(
  s: StageLog,
  w: WorkflowStage | undefined,
  at: { reached: boolean; over: boolean; branched: boolean },
): RunState {
  if (!at.reached) return at.over ? 'notreached' : 'running';
  if (w && !at.branched) return stageStatus(w.status);
  if (s.skipped) return 'skipped';
  return at.over ? 'passed' : 'running';
}

/** A stage's state once its steps are known: in a finished run with branches the steps decide it. */
function settleSteps(read: StepView[], initial: RunState, settled: boolean): { state: RunState; steps: StepView[] } {
  let state = initial;
  let steps = read;
  if (settled && steps.some((x) => x.state === 'failed')) state = 'failed';
  else if (settled && steps.some((x) => x.state === 'aborted')) state = 'aborted';
  if (settled && state === 'passed' && steps.some((x) => x.state === 'running')) {
    steps = steps.map((x) => (x.state === 'running' ? { ...x, state: 'unknown' } : x));
  }
  return { state, steps: blameRecorder(steps, state) };
}

/** The recording step is blamed only when nothing else in the stage failed. */
function blameRecorder(steps: StepView[], state: RunState): StepView[] {
  const tail = steps.at(-1);
  if (state !== 'failed' || tail?.kind !== 'other' || tail.state !== 'passed') return steps;
  if (steps.some((x) => x.state === 'failed')) return steps;
  return [...steps.slice(0, -1), { ...tail, state: 'failed' }];
}

/** When a stage started, waited for a machine, began work and ended. */
function stageTimes(
  s: StageLog,
  w: WorkflowStage | undefined,
  steps: StepView[],
  state: RunState,
  at: { reached: boolean; branched: boolean },
): Pick<StageView, 'startedAt' | 'firstStepAt' | 'waitedMs' | 'endedAt' | 'durationMs'> {
  const firstStepAt = earliest(steps.map((x) => x.startedAt));
  const startedAt = w?.startTimeMillis ?? firstStepAt ?? s.firstAt;
  const waitedMs =
    firstStepAt !== null && startedAt !== null && firstStepAt - startedAt > WAIT_MS ? firstStepAt - startedAt : 0;
  const endedAt = endOf(s, w, state, at);
  const from = waitedMs ? firstStepAt : startedAt;
  return {
    startedAt,
    firstStepAt,
    waitedMs,
    endedAt,
    durationMs: endedAt !== null && from !== null ? endedAt - from : null,
  };
}

/** When a stage ended; null while it runs or when it was never reached. */
function endOf(
  s: StageLog,
  w: WorkflowStage | undefined,
  state: RunState,
  at: { reached: boolean; branched: boolean },
): number | null {
  if (!at.reached || state === 'running') return null;
  return at.branched || !w ? s.lastAt : w.startTimeMillis + w.durationMillis;
}

/** What failed in the steps, in words; the console's own error lines when no step names one. */
function failureLinesOf(steps: StepView[], model: ConsoleModel): string[] {
  const lines: string[] = [];
  for (const step of steps) {
    for (const t of step.pytest?.tests ?? []) {
      if (t.outcome === 'failed' || t.outcome === 'error') lines.push(`${t.id}${t.message ? ` - ${t.message}` : ''}`);
    }
    for (const u of step.pytest?.unnamed ?? []) lines.push(`${u.name}${u.message ? ` - ${u.message}` : ''}`);
    if (step.bitbake) lines.push(...step.bitbake.errors);
  }
  if (!lines.length) lines.push(...model.outside.map((l) => l.text).filter((t) => t.startsWith('ERROR:')));
  return lines;
}

const humanise = (id: string): string => id.replace(/[_-]+/g, ' ').replace(/^./, (c) => c.toUpperCase());

/** A lane of a plan line as it is written; every field is checked before use. */
interface RawLane {
  lane?: unknown;
  steps?: unknown;
  board?: unknown;
  parts?: unknown;
}

/** A step of a plan line as it is written. */
interface RawStep {
  id?: unknown;
  kind?: unknown;
  label?: unknown;
  runs_on?: unknown;
  after?: unknown;
}

const V1_NAMES = { build: 'Build', host: 'Host tests', board: 'Board tests' } as const;

/** The steps of one lane; a step without an id is skipped, and one that names nothing follows the step above it. */
function readSteps(raw: RawStep[]): PlanStep[] {
  const steps: PlanStep[] = [];
  for (const x of raw) {
    if (typeof x.id !== 'string') continue;
    const previous = steps.at(-1);
    steps.push({
      id: x.id,
      kind: x.kind === 'build' || x.kind === 'test' ? x.kind : 'other',
      label: typeof x.label === 'string' ? x.label : humanise(x.id),
      runsOn: typeof x.runs_on === 'string' ? x.runs_on : null,
      after: Array.isArray(x.after)
        ? x.after.filter((a): a is string => typeof a === 'string')
        : previous
          ? [previous.id]
          : [],
    });
  }
  return steps;
}

/** Version 1: the three parts it could name. */
function readParts(board: string, parts: Array<keyof typeof V1_NAMES>): Plan['lanes'][number] {
  return {
    lane: board,
    steps: parts.map((p, i) => ({
      id: p,
      kind: p === 'build' ? 'build' : 'test',
      label: V1_NAMES[p],
      runsOn: null,
      after: i ? [parts.at(i - 1)!] : [],
    })),
  };
}

/** One lane of a plan line, or null when it is not the expected shape or holds no step. */
function readLane(l: RawLane): Plan['lanes'][number] | null {
  if (typeof l.lane === 'string' && Array.isArray(l.steps)) {
    const steps = readSteps(l.steps as RawStep[]);
    return steps.length ? { lane: l.lane, steps } : null;
  }
  if (
    typeof l.board === 'string' &&
    Array.isArray(l.parts) &&
    l.parts.every((p) => p === 'build' || p === 'host' || p === 'board')
  ) {
    return readParts(l.board, l.parts as Array<keyof typeof V1_NAMES>);
  }
  return null;
}

/**
 * The plan line is the pipeline's own statement; anything that is not the expected shape is ignored, not repaired.
 * Version 2 names each step's kind, label, agent label and what it follows. Version 1 only listed three fixed parts;
 * it is translated so runs already recorded keep displaying. Fields it does not know are ignored.
 */
export function readPlan(text: string | null): Plan | null {
  if (!text) return null;
  try {
    const raw = JSON.parse(text) as { v?: number; lanes?: RawLane[] };
    const lanes: Plan['lanes'] = [];
    for (const l of raw.lanes ?? []) {
      const lane = readLane(l);
      if (lane) lanes.push(lane);
    }
    return lanes.length ? { lanes } : null;
  } catch {
    return null;
  }
}

function worst(states: RunState[]): RunState {
  const live = states.filter((s) => s !== 'skipped' && s !== 'notreached');
  if (!live.length) return states.includes('notreached') ? 'notreached' : 'skipped';
  for (const s of ['failed', 'aborted', 'running', 'unstable', 'unknown'] as const) if (live.includes(s)) return s;
  return 'passed';
}

/** The tests of a lane's pytest steps, added up; null when the lane ran none. */
function laneTests(steps: StepView[]): LaneView['tests'] {
  const tests = { passed: 0, failed: 0, skipped: 0, planned: 0 };
  let any = false;
  for (const step of steps) {
    if (!step.pytest) continue;
    any = true;
    const c = countOutcomes(step.pytest);
    tests.passed += c.passed + c.xfailed;
    tests.failed += c.failed + c.error + c.xpassed;
    tests.skipped += c.skipped;
    tests.planned += step.pytest.selected ?? 0;
  }
  return any ? tests : null;
}

/** How much of the image came from cache, from the lane's first BitBake step. */
function laneCache(steps: StepView[]): LaneView['cache'] {
  const first = steps.find((s) => s.bitbake)?.bitbake;
  if (!first) return null;
  return {
    hitRate: cacheHitRate(first.sstate),
    wanted: first.sstate?.wanted ?? 0,
    reused: (first.sstate?.local ?? 0) + (first.sstate?.mirrors ?? 0),
    missed: first.sstate?.missed ?? 0,
    push: steps.map((s) => s.cachePush).find(Boolean) ?? null,
  };
}

/**
 * The artifacts of a lane: all of them when it is the only one, else those named for its machine. A file naming two
 * machines, one the start of the other (`board4` and `board4-64`), belongs to the longer.
 */
function laneArtifacts(machine: string | null, machines: string[], artifacts: Artifact[]): Artifact[] {
  if (machines.length <= 1 || machine === null) return artifacts;
  const names = (a: Artifact, m: string): boolean => a.name.includes(m) || a.path.includes(m);
  return artifacts.filter(
    (a) => names(a, machine) && !machines.some((o) => o.length > machine.length && o.includes(machine) && names(a, o)),
  );
}

function laneViews(stages: StageView[], artifacts: Artifact[]): LaneView[] {
  const names = [...new Set(stages.map((s) => s.lane))];
  return names.map((machine) => {
    const mine = stages.filter((s) => s.lane === machine);
    const steps = mine.flatMap((s) => s.steps);
    const durations = mine.map((s) => s.durationMs);
    const finished = mine.every((s) => s.state !== 'running') && durations.every((d) => d !== null);
    return {
      machine,
      state: worst(mine.map((s) => s.state)),
      startedAt: earliest(mine.map((s) => s.startedAt)),
      durationMs: finished ? durations.reduce((n, d) => n + d, 0) : null,
      stages: mine.map((s) => s.name),
      cache: laneCache(steps),
      tests: laneTests(steps),
      artifacts: laneArtifacts(
        machine,
        names.filter((n): n is string => n !== null),
        artifacts,
      ),
      agents: mine.filter((s) => s.agent).map((s) => ({ stage: s.name, agent: s.agent!, state: s.state })),
    };
  });
}

/** How many cases a test report holds, and how many failed or were skipped. */
function junitSummary(report: JunitReport): NonNullable<BuildView['junit']> {
  const cases = report.suites.flatMap((x) => x.cases);
  const failed = (c: JunitCase): boolean => !['PASSED', 'FIXED', 'SKIPPED'].includes(c.status);
  return {
    total: cases.length,
    failed: cases.filter((c) => failed(c)).length,
    skipped: cases.filter((c) => c.status === 'SKIPPED').length,
  };
}

/** The first line of a failure's text. */
function firstLine(detail: string | null): string | null {
  return detail ? detail.split('\n').at(0)! : null;
}

/** The outcome a test report's status stands for. */
function junitOutcome(status: string): Outcome {
  if (status === 'PASSED' || status === 'FIXED') return 'passed';
  return status === 'SKIPPED' ? 'skipped' : 'failed';
}

/** The test files a run named, as the dotted module names a test report uses. */
function moduleNames(p: PytestRun): string[] {
  const files = p.files.length ? p.files.map((f) => f.file) : [...new Set(p.tests.map((t) => t.id.split('::').at(0)!))];
  return files.map((f) => f.replace(/\.py$/, '').replace(/\//g, '.'));
}

/** A case of the test report that the console never showed, as a test row. */
function newRow(c: JunitCase, id: string, cls: string, p: PytestRun): TestRow {
  const detail = c.errorDetails ?? c.errorStackTrace ?? null;
  const u = p.unnamed.find((x) => x.name === (cls ? `${cls}.` : '') + c.name);
  const outcome = junitOutcome(c.status);
  return {
    id,
    outcome,
    t0: null,
    t1: null,
    ms: Math.round(c.duration * 1000),
    output: [],
    failure: u?.lines ?? [],
    more: outcome === 'failed' || Boolean(c.stdout),
    summary: u?.summary ?? (outcome === 'failed' && detail ? summariseFailure(detail.split('\n')) : null),
    message: u?.message ?? firstLine(detail),
  };
}

/** One case of a test report as a test row: the console's own row (taken off `seen`) when it saw the test. */
function rowOfCase(c: JunitCase, groups: string[], p: PytestRun, seen: Map<string, TestRow>): TestRow | null {
  const group = groups.find((g) => c.className === g || c.className.startsWith(`${g}.`));
  if (!group) return null;
  const cls = c.className.slice(group.length + 1);
  const id = `${group.replace(/\./g, '/')}.py::${cls ? `${cls}::` : ''}${c.name}`;
  const have = seen.get(id);
  if (!have) return newRow(c, id, cls, p);
  seen.delete(id);
  const detail = c.errorDetails ?? c.errorStackTrace ?? null;
  return { ...have, ms: Math.round(c.duration * 1000), message: have.message ?? firstLine(detail) };
}

/** The console's own order is the order they ran in; tests only the report has (lost lines) go first. */
function inConsoleOrder(mapped: TestRow[], seenOnConsole: TestRow[]): TestRow[] {
  if (!seenOnConsole.length) return mapped;
  const known = new Set(seenOnConsole.map((t) => t.id));
  const position = (t: TestRow): number => seenOnConsole.findIndex((x) => x.id === t.id);
  return [
    ...mapped.filter((t) => !known.has(t.id)),
    ...mapped.filter((t) => known.has(t.id)).sort((a, b) => position(a) - position(b)),
  ];
}

/**
 * Once a suite has finished, the test report is the complete list: the console can lose a test (the first one, when the
 * log is read in chunks) or never name any (pytest without -v). Names, results and times come from the report; a test the
 * console also saw keeps its own output. Totals come from pytest's summary, not from counting.
 */
export function applyJunit(step: StepView, report: JunitReport | null): StepView {
  const p = step.pytest;
  if (!p || !report || !p.summary || (!p.tests.length && !p.files.length)) return step;
  const groups = moduleNames(p);
  const seen = new Map(p.tests.map((t) => [t.id, t]));
  const mapped: TestRow[] = [];
  const used = new Set<string>();
  for (const c of report.suites.flatMap((x) => x.cases)) {
    const row = rowOfCase(c, groups, p, seen);
    // One report holds every parallel branch's cases, so the same test can occur once per branch: the first is taken.
    if (row && !used.has(row.id)) {
      used.add(row.id);
      mapped.push(row);
    }
  }
  if (!mapped.length) return step;
  return { ...step, pytest: { ...p, tests: inConsoleOrder(mapped, p.tests), files: [], unnamed: [] } };
}

/** The same mapping for a step read in full: failure text comes from the report when the console held none. */
export function junitFailureText(report: JunitReport, id: string): string[] | null {
  for (const c of report.suites.flatMap((x) => x.cases)) {
    const detail = c.errorStackTrace ?? c.errorDetails;
    if (detail && id.endsWith(`::${c.name}`) && id.includes(c.className.split('.').at(-1) ?? '')) {
      return detail.split('\n');
    }
  }
  return null;
}
