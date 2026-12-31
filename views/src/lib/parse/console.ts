/** A pipeline console as a tree of nodes with the lines each wrote; stages, branches and steps are read from it. */
import type { LogEvent } from './html';

export interface Line {
	/** Epoch ms from Jenkins' timestamp; null when the line has none. */
	t: number | null;
	text: string;
}

interface Node {
	id: number;
	/** Equal to `id` for a block that opens; null for a single step. */
	startId: number | null;
	enclosingId: number | null;
	label: string | null;
	name: string;
	lines: Line[];
}

export interface StepLog {
	/** The node id; stable for the life of the build. */
	id: number;
	tool: string;
	/** For sh, the command that does the work, else the tool name. */
	command: string;
	lines: Line[];
}

export interface StageLog {
	id: number;
	name: string;
	/** The parallel branch the stage ran in, if any. */
	branch: string | null;
	agent: string | null;
	skipped: boolean;
	steps: StepLog[];
}

/** A shell step echoes each command it runs; the one that does the work is named by its program. */
const MAIN_COMMAND = /\b(pytest|bitbake|kas|just)\b/;
const LEADING = 12;
const NOT_STEPS = new Set(['getContext']);
const BRANCH = 'Branch: ';

export interface Saved {
	nodes: Array<Omit<Node, 'lines'> & { lines: Array<[number | null, string]> }>;
	outside: Array<[number | null, string]>;
	agents: Array<[number, string]>;
	skipped: string[];
	commit: string | null;
	ref: string | null;
	commitMessage: string | null;
	verdict: string | null;
}

export class ConsoleModel {
	private nodes = new Map<number, Node>();
	private agents = new Map<number, string>();
	private skippedNames = new Set<string>();
	private owner = new Map<number, number | null>();
	outside: Line[] = [];
	commit: string | null = null;
	ref: string | null = null;
	commitMessage: string | null = null;
	verdict: string | null = null;

	/** Adds events; returns the ids of the nodes whose lines or existence changed. */
	apply(events: LogEvent[]): Set<number> {
		const touched = new Set<number>();
		for (const e of events) {
			if (e.type === 'node') {
				if (this.nodes.has(e.id)) continue;
				this.nodes.set(e.id, { id: e.id, startId: e.startId, enclosingId: e.enclosingId, label: e.label, name: e.name, lines: [] });
				touched.add(e.id);
				continue;
			}
			const line = { t: e.t, text: e.text };
			const node = e.node === null ? undefined : this.nodes.get(e.node);
			(node ? node.lines : this.outside).push(line);
			if (node) touched.add(node.id);
			this.scan(line.text, node);
		}
		return touched;
	}

	private scan(text: string, node: Node | undefined): void {
		let m: RegExpExecArray | null;
		if ((m = /^Running on (\S+)/.exec(text)) && node) {
			const stage = this.stageOf(node.id);
			if (stage !== null) this.agents.set(stage, m[1]);
		} else if ((m = /^Checking out Revision (\w{7,40}) \((.*)\)/.exec(text)) && !this.commit) {
			[this.commit, this.ref] = [m[1], m[2]];
		} else if ((m = /^Commit message: "(.*)"$/.exec(text)) && this.commitMessage === null) {
			this.commitMessage = m[1];
		} else if ((m = /^Finished: (\w+)/.exec(text))) {
			this.verdict = m[1];
		} else if ((m = /^Stage "(.+)" skipped/.exec(text))) {
			this.skippedNames.add(m[1]);
		}
	}

	private isStage(n: Node): boolean {
		return n.label !== null && n.startId === n.id && n.name.startsWith('{ (') && !n.label.startsWith(BRANCH);
	}

	/** The nearest enclosing stage's id, or null. */
	private stageOf(id: number): number | null {
		if (this.owner.has(id)) return this.owner.get(id)!;
		let found: number | null = null;
		for (let n = this.nodes.get(id), hops = 0; n && hops < 64; hops++) {
			if (this.isStage(n)) {
				found = n.id;
				break;
			}
			n = n.enclosingId === null ? undefined : this.nodes.get(n.enclosingId);
		}
		this.owner.set(id, found);
		return found;
	}

	private branchOf(id: number): string | null {
		for (let n = this.nodes.get(id), hops = 0; n && hops < 64; hops++) {
			if (n.label?.startsWith(BRANCH)) return n.label.slice(BRANCH.length);
			n = n.enclosingId === null ? undefined : this.nodes.get(n.enclosingId);
		}
		return null;
	}

	stages(): StageLog[] {
		const stages = [...this.nodes.values()].filter((n) => this.isStage(n)).sort((a, b) => a.id - b.id);
		const byStage = new Map<number, StepLog[]>(stages.map((s) => [s.id, []]));
		for (const n of [...this.nodes.values()].sort((a, b) => a.id - b.id)) {
			if (n.startId !== null || NOT_STEPS.has(n.name)) continue;
			const stage = this.stageOf(n.id);
			if (stage !== null) byStage.get(stage)!.push({ id: n.id, tool: n.name, command: commandOf(n), lines: n.lines });
		}
		return stages.map((s) => ({
			id: s.id,
			name: s.label!,
			branch: this.branchOf(s.id),
			agent: this.agents.get(s.id) ?? null,
			skipped: this.skippedNames.has(s.label!),
			steps: byStage.get(s.id)!
		}));
	}

	/** All lines of a step, or of every node when no id is given, oldest first. */
	linesOf(id?: number): Line[] {
		if (id !== undefined) return this.nodes.get(id)?.lines ?? [];
		return [...this.outside, ...[...this.nodes.values()].flatMap((n) => n.lines)];
	}

	save(): Saved {
		const pack = (l: Line): [number | null, string] => [l.t, l.text];
		return {
			nodes: [...this.nodes.values()].map((n) => ({ ...n, lines: n.lines.map(pack) })),
			outside: this.outside.map(pack),
			agents: [...this.agents],
			skipped: [...this.skippedNames],
			commit: this.commit, ref: this.ref, commitMessage: this.commitMessage, verdict: this.verdict
		};
	}

	static load(s: Saved): ConsoleModel {
		const m = new ConsoleModel();
		const unpack = ([t, text]: [number | null, string]): Line => ({ t, text });
		for (const n of s.nodes) m.nodes.set(n.id, { ...n, lines: n.lines.map(unpack) });
		m.outside = s.outside.map(unpack);
		m.agents = new Map(s.agents);
		m.skippedNames = new Set(s.skipped);
		Object.assign(m, { commit: s.commit, ref: s.ref, commitMessage: s.commitMessage, verdict: s.verdict });
		return m;
	}
}

function commandOf(n: Node): string {
	if (n.name !== 'sh') return n.name;
	let command = 'sh';
	for (const l of n.lines.slice(0, LEADING)) {
		if (!l.text.startsWith('+ ')) break;
		const candidate = l.text.slice(2);
		if (command === 'sh' || (!MAIN_COMMAND.test(command) && MAIN_COMMAND.test(candidate))) command = candidate;
	}
	return command;
}
