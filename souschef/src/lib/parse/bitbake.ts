/** Reads BitBake's progress out of console lines (raw, or wrapped by kas' timestamp prefix). */
import type { Line } from './console';

export interface RunningTask {
	recipe: string;
	task: string;
	since: number | null;
}

export interface BitbakeProgress {
	phase: 'starting' | 'parsing recipes' | 'initialising tasks' | 'setscene' | 'running tasks' | 'finished';
	machine: string | null;
	parse: { files: number; cached: number; parsed: number } | null;
	sstate: { wanted: number; local: number; mirrors: number; missed: number; current: number; matchPct: number; completePct: number } | null;
	/** Last "Running setscene task N of M". */
	setscene: { done: number; total: number } | null;
	/** Last "Running task N of M". */
	tasks: { done: number; total: number } | null;
	summary: { attempted: number; notRerun: number; failed: number } | null;
	running: RunningTask[];
	failedTasks: string[];
	warnings: string[];
	errors: string[];
	warningCount: number;
	errorCount: number;
	/** Pushes to the build cache reported by the build's own cache-push step, if any. */
	cachePush: { scanned: number; uploaded: number; present: number; failed: number } | null;
}

const KAS = /^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d - (\w+)\s+- /;
const LIMIT = 40;

export function recipeName(full: string): string {
	const parts = full.split('-');
	return parts.length >= 3 ? parts.slice(0, -2).join('-') : full;
}

/** Share of wanted sstate objects found without building: (local + mirrors) / wanted. */
export function cacheHitRate(s: BitbakeProgress['sstate']): number | null {
	if (!s || s.wanted === 0) return null;
	return (s.local + s.mirrors) / s.wanted;
}

/** The cache-push step's one-line report; it is a separate command from the build, so it is read from any step. */
export function parseCachePush(lines: Line[]): BitbakeProgress['cachePush'] {
	for (const { text } of lines) {
		const m = /sstate push to \S+: scanned (\d+); uploaded (\d+) \([^)]*\); already present (\d+); failed (\d+)/.exec(text);
		if (m) return { scanned: +m[1], uploaded: +m[2], present: +m[3], failed: +m[4] };
	}
	return null;
}

export function isBitbake(lines: Line[]): boolean {
	return lines.some((l) => /Sstate summary:|NOTE: Running (setscene |noexec )?task |BB_VERSION\s+=/.test(l.text));
}

export function parseBitbake(lines: Line[]): BitbakeProgress {
	const p: BitbakeProgress = {
		phase: 'starting', machine: null, parse: null, sstate: null, setscene: null, tasks: null, summary: null,
		running: [], failedTasks: [], warnings: [], errors: [], warningCount: 0, errorCount: 0, cachePush: null
	};
	const running = new Map<string, RunningTask>();
	const seen = new Set<string>();

	for (const line of lines) {
		let text = line.text;
		let level = 'INFO';
		const kas = KAS.exec(text);
		if (kas) {
			level = kas[1];
			text = text.slice(kas[0].length);
		}

		let m: RegExpExecArray | null;
		if (text.includes('Loading cache...done.') && p.phase === 'starting') p.phase = 'parsing recipes';
		if (text.includes('Parsing recipes...done.') && p.phase === 'parsing recipes') p.phase = 'initialising tasks';
		if ((m = /Parsing of (\d+) .bb files complete \((\d+) cached, (\d+) parsed\)/.exec(text))) {
			p.parse = { files: +m[1], cached: +m[2], parsed: +m[3] };
			p.phase = 'initialising tasks';
		}
		if ((m = /^MACHINE\s+= "(.+)"/.exec(text))) p.machine = m[1];
		if ((m = /Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+) Current (\d+) \((\d+)% match, (\d+)% complete\)/.exec(text))) {
			p.sstate = { wanted: +m[1], local: +m[2], mirrors: +m[3], missed: +m[4], current: +m[5], matchPct: +m[6], completePct: +m[7] };
			p.phase = 'initialising tasks';
		}
		if ((m = /NOTE: Running (setscene |noexec )?task (\d+) of (\d+)/.exec(text))) {
			const counts = { done: +m[2], total: +m[3] };
			if (m[1] === 'setscene ') {
				p.setscene = counts;
				p.phase = 'setscene';
			} else {
				p.tasks = counts;
				p.phase = 'running tasks';
			}
		}
		if ((m = /NOTE: recipe (\S+): task (\S+): (Started|Succeeded|Failed|Skipped)/.exec(text))) {
			const key = `${m[1]}:${m[2]}`;
			running.delete(key);
			if (m[3] === 'Started') running.set(key, { recipe: recipeName(m[1]), task: m[2], since: line.t });
			if (m[3] === 'Failed') p.failedTasks.push(`${recipeName(m[1])}:${m[2]}`);
		}
		if ((m = /NOTE: Tasks Summary: Attempted (\d+) tasks of which (\d+) didn't need to be rerun and (?:all succeeded|(\d+) tasks? failed)/.exec(text))) {
			p.summary = { attempted: +m[1], notRerun: +m[2], failed: m[3] ? +m[3] : 0 };
			p.phase = 'finished';
		}
		if ((m = /sstate push to \S+: scanned (\d+); uploaded (\d+) \([^)]*\); already present (\d+); failed (\d+)/.exec(text))) {
			p.cachePush = { scanned: +m[1], uploaded: +m[2], present: +m[3], failed: +m[4] };
		}

		const isWarning = text.startsWith('WARNING:') || level === 'WARNING';
		const isError = text.startsWith('ERROR:') || level === 'ERROR' || level === 'CRITICAL';
		if (isWarning || isError) {
			const key = (isError ? 'E' : 'W') + text;
			if (seen.has(key)) continue;
			seen.add(key);
			const bucket = isError ? p.errors : p.warnings;
			if (isError) p.errorCount++;
			else p.warningCount++;
			if (bucket.length < LIMIT) bucket.push(text);
		}
	}
	p.running = [...running.values()];
	return p;
}
