/** View models shared by the server (which builds them) and the pages (which render them). */
import type { BitbakeProgress } from './parse/bitbake';
import type { PytestRun } from './parse/pytest';

export type RunState = 'queued' | 'running' | 'passed' | 'failed' | 'unstable' | 'aborted' | 'skipped' | 'unknown';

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

export interface StageView {
	id: number;
	name: string;
	/** The board type this stage works on; null when it cannot be told. */
	lane: string | null;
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
	/** Failure details or captured output exist; fetched when opened. */
	more: boolean;
}

export interface JunitCaseDetail {
	detail: string | null;
	stdout: string | null;
}

/** A run's work for one board type. A run holds one lane per board type it covers. */
export interface LaneView {
	machine: string | null;
	state: RunState;
	startedAt: number | null;
	durationMs: number | null;
	stages: string[];
	/** From the lane's first BitBake step: how much of the image came from cache. */
	cache: { hitRate: number | null; wanted: number; reused: number; missed: number; push: BitbakeProgress['cachePush'] } | null;
	/** Summed over the lane's pytest steps; planned is the number the suites selected to run. */
	tests: { passed: number; failed: number; skipped: number; planned: number } | null;
	artifacts: Artifact[];
	/** Agents of the lane's stages, for finding the one that ran on a board. */
	agents: Array<{ stage: string; agent: string; state: RunState }>;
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
	commit: string | null;
	commitMessage: string | null;
	lanes: LaneView[];
	stages: StageView[];
	artifacts: Artifact[];
	junit: { total: number; failed: number; skipped: number; cases: JunitCase[] } | null;
	warnings: number;
	errors: number;
	failureLines: string[];
}

/** The smaller record the history and images pages list: one build's work for one board type. */
export interface BuildRow {
	job: string;
	number: number;
	/** The lane's state, not the whole run's. */
	state: RunState;
	runState: RunState;
	startedAt: number;
	durationMs: number | null;
	machine: string | null;
	/** True when the run also covers other board types. */
	shared: boolean;
	commit: string | null;
	commitMessage: string | null;
	stageMs: Record<string, number | null>;
	stageState: Record<string, RunState>;
	cache: LaneView['cache'];
	tests: LaneView['tests'];
	artifacts: Artifact[];
	/** State of the lane's stage that ran on a board bench; null when none ran. */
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

/** Where a live build is, in a few words and numbers: all the Now page needs of it. */
export interface LiveSummary {
	job: string;
	number: number;
	startedAt: number;
	estimatedMs: number | null;
	commit: string | null;
	commitMessage: string | null;
	lanes: Array<{
		machine: string | null;
		stages: Array<{ name: string; state: RunState; agent: string | null }>;
		/** What the lane is doing right now. */
		doing: string;
		bitbake: BitbakeProgress | null;
	}>;
}

/** Whether a source answers; the data shown may be older than `at` when it does not. */
export interface Health {
	ok: boolean;
	error: string | null;
	/** While not ok: when the data shown was last read successfully. Null while ok. */
	at: number | null;
}

export interface Snapshot {
	/** Server time when this was made. */
	now: number;
	jenkins: Health;
	agents: AgentView[];
	queue: QueueItem[];
	running: LiveSummary[];
	rows: BuildRow[];
}

export interface CacheData {
	instance: import('./server/bakery').Instance | null;
	projects: Array<{
		slug: string;
		name: string;
		usage: import('./server/bakery').BackendUsage[] | null;
		backends: import('./server/bakery').BackendConfig[] | null;
	}>;
	gcActivity: import('./server/bakery').GcActivityRun[] | null;
	gcRuns: import('./server/bakery').GcRun[] | null;
}

export interface CacheSnapshot {
	health: Health;
	data: CacheData | null;
}
