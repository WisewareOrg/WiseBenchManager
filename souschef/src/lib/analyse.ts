/** Turns the console model plus Jenkins' own stage data into the view models. Pure, so the parsers are tested on real logs. */
import { cacheHitRate, type BitbakeProgress } from './parse/bitbake';
import { consoleSource, type BitbakeSource } from './parse/bitbake-source';
import type { ConsoleModel, StageLog, StepLog } from './parse/console';
import { countOutcomes, isPytest, parsePytest, summariseFailure, type TestRow } from './parse/pytest';
import { testName } from './words';
import type { Artifact, BuildView, LaneView, Plan, PlanStep, RunState, StageView, StepView } from './types';

export interface WorkflowStage {
	id: string;
	name: string;
	status: string;
	startTimeMillis: number;
	durationMillis: number;
}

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
		lastBuiltRevision?: { SHA1: string };
	}>;
}

export interface JunitReport {
	suites: Array<{
		cases: Array<{
			className: string; name: string; status: string; duration: number;
			errorDetails: string | null; errorStackTrace: string | null; stdout: string | null; stderr: string | null;
		}>;
	}>;
}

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

export function resultState(result: string | null, building: boolean): RunState {
	if (building) return 'running';
	switch (result) {
		case 'SUCCESS': return 'passed';
		case 'FAILURE': return 'failed';
		case 'UNSTABLE': return 'unstable';
		case 'ABORTED': return 'aborted';
		case 'NOT_BUILT': return 'skipped';
		default: return 'unknown';
	}
}

function stageStatus(status: string): RunState {
	switch (status) {
		case 'SUCCESS': return 'passed';
		case 'FAILED': return 'failed';
		case 'UNSTABLE': return 'unstable';
		case 'ABORTED': return 'aborted';
		case 'IN_PROGRESS': case 'PAUSED_PENDING_INPUT': return 'running';
		case 'NOT_EXECUTED': return 'skipped';
		default: return 'unknown';
	}
}

/** One step read in full: this is what the detail view returns. */
export function analyseStep(step: StepLog, open: boolean, stageFailed: boolean, source: BitbakeSource = consoleSource): StepView {
	const lines = step.lines;
	const times = lines.map((l) => l.t).filter((t): t is number => t !== null);
	const base = { id: step.id, tool: step.tool, command: step.command, lineCount: lines.length, startedAt: times[0] ?? null, endedAt: open ? null : (times.at(-1) ?? null), lastAt: times.at(-1) ?? null };

	if (source.recognises(lines)) {
		const bitbake = source.progress(lines);
		const failed = bitbake.failedTasks.length > 0 || (bitbake.summary?.failed ?? 0) > 0 || (bitbake.errorCount > 0 && !open);
		const state: RunState = failed || step.failed ? 'failed' : open && bitbake.phase !== 'finished' ? 'running' : bitbake.summary ? 'passed' : open ? 'running' : 'unknown';
		return { ...base, kind: 'bitbake', state, bitbake, pytest: null, tail: [], cachePush: null };
	}
	if (isPytest(lines)) {
		const pytest = parsePytest(lines);
		const counts = countOutcomes(pytest);
		const failed = counts.failed + counts.error > 0;
		const state: RunState = pytest.summary ? (failed ? 'failed' : 'passed') : step.failed ? 'failed' : open ? 'running' : failed ? 'failed' : 'unknown';
		return { ...base, kind: 'pytest', state, bitbake: null, pytest, tail: [], cachePush: null };
	}
	const state: RunState = open ? 'running' : stageFailed || step.failed ? 'failed' : 'passed';
	return { ...base, kind: 'other', state, bitbake: null, pytest: null, tail: lines.slice(-TAIL).map((l) => l.text), cachePush: source.cachePush(lines) };
}

const brief = (s: string) => (s.length > BRIEF ? `${s.slice(0, BRIEF)}…` : s);

/** The step without the bulk text: lists are cut short and flagged so the page can ask for the rest. */
export function compactStep(step: StepView): StepView {
	const bitbake = step.bitbake && { ...step.bitbake, warnings: step.bitbake.warnings.slice(0, 3).map(brief), errors: step.bitbake.errors.slice(0, 5).map(brief) };
	const pytest = step.pytest && {
		...step.pytest,
		tests: step.pytest.tests.map((t) => ({ ...t, output: [], failure: [], more: t.output.length > 0 || t.failure.length > 0 })),
		unnamed: step.pytest.unnamed.map((u) => ({ ...u, lines: [], more: u.lines.length > 0 }))
	};
	return { ...step, bitbake, pytest, tail: step.tail.slice(-3) };
}

/** Keeps each step's compact view until its lines change, so a live build re-reads only the step that is writing. */
export class Analyser {
	private steps = new Map<string, { lines: number; open: boolean; failed: boolean; view: StepView }>();

	step(job: string, number: number, step: StepLog, open: boolean, stageFailed: boolean): StepView {
		const key = `${job}#${number}:${step.id}`;
		const hit = this.steps.get(key);
		if (hit && hit.lines === step.lines.length && hit.open === open && hit.failed === stageFailed) return hit.view;
		const view = compactStep(analyseStep(step, open, stageFailed));
		this.steps.set(key, { lines: step.lines.length, open, failed: stageFailed, view });
		return view;
	}

	forget(job: string, number: number): void {
		const prefix = `${job}#${number}:`;
		for (const key of this.steps.keys()) if (key.startsWith(prefix)) this.steps.delete(key);
	}

	analyse(job: string, meta: Meta, model: ConsoleModel): BuildView {
		const { build } = meta;
		const state = resultState(build.result, build.building);
		const wfById = new Map((meta.stages ?? []).map((s) => [s.id, s]));
		const wfByName = new Map((meta.stages ?? []).map((s) => [s.name, s]));
		const logStages = model.stages();
		const params = Object.fromEntries(build.actions.flatMap((a) => a.parameters ?? []).map((p) => [p.name, String(p.value)]));

		const stages: StageView[] = logStages.map((s: StageLog) => {
			const w = wfById.get(String(s.id)) ?? wfByName.get(s.name);
			const reached = s.agent !== null || s.steps.length > 0;
			// Jenkins' stage summary credits parallel branches' work to whichever stage started last, so in a run with
			// branches a stage's state comes from the console: its block closing, and what its steps did.
			const branched = logStages.some((x) => x.branch !== null);
			const over = s.ended || !build.building;
			let stageState: RunState;
			if (!reached) stageState = over ? 'notreached' : 'running';
			else if (w && !branched) stageState = stageStatus(w.status);
			else if (s.skipped) stageState = 'skipped';
			else if (!over) stageState = 'running';
			else stageState = 'passed';
			const open = stageState === 'running';
			let steps = s.steps.map((step, j) => applyJunit(this.step(job, build.number, step, open && j === s.steps.length - 1, false), meta.junit));
			if (branched && reached && over && steps.some((x) => x.state === 'failed')) stageState = 'failed';
			if (branched && reached && over && stageState === 'passed' && steps.some((x) => x.state === 'running')) steps = steps.map((x) => (x.state === 'running' ? { ...x, state: 'unknown' as RunState } : x));
			// The recording step is blamed only when nothing else in the stage failed.
			const tail = steps.at(-1);
			if (stageState === 'failed' && tail && tail.kind === 'other' && tail.state === 'passed' && !steps.some((x) => x.state === 'failed')) steps[steps.length - 1] = { ...tail, state: 'failed' };
			const bitbakeMachine = steps.find((x) => x.bitbake?.machine)?.bitbake?.machine ?? null;
			const lane = s.branch ?? bitbakeMachine;
			const firstStepAt = steps.map((x) => x.startedAt).filter((t): t is number => t !== null).sort((a, b) => a - b)[0] ?? null;
			const startedAt = w?.startTimeMillis ?? firstStepAt ?? s.firstAt;
			const waitedMs = firstStepAt !== null && startedAt !== null && firstStepAt - startedAt > WAIT_MS ? firstStepAt - startedAt : 0;
			const endedAt = !reached || stageState === 'running' ? null : branched || !w ? (s.lastAt ?? null) : w.startTimeMillis + w.durationMillis;
			const from = waitedMs ? firstStepAt : startedAt;
			return {
				id: s.id, name: s.name, lane, agent: s.agent, state: stageState,
				startedAt, firstStepAt, waitedMs, endedAt,
				durationMs: endedAt !== null && from !== null ? endedAt - from : null,
				steps
			};
		});

		// A stage with no branch and no BitBake output (a board stage of a plain run) takes the run's only other lane.
		const known = [...new Set(stages.map((s) => s.lane).filter((l): l is string => l !== null))];
		if (known.length === 1) for (const s of stages) s.lane ??= known[0];

		const lanes = laneViews(stages, meta.artifacts);
		const allSteps = stages.flatMap((s) => s.steps);
		const revision = build.actions.find((a) => a.lastBuiltRevision)?.lastBuiltRevision?.SHA1 ?? model.commit;

		const failureLines: string[] = [];
		if (state === 'failed') {
			for (const step of allSteps) {
				for (const t of step.pytest?.tests ?? []) if (t.outcome === 'failed' || t.outcome === 'error') failureLines.push(`${t.id}${t.message ? ` - ${t.message}` : ''}`);
				for (const u of step.pytest?.unnamed ?? []) failureLines.push(`${u.name}${u.message ? ` - ${u.message}` : ''}`);
				if (step.bitbake) failureLines.push(...step.bitbake.errors);
			}
			if (!failureLines.length) failureLines.push(...model.outside.map((l) => l.text).filter((t) => t.startsWith('ERROR:')));
		}

		return {
			job, number: build.number, state, startedAt: build.timestamp,
			durationMs: build.building ? null : build.duration,
			estimatedMs: build.estimatedDuration && build.estimatedDuration > 0 ? build.estimatedDuration : null,
			cause: build.actions.flatMap((a) => a.causes ?? [])[0]?.shortDescription ?? null,
			params, commit: revision, commitMessage: model.commitMessage,
			lanes, stages, artifacts: meta.artifacts,
			junit: meta.junit ? junitSummary(meta.junit) : null,
			warnings: allSteps.reduce((n, s) => Math.max(n, s.bitbake?.warningCount ?? 0), 0),
			errors: allSteps.reduce((n, s) => Math.max(n, s.bitbake?.errorCount ?? 0), 0),
			failureLines: failureLines.slice(0, 30),
			plan: readPlan(model.plan)
		};
	}
}

const humanise = (id: string) => id.replace(/[_-]+/g, ' ').replace(/^./, (c) => c.toUpperCase());

/**
 * The plan line is the pipeline's own statement; anything that is not the expected shape is ignored, not repaired.
 * Version 2 names each step's kind, label, agent label and what it follows. Version 1 only listed three fixed parts;
 * it is translated so runs already recorded keep displaying. Fields it does not know are ignored.
 */
export function readPlan(text: string | null): Plan | null {
	if (!text) return null;
	try {
		const raw = JSON.parse(text) as { v?: number; lanes?: Array<Record<string, unknown>> };
		const lanes: Plan['lanes'] = [];
		for (const l of raw.lanes ?? []) {
			if (typeof l.lane === 'string' && Array.isArray(l.steps)) {
				const steps: PlanStep[] = [];
				for (const x of l.steps as Array<Record<string, unknown>>) {
					if (typeof x.id !== 'string') continue;
					const kind = x.kind === 'build' || x.kind === 'test' ? x.kind : 'other';
					steps.push({
						id: x.id, kind, label: typeof x.label === 'string' ? x.label : humanise(x.id),
						runsOn: typeof x.runs_on === 'string' ? x.runs_on : null,
						after: Array.isArray(x.after) ? x.after.filter((a): a is string => typeof a === 'string') : steps.length ? [steps[steps.length - 1].id] : []
					});
				}
				if (steps.length) lanes.push({ lane: l.lane, steps });
			} else if (typeof l.board === 'string' && Array.isArray(l.parts) && l.parts.every((p) => p === 'build' || p === 'host' || p === 'board')) {
				// Version 1: the three parts it could name.
				const names = { build: 'Build', host: 'Host tests', board: 'Board tests' } as const;
				const parts = l.parts as Array<keyof typeof names>;
				lanes.push({ lane: l.board, steps: parts.map((p, i) => ({ id: p, kind: p === 'build' ? 'build' : 'test', label: names[p], runsOn: null, after: i ? [parts[i - 1]] : [] })) });
			}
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

function laneViews(stages: StageView[], artifacts: Artifact[]): LaneView[] {
	const names = [...new Set(stages.map((s) => s.lane))];
	return names.map((machine) => {
		const mine = stages.filter((s) => s.lane === machine);
		const steps = mine.flatMap((s) => s.steps);
		const first: BitbakeProgress | null = steps.find((s) => s.bitbake)?.bitbake ?? null;
		const tests = { passed: 0, failed: 0, skipped: 0, planned: 0 };
		let anyTests = false;
		for (const step of steps) {
			if (!step.pytest) continue;
			anyTests = true;
			const c = countOutcomes(step.pytest);
			tests.passed += c.passed + c.xfailed;
			tests.failed += c.failed + c.error + c.xpassed;
			tests.skipped += c.skipped;
			tests.planned += step.pytest.selected ?? 0;
		}
		const durations = mine.map((s) => s.durationMs);
		const finished = mine.every((s) => s.state !== 'running') && durations.every((d) => d !== null);
		return {
			machine,
			state: worst(mine.map((s) => s.state)),
			startedAt: mine.map((s) => s.startedAt).filter((t): t is number => t !== null).sort((a, b) => a - b)[0] ?? null,
			durationMs: finished ? durations.reduce<number>((n, d) => n + (d ?? 0), 0) : null,
			stages: mine.map((s) => s.name),
			cache: first
				? {
						hitRate: cacheHitRate(first.sstate),
						wanted: first.sstate?.wanted ?? 0,
						reused: (first.sstate?.local ?? 0) + (first.sstate?.mirrors ?? 0),
						missed: first.sstate?.missed ?? 0,
						push: steps.map((s) => s.cachePush).find(Boolean) ?? null
					}
				: null,
			tests: anyTests ? tests : null,
			artifacts: names.length === 1 || machine === null ? artifacts : artifacts.filter((a) => machine && (a.name.includes(machine) || a.path.includes(machine))),
			agents: mine.filter((s) => s.agent).map((s) => ({ stage: s.name, agent: s.agent!, state: s.state }))
		};
	});
}

export function junitSummary(report: JunitReport): NonNullable<BuildView['junit']> {
	const cases = report.suites.flatMap((x) => x.cases);
	const failed = (c: JunitReport['suites'][number]['cases'][number]) => !['PASSED', 'FIXED', 'SKIPPED'].includes(c.status);
	return { total: cases.length, failed: cases.filter(failed).length, skipped: cases.filter((c) => c.status === 'SKIPPED').length };
}

/**
 * Once a suite has finished, the test report is the complete list: the console can lose a test (the first one, when the
 * log is read in chunks) or never name any (pytest without -v). Names, results and times come from the report; a test the
 * console also saw keeps its own output. Totals come from pytest's summary, not from counting.
 */
export function applyJunit(step: StepView, report: JunitReport | null): StepView {
	const p = step.pytest;
	if (!p || !report || !p.summary || (!p.tests.length && !p.files.length)) return step;
	const files = p.files.length ? p.files.map((f) => f.file) : [...new Set(p.tests.map((t) => t.id.split('::')[0]))];
	const groups = files.map((f) => f.replace(/\.py$/, '').replace(/\//g, '.'));
	const seen = new Map(p.tests.map((t) => [t.id, t]));
	const mapped: TestRow[] = [];
	for (const c of report.suites.flatMap((x) => x.cases)) {
		const group = groups.find((g) => c.className === g || c.className.startsWith(`${g}.`));
		if (!group) continue;
		const cls = c.className.slice(group.length + 1);
		const id = `${group.replace(/\./g, '/')}.py::${cls ? `${cls}::` : ''}${c.name}`;
		const u = p.unnamed.find((x) => x.name === (cls ? `${cls}.` : '') + c.name);
		const outcome = c.status === 'PASSED' || c.status === 'FIXED' ? 'passed' : c.status === 'SKIPPED' ? 'skipped' : 'failed';
		const detail = c.errorDetails ?? c.errorStackTrace ?? null;
		const ms = Math.round(c.duration * 1000);
		const have = seen.get(id);
		if (have) {
			seen.delete(id);
			mapped.push({ ...have, ms, message: have.message ?? (detail ? detail.split('\n')[0] : null) });
			continue;
		}
		mapped.push({
			id, outcome, t0: null, t1: null, ms, output: [], failure: u?.lines ?? [], more: outcome === 'failed' || Boolean(c.stdout),
			summary: u?.summary ?? (outcome === 'failed' && detail ? summariseFailure(detail.split('\n')) : null), message: u?.message ?? (detail ? detail.split('\n')[0] : null)
		});
	}
	if (!mapped.length) return step;
	// The console's own order is the order they ran in; tests only the report has (lost lines) go first.
	const known = new Set(p.tests.map((t) => t.id));
	const ordered = p.tests.length ? [...mapped.filter((t) => !known.has(t.id)), ...mapped.filter((t) => known.has(t.id)).sort((a, b) => p.tests.findIndex((x) => x.id === a.id) - p.tests.findIndex((x) => x.id === b.id))] : mapped;
	return { ...step, pytest: { ...p, tests: ordered, files: [], unnamed: [] } };
}

/** The same mapping for a step read in full: failure text comes from the report when the console held none. */
export function junitFailureText(report: JunitReport, id: string): string[] | null {
	for (const c of report.suites.flatMap((x) => x.cases)) {
		const detail = c.errorStackTrace ?? c.errorDetails;
		if (detail && id.endsWith(`::${c.name}`) && id.includes(c.className.split('.').slice(-1)[0] ?? '')) return detail.split('\n');
	}
	return null;
}
