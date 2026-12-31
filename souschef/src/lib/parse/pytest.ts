/** Reads pytest console output, both `-v` (one test per entry, with its output) and the default dots. */
import type { Line } from './console';

/** How one test ended, or `running` while it has not. */
export type Outcome = 'passed' | 'failed' | 'skipped' | 'error' | 'xfailed' | 'xpassed' | 'running';

/** One test of a verbose run: its result, its times and what it printed. */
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

/** A failure in brief. */
export interface FailureSummary {
  doc: string | null;
  call: string | null;
  at: string | null;
  lines: number;
}

/** One line of dots from the default reporter: a test file and one character per test. */
interface FileRow {
  file: string;
  results: Outcome[];
}

/** What a pytest session has shown so far. */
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
  unnamed: Array<{
    name: string;
    message: string | null;
    lines: string[];
    more?: boolean;
    summary?: FailureSummary | null;
  }>;
}

const RESULT = '(PASSED|FAILED|SKIPPED|ERROR|XFAIL|XPASS)';
const RESULT_LINE = new RegExp(`^${RESULT}\\b(?: \\((.*?)\\))?\\s*(?:\\[\\s*\\d+%\\])?\\s*$`);
const DOT = new Map<string, Outcome>([
  ['.', 'passed'],
  ['F', 'failed'],
  ['s', 'skipped'],
  ['E', 'error'],
  ['x', 'xfailed'],
  ['X', 'xpassed'],
]);
const OUTCOME = new Map<string, Outcome>([
  ['PASSED', 'passed'],
  ['FAILED', 'failed'],
  ['SKIPPED', 'skipped'],
  ['ERROR', 'error'],
  ['XFAIL', 'xfailed'],
  ['XPASS', 'xpassed'],
]);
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

/** Whether these lines are a pytest session. */
export function isPytest(lines: Line[]): boolean {
  return lines.some((l) => l.text.includes('test session starts'));
}

/** Where in pytest's output the reader is: which kind of line the next one is. */
type Section = 'run' | 'failures' | 'summary' | 'other';

/** What reading the lines so far has found. */
interface Reading {
  run: PytestRun;
  /** The test whose result has not come yet. */
  open: TestRow | null;
  section: Section;
  failure: { name: string; lines: string[] } | null;
  failures: Array<{ name: string; lines: string[] }>;
  shorts: Array<{ id: string; message: string }>;
  started: boolean;
}

const COLLECTED = /^(?:collecting \.\.\. )?collected (\d+) items?(?: \/ (\d+) deselected)?(?: \/ (\d+) selected)?/;
const SHORT = /^(?:FAILED|ERROR) (\S+\.py::\S+?(?:\[.*\])?)(?: - (.*))?$/;
const DOTS = /^(\S+\.py) ([.FsExX]+)\s*(?:\[\s*\d+%\])?$/;

/** A test's result: the test is closed with its outcome, time and, for a skip or error, the reason. */
function closeTest(r: Reading, row: TestRow, outcome: Outcome, t: number | null, reason: string | null): void {
  row.outcome = outcome;
  row.t1 = t;
  row.ms = t !== null && row.t0 !== null ? t - row.t0 : null;
  if (reason) row.message = reason;
  if (r.open === row) r.open = null;
}

/** The "collected N items" line: how many tests the session will run. */
function readCollected(run: PytestRun, text: string): boolean {
  const m = COLLECTED.exec(text);
  if (!m) return false;
  const deselected = m.at(2);
  const selected = m.at(3);
  run.collected = Number(m[1]);
  run.deselected = deselected ? Number(deselected) : 0;
  run.selected = selected ? Number(selected) : run.collected - run.deselected;
  return true;
}

/** The counts of the final banner, e.g. "3 failed, 28 passed in 271.53s". */
function readFinalBanner(run: PytestRun, title: string): void {
  const counts: Record<string, number> = {};
  for (const c of title.matchAll(/(\d+) (\w+)/g)) {
    const [, count = '', word = ''] = c;
    if (!/^s$|^\d/.test(word)) counts[word] = Number(count);
  }
  run.summary = { counts, duration: /\bin (\S+)/.exec(title)?.[1] ?? '', text: title };
}

/** A `=== title ===` banner: it opens a section, or is the final banner. */
function readBanner(r: Reading, text: string): boolean {
  const banner = /^=+ (.+?) =+$/.exec(text);
  if (!banner) return false;
  const title = banner.at(1)!;
  if (title === 'FAILURES' || title === 'ERRORS') r.section = 'failures';
  else if (title === 'short test summary info') r.section = 'summary';
  else if (title.endsWith('summary')) r.section = 'other';
  else if (/\bin \d[\d.]*s\b/.test(title) || title.startsWith('no tests ran')) readFinalBanner(r.run, title);
  return true;
}

/** A line of the failures section: a `___ name ___` heading starts one failure, other lines belong to it. */
function readFailureLine(r: Reading, text: string): void {
  const head = /^_+ (.+?) _+$/.exec(text);
  if (head) {
    r.failure = { name: head.at(1)!, lines: [] };
    r.failures.push(r.failure);
  } else if (r.failure && r.failure.lines.length < FAILURE_CAP) r.failure.lines.push(text);
}

/** A line of the short summary: the message of one failed test. */
function readShort(r: Reading, text: string): void {
  const m = SHORT.exec(text);
  const message = m?.at(2);
  if (m && message !== undefined) r.shorts.push({ id: m.at(1)!, message });
}

/** The start of a verbose test line, possibly with its result on the same line. */
function startTest(r: Reading, t: number | null, node: { id: string; rest: string }): void {
  r.run.verbose = true;
  if (r.open) closeTest(r, r.open, 'error', t, 'no result reported');
  const row: TestRow = { id: node.id, outcome: 'running', t0: t, t1: null, output: [], message: null, failure: [] };
  r.run.tests.push(row);
  r.open = row;
  const done = RESULT_LINE.exec(node.rest);
  if (done) closeTest(r, row, OUTCOME.get(done.at(1)!)!, t, done.at(2) ?? null);
  else if (node.rest) row.output.push(node.rest);
}

/** A line of the run section: a test, the result of the open test, its output, or a line of dots. */
function readRunLine(r: Reading, t: number | null, text: string): void {
  const node = readNodeId(text);
  if (node) {
    startTest(r, t, node);
    return;
  }
  if (r.open) {
    const result = RESULT_LINE.exec(text);
    if (result) closeTest(r, r.open, OUTCOME.get(result.at(1)!)!, t, result.at(2) ?? null);
    else r.open.output.push(text);
    return;
  }
  const dots = DOTS.exec(text);
  if (dots) r.run.files.push({ file: dots.at(1)!, results: Array.from(dots.at(2)!, (c) => DOT.get(c)!) });
}

/** Gives each failure section to the test it belongs to, or to the unnamed ones when no test claims it. */
function attachFailures(r: Reading): void {
  for (const f of r.failures) {
    const [head = '', ...params] = f.name.split('[');
    const tail = [head.replace(/\./g, '::'), ...params].join('[');
    const row = [...r.run.tests].reverse().find((t) => t.id.endsWith(`::${tail}`));
    if (row) {
      row.failure = f.lines;
      row.summary = summariseFailure(f.lines);
    } else {
      r.run.unnamed.push({
        name: f.name,
        message: r.shorts.find((s) => s.id.endsWith(`::${tail}`))?.message ?? null,
        lines: f.lines,
        summary: summariseFailure(f.lines),
      });
    }
  }
  for (const s of r.shorts) {
    const row = r.run.tests.find((t) => t.id === s.id);
    if (row) row.message = s.message;
  }
}

/** What pytest's console output shows so far. */
export function parsePytest(lines: Line[]): PytestRun {
  const r: Reading = {
    run: {
      verbose: false,
      collected: null,
      deselected: 0,
      selected: null,
      tests: [],
      files: [],
      summary: null,
      current: null,
      unnamed: [],
    },
    open: null,
    section: 'run',
    failure: null,
    failures: [],
    shorts: [],
    started: false,
  };

  for (const { t, text } of lines) {
    if (!r.started) {
      r.started = text.includes('test session starts');
      continue;
    }
    if (readCollected(r.run, text) || readBanner(r, text)) continue;
    if (r.section === 'failures') readFailureLine(r, text);
    else if (r.section === 'summary') readShort(r, text);
    else if (r.section === 'run') readRunLine(r, t, text);
  }

  r.run.current = r.open ? r.open.id : null;
  attachFailures(r);
  return r.run;
}

/** How many tests ended each way, counting named tests and the dots of the default reporter. */
export function countOutcomes(run: PytestRun): Record<Outcome, number> {
  const counts: Record<Outcome, number> = {
    passed: 0,
    failed: 0,
    skipped: 0,
    error: 0,
    xfailed: 0,
    xpassed: 0,
    running: 0,
  };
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
  const place = own >= 0 ? f.at(own) : last;
  return {
    doc,
    call: marked >= 0 ? f.at(marked)!.slice(1).trim() : null,
    at: place ? (/^\S+?:\d+/.exec(place)?.[0] ?? null) : null,
    lines: f.length,
  };
}
