/**
 * A Jenkins run is not a thing the pages show. Its stages become builds and test runs, read from here.
 * Nothing here knows a project's names: what a step is called, where it runs and what it follows come from the plan
 * the pipeline declared; a run that declared none shows under what Jenkins and pytest call things.
 */
import type { BitbakeProgress } from './parse/bitbake';
import { listTests, count, totalOf, unnamedFailures, type TestItem } from './tests';
import {
  itemKey,
  type BuildItem,
  type BuildView,
  type ComingItem,
  type PlanStep,
  type RunState,
  type StageView,
  type StepView,
  type TestRunItem,
} from './types';
import { cap, pct, plural, stageLabel, stepName, suiteName } from './words';

/** How a run's address names a board type that could not be told. */
const BOARD_NONE = 'unknown';
/** The board type an address names. */
export const boardOf = (param: string): string | null => (param === BOARD_NONE ? null : param);

/** The key under which a test run is addressed: the directory pytest was pointed at, with `~2` for a second run of it. */
function suiteDir(step: StepView): string {
  const tokens = /\bpytest\b((?:\s+\S+)*)/.exec(step.command)?.at(1)?.trim().split(/\s+/) ?? [];
  const first = tokens.find((t) => t && !t.startsWith('-'));
  return first?.replace(/\/$/, '').split('/').pop() ?? 'tests';
}

const slug = (s: string) =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_|_$/g, '') || 'stage';
const worst = (states: RunState[]): RunState => {
  for (const s of ['failed', 'aborted', 'running', 'unstable', 'unknown'] as const) if (states.includes(s)) return s;
  return states.length ? 'passed' : 'unknown';
};

function stoppedAt(stage: StageView): string {
  const last = stage.steps.findLast((s) => s.state === 'failed' || s.state === 'aborted') ?? stage.steps.at(-1);
  return last ? `Stopped at ${stepName(last.command)}` : 'Stopped before its first step';
}

/** The builds, test runs and coming parts of one Jenkins run. */
export interface Derived {
  builds: BuildItem[];
  tests: TestRunItem[];
  coming: ComingItem[];
}

const lower = (s: string) => s.toLowerCase();

/** The sentence for a test run, from its label and counts. */
function testVerdict(t: Pick<TestRunItem, 'state' | 'label' | 'counts' | 'stoppedAt'>): string {
  const { passed, failed, done, total } = t.counts;
  if (t.state === 'running') {
    return `${cap(t.label)}, ${String(done)} of ${String(total ?? '?')} done${failed ? `, ${String(failed)} failed` : ''}`;
  }
  if (t.state === 'aborted') {
    return `${cap(t.label)} stopped, ${String(done)} of ${String(total ?? '?')} done`;
  }
  if (t.state === 'failed') {
    return t.stoppedAt ?? `${String(failed)} of ${String(total ?? done)} ${lower(t.label)} failed`;
  }
  return `${plural(passed, 'test')} passed`;
}

/** What the items of one run share. */
interface Common {
  job: string;
  number: number;
  commit: string | null;
  commitMessage: string | null;
  runRunning: boolean;
}

/** The commit a stage checked out, or the run's when its log does not say: what the stage built or tested. */
function ownCommit(stage: StageView, common: Common): Pick<Common, 'commit' | 'commitMessage'> {
  return stage.commit
    ? { commit: stage.commit, commitMessage: stage.commitMessage ?? common.commitMessage }
    : { commit: common.commit, commitMessage: common.commitMessage };
}

/** One stage of a run, with the parts of it the items are made from. */
interface StageParts {
  v: BuildView;
  common: Common;
  stage: StageView;
  board: string | null;
  bake: StepView[];
  pytest: StepView[];
  /** When the stage's work began: after the wait for a machine, when there was one. */
  from: number | null;
  waiting: boolean;
}

/** The steps the plan declares for a lane, leaving out those that are neither a build nor a test. */
function declaredSteps(v: BuildView, lane: string | null): PlanStep[] {
  return v.plan?.lanes.find((l) => l.lane === lane)?.steps.filter((s) => s.kind !== 'other') ?? [];
}

/** How many items a lane holds so far. */
function inLane(builds: BuildItem[], tests: TestRunItem[], lane: string | null): number {
  return builds.filter((b) => b.board === lane).length + tests.filter((t) => t.board === lane).length;
}

/** The words for a build that is running. */
function runningVerdict(
  running: BitbakeProgress | null | undefined,
  tasks: BuildItem['tasks'],
  tail: StepView | undefined,
): string {
  if (!running) return tail ? stepName(tail.command) : 'Building';
  if (tasks) return `Building, ${String(Math.floor(pct(tasks.done, tasks.total)))}% of tasks done`;
  if (running.setscene) return 'Restoring from the cache';
  return `BitBake is ${running.phase}`;
}

/** The words for a build that failed in BitBake. */
function failedVerdict(bake: StepView[]): string {
  const f = bake.find((s) => s.state === 'failed')?.bitbake;
  if (!f) return 'Failed';
  const k = f.failedTasks.length;
  return `BitBake: ${k ? plural(k, 'task') + ' failed' : plural(f.errorCount, 'error')}`;
}

/** The words for a build: where it is or how it ended. */
function buildVerdict(at: StageParts, state: RunState, running: BitbakeProgress | null | undefined): string {
  const { stage, bake } = at;
  if (!bake.length) {
    if (state === 'failed' || state === 'aborted') return stoppedAt(stage);
    return at.waiting ? 'Waiting for the machine' : 'Getting ready to build';
  }
  if (state === 'running') {
    const tail = stage.steps.findLast((s) => s.state === 'running');
    return runningVerdict(running, tasksOf(running), tail);
  }
  if (state === 'failed') return failedVerdict(bake);
  if (state === 'aborted') return stoppedAt(stage);
  const rate = at.v.lanes.find((l) => l.machine === at.board)?.cache?.hitRate;
  return typeof rate === 'number' ? `Built, ${(rate * 100).toFixed(0)}% from the cache` : 'Built';
}

/** How far BitBake has counted its tasks. */
function tasksOf(running: BitbakeProgress | null | undefined): BuildItem['tasks'] {
  return running?.tasks
    ? { done: running.tasks.done, total: running.tasks.total, running: running.running.length }
    : null;
}

/** A build's state: its BitBake steps' worst, or running or failed when the stage has none. */
function buildStateOf(stage: StageView, bake: StepView[]): RunState {
  if (bake.length) return worst(bake.map((s) => s.state));
  return stage.state === 'running' || stage.state === 'aborted' ? stage.state : 'failed';
}

/** The build a stage is: its BitBake steps, or what stands in for them when it stopped before any. */
function buildOf(at: StageParts): BuildItem {
  const { v, common, stage, board, bake, from } = at;
  const cachePushes = stage.steps.filter((s) => s.cachePush);
  const lastWork = [...bake, ...cachePushes].sort((a, b) => (a.lastAt ?? 0) - (b.lastAt ?? 0)).at(-1);
  const state = buildStateOf(stage, bake);
  const ended = state !== 'running' ? (lastWork?.lastAt ?? stage.endedAt) : null;
  const running = bake.findLast((s) => s.state === 'running')?.bitbake;
  const tasks = tasksOf(running);
  const lane = v.lanes.find((l) => l.machine === board);
  return {
    ...common,
    ...ownCommit(stage, common),
    board,
    stageId: stage.id,
    state,
    stoppedAt: !bake.length && (state === 'failed' || state === 'aborted') ? stoppedAt(stage) : null,
    startedAt: from,
    waitedMs: stage.waitedMs,
    endedAt: ended,
    durationMs: ended !== null && from !== null ? ended - from : null,
    agent: stage.agent,
    label: 'Build',
    runsOn: null,
    order: 0,
    verdict: buildVerdict(at, state, running),
    progress: tasks ? pct(tasks.done, tasks.total) : null,
    tasks,
    cache: lane?.cache ?? null,
    image: lane?.artifacts.at(0) ?? null,
    stepIds: [...bake, ...cachePushes].map((s) => s.id),
    tests: [],
    siblings: [],
  };
}

/** One count of pytest's final banner; undefined when there is no banner or it does not name the count. */
function bannerCount(counts: Record<string, number> | undefined, name: string): number | undefined {
  return Object.entries(counts ?? {}).find(([word]) => word === name)?.[1];
}

/** What a test run counts: the final banner's numbers when there is one, else the tests listed. */
function countsOf(step: StepView, list: TestItem[], total: number | null, done: number): TestRunItem['counts'] {
  const sum = step.pytest?.summary?.counts;
  return {
    passed: bannerCount(sum, 'passed') ?? count(list, 'passed'),
    failed: sum ? (bannerCount(sum, 'failed') ?? 0) + (bannerCount(sum, 'error') ?? 0) : count(list, 'failed'),
    skipped: bannerCount(sum, 'skipped') ?? count(list, 'skipped'),
    done,
    total: total ?? (step.pytest?.summary ? done : null),
  };
}

/** The tests of a run that failed, as the page names them: named tests, or the failures nothing claimed. */
function failingOf(step: StepView, list: TestItem[]): TestRunItem['failing'] {
  const head = list.at(0);
  const named = head !== undefined && head.name !== null;
  return (named ? list.filter((t) => t.state === 'failed') : unnamedFailures(step))
    .slice(0, 5)
    .map((t) => ({ id: t.id, name: t.name ?? '', tag: t.tag }));
}

/** The test run a pytest step is; `times` counts the runs of the same directory so far, this one included. */
function testRunOf(at: StageParts, step: StepView, times: number): TestRunItem {
  const { common, stage, board, bake, pytest } = at;
  const dir = suiteDir(step);
  const list = listTests(step, Date.now());
  const total = totalOf(step, list);
  const done = list.filter((t) => t.state !== 'running').length;
  const cur = list.find((t) => t.state === 'running');
  return {
    ...common,
    ...ownCommit(stage, common),
    board,
    label: `${suiteName(dir)} tests`,
    runsOn: null,
    order: 0,
    dir: times > 1 ? `${dir}~${String(times)}` : dir,
    stageId: stage.id,
    stepId: step.id,
    state: step.state,
    stoppedAt: null,
    startedAt: step.startedAt,
    waitedMs: pytest.at(0) === step && !bake.length ? stage.waitedMs : 0,
    endedAt: step.endedAt,
    durationMs: step.endedAt && step.startedAt ? step.endedAt - step.startedAt : null,
    agent: stage.agent,
    verdict: '',
    progress: step.state === 'running' && total ? pct(done, total) : null,
    counts: countsOf(step, list, total, done),
    failing: failingOf(step, list),
    // A test still "running" in a step that is over was cut off, not under way.
    cells: list.map((t) => ({ state: t.state === 'running' && step.state !== 'running' ? 'skipped' : t.state, ms: t.ms })),
    current: cur ? { name: cur.name ?? cur.suite, tag: cur.tag, startedAt: cur.t0 } : null,
    build: null,
  };
}

/** A stage that is a test step by the plan and stopped before pytest started is a failed test run. */
function stoppedTestOf(at: StageParts): TestRunItem {
  const { common, stage, board, from } = at;
  const state: RunState = stage.state === 'running' || stage.state === 'aborted' ? stage.state : 'failed';
  const last = stage.steps.findLast((s) => s.state === 'running') ?? stage.steps.at(-1);
  return {
    ...common,
    ...ownCommit(stage, common),
    board,
    label: stageLabel(stage.name),
    runsOn: null,
    order: 0,
    dir: slug(stage.name),
    stageId: stage.id,
    stepId: null,
    state,
    stoppedAt: state === 'failed' || state === 'aborted' ? stoppedAt(stage) : null,
    startedAt: from,
    waitedMs: stage.waitedMs,
    endedAt: stage.endedAt,
    durationMs: stage.endedAt && from ? stage.endedAt - from : null,
    agent: stage.agent,
    verdict:
      state === 'failed' || state === 'aborted'
        ? stoppedAt(stage)
        : `Getting ready${last ? `: ${stepName(last.command)}` : ''}`,
    progress: null,
    counts: { passed: 0, failed: 0, skipped: 0, done: 0, total: null },
    failing: [],
    cells: [],
    current: null,
    build: null,
  };
}

/** What each item is called and where it stands in its lane's order: from the plan, matched by kind in sequence. */
function nameFromPlan(v: BuildView, builds: BuildItem[], tests: TestRunItem[]): void {
  const lanes = new Set([...builds.map((b) => b.board), ...tests.map((t) => t.board)]);
  for (const lane of lanes) {
    const steps = declaredSteps(v, lane);
    const own = [
      ...builds.filter((b) => b.board === lane).map((x) => ({ x, kind: 'build' as const })),
      ...tests.filter((t) => t.board === lane).map((x) => ({ x, kind: 'test' as const })),
    ].sort((a, b) => (a.x.startedAt ?? 0) - (b.x.startedAt ?? 0) || a.x.stageId - b.x.stageId);
    const used = new Set<number>();
    own.forEach(({ x, kind }, position) => {
      const at = steps.findIndex((s, i) => s.kind === kind && !used.has(i));
      if (at < 0) {
        x.order = 100 + position;
        return;
      }
      used.add(at);
      const step = steps.at(at)!;
      x.label = step.label;
      x.runsOn = step.runsOn;
      x.order = at;
    });
  }
}

/** Each test run's words, and the build whose image it ran. */
function linkTests(builds: BuildItem[], tests: TestRunItem[]): void {
  for (const t of tests) {
    t.verdict ||= testVerdict(t);
    const b = builds.find((x) => x.board === t.board);
    if (b) {
      t.build = itemKey(b.job, b.number, b.board);
      b.tests.push(t.dir);
    }
  }
}

/** Each build's links to the other builds and test runs of the same Jenkins run. */
function linkSiblings(builds: BuildItem[], tests: TestRunItem[]): void {
  for (const b of builds) {
    b.siblings = [
      ...builds
        .filter((x) => x !== b)
        .map((x) => ({ kind: 'build' as const, key: x.board ?? BOARD_NONE, board: x.board })),
      ...tests
        .filter((t) => t.board !== b.board)
        .map((t) => ({ kind: 'test' as const, key: `${t.board ?? BOARD_NONE}/${t.dir}`, board: t.board })),
    ];
  }
}

/**
 * What a stage with neither BitBake nor pytest is: the kind of step the plan says comes next, else a build when it is the
 * lane's first.
 */
function emptyKindOf(
  v: BuildView,
  items: { builds: BuildItem[]; tests: TestRunItem[] },
  board: string | null,
  first: boolean,
): 'build' | 'test' {
  const declared = declaredSteps(v, board).at(inLane(items.builds, items.tests, board))?.kind;
  if (declared === 'build' || declared === 'test') return declared;
  return first ? 'build' : 'test';
}

/**
 * Adds the build and test runs a stage is; a stage still waiting for its machine adds nothing unless it is its lane's
 * first.
 */
function addStage(
  v: BuildView,
  common: Common,
  stage: StageView,
  items: { builds: BuildItem[]; tests: TestRunItem[]; seenDir: Map<string, number> },
): void {
  if (stage.state === 'notreached') return;
  const board = stage.lane;
  const bake = stage.steps.filter((s) => s.bitbake);
  const pytest = stage.steps.filter((s) => s.pytest);
  const waiting = stage.agent === null && !stage.steps.length;
  const first = !v.stages.some((x) => x.lane === board && x.id < stage.id && x.steps.length);
  if (waiting && !first) return;
  const from = stage.waitedMs ? stage.firstStepAt : stage.startedAt;
  const at: StageParts = { v, common, stage, board, bake, pytest, from, waiting };
  const emptyKind = emptyKindOf(v, items, board, first);

  if (bake.length || (!pytest.length && emptyKind === 'build')) items.builds.push(buildOf(at));
  // Each pytest session is a test run.
  for (const step of pytest) {
    const key = `${v.job}#${String(v.number)}:${String(board)}:${suiteDir(step)}`;
    const times = (items.seenDir.get(key) ?? 0) + 1;
    items.seenDir.set(key, times);
    items.tests.push(testRunOf(at, step, times));
  }
  if (!pytest.length && !bake.length && emptyKind === 'test') items.tests.push(stoppedTestOf(at));
}

/** A Jenkins run as builds, test runs and the parts still to come. */
export function derive(v: BuildView): Derived {
  const builds: BuildItem[] = [];
  const tests: TestRunItem[] = [];
  const seenDir = new Map<string, number>();
  const common: Common = {
    job: v.job,
    number: v.number,
    commit: v.commit,
    commitMessage: v.commitMessage,
    runRunning: v.state === 'running',
  };
  for (const stage of v.stages) addStage(v, common, stage, { builds, tests, seenDir });

  nameFromPlan(v, builds, tests);
  linkTests(builds, tests);
  linkSiblings(builds, tests);
  return { builds, tests, coming: v.state === 'running' ? comingOf(v, builds, tests) : [] };
}

/** The declared steps that have not started, with what holds each. Nothing is added to a run that declared no plan. */
function comingOf(v: BuildView, builds: BuildItem[], tests: TestRunItem[]): ComingItem[] {
  const out: ComingItem[] = [];
  for (const lane of v.plan?.lanes ?? []) {
    const steps = lane.steps.filter((s) => s.kind !== 'other');
    const items = [...builds.filter((b) => b.board === lane.lane), ...tests.filter((t) => t.board === lane.lane)];
    const matched = steps.map((s, i) => items.find((x) => x.order === i && x.label === s.label));
    const failedAt = matched.findIndex((m) => m?.state === 'failed');
    steps.forEach((step: PlanStep, i) => {
      if (matched[i]) return;
      const mk = (kind: ComingItem['holder']['kind'], text: string, reason: string): ComingItem => ({
        job: v.job,
        number: v.number,
        board: lane.lane,
        step: step.id,
        kind: step.kind,
        label: step.label,
        order: i,
        runsOn: step.runsOn,
        startedAt: v.startedAt,
        reason,
        holder: { kind, text },
      });
      if (failedAt >= 0 && failedAt < i) {
        out.push(mk('skipped', `will not run, the ${lower(steps.at(failedAt)!.label)} failed`, 'Will not run'));
        return;
      }
      const follows = step.after.map((id) => steps.findIndex((s) => s.id === id)).filter((j) => j >= 0 && j !== i);
      const pending = follows
        .filter((j) => {
          const state = matched.at(j)?.state;
          return state === undefined || state === 'running';
        })
        .sort((a, b) => b - a);
      const reason = pending.length
        ? `Waits for its ${pending
            .map((j) => lower(steps.at(j)!.label))
            .reverse()
            .join(' and ')}`
        : step.runsOn
          ? `Waits for a machine labelled ${step.runsOn}`
          : 'Waits for its turn';
      out.push(
        pending.length
          ? mk('after', `after the ${lower(steps.at(pending.at(0)!)!.label)}`, reason)
          : mk('turn', reason, reason),
      );
    });
  }
  return out;
}
