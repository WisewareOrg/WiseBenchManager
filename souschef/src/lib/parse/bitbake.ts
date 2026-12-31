/** Reads BitBake's progress out of console lines (raw, or wrapped by kas' timestamp prefix). */
import type { Line } from './console';

/** A task BitBake has started and not yet finished. */
interface RunningTask {
  recipe: string;
  task: string;
  since: number | null;
}

/** Where a BitBake run stands, as far as its console text says. */
export interface BitbakeProgress {
  phase: 'starting' | 'parsing recipes' | 'initialising tasks' | 'setscene' | 'running tasks' | 'finished';
  machine: string | null;
  parse: { files: number; cached: number; parsed: number } | null;
  sstate: {
    wanted: number;
    local: number;
    mirrors: number;
    missed: number;
    current: number;
    matchPct: number;
    completePct: number;
  } | null;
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

/** The recipe a `name-version-revision` string stands for. */
function recipeName(full: string): string {
  const parts = full.split('-');
  return parts.length >= 3 ? parts.slice(0, -2).join('-') : full;
}

/** Share of wanted sstate objects found without building: (local + mirrors) / wanted. */
export function cacheHitRate(s: BitbakeProgress['sstate']): number | null {
  if (!s || s.wanted === 0) return null;
  return (s.local + s.mirrors) / s.wanted;
}

const CACHE_PUSH = /sstate push to \S+: scanned (\d+); uploaded (\d+) \([^)]*\); already present (\d+); failed (\d+)/;

/** The counts of a cache-push report line. */
function cachePushOf(m: RegExpExecArray): NonNullable<BitbakeProgress['cachePush']> {
  return { scanned: Number(m[1]), uploaded: Number(m[2]), present: Number(m[3]), failed: Number(m[4]) };
}

/** The cache-push step's one-line report; it is a separate command from the build, so it is read from any step. */
export function parseCachePush(lines: Line[]): BitbakeProgress['cachePush'] {
  for (const { text } of lines) {
    const m = CACHE_PUSH.exec(text);
    if (m) return cachePushOf(m);
  }
  return null;
}

/** Whether these lines are a BitBake run. */
export function isBitbake(lines: Line[]): boolean {
  return lines.some((l) => /Sstate summary:|NOTE: Running (setscene |noexec )?task |BB_VERSION\s+=/.test(l.text));
}

/** What reading one console line changes: the progress so far, and the tasks and warnings seen so far. */
interface Reading {
  p: BitbakeProgress;
  running: Map<string, RunningTask>;
  seen: Set<string>;
}

const PARSED = /Parsing of (\d+) .bb files complete \((\d+) cached, (\d+) parsed\)/;
const MACHINE = /^MACHINE\s+= "(.+)"/;
const SSTATE =
  /Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+) Current (\d+) \((\d+)% match, (\d+)% complete\)/;
const COUNT = /NOTE: Running (setscene |noexec )?task (\d+) of (\d+)/;
const TASK = /NOTE: recipe (\S+): task (\S+): (Started|Succeeded|Failed|Skipped)/;
const SUMMARY =
  /NOTE: Tasks Summary: Attempted (\d+) tasks of which (\d+) didn't need to be rerun and (?:all succeeded|(\d+) tasks? failed)/;

/** The phase moves on when the cache load or the recipe parse reports done. */
function readPhase(p: BitbakeProgress, text: string): void {
  if (text.includes('Loading cache...done.') && p.phase === 'starting') p.phase = 'parsing recipes';
  if (text.includes('Parsing recipes...done.') && p.phase === 'parsing recipes') p.phase = 'initialising tasks';
}

/** Recipe parsing, the machine and the sstate summary. */
function readSetup(p: BitbakeProgress, text: string): void {
  const parsed = PARSED.exec(text);
  if (parsed) {
    p.parse = { files: Number(parsed[1]), cached: Number(parsed[2]), parsed: Number(parsed[3]) };
    p.phase = 'initialising tasks';
  }
  const machine = MACHINE.exec(text);
  if (machine) p.machine = machine.at(1) ?? null;
  const s = SSTATE.exec(text);
  if (s) {
    p.sstate = {
      wanted: Number(s[1]),
      local: Number(s[2]),
      mirrors: Number(s[3]),
      missed: Number(s[4]),
      current: Number(s[5]),
      matchPct: Number(s[6]),
      completePct: Number(s[7]),
    };
    p.phase = 'initialising tasks';
  }
}

/** "Running task N of M" lines, which also say which phase the run is in. */
function readCounts(p: BitbakeProgress, text: string): void {
  const m = COUNT.exec(text);
  if (!m) return;
  const counts = { done: Number(m[2]), total: Number(m[3]) };
  if (m[1] === 'setscene ') {
    p.setscene = counts;
    p.phase = 'setscene';
  } else {
    p.tasks = counts;
    p.phase = 'running tasks';
  }
}

/** A task starting, ending or failing. */
function readTask(r: Reading, text: string, at: number | null): void {
  const m = TASK.exec(text);
  if (!m) return;
  const [, full = '', task = '', outcome = ''] = m;
  const key = `${full}:${task}`;
  r.running.delete(key);
  if (outcome === 'Started') r.running.set(key, { recipe: recipeName(full), task, since: at });
  if (outcome === 'Failed') r.p.failedTasks.push(`${recipeName(full)}:${task}`);
}

/** The final task summary and the cache-push report. */
function readSummary(p: BitbakeProgress, text: string): void {
  const m = SUMMARY.exec(text);
  if (m) {
    p.summary = { attempted: Number(m[1]), notRerun: Number(m[2]), failed: m[3] ? Number(m[3]) : 0 };
    p.phase = 'finished';
  }
  const push = CACHE_PUSH.exec(text);
  if (push) p.cachePush = cachePushOf(push);
}

/** A warning or an error, counted once however often it repeats and kept up to the limit. */
function readProblem(r: Reading, text: string, level: string): void {
  const isWarning = text.startsWith('WARNING:') || level === 'WARNING';
  const isError = text.startsWith('ERROR:') || level === 'ERROR' || level === 'CRITICAL';
  if (!isWarning && !isError) return;
  const key = (isError ? 'E' : 'W') + text;
  if (r.seen.has(key)) return;
  r.seen.add(key);
  const bucket = isError ? r.p.errors : r.p.warnings;
  if (isError) r.p.errorCount++;
  else r.p.warningCount++;
  if (bucket.length < LIMIT) bucket.push(text);
}

/** What BitBake's progress is, read from console lines. */
export function parseBitbake(lines: Line[]): BitbakeProgress {
  const r: Reading = {
    p: {
      phase: 'starting',
      machine: null,
      parse: null,
      sstate: null,
      setscene: null,
      tasks: null,
      summary: null,
      running: [],
      failedTasks: [],
      warnings: [],
      errors: [],
      warningCount: 0,
      errorCount: 0,
      cachePush: null,
    },
    running: new Map<string, RunningTask>(),
    seen: new Set<string>(),
  };

  for (const line of lines) {
    let text = line.text;
    let level = 'INFO';
    const kas = KAS.exec(text);
    if (kas) {
      level = kas.at(1) ?? level;
      text = text.slice(kas[0].length);
    }
    readPhase(r.p, text);
    readSetup(r.p, text);
    readCounts(r.p, text);
    readTask(r, text, line.t);
    readSummary(r.p, text);
    readProblem(r, text, level);
  }
  r.p.running = [...r.running.values()];
  return r.p;
}
