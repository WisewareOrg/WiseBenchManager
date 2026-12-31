/** A pipeline console as a tree of nodes with the lines each wrote; stages, branches and steps are read from it. */
import type { LogEvent } from './html';

/** One line of console output. */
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

/** One step of a stage and the lines it wrote. */
export interface StepLog {
  /** The node id; stable for the life of the build. */
  id: number;
  tool: string;
  /** For sh, the command that does the work, else the tool name. */
  command: string;
  lines: Line[];
  /** Jenkins reported this step's exit code as an error. */
  failed: boolean;
}

/** One stage of the pipeline and the steps in it. */
export interface StageLog {
  id: number;
  name: string;
  /** The parallel branch the stage ran in, if any. */
  branch: string | null;
  agent: string | null;
  /** What the stage checked out, which is not always what the pipeline script was read from. */
  revision: Revision | null;
  skipped: boolean;
  steps: StepLog[];
  /** Jenkins closed the stage's block: it is over, whatever the stage summary says. */
  ended: boolean;
  /** Times of the stage's own output lines; null for a stage that wrote none (waiting for a machine, or skipped). */
  firstAt: number | null;
  lastAt: number | null;
}

const LEADING = 12;
const NOT_STEPS = new Set(['getContext']);
const BRANCH = 'Branch: ';

/** A model in the form it is stored in. */
export interface Saved {
  nodes: Array<Omit<Node, 'lines'> & { lines: Array<[number | null, string]> }>;
  outside: Array<[number | null, string]>;
  agents: Array<[number, string]>;
  /** Optional: agents named by a `node` block that encloses stages instead of sitting inside one. */
  blockAgents?: Array<[number, string]>;
  skipped: string[];
  /** Optional: models stored before these were kept lack them. */
  ended?: number[];
  failedNodes?: number[];
  /** Optional: what each stage or `node` block checked out. */
  revisions?: Array<[number, Revision]>;
  commit: string | null;
  ref: string | null;
  commitMessage: string | null;
  verdict: string | null;
  plan?: string | null;
}

/** What a stage, or the `node` block around it, checked out: the revision and the message of its commit. */
export interface Revision {
  commit: string;
  message: string | null;
}

/** The nodes and lines of a console, built up from its events and read back as stages and steps. */
export class ConsoleModel {
  private nodes = new Map<number, Node>();
  private agents = new Map<number, string>();
  private blockAgents = new Map<number, string>();
  private revisions = new Map<number, Revision>();
  private skippedNames = new Set<string>();
  private owner = new Map<number, number | null>();
  private ended = new Set<number>();
  private failedNodes = new Set<number>();
  private times = new Map<number, [number, number]>();
  /** The model came from a finished build, so every stage in it is over. */
  complete = false;
  outside: Line[] = [];
  commit: string | null = null;
  ref: string | null = null;
  commitMessage: string | null = null;
  verdict: string | null = null;
  /** The JSON of a `bench-plan` line: what the pipeline said it would run. */
  plan: string | null = null;

  /** Adds events; returns the ids of the nodes whose lines or existence changed. */
  apply(events: LogEvent[]): Set<number> {
    const touched = new Set<number>();
    for (const e of events) {
      if (e.type === 'node') {
        if (e.startId !== null && e.startId !== e.id) this.ended.add(e.startId);
        if (this.nodes.has(e.id)) continue;
        this.nodes.set(e.id, {
          id: e.id,
          startId: e.startId,
          enclosingId: e.enclosingId,
          label: e.label,
          name: e.name,
          lines: [],
        });
        touched.add(e.id);
        continue;
      }
      const line = { t: e.t, text: e.text };
      const node = e.node === null ? undefined : this.nodes.get(e.node);
      (node ? node.lines : this.outside).push(line);
      if (node) touched.add(node.id);
      this.scan(line.text, node);
      if (node && line.t !== null) this.stamp(node.id, line.t);
    }
    return touched;
  }

  private scan(text: string, node: Node | undefined): void {
    if (node && this.scanNode(text, node)) return;
    let m: RegExpExecArray | null;
    if ((m = /^bench-plan (\{.*\})\s*$/.exec(text)) && this.plan === null) {
      this.plan = m.at(1)!;
    } else if ((m = /^Finished: (\w+)/.exec(text))) {
      this.verdict = m.at(1)!;
    } else if ((m = /^Stage "(.+)" skipped/.exec(text))) {
      this.skippedNames.add(m.at(1)!);
    }
  }

  /** The lines only a node can have written: its agent, what it checked out and a failing exit code. */
  private scanNode(text: string, node: Node): boolean {
    let m: RegExpExecArray | null;
    if ((m = /^Running on (\S+)/.exec(text))) {
      const stage = this.stageOf(node.id);
      if (stage !== null) this.agents.set(stage, m.at(1)!);
      else this.blockAgents.set(node.id, m.at(1)!);
    } else if ((m = /^Checking out Revision (\w{7,40}) \((.*)\)/.exec(text))) {
      // Jenkins reads the pipeline script before any stage runs; only a checkout inside a stage is the build's own.
      if (!this.commit) [this.commit, this.ref] = [m.at(1)!, m.at(2)!];
      this.revisions.set(this.revisionKey(node), { commit: m.at(1)!, message: null });
    } else if ((m = /^Commit message: "(.*)"$/.exec(text))) {
      const own = this.revisions.get(this.revisionKey(node));
      if (own) own.message = m.at(1)!;
      this.commitMessage ??= m.at(1)!;
    } else if (/^ERROR: script returned exit code \d+/.test(text)) {
      this.failedNodes.add(node.id);
    } else {
      return false;
    }
    return true;
  }

  private stamp(id: number, t: number): void {
    const stage = this.stageOf(id);
    if (stage === null) return;
    const seen = this.times.get(stage);
    if (!seen) this.times.set(stage, [t, t]);
    else {
      seen[0] = Math.min(seen[0], t);
      seen[1] = Math.max(seen[1], t);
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

  /** The agent of a stage: named inside it, or by the `node` block that encloses it. */
  private agentOf(stage: Node): string | null {
    const own = this.agents.get(stage.id);
    if (own) return own;
    for (
      let n = stage.enclosingId === null ? undefined : this.nodes.get(stage.enclosingId), hops = 0;
      n && hops < 64;
      hops++
    ) {
      const found = this.blockAgents.get(n.id);
      if (found) return found;
      n = n.enclosingId === null ? undefined : this.nodes.get(n.enclosingId);
    }
    return null;
  }

  /** Where a checkout is kept: with its stage, or with the nearest block, such as `node`, around it. */
  private revisionKey(node: Node): number {
    const stage = this.stageOf(node.id);
    if (stage !== null) return stage;
    for (let n = node, hops = 0; hops < 64; hops++) {
      const up = n.enclosingId === null ? undefined : this.nodes.get(n.enclosingId);
      if (!up) return node.id;
      if (up.startId !== null) return up.id;
      n = up;
    }
    return node.id;
  }

  /** What a stage checked out: its own checkout, else that of a block around it. */
  private revisionOf(stage: Node): Revision | null {
    const own = this.revisions.get(stage.id);
    if (own) return own;
    for (
      let n = stage.enclosingId === null ? undefined : this.nodes.get(stage.enclosingId), hops = 0;
      n && hops < 64;
      hops++
    ) {
      const found = this.revisions.get(n.id);
      if (found) return found;
      n = n.enclosingId === null ? undefined : this.nodes.get(n.enclosingId);
    }
    return null;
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
      if (stage !== null) {
        byStage
          .get(stage)!
          .push({ id: n.id, tool: n.name, command: commandOf(n), lines: n.lines, failed: this.failedNodes.has(n.id) });
      }
    }
    return stages.map((s) => ({
      id: s.id,
      name: s.label!,
      branch: this.branchOf(s.id),
      agent: this.agentOf(s),
      revision: this.revisionOf(s),
      skipped: this.skippedNames.has(s.label!),
      steps: byStage.get(s.id)!,
      ended: this.complete || this.ended.has(s.id),
      firstAt: this.times.get(s.id)?.[0] ?? null,
      lastAt: this.times.get(s.id)?.[1] ?? null,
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
      nodes: [...this.nodes.values()].map((n) => ({ ...n, lines: n.lines.map((l) => pack(l)) })),
      outside: this.outside.map((l) => pack(l)),
      agents: [...this.agents],
      blockAgents: [...this.blockAgents],
      revisions: [...this.revisions],
      skipped: [...this.skippedNames],
      ended: [...this.ended],
      failedNodes: [...this.failedNodes],
      commit: this.commit,
      ref: this.ref,
      commitMessage: this.commitMessage,
      verdict: this.verdict,
      plan: this.plan,
    };
  }

  static load(s: Saved): ConsoleModel {
    const m = new ConsoleModel();
    const unpack = ([t, text]: [number | null, string]): Line => ({ t, text });
    for (const n of s.nodes) m.nodes.set(n.id, { ...n, lines: n.lines.map((l) => unpack(l)) });
    m.outside = s.outside.map((l) => unpack(l));
    m.agents = new Map(s.agents);
    m.blockAgents = new Map(s.blockAgents ?? []);
    m.revisions = new Map(s.revisions ?? []);
    m.skippedNames = new Set(s.skipped);
    m.ended = new Set(s.ended ?? []);
    m.failedNodes = new Set(s.failedNodes ?? []);
    for (const n of m.nodes.values()) for (const l of n.lines) if (l.t !== null) m.stamp(n.id, l.t);
    Object.assign(m, {
      commit: s.commit,
      ref: s.ref,
      commitMessage: s.commitMessage,
      verdict: s.verdict,
      plan: s.plan ?? null,
    });
    return m;
  }
}

/** A shell step echoes each command it runs, substitutions first; the last of the leading ones is the command itself. */
function commandOf(n: Node): string {
  if (n.name !== 'sh') return n.name;
  let command = 'sh';
  for (const l of n.lines.slice(0, LEADING)) {
    if (!l.text.startsWith('+ ')) break;
    command = l.text.slice(2);
  }
  return command;
}
