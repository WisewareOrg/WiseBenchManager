/** Splits a Jenkins pipeline console log into stages and steps. Pure: text in, structure out. */

export interface Line {
	/** Epoch ms from Jenkins' timestamp prefix; null when the line has none. */
	t: number | null;
	text: string;
}

export interface Step {
	/** The pipeline step: sh, archiveArtifacts, junit, ... */
	tool: string;
	/** For sh, the first echoed command; otherwise the tool name. */
	command: string;
	lines: Line[];
}

export interface StageLog {
	name: string;
	agent: string | null;
	skipped: boolean;
	/** Lines of the stage outside any step (checkout output, node banners). */
	lines: Line[];
	steps: Step[];
}

export interface ConsoleLog {
	stages: StageLog[];
	/** Lines before the first stage and after the last. */
	outside: Line[];
	commit: string | null;
	ref: string | null;
	commitMessage: string | null;
	/** Jenkins' own verdict line, e.g. FAILURE; null while the build runs. */
	verdict: string | null;
}

const STAMP = /^\[(\d{4}-\d\d-\d\dT[\d:.]+Z)\] ?/;
const ANSI = /\x1b\[[0-9;?]*[A-Za-z]/g;
/** A shell step echoes each command it runs; the one that does the work is named by its program. */
const MAIN_COMMAND = /\b(pytest|bitbake|kas|just)\b/;
const LEADING = 12;
const WRAPPERS = new Set(['node', 'timeout', 'timestamps', 'stage', 'script', 'ws', 'dir', 'withEnv', 'getContext', 'retry']);

export function splitLines(text: string): Line[] {
	const lines = text.split('\n');
	if (lines.at(-1) === '') lines.pop();
	return lines.map((raw) => {
		const clean = raw.replace(/\r$/, '').replace(ANSI, '');
		const m = STAMP.exec(clean);
		return m ? { t: Date.parse(m[1]), text: clean.slice(m[0].length) } : { t: null, text: clean };
	});
}

export function segment(text: string): ConsoleLog {
	const log: ConsoleLog = { stages: [], outside: [], commit: null, ref: null, commitMessage: null, verdict: null };
	let stage: StageLog | null = null;
	let step: Step | null = null;

	for (const line of splitLines(text)) {
		const body = line.text;
		const marker = /^\[Pipeline\] (.*)$/.exec(body);
		if (marker) {
			const what = marker[1];
			const opens = /^\{ \((.+)\)$/.exec(what);
			if (opens) {
				stage = { name: opens[1], agent: null, skipped: false, lines: [], steps: [] };
				log.stages.push(stage);
				step = null;
			} else if (what === '// stage') {
				stage = null;
				step = null;
			} else if (stage && !what.startsWith('{') && !what.startsWith('}') && !what.startsWith('//') && !WRAPPERS.has(what)) {
				step = { tool: what, command: what, lines: [] };
				stage.steps.push(step);
			} else {
				step = null;
			}
			continue;
		}

		const verdict = /^Finished: (\w+)/.exec(body);
		if (verdict) log.verdict = verdict[1];
		const skipped = /^Stage "(.+)" skipped/.exec(body);
		if (skipped) {
			const target = log.stages.find((s) => s.name === skipped[1]);
			if (target) target.skipped = true;
		}

		const revision = /^Checking out Revision (\w{7,40}) \((.*)\)/.exec(body);
		if (revision && !log.commit) [log.commit, log.ref] = [revision[1], revision[2]];
		const message = /^Commit message: "(.*)"$/.exec(body);
		if (message && !log.commitMessage) log.commitMessage = message[1];
		const agent = /^Running on (\S+)/.exec(body);
		if (agent && stage) stage.agent = agent[1];

		if (step) {
			if (step.tool === 'sh' && body.startsWith('+ ') && step.lines.length < LEADING) {
				const candidate = body.slice(2);
				if (step.command === 'sh' || (!MAIN_COMMAND.test(step.command) && MAIN_COMMAND.test(candidate))) step.command = candidate;
			}
			step.lines.push(line);
		} else if (stage) {
			stage.lines.push(line);
		} else {
			log.outside.push(line);
		}
	}
	return log;
}
