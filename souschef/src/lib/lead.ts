/**
 * The lead of each page: the one thing it puts first, decided from the data by rule. Nothing here knows a project's
 * names; targets, steps and counts come from the runs. When a source cannot be read, no lead says that nothing is
 * wrong: it says what it cannot know.
 */
import { buildHref, testHref } from './format';
import type { BuildItem, Health, RunState, Snapshot, TestRunItem } from './types';
import { clock, dur, n, plural } from './words';

/** A sentence made of plain words and links. */
export type Say = ReadonlyArray<string | { text: string; href: string }>;

/** What colour the lead takes: wrong now, work that had to be done, fine, running, or not known. */
export type Tone = 'fail' | 'work' | 'ok' | 'live' | 'off';

/** One failing test, as a link to it. */
export interface Chip {
  name: string;
  tag: string | null;
  href: string;
}

/** One of several things wrong. */
export interface LeadLine {
  title: string;
  sub: Say;
}

/** What a page puts first. */
export interface Lead {
  tone: Tone;
  title: string;
  sub: Say;
  /** At most six failing tests; `more` counts the rest. */
  chips: Chip[];
  more: number;
  /** Set when several things are wrong: one line for each, and the title counts them. */
  lines: LeadLine[];
  /** A figure that belongs to the sentence: the figure itself, and the words after it. */
  right: { figure: string; words: string } | null;
}

const MAX_CHIPS = 6;
/** A build that found less than this share of what it wanted in the cache is the one the Caches lead names. */
const CACHE_LOW = 0.9;
/** More recipes than this, and more than three times the usual, is far more than usual. */
const FAR_MORE = 10;

const lead = (tone: Tone, title: string, sub: Say = [], extra: Partial<Lead> = {}): Lead => ({
  tone,
  title,
  sub,
  chips: [],
  more: 0,
  lines: [],
  right: null,
  ...extra,
});

/** The suite a test run is of: the directory pytest was pointed at, which no renaming of the step changes. */
const suiteOf = (t: TestRunItem): string => t.dir.replace(/~\d+$/, '');

const finished = (state: RunState): boolean => state === 'passed' || state === 'failed' || state === 'unstable';

const lower = (s: string): string => s.toLowerCase();

const lowerFirst = (s: string): string => s.charAt(0).toLowerCase() + s.slice(1);

/** Whether `a` started after `b`; a run not yet started is the newest. */
const startedAfter = (a: { startedAt: number | null }, b: { startedAt: number | null }): boolean =>
  (a.startedAt ?? Infinity) > (b.startedAt ?? Infinity);

/** The newest of a list by start time. */
const newest = <T extends { startedAt: number | null }>(list: T[]): T | undefined =>
  list.reduce<T | undefined>((best, x) => (!best || startedAfter(x, best) ? x : best), undefined);

/** The newest finished build of every target. */
export function newestBuilds(core: Pick<Snapshot, 'builds'>): BuildItem[] {
  const boards = [...new Set(core.builds.map((b) => b.board))];
  return boards
    .map(
      (board) =>
        newest(core.builds.filter((b) => b.board === board && b.label === 'Build' && finished(b.state))) ??
        newest(core.builds.filter((b) => b.board === board && finished(b.state))),
    )
    .filter((b): b is BuildItem => b !== undefined && b.board !== null);
}

/** The newest finished run of every target and suite; a suite is told by its directory, not by its step's name. */
export function newestTests(core: Pick<Snapshot, 'tests'>): TestRunItem[] {
  const seen = new Set<string>();
  const out: TestRunItem[] = [];
  const byStart = core.tests
    .filter((t) => finished(t.state) && t.board !== null)
    .sort((a, b) => Number(startedAfter(b, a)) - Number(startedAfter(a, b)));
  for (const t of byStart) {
    const key = `${t.board!}\u0000${suiteOf(t)}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(t);
  }
  return out;
}

/** How many tests a run counts: what pytest planned, else what it has done. */
const totalOf = (t: TestRunItem): number => t.counts.total ?? t.counts.done;

/** "raspberry fails 1 of 31 host tests". */
function failsSay(t: TestRunItem): string {
  if (t.stoppedAt) return `${t.board!}: ${lowerFirst(t.stoppedAt)}`;
  return `${t.board!} fails ${String(t.counts.failed)} of ${String(totalOf(t))} ${lower(t.label)}`;
}

const runLink = (job: string, number: number, href: string): Say[number] => ({
  text: `${job} #${String(number)}`,
  href,
});

/** The failing tests of a run as chips, at most six. */
function chipsOf(t: TestRunItem): Pick<Lead, 'chips' | 'more'> {
  const chips = t.failing.slice(0, MAX_CHIPS).map((f) => ({
    name: f.name,
    tag: f.tag,
    href: testHref(t.job, t.number, t.board, t.dir, f.id),
  }));
  return { chips, more: Math.max(0, t.failing.length - chips.length) };
}

/** Where a run that is being tested again stands, as words with a link. */
function again(t: TestRunItem, core: Pick<Snapshot, 'tests'>): Say {
  const x = core.tests.find((y) => y.state === 'running' && y.board === t.board && suiteOf(y) === suiteOf(t));
  if (!x) return [];
  const failed = x.counts.failed ? String(x.counts.failed) : 'none';
  return [
    ' ',
    { text: 'Being tested again now', href: testHref(x.job, x.number, x.board, x.dir) },
    `: ${String(x.counts.done)} of ${x.counts.total === null ? '?' : String(x.counts.total)} done, ${failed} failed so far.`,
  ];
}

/** What a source that cannot be read says in place of "nothing is wrong". */
function unreadable(sources: Array<[string, Health | null]>): Lead | null {
  const down = sources.filter(([, h]) => !h?.ok);
  if (!down.length) return null;
  const names = down.map(([name]) => name).join(' and ');
  const missing = down.every(([, h]) => h === null);
  const at = down.map(([, h]) => h?.at ?? null).filter((t): t is number => t !== null);
  const since = at.length ? ` The last answer came at ${clock(Math.min(...at))}.` : '';
  if (missing) return lead('off', `${names} is not set up`, ['Nothing here can be judged without it.']);
  return lead('off', `${names} is not answering`, [
    `What is shown is what it last said.${since} Nothing here can say that nothing is wrong.`,
  ]);
}

/** Several things wrong are listed, one line each; one is the lead itself. */
function wrong(items: Array<{ title: string; sub: Say; test?: TestRunItem }>): Lead | null {
  const only = items.at(0);
  if (only === undefined) return null;
  if (items.length === 1) return lead('fail', only.title, only.sub, only.test ? chipsOf(only.test) : {});
  return lead('fail', `${String(items.length)} things are wrong`, [], {
    lines: items.map((i) => ({ title: i.title, sub: i.sub })),
  });
}

/** What is wrong on a build that did not work. */
function buildWrong(b: BuildItem): { title: string; sub: Say } {
  const board = b.board!;
  const when = b.endedAt ? `, ${clock(b.endedAt)}` : '';
  return {
    title: `${board} does not build`,
    sub: [`${b.verdict}, `, runLink(b.job, b.number, buildHref(b.job, b.number, b.board)), `${when}.`],
  };
}

/** The Bench: is anything wrong? A machine that is offline first, then a target's newest build or test run. */
export function benchLead(core: Snapshot): Lead {
  const offline = core.agents
    .filter((a) => a.state === 'offline')
    .map((a) => ({
      title: `${a.name} is offline`,
      sub: [`${a.offlineReason ?? 'Jenkins gives no reason.'} Nothing can run on it until it is back.`] as Say,
    }));
  const builds = newestBuilds(core)
    .filter((b) => b.state === 'failed')
    .map((b) => buildWrong(b));
  const tests = newestTests(core)
    .filter((t) => t.state === 'failed')
    .map((t) => ({
      title: failsSay(t),
      sub: [
        runLink(t.job, t.number, testHref(t.job, t.number, t.board, t.dir)),
        `, ended ${t.endedAt ? clock(t.endedAt) : 'just now'}.`,
        ...again(t, core),
      ] as Say,
      test: t,
    }));
  const bad = wrong([...offline, ...builds, ...tests]);
  if (bad) return bad;
  const down = unreadable([['Jenkins', core.jenkins]]);
  if (down) return down;
  const boards = [...new Set(core.builds.map((b) => b.board).filter((b): b is string => b !== null))];
  const untested = boards.filter((b) => !core.tests.some((t) => t.board === b && finished(t.state)));
  if (!newestBuilds(core).length && !newestTests(core).length) {
    return lead('off', 'Nothing has finished yet', ['There is nothing to judge until a build or a test run ends.']);
  }
  return lead(
    'ok',
    'Nothing is wrong',
    untested.length
      ? [`${untested.join(' and ')} has no finished tests yet. Everything else passed.`]
      : ['Every target builds and passes its tests.'],
  );
}

/** Builds: do the newest builds work? */
export function buildsLead(core: Snapshot, board: string | null): Lead {
  const newestOnes = newestBuilds(core).filter((b) => board === null || b.board === board);
  const bad = newestOnes.filter((b) => b.state === 'failed');
  if (bad.length) {
    const sub = bad.flatMap((b, i): Say => [
      ...(i ? [' '] : []),
      `${b.verdict}, `,
      runLink(b.job, b.number, buildHref(b.job, b.number, b.board)),
      '.',
    ]);
    const title =
      bad.length === 1 ? `${bad.at(0)!.board!} does not build` : `${String(bad.length)} targets do not build`;
    return lead('fail', title, sub);
  }
  const down = unreadable([['Jenkins', core.jenkins]]);
  if (down) return down;
  const long = [...newestOnes].sort((a, b) => (b.durationMs ?? 0) - (a.durationMs ?? 0)).at(0);
  if (!long) return lead('off', 'No build has finished yet', []);
  const title = newestOnes.length > 1 ? 'Every target builds' : `${long.board!} builds`;
  return lead('ok', title, [
    'Of the newest builds, ',
    runLink(long.job, long.number, buildHref(long.job, long.number, long.board)),
    ` took longest: ${dur(long.durationMs)}, ${lowerFirst(long.verdict)}.`,
  ]);
}

/** Tests: what fails now? */
export function testsLead(core: Snapshot, filter: (t: TestRunItem) => boolean): Lead {
  const now = newestTests(core).filter((t) => filter(t));
  const bad = now.filter((t) => t.state === 'failed');
  const at = (t: TestRunItem): Say => [
    runLink(t.job, t.number, testHref(t.job, t.number, t.board, t.dir)),
    `, ended ${t.endedAt ? clock(t.endedAt) : 'just now'}.`,
    ...again(t, core),
  ];
  if (bad.length === 1 && bad[0]) return lead('fail', failsSay(bad[0]), at(bad[0]), chipsOf(bad[0]));
  if (bad.length) {
    return lead('fail', `${String(bad.length)} suites fail`, [], {
      lines: bad.map((t) => ({ title: failsSay(t), sub: at(t) })),
    });
  }
  const down = unreadable([['Jenkins', core.jenkins]]);
  if (down) return down;
  if (!now.length) return lead('off', 'No test run has finished yet', []);
  return lead('ok', 'Everything passes', [
    `The newest run of ${now.length === 1 ? 'this suite' : `all ${String(now.length)} suites`} passed.`,
  ]);
}

/** A test run's own lead: what failed. Runs that are going or passed have none; their figure carries the colour. */
export function testRunLead(t: TestRunItem): Lead | null {
  if (t.state === 'failed' && !t.stoppedAt) {
    return lead('fail', `${String(t.counts.failed)} of ${String(totalOf(t))} ${lower(t.label)} failed`, [], chipsOf(t));
  }
  if (t.state === 'failed') return lead('fail', t.stoppedAt!, []);
  if (t.state === 'aborted') {
    return lead(
      'off',
      `Stopped, ${String(t.counts.done)} of ${t.counts.total === null ? '?' : String(t.counts.total)} done`,
    );
  }
  return null;
}

/** The median of a list of numbers. */
const median = (list: number[]): number => [...list].sort((a, b) => a - b).at(Math.floor(list.length / 2))!;

/** What the build's cost is, and whether it is far more than usual; the earlier builds are what "usual" means. */
function costSay(compiled: number, earlier: number[], board: string | null): { far: boolean; say: string } {
  const far = earlier.length >= 2 && compiled > FAR_MORE && compiled > 3 * median(earlier);
  if (far) {
    const list = earlier
      .map(String)
      .join(', ')
      .replace(/, (\d+)$/, ' and $1');
    return { far, say: `Far more than usual: the ${String(earlier.length)} builds before it compiled ${list}.` };
  }
  if (earlier.length < 2 && compiled) {
    const held = earlier.length ? 'Only one earlier build is' : 'No earlier build is';
    return { far, say: `${held} held for ${board ?? 'this target'}, so there is no usual to compare with.` };
  }
  return { far, say: '' };
}

/** A build's Overview: is it any good, and what did it cost? */
export function overviewLead(
  b: BuildItem,
  tests: TestRunItem[],
  facts: { compiled: number; earlierCompiled: number[]; inBitbake: string },
): Lead {
  const right = { figure: facts.inBitbake, words: 'in BitBake' };
  const cost = costSay(facts.compiled, facts.earlierCompiled, b.board);
  const compiledSay = facts.compiled ? `${plural(facts.compiled, 'recipe')} compiled.` : 'Nothing had to be compiled.';
  const bad = tests.filter((t) => t.state === 'failed' && !t.stoppedAt);
  if (bad.length) {
    const parts = bad.map((t) => `${String(t.counts.failed)} of ${String(totalOf(t))} ${lower(t.label)}`);
    const chips = bad.flatMap((t) => chipsOf(t).chips).slice(0, MAX_CHIPS);
    const all = bad.reduce((sum, t) => sum + t.failing.length, 0);
    return lead('fail', `Its image fails ${parts.join(' and ')}`, [`The build itself worked. ${compiledSay}`], {
      chips,
      more: Math.max(0, all - chips.length),
      right,
    });
  }
  if (facts.compiled) {
    return lead('work', `${plural(facts.compiled, 'recipe')} had to be compiled`, cost.say ? [cost.say] : [], {
      right,
    });
  }
  return lead('ok', 'Nothing had to be compiled', [], { right });
}

/** Caches: is the cache saving work? Judged on the newest build of every target. */
export function cachesLead(core: Snapshot, bakery: Health | null): Lead {
  const newestOnes = newestBuilds(core).filter((b) => b.cache && b.cache.hitRate !== null && b.cache.wanted > 0);
  const rates = newestOnes.map((b) => ({ b, rate: b.cache!.hitRate!, missed: b.cache!.missed }));
  const worst = rates.reduce<(typeof rates)[number] | undefined>((w, x) => (!w || x.rate < w.rate ? x : w), undefined);
  if (worst && worst.rate < CACHE_LOW) {
    const rest = rates.filter((x) => x !== worst).map((x) => x.rate);
    const others = rest.length ? ` The other builds found ${pct(Math.min(...rest))} or more.` : '';
    return lead(
      'work',
      `${n(worst.missed)} objects had to be built for ${worst.b.board!}`,
      [
        `The cache had only ${pct(worst.rate)} of what `,
        runLink(worst.b.job, worst.b.number, buildHref(worst.b.job, worst.b.number, worst.b.board)),
        ` wanted.${others}`,
      ],
      { right: { figure: pct(1 - worst.rate), words: 'missing' } },
    );
  }
  const down = unreadable([
    ['Jenkins', core.jenkins],
    ['Bakery', bakery],
  ]);
  if (down) return down;
  if (!worst) return lead('off', 'No build has reported its cache use yet', []);
  return lead('ok', `The newest builds found ${pct(Math.min(...rates.map((x) => x.rate)))} or more in the cache`, []);
}

/** A share as a percentage with one decimal. */
const pct = (share: number): string => `${(share * 100).toFixed(1)}%`;
