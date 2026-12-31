/** Turns a console log plus Jenkins' own stage data into the view models. Pure, so the parsers are tested on real logs. */
import { cacheHitRate, isBitbake, parseBitbake, parseCachePush } from './parse/bitbake';
import { segment, type ConsoleLog, type Line } from './parse/console';
import { countOutcomes, isPytest, parsePytest } from './parse/pytest';
import type { Artifact, BuildView, JunitCase, RunState, StageView, StepView } from './types';

export interface WorkflowStage {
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

export interface Parts {
	job: string;
	build: JenkinsBuild;
	log: string;
	stages: WorkflowStage[] | null;
	artifacts: Artifact[];
	junit: BuildView['junit'];
}

const TAIL = 12;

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

function stepFrom(index: number, step: { tool: string; command: string; lines: Line[] }, open: boolean, stageFailed: boolean): StepView {
	const lines = step.lines;
	const times = lines.map((l) => l.t).filter((t): t is number => t !== null);
	const base = {
		index, tool: step.tool, command: step.command, lineCount: lines.length,
		startedAt: times[0] ?? null, endedAt: open ? null : (times.at(-1) ?? null)
	};
	const tail = (): string[] => lines.slice(-TAIL).map((l) => l.text);

	if (isBitbake(lines)) {
		const bitbake = parseBitbake(lines);
		const failed = bitbake.failedTasks.length > 0 || (bitbake.summary?.failed ?? 0) > 0 || (bitbake.errorCount > 0 && !open);
		const state: RunState = failed ? 'failed' : open && bitbake.phase !== 'finished' ? 'running' : bitbake.summary ? 'passed' : open ? 'running' : 'unknown';
		return { ...base, kind: 'bitbake', state, bitbake, pytest: null, tail: [] };
	}
	if (isPytest(lines)) {
		const pytest = parsePytest(lines);
		const counts = countOutcomes(pytest);
		const failed = counts.failed + counts.error > 0;
		const state: RunState = pytest.summary ? (failed ? 'failed' : 'passed') : open ? 'running' : failed ? 'failed' : 'unknown';
		return { ...base, kind: 'pytest', state, bitbake: null, pytest, tail: [] };
	}
	const state: RunState = open ? 'running' : stageFailed ? 'failed' : 'passed';
	return { ...base, kind: 'other', state, bitbake: null, pytest: null, tail: tail() };
}

export function analyse(parts: Parts): { view: BuildView; log: ConsoleLog } {
	const { build } = parts;
	const log = segment(parts.log);
	const state = resultState(build.result, build.building);
	const wf = new Map((parts.stages ?? []).map((s) => [s.name, s]));

	const stages: StageView[] = log.stages.map((s, i) => {
		const w = wf.get(s.name);
		const last = i === log.stages.length - 1;
		let stageState: RunState;
		if (w) stageState = stageStatus(w.status);
		else if (s.skipped) stageState = 'skipped';
		else stageState = build.building && last ? 'running' : s.steps.length ? 'unknown' : 'skipped';
		if (s.skipped && stageState === 'unknown') stageState = 'skipped';
		const steps = s.steps.map((step, j) =>
			stepFrom(j, step, stageState === 'running' && j === s.steps.length - 1, stageState === 'failed' && j === s.steps.length - 1)
		);
		const firstTime = s.steps.flatMap((x) => x.lines.map((l) => l.t)).find((t) => t !== null) ?? null;
		return {
			name: s.name, agent: s.agent, state: stageState,
			startedAt: w?.startTimeMillis ?? firstTime,
			durationMs: w ? w.durationMillis : null,
			steps
		};
	});

	const bitbakeSteps = stages.flatMap((s) => s.steps).filter((s) => s.bitbake);
	const first = bitbakeSteps[0]?.bitbake ?? null;
	const sstate = first?.sstate ?? null;
	const cache = first
		? {
				hitRate: cacheHitRate(sstate),
				wanted: sstate?.wanted ?? 0,
				reused: (sstate?.local ?? 0) + (sstate?.mirrors ?? 0),
				missed: sstate?.missed ?? 0,
				push: log.stages.flatMap((s) => s.steps).map((s) => parseCachePush(s.lines)).find(Boolean) ?? null
			}
		: null;

	const params = Object.fromEntries(
		build.actions.flatMap((a) => a.parameters ?? []).map((p) => [p.name, String(p.value)])
	);
	const machine = params.BENCH_MACHINE ?? first?.machine ?? bitbakeSteps.find((s) => s.bitbake?.machine)?.bitbake?.machine ?? null;
	const revision = build.actions.find((a) => a.lastBuiltRevision)?.lastBuiltRevision?.SHA1 ?? log.commit;

	const failureLines: string[] = [];
	if (state === 'failed') {
		for (const step of stages.flatMap((s) => s.steps)) {
			for (const t of step.pytest?.tests ?? []) if (t.outcome === 'failed' || t.outcome === 'error') failureLines.push(`${t.id}${t.message ? ` - ${t.message}` : ''}`);
			if (step.bitbake) failureLines.push(...step.bitbake.errors.slice(0, 5));
		}
		if (!failureLines.length) failureLines.push(...log.outside.map((l) => l.text).filter((t) => t.startsWith('ERROR:')));
	}

	const view: BuildView = {
		job: parts.job, number: build.number, state,
		startedAt: build.timestamp,
		durationMs: build.building ? null : build.duration,
		estimatedMs: build.estimatedDuration && build.estimatedDuration > 0 ? build.estimatedDuration : null,
		cause: build.actions.flatMap((a) => a.causes ?? [])[0]?.shortDescription ?? null,
		params, machine, commit: revision, commitMessage: log.commitMessage,
		stages, artifacts: parts.artifacts, junit: parts.junit, cache,
		warnings: new Set(bitbakeSteps.flatMap((s) => s.bitbake!.warnings)).size,
		errors: new Set(bitbakeSteps.flatMap((s) => s.bitbake!.errors)).size,
		failureLines: failureLines.slice(0, 30)
	};
	return { view, log };
}

export function junitCases(report: { suites: Array<{ cases: Array<{ className: string; name: string; status: string; duration: number; errorDetails: string | null; errorStackTrace: string | null; stdout: string | null; stderr: string | null }> }> }): BuildView['junit'] {
	const cases: JunitCase[] = report.suites.flatMap((s) =>
		s.cases.map((c) => {
			return {
				group: c.className,
				name: c.name,
				state: (c.status === 'PASSED' || c.status === 'FIXED' ? 'passed' : c.status === 'SKIPPED' ? 'skipped' : 'failed') as JunitCase['state'],
				durationMs: Math.round(c.duration * 1000),
				detail: c.errorDetails ?? c.errorStackTrace ?? null,
				stdout: [c.stdout, c.stderr].filter(Boolean).join('\n') || null
			};
		})
	);
	return {
		total: cases.length,
		failed: cases.filter((c) => c.state === 'failed').length,
		skipped: cases.filter((c) => c.state === 'skipped').length,
		cases
	};
}
