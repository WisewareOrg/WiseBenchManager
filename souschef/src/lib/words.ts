/** The words the pages use for durations, test ids and steps. Pure, shared by the server (verdicts) and the pages. */

/** The text with its first letter upper-cased. */
export const cap = (s: string): string => s.charAt(0).toUpperCase() + s.slice(1);
/** A number grouped in thousands. */
export const n = (x: number): string => x.toLocaleString('en-US');
/** A count and its noun, the noun made plural unless the count is one. */
export const plural = (x: number, w: string): string => `${n(x)} ${w}${x === 1 ? '' : 's'}`;
/** `a` as a percentage of `b`; zero when `b` is zero. */
export const pct = (a: number, b: number): number => (b ? (a / b) * 100 : 0);
/** The first seven characters of a commit id; empty when unknown. */
export const short = (c: string | null | undefined): string => (c ?? '').slice(0, 7);

/** `38 m 03 s`, `1 h 12 m`, `28 s`; empty when unknown. */
export function dur(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '';
  const s = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return h
    ? `${String(h)} h ${String(m)} m`
    : m
      ? `${String(m)} m ${String(s % 60).padStart(2, '0')} s`
      : `${String(s)} s`;
}

/** A timestamp as a time of day. */
export const clock = (t: number): string =>
  new Date(t).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

/** A byte count in GiB or MiB. */
export function size(b: number | null): string {
  if (b === null) return '';
  return b >= 2 ** 30 ? `${(b / 2 ** 30).toFixed(1)} GiB` : `${(b / 2 ** 20).toFixed(1)} MiB`;
}

const words = (s: string) => cap(s.replace(/^test_/, '').replace(/_/g, ' '));

/** `tests/x/test_a_b.py::TestC::test_d_e[TST001]` becomes suite "A b", name "D e", tag "TST001". */
export function testName(id: string): { suite: string; name: string; tag: string | null } {
  const m = /^(.*?)(?:\[(.*)\])?$/.exec(id)!;
  const path = m.at(1)!;
  const tag = m.at(2) ?? null;
  const parts = path.split('::');
  const file = parts.at(0)!.split('/').pop()!.replace(/\.py$/, '');
  return { suite: words(file), name: words(parts.at(-1)!), tag };
}

/** The name of a test directory, humanised: `host_suite` is "Host suite". */
export const suiteName = (dir: string): string => words(dir.replace(/~\d+$/, ''));

/**
 * A step's command as the page names it: what follows the last ` -- ` (where a wrapper ends and the command starts).
 * A pytest run is named for the directory it was pointed at.
 */
export function stepName(command: string): string {
  const tail = command.includes(' -- ') ? command.slice(command.lastIndexOf(' -- ') + 4) : command;
  const tests = /\bpytest\s+(?:-\S+\s+)*([^\s-]\S*)/.exec(tail);
  return tests ? suiteName(tests.at(1)!.replace(/\/$/, '').split('/').pop()!) : tail;
}

/** `image (lane-a)` is "Image". */
export const stageLabel = (name: string): string => cap(name.replace(/ \(.*\)$/, ''));

/** Consecutive equal lines become one line with a count; `== ` lines are marked for emphasis, `E ` lines as errors. */
export function collapse(lines: string[]): Array<{ text: string; times: number; kind: 'plain' | 'strong' | 'error' }> {
  const out: Array<{ text: string; times: number; kind: 'plain' | 'strong' | 'error' }> = [];
  for (const l of lines) {
    const last = out.at(-1);
    if (last?.text === l) last.times++;
    else out.push({ text: l, times: 1, kind: l.startsWith('== ') ? 'strong' : /^E {2,}/.test(l) ? 'error' : 'plain' });
  }
  return out;
}
