/** Reads pytest console output, both `-v` (one test per entry, with its output) and the default dots. */
import type { Line } from './console';

export type Outcome = 'passed' | 'failed' | 'skipped' | 'error' | 'xfailed' | 'xpassed' | 'running';

export interface TestRow {
	id: string;
	outcome: Outcome;
	t0: number | null;
	t1: number | null;
	/** Output the test printed while it ran (needs `-v --capture=tee-sys`). */
	output: string[];
	/** Crash message from the short summary, or the skip reason. */
	message: string | null;
	/** The failure section: assertion, traceback and captured output. */
	failure: string[];
	/** Output or a failure section exists but was left out to keep the payload small. */
	more?: boolean;
	/** Time taken, from the console's own markers or from the test report. */
	ms?: number | null;
	/** The failure in brief: the test's docstring, the line that failed and where. */
	summary?: FailureSummary | null;
	/** Set by the server: the last earlier run of the same board that ran this test. */
	earlier?: { job: string; number: number; failed: boolean } | null;
}

export interface FailureSummary {
	doc: string | null;
	call: string | null;
	at: string | null;
	lines: number;
}

/** One line of dots from the default reporter: a test file and one character per test. */
export interface FileRow {
	file: string;
	results: Outcome[];
}

export interface PytestRun {
	verbose: boolean;
	collected: number | null;
	deselected: number;
	/** Tests the session will run: collected minus deselected. */
	selected: number | null;
	tests: TestRow[];
	files: FileRow[];
	/** Counts from the final banner, e.g. "3 failed, 28 passed in 271.53s". */
	summary: { counts: Record<string, number>; duration: string; text: string } | null;
	/** The test open right now (verbose output only). */
	current: string | null;
	/** Failure sections no listed test claimed: all of them when the run printed no test names. */
	unnamed: Array<{ name: string; message: string | null; lines: string[]; more?: boolean; summary?: FailureSummary | null }>;
}

const RESULT = '(PASSED|FAILED|SKIPPED|ERROR|XFAIL|XPASS)';
const RESULT_LINE = new RegExp(`^${RESULT}\\b(?: \\((.*?)\\))?\\s*(?:\\[\\s*\\d+%\\])?\\s*$`);
const DOT: Record<string, Outcome> = { '.': 'passed', F: 'failed', s: 'skipped', E: 'error', x: 'xfailed', X: 'xpassed' };
const OUTCOME: Record<string, Outcome> = {
	PASSED: 'passed', FAILED: 'failed', SKIPPED: 'skipped', ERROR: 'error', XFAIL: 'xfailed', XPASS: 'xpassed'
};
const FAILURE_CAP = 200;

/** Reads a node id at the start of a line, balancing brackets so ids with parameters like `a[1]` stay whole. */
export function readNodeId(text: string): { id: string; rest: string } | null {
	const m = /^[^\s:[]+\.py::[^\s[]+/.exec(text);
	if (!m) return null;
	let end = m[0].length;
	if (text[end] === '[') {
		let depth = 0;
		for (let i = end; i < text.length; i++) {
			if (text[i] === '[') depth++;
			else if (text[i] === ']' && --depth === 0) {
				end = i + 1;
				break;
			}
		}
		if (depth !== 0) return null;
	}
	return { id: text.slice(0, end), rest: text.slice(end).replace(/^ /, '') };
}

export function isPytest(lines: Line[]): boolean {
	return lines.some((l) => l.text.includes('test session starts'));
}

export function parsePytest(lines: Line[]): PytestRun {
	const run: PytestRun = { verbose: false, collected: null, deselected: 0, selected: null, tests: [], files: [], summary: null, current: null, unnamed: [] };
	let open: TestRow | null = null;
	let section: 'run' | 'failures' | 'summary' | 'other' = 'run';
	let failure: { name: string; lines: string[] } | null = null;
	const failures: { name: string; lines: string[] }[] = [];
	const shorts: { id: string; message: string }[] = [];
	let started = false;

	const close = (row: TestRow, outcome: Outcome, t: number | null, reason: string | null) => {
		row.outcome = outcome;
		row.t1 = t;
		row.ms = t !== null && row.t0 !== null ? t - row.t0 : null;
		if (reason) row.message = reason;
		if (open === row) open = null;
	};

	for (const { t, text } of lines) {
		if (!started) {
			started = text.includes('test session starts');
			continue;
		}
		let m: RegExpExecArray | null;
		if ((m = /^(?:collecting \.\.\. )?collected (\d+) items?(?: \/ (\d+) deselected)?(?: \/ (\d+) selected)?/.exec(text))) {
			run.collected = +m[1];
			run.deselected = m[2] ? +m[2] : 0;
			run.selected = m[3] ? +m[3] : run.collected - run.deselected;
			continue;
		}
		const banner = /^=+ (.+?) =+$/.exec(text);
		if (banner) {
			const title = banner[1];
			if (title === 'FAILURES' || title === 'ERRORS') section = 'failures';
			else if (title === 'short test summary info') section = 'summary';
			else if (title.endsWith('summary')) section = 'other';
			else if (/\bin \d[\d.]*s\b/.test(title) || title.startsWith('no tests ran')) {
				const counts: Record<string, number> = {};
				for (const c of title.matchAll(/(\d+) (\w+)/g)) if (!/^s$|^\d/.test(c[2])) counts[c[2]] = +c[1];
				run.summary = { counts, duration: /\bin (\S+)/.exec(title)?.[1] ?? '', text: title };
			}
			continue;
		}

		if (section === 'failures') {
			const head = /^_+ (.+?) _+$/.exec(text);
			if (head) {
				failure = { name: head[1], lines: [] };
				failures.push(failure);
			} else if (failure && failure.lines.length < FAILURE_CAP) failure.lines.push(text);
			continue;
		}
		if (section === 'other') continue;
		if (section === 'summary') {
			if ((m = /^(?:FAILED|ERROR) (\S+\.py::\S+?(?:\[.*\])?)(?: - (.*))?$/.exec(text)) && m[2] !== undefined) shorts.push({ id: m[1], message: m[2] });
			continue;
		}

		const node = readNodeId(text);
		if (node) {
			run.verbose = true;
			if (open) close(open, 'error', t, 'no result reported');
			const row: TestRow = { id: node.id, outcome: 'running', t0: t, t1: null, output: [], message: null, failure: [] };
			run.tests.push(row);
			open = row;
			const done = RESULT_LINE.exec(node.rest);
			if (done) close(row, OUTCOME[done[1]], t, done[2] ?? null);
			else if (node.rest) row.output.push(node.rest);
			continue;
		}
		if (open && (m = RESULT_LINE.exec(text))) {
			close(open, OUTCOME[m[1]], t, m[2] ?? null);
			continue;
		}
		if (open) {
			open.output.push(text);
			continue;
		}
		if ((m = /^(\S+\.py) ([.FsExX]+)\s*(?:\[\s*\d+%\])?$/.exec(text))) {
			run.files.push({ file: m[1], results: [...m[2]].map((c) => DOT[c]) });
		}
	}

	run.current = open ? (open as TestRow).id : null;
	for (const f of failures) {
		const [head, ...params] = f.name.split('[');
		const tail = [head.replace(/\./g, '::'), ...params].join('[');
		const row = [...run.tests].reverse().find((t) => t.id.endsWith(`::${tail}`));
		if (row) {
			row.failure = f.lines;
			row.summary = summariseFailure(f.lines);
		} else run.unnamed.push({ name: f.name, message: shorts.find((s) => s.id.endsWith(`::${tail}`))?.message ?? null, lines: f.lines, summary: summariseFailure(f.lines) });
	}
	for (const s of shorts) {
		const row = run.tests.find((t) => t.id === s.id);
		if (row) row.message = s.message;
	}
	return run;
}

export function countOutcomes(run: PytestRun): Record<Outcome, number> {
	const counts: Record<Outcome, number> = { passed: 0, failed: 0, skipped: 0, error: 0, xfailed: 0, xpassed: 0, running: 0 };
	for (const t of run.tests) counts[t.outcome]++;
	for (const f of run.files) for (const r of f.results) counts[r]++;
	return counts;
}

/** The test's own docstring, the marked line and the assertion, taken from pytest's failure section. */
export function summariseFailure(f: string[]): FailureSummary {
	const doc = /"""(.+?)(?:"""|$)/.exec(f.find((l) => l.includes('"""')) ?? '')?.[1] ?? null;
	const marked = f.findIndex((l) => l.startsWith('>'));
	const own = f.findIndex((l, i) => i > marked && /^tests\/\S+:\d+:/.test(l));
	const last = f.findLast((l) => /^\S+\.py:\d+: \w+/.test(l));
	const place = own >= 0 ? f[own] : last;
	return { doc, call: marked >= 0 ? f[marked].slice(1).trim() : null, at: place ? (/^\S+?:\d+/.exec(place)?.[0] ?? null) : null, lines: f.length };
}
