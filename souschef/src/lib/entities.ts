/** A Jenkins run is not a thing the pages show. Its stages become builds and test runs, read from here. */
import { listTests, count, totalOf, unnamedFailures } from './tests';
import { itemKey, type BuildItem, type ComingItem, type BuildView, type RunState, type StageView, type StepView, type Suite, type TestRunItem } from './types';
import { cap, pct, plural, stepName } from './words';

export const BOARD_NONE = 'unknown';
export const boardParam = (board: string | null) => board ?? BOARD_NONE;
export const boardOf = (param: string) => (param === BOARD_NONE ? null : param);

/** The key under which a test run is addressed: its suite directory, with `~2` for a second run of the same one. */
export function suiteDir(step: StepView): string {
	const tokens = /\bpytest\b((?:\s+\S+)*)/.exec(step.command)?.[1].trim().split(/\s+/) ?? [];
	const first = tokens.find((t) => t && !t.startsWith('-'));
	return first?.replace(/\/$/, '').split('/').pop() ?? 'tests';
}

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

export function derive(v: BuildView, isBoardAgent: (agent: string | null) => boolean): Derived {
	const builds: BuildItem[] = [];
	const tests: TestRunItem[] = [];
	const seenDir = new Map<string, number>();
	const common = { job: v.job, number: v.number, commit: v.commit, commitMessage: v.commitMessage };

	for (const stage of v.stages) {
		if (stage.state === 'notreached') continue;
		// A stage still waiting for a machine is a build waiting if it is its board type's first; a later one (the board tests) makes no row yet.
		const waiting = stage.agent === null && !stage.steps.length;
		if (waiting && v.stages.some((x) => x.lane === stage.lane && x.id < stage.id && x.steps.length)) continue;
		const board = stage.lane;
		const bake = stage.steps.filter((s) => s.bitbake);
		const pytest = stage.steps.filter((s) => s.pytest);
		const onBoard = isBoardAgent(stage.agent);
		const from = stage.waitedMs ? stage.firstStepAt : stage.startedAt;

		// A stage that built, or that did nothing but stop on a builder, is a build.
		if (bake.length || (!pytest.length && !onBoard)) {
			const lastWork = [...bake, ...stage.steps.filter((s) => s.cachePush)].sort((a, b) => (a.lastAt ?? 0) - (b.lastAt ?? 0)).at(-1);
			const state: RunState = !bake.length ? (stage.state === 'running' ? 'running' : 'failed') : worst(bake.map((s) => s.state));
			const buildDone = state !== 'running';
			const ended = buildDone ? (lastWork?.lastAt ?? stage.endedAt) : null;
			const tail = stage.steps.some((s) => s.state === 'running') ? stage.steps.findLast((s) => s.state === 'running') : undefined;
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
				agent: stage.agent, runRunning: v.state === 'running', verdict, progress: tasks ? pct(tasks.done, tasks.total) : null, tasks, cache,
				image: v.lanes.find((l) => l.machine === board)?.artifacts[0] ?? null,
				stepIds: [...bake, ...stage.steps.filter((s) => s.cachePush)].map((s) => s.id), tests: [], siblings: []
			});
		}

		// Each pytest session is a test run. A board stage that stopped before pytest is a failed one.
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
			const suite: Suite = onBoard ? 'board' : 'host';
			const state = step.state;
			const cur = list.find((t) => t.state === 'running');
			let verdict: string;
			if (state === 'running') verdict = `${cap(suite)} tests, ${done} of ${total ?? '?'} done${failedN ? `, ${failedN} failed` : ''}`;
			else if (state === 'failed') verdict = `${failedN} of ${sum ? Object.entries(sum).filter(([k]) => ['passed', 'failed', 'error', 'skipped', 'xfailed', 'xpassed'].includes(k)).reduce((a, [, v]) => a + v, 0) : list.length} ${suite} tests failed`;
			else verdict = `${plural(sum?.passed ?? count(list, 'passed'), `${suite} test`)} passed`;
			const first = step.startedAt;
			tests.push({
				...common, runRunning: v.state === 'running', board, suite, dir: times > 1 ? `${dir0}~${times}` : dir0, stageId: stage.id, stepId: step.id, state, stoppedAt: null,
				startedAt: first, waitedMs: pytest[0] === step && !(bake.length) ? stage.waitedMs : 0, endedAt: step.endedAt, durationMs: step.endedAt && first ? step.endedAt - first : null,
				agent: stage.agent, verdict, progress: state === 'running' && total ? pct(done, total) : null,
				counts: { passed: sum?.passed ?? count(list, 'passed'), failed: failedN, skipped: sum?.skipped ?? count(list, 'skipped'), done, total },
				failing, current: cur ? { name: cur.name ?? cur.suite, tag: cur.tag, startedAt: cur.t0 } : null, build: null
			});
		}
		if (onBoard && !pytest.length) {
			const state: RunState = stage.state === 'running' ? 'running' : 'failed';
			const last = stage.steps.findLast((s) => s.state === 'running') ?? stage.steps.at(-1);
			tests.push({
				...common, runRunning: v.state === 'running', board, suite: 'board', dir: 'target_suite', stageId: stage.id, stepId: null, state, stoppedAt: state === 'failed' ? stoppedAt(stage) : null,
				startedAt: from, waitedMs: stage.waitedMs, endedAt: stage.endedAt, durationMs: stage.endedAt && from ? stage.endedAt - from : null, agent: stage.agent,
				verdict: state === 'failed' ? stoppedAt(stage) : `Getting the board ready${last ? `: ${stepName(last.command)}` : ''}`, progress: null,
				counts: { passed: 0, failed: 0, skipped: 0, done: 0, total: null }, failing: [], current: null, build: null
			});
		}
	}

	// Link what belongs together: a test run to the build of its board in the same run, and the run's other parts to each other.
	for (const t of tests) {
		const b = builds.find((x) => x.board === t.board);
		if (b) {
			t.build = itemKey(b.job, b.number, b.board);
			b.tests.push(`${t.dir}`);
		}
	}
	for (const b of builds) b.siblings = [...builds.filter((x) => x !== b).map((x) => ({ kind: 'build' as const, key: x.board ?? BOARD_NONE, board: x.board })), ...tests.filter((t) => t.board !== b.board).map((t) => ({ kind: 'test' as const, key: `${t.board ?? BOARD_NONE}/${t.dir}`, board: t.board }))];
	return { builds, tests, coming: v.state === 'running' ? comingOf(v, builds, tests) : [] };
}

const partName = { build: 'build', host: 'host tests', board: 'board tests' } as const;

/** The parts the plan names that have not started, with what holds each. Nothing is added to a run that declared no plan. */
function comingOf(v: BuildView, builds: BuildItem[], tests: TestRunItem[]): ComingItem[] {
	const out: ComingItem[] = [];
	for (const lane of v.plan?.lanes ?? []) {
		const item = (part: string) => (part === 'build' ? builds.find((b) => b.board === lane.board) : tests.find((t) => t.board === lane.board && t.suite === part));
		const items = lane.parts.map((p) => item(p));
		const failedAt = items.findIndex((s) => s?.state === 'failed');
		lane.parts.forEach((part, i) => {
			if (items[i]) return;
			const mk = (kind: ComingItem['holder']['kind'], text: string, reason: string): ComingItem => ({ job: v.job, number: v.number, board: lane.board, part, startedAt: v.startedAt, reason, holder: { kind, text } });
			if (failedAt >= 0 && failedAt < i) {
				out.push(mk('skipped', `will not run, the ${partName[lane.parts[failedAt]]} failed`, 'Will not run'));
				return;
			}
			const above = i > 0 ? items[i - 1] : undefined;
			const aboveName = i > 0 ? partName[lane.parts[i - 1]] : '';
			const unfinished = lane.parts.slice(0, i).filter((_, j) => !items[j] || items[j]!.state === 'running').map((p) => partName[p]);
			const reason = unfinished.length ? `Waits for its ${unfinished.join(' and ')}` : part === 'board' ? 'Waits for the board' : 'Waits for the machine';
			if (i > 0 && (!above || above.state === 'running')) out.push(mk('after', `after the ${aboveName}`, reason));
			else out.push(mk('turn', reason, reason));
		});
	}
	return out;
}
