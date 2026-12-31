/** Turns the console model plus Jenkins' own stage data into the view models. Pure, so the parsers are tested on real logs. */
import { cacheHitRate, isBitbake, parseBitbake, parseCachePush, type BitbakeProgress } from './parse/bitbake';
import type { ConsoleModel, StageLog, StepLog } from './parse/console';
import { countOutcomes, isPytest, parsePytest } from './parse/pytest';
import type { Artifact, BuildView, JunitCase, JunitCaseDetail, LaneView, RunState, StageView, StepView } from './types';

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
export function analyseStep(step: StepLog, open: boolean, stageFailed: boolean): StepView {
	const lines = step.lines;
	const times = lines.map((l) => l.t).filter((t): t is number => t !== null);
	const base = { id: step.id, tool: step.tool, command: step.command, lineCount: lines.length, startedAt: times[0] ?? null, endedAt: open ? null : (times.at(-1) ?? null) };

	if (isBitbake(lines)) {
		const bitbake = parseBitbake(lines);
		const failed = bitbake.failedTasks.length > 0 || (bitbake.summary?.failed ?? 0) > 0 || (bitbake.errorCount > 0 && !open);
		const state: RunState = failed ? 'failed' : open && bitbake.phase !== 'finished' ? 'running' : bitbake.summary ? 'passed' : open ? 'running' : 'unknown';
		return { ...base, kind: 'bitbake', state, bitbake, pytest: null, tail: [], cachePush: null };
	}
	if (isPytest(lines)) {
		const pytest = parsePytest(lines);
		const counts = countOutcomes(pytest);
		const failed = counts.failed + counts.error > 0;
		const state: RunState = pytest.summary ? (failed ? 'failed' : 'passed') : open ? 'running' : failed ? 'failed' : 'unknown';
		return { ...base, kind: 'pytest', state, bitbake: null, pytest, tail: [], cachePush: null };
	}
	const state: RunState = open ? 'running' : stageFailed ? 'failed' : 'passed';
	return { ...base, kind: 'other', state, bitbake: null, pytest: null, tail: lines.slice(-TAIL).map((l) => l.text), cachePush: parseCachePush(lines) };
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

		const stages: StageView[] = logStages.map((s: StageLog, i) => {
			const w = wfById.get(String(s.id)) ?? wfByName.get(s.name);
			const last = i === logStages.length - 1;
			let stageState: RunState;
			if (w) stageState = stageStatus(w.status);
			else if (s.skipped) stageState = 'skipped';
			else stageState = build.building && last ? 'running' : s.steps.length ? 'unknown' : 'skipped';
			const steps = s.steps.map((step, j) =>
				this.step(job, build.number, step, stageState === 'running' && j === s.steps.length - 1, stageState === 'failed' && j === s.steps.length - 1)
			);
			const bitbakeMachine = steps.find((x) => x.bitbake?.machine)?.bitbake?.machine ?? null;
			const lane = s.branch ?? bitbakeMachine ?? (params.BENCH_MACHINE && params.BENCH_MACHINE !== 'all' ? params.BENCH_MACHINE : null);
			const firstTime = steps.map((x) => x.startedAt).find((t) => t !== null) ?? null;
			return {
				id: s.id, name: s.name, lane, agent: s.agent, state: stageState,
				startedAt: w?.startTimeMillis ?? firstTime,
				durationMs: w && stageState !== 'running' ? w.durationMillis : null,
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
			failureLines: failureLines.slice(0, 30)
		};
	}
}

function worst(states: RunState[]): RunState {
	const live = states.filter((s) => s !== 'skipped');
	if (!live.length) return 'skipped';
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
	const cases: JunitCase[] = report.suites.flatMap((s) =>
		s.cases.map((c) => ({
			group: c.className,
			name: c.name,
			state: (c.status === 'PASSED' || c.status === 'FIXED' ? 'passed' : c.status === 'SKIPPED' ? 'skipped' : 'failed') as JunitCase['state'],
			durationMs: Math.round(c.duration * 1000),
			more: Boolean(c.errorDetails || c.errorStackTrace || c.stdout || c.stderr)
		}))
	);
	return { total: cases.length, failed: cases.filter((c) => c.state === 'failed').length, skipped: cases.filter((c) => c.state === 'skipped').length, cases };
}

export function junitDetail(report: JunitReport, index: number): JunitCaseDetail | null {
	const c = report.suites.flatMap((s) => s.cases)[index];
	if (!c) return null;
	return { detail: c.errorDetails ?? c.errorStackTrace ?? null, stdout: [c.stdout, c.stderr].filter(Boolean).join('\n') || null };
}
