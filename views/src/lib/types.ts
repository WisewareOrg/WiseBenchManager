/** View models shared by the server (which builds them) and the pages (which render them). */
import type { BitbakeProgress } from './parse/bitbake';
import type { PytestRun } from './parse/pytest';

export type RunState = 'queued' | 'running' | 'passed' | 'failed' | 'unstable' | 'aborted' | 'skipped' | 'unknown';

export interface StepView {
	index: number;
	tool: string;
	command: string;
	kind: 'bitbake' | 'pytest' | 'other';
	lineCount: number;
	startedAt: number | null;
	endedAt: number | null;
	state: RunState;
	bitbake: BitbakeProgress | null;
	pytest: PytestRun | null;
	/** Last lines of a step that is neither bitbake nor pytest. */
	tail: string[];
}

export interface StageView {
	name: string;
	agent: string | null;
	state: RunState;
	startedAt: number | null;
	durationMs: number | null;
	steps: StepView[];
}

export interface Artifact {
	name: string;
	path: string;
	size: number | null;
}

export interface JunitCase {
	group: string;
	name: string;
	state: 'passed' | 'failed' | 'skipped';
	durationMs: number;
	detail: string | null;
	stdout: string | null;
}

export interface BuildView {
	job: string;
	number: number;
	state: RunState;
	startedAt: number;
	durationMs: number | null;
	estimatedMs: number | null;
	cause: string | null;
	params: Record<string, string>;
	machine: string | null;
	commit: string | null;
	commitMessage: string | null;
	stages: StageView[];
	artifacts: Artifact[];
	junit: { total: number; failed: number; skipped: number; cases: JunitCase[] } | null;
	/** From the first bitbake step: how much of the image came from cache. */
	cache: { hitRate: number | null; wanted: number; reused: number; missed: number; push: BitbakeProgress['cachePush'] } | null;
	warnings: number;
	errors: number;
	failureLines: string[];
}

/** The smaller record the history and images pages list. */
export interface BuildRow {
	job: string;
	number: number;
	state: RunState;
	startedAt: number;
	durationMs: number | null;
	machine: string | null;
	commit: string | null;
	commitMessage: string | null;
	stageMs: Record<string, number | null>;
	stageState: Record<string, RunState>;
	cache: BuildView['cache'];
	/** Summed over every pytest step; planned is the number the suites selected to run. */
	tests: { passed: number; failed: number; skipped: number; planned: number } | null;
	artifacts: Artifact[];
	/** State of the stage that ran on a board bench; null when none ran. */
	boardState: RunState | null;
}

export interface AgentView {
	name: string;
	labels: string[];
	state: 'busy' | 'idle' | 'offline';
	offlineReason: string | null;
	running: { job: string; number: number; display: string } | null;
}

export interface QueueItem {
	id: number;
	job: string;
	why: string;
	since: number;
	stuck: boolean;
}

/** A source that can fail without taking the page down. */
export type Source<T> =
	| { ok: true; data: T; at: number }
	| { ok: false; error: string; stale: { data: T; at: number } | null };
