/**
 * A Jenkins run is not a thing the pages show. Its stages become builds and test runs, read from here.
 * Nothing here knows a project's names: what a step is called, where it runs and what it follows come from the plan
 * the pipeline declared; a run that declared none shows under what Jenkins and pytest call things.
 */
import { listTests, count, totalOf, unnamedFailures } from './tests';
import { itemKey, type BuildItem, type BuildView, type ComingItem, type PlanStep, type RunState, type StageView, type StepView, type TestRunItem } from './types';
import { cap, pct, plural, stageLabel, stepName, suiteName } from './words';

export const BOARD_NONE = 'unknown';
export const boardParam = (board: string | null) => board ?? BOARD_NONE;
export const boardOf = (param: string) => (param === BOARD_NONE ? null : param);

/** The key under which a test run is addressed: the directory pytest was pointed at, with `~2` for a second run of it. */
export function suiteDir(step: StepView): string {
	const tokens = /\bpytest\b((?:\s+\S+)*)/.exec(step.command)?.[1].trim().split(/\s+/) ?? [];
	const first = tokens.find((t) => t && !t.startsWith('-'));
	return first?.replace(/\/$/, '').split('/').pop() ?? 'tests';
}

const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_|_$/g, '') || 'stage';
const worst = (states: RunState[]): RunState => {
	for (const s of ['failed', 'aborted', 'running', 'unstable', 'unknown'] as const) if (states.includes(s)) return s;
	return states.length ? 'passed' : 'unknown';
};

function stoppedAt(stage: StageView): string {
	const last = stage.steps.findLast((s) => s.state === 'failed') ?? stage.steps.at(-1);
	return last ? `Stopped at ${stepName(last.command)}` : 'Stopped before its first step';
}

export interface Derived {
	builds: BuildItem[];
	tests: TestRunItem[];
	coming: ComingItem[];
}

const lower = (s: string) => s.toLowerCase();

/** The sentence for a test run, from its label and counts. */
export function testVerdict(t: Pick<TestRunItem, 'state' | 'label' | 'counts' | 'stoppedAt'>): string {
	const { passed, failed, done, total } = t.counts;
	if (t.state === 'running') return `${cap(t.label)}, ${done} of ${total ?? '?'} done${failed ? `, ${failed} failed` : ''}`;
	if (t.state === 'failed') return t.stoppedAt ?? `${failed} of ${total ?? done} ${lower(t.label)} failed`;
	return `${plural(passed, 'test')} passed`;
}

export function derive(v: BuildView): Derived {
	const builds: BuildItem[] = [];
	const tests: TestRunItem[] = [];
	const seenDir = new Map<string, number>();
	const common = { job: v.job, number: v.number, commit: v.commit, commitMessage: v.commitMessage, runRunning: v.state === 'running' };
	const plan = (lane: string | null) => v.plan?.lanes.find((l) => l.lane === lane)?.steps.filter((s) => s.kind !== 'other') ?? [];
	const inLane = (lane: string | null) => builds.filter((b) => b.board === lane).length + tests.filter((t) => t.board === lane).length;

	for (const stage of v.stages) {
		if (stage.state === 'notreached') continue;
		const board = stage.lane;
		const bake = stage.steps.filter((s) => s.bitbake);
		const pytest = stage.steps.filter((s) => s.pytest);
		const from = stage.waitedMs ? stage.firstStepAt : stage.startedAt;
		const waiting = stage.agent === null && !stage.steps.length;
		const first = !v.stages.some((x) => x.lane === board && x.id < stage.id && x.steps.length);
		if (waiting && !first) continue;
		// A stage with neither BitBake nor pytest is the kind of step the plan says comes next, else a build when it is the lane's first.
		const declared = plan(board)[inLane(board)]?.kind;
		const emptyKind: 'build' | 'test' = declared === 'build' || declared === 'test' ? declared : first ? 'build' : 'test';

		if (bake.length || (!pytest.length && emptyKind === 'build')) {
			const lastWork = [...bake, ...stage.steps.filter((s) => s.cachePush)].sort((a, b) => (a.lastAt ?? 0) - (b.lastAt ?? 0)).at(-1);
			const state: RunState = !bake.length ? (stage.state === 'running' ? 'running' : 'failed') : worst(bake.map((s) => s.state));
			const ended = state !== 'running' ? (lastWork?.lastAt ?? stage.endedAt) : null;
			const tail = stage.steps.findLast((s) => s.state === 'running');
			const running = bake.findLast((s) => s.state === 'running')?.bitbake;
			const tasks = running?.tasks ? { done: running.tasks.done, total: running.tasks.total, running: running.running.length } : null;
			const cache = v.lanes.find((l) => l.machine === board)?.cache ?? null;
			let verdict: string;
			if (!bake.length) verdict = state === 'failed' ? stoppedAt(stage) : waiting ? 'Waiting for the machine' : 'Getting ready to build';
			else if (state === 'running') verdict = running ? (tasks ? `Building, ${Math.floor(pct(tasks.done, tasks.total))}% of tasks done` : running.setscene ? 'Restoring from the cache' : `BitBake is ${running.phase === 'starting' ? 'starting' : running.phase}`) : tail ? stepName(tail.command) : 'Building';
			else if (state === 'failed') {
				const f = bake.find((s) => s.state === 'failed')?.bitbake;
				const k = f?.failedTasks.length ?? 0;
				verdict = f ? `BitBake: ${k ? plural(k, 'task') + ' failed' : plural(f.errorCount, 'error')}` : 'Failed';
			} else verdict = cache?.hitRate != null ? `Built, ${(cache.hitRate * 100).toFixed(0)}% from the cache` : 'Built';
			builds.push({
				...common, board, stageId: stage.id, state, stoppedAt: !bake.length && state === 'failed' ? stoppedAt(stage) : null,
				startedAt: from, waitedMs: stage.waitedMs, endedAt: ended, durationMs: ended !== null && from !== null ? ended - from : null,
				agent: stage.agent, label: 'Build', runsOn: null, order: 0, verdict, progress: tasks ? pct(tasks.done, tasks.total) : null, tasks, cache,
				image: v.lanes.find((l) => l.machine === board)?.artifacts[0] ?? null,
				stepIds: [...bake, ...stage.steps.filter((s) => s.cachePush)].map((s) => s.id), tests: [], siblings: []
			});
		}

		// Each pytest session is a test run.
		for (const step of pytest) {
			const dir0 = suiteDir(step);
			const k = `${v.job}#${v.number}:${board}:${dir0}`;
			const times = (seenDir.get(k) ?? 0) + 1;
			seenDir.set(k, times);
			const list = listTests(step, Date.now());
			const total = totalOf(step, list);
			const done = list.filter((t) => t.state !== 'running').length;
			const sum = step.pytest?.summary?.counts;
			const failedN = sum ? (sum.failed ?? 0) + (sum.error ?? 0) : count(list, 'failed');
			const named = list.length > 0 && list[0].name !== null;
			const failing = (named ? list.filter((t) => t.state === 'failed') : unnamedFailures(step)).slice(0, 5).map((t) => ({ id: t.id, name: t.name ?? '', tag: t.tag }));
			const cur = list.find((t) => t.state === 'running');
			tests.push({
				...common, board, label: `${suiteName(dir0)} tests`, runsOn: null, order: 0, dir: times > 1 ? `${dir0}~${times}` : dir0, stageId: stage.id, stepId: step.id, state: step.state, stoppedAt: null,
				startedAt: step.startedAt, waitedMs: pytest[0] === step && !bake.length ? stage.waitedMs : 0, endedAt: step.endedAt, durationMs: step.endedAt && step.startedAt ? step.endedAt - step.startedAt : null,
				agent: stage.agent, verdict: '', progress: step.state === 'running' && total ? pct(done, total) : null,
				counts: { passed: sum?.passed ?? count(list, 'passed'), failed: failedN, skipped: sum?.skipped ?? count(list, 'skipped'), done, total: total ?? (step.pytest?.summary ? done : null) },
				failing, current: cur ? { name: cur.name ?? cur.suite, tag: cur.tag, startedAt: cur.t0 } : null, build: null
			});
		}
		// A stage that is a test step by the plan and stopped before pytest started is a failed test run.
		if (!pytest.length && !bake.length && emptyKind === 'test') {
			const state: RunState = stage.state === 'running' ? 'running' : 'failed';
			const last = stage.steps.findLast((s) => s.state === 'running') ?? stage.steps.at(-1);
			const name = stageLabel(stage.name);
			tests.push({
				...common, board, label: name, runsOn: null, order: 0, dir: slug(stage.name), stageId: stage.id, stepId: null, state, stoppedAt: state === 'failed' ? stoppedAt(stage) : null,
				startedAt: from, waitedMs: stage.waitedMs, endedAt: stage.endedAt, durationMs: stage.endedAt && from ? stage.endedAt - from : null, agent: stage.agent,
				verdict: '', progress: null, counts: { passed: 0, failed: 0, skipped: 0, done: 0, total: null }, failing: [], current: null, build: null,
				...(state === 'running' ? { stoppedAt: null } : {})
			});
			const placeholder = tests.at(-1)!;
			placeholder.verdict = state === 'failed' ? stoppedAt(stage) : `Getting ready${last ? `: ${stepName(last.command)}` : ''}`;
		}
	}

	// What each item is called and where it stands in its lane's order: from the plan, matched by kind in sequence.
	const lanes = new Set([...builds.map((b) => b.board), ...tests.map((t) => t.board)]);
	for (const lane of lanes) {
		const steps = plan(lane);
		const own = [...builds.filter((b) => b.board === lane).map((x) => ({ x, kind: 'build' as const })), ...tests.filter((t) => t.board === lane).map((x) => ({ x, kind: 'test' as const }))].sort((a, b) => (a.x.startedAt ?? 0) - (b.x.startedAt ?? 0) || a.x.stageId - b.x.stageId);
		const used = new Set<number>();
		own.forEach(({ x, kind }, position) => {
			const at = steps.findIndex((s, i) => s.kind === kind && !used.has(i));
			if (at >= 0) {
				used.add(at);
				x.label = steps[at].label;
				x.runsOn = steps[at].runsOn;
				x.order = at;
			} else x.order = 100 + position;
		});
	}
	for (const t of tests) {
		t.verdict ||= testVerdict(t);
		const b = builds.find((x) => x.board === t.board);
		if (b) {
			t.build = itemKey(b.job, b.number, b.board);
			b.tests.push(t.dir);
		}
	}
	for (const b of builds) b.siblings = [...builds.filter((x) => x !== b).map((x) => ({ kind: 'build' as const, key: x.board ?? BOARD_NONE, board: x.board })), ...tests.filter((t) => t.board !== b.board).map((t) => ({ kind: 'test' as const, key: `${t.board ?? BOARD_NONE}/${t.dir}`, board: t.board }))];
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
				job: v.job, number: v.number, board: lane.lane, step: step.id, kind: step.kind, label: step.label, order: i, runsOn: step.runsOn, startedAt: v.startedAt, reason, holder: { kind, text }
			});
			if (failedAt >= 0 && failedAt < i) return void out.push(mk('skipped', `will not run, the ${lower(steps[failedAt].label)} failed`, 'Will not run'));
			const follows = step.after.map((id) => steps.findIndex((s) => s.id === id)).filter((j) => j >= 0 && j !== i);
			const pending = follows.filter((j) => !matched[j] || matched[j]!.state === 'running').sort((a, b) => b - a);
			const reason = pending.length ? `Waits for its ${pending.map((j) => lower(steps[j].label)).reverse().join(' and ')}` : step.runsOn ? `Waits for a machine labelled ${step.runsOn}` : 'Waits for its turn';
			out.push(pending.length ? mk('after', `after the ${lower(steps[pending[0]].label)}`, reason) : mk('turn', reason, reason));
		});
	}
	return out;
}
