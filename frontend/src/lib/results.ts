/** What the pages say of the results of a test run. Pure. */
import type { Result, ResultOutcome, TestRun } from './boundary';
import { duration, since } from './format';

/** What a colour stands for, in the key of a graph. */
interface Meaning {
  word: string;
  colour: string;
}

const FAILED = { word: 'failed', colour: 'fail' };

/** The word and the colour for how a test ended; an error counts as a failure. */
export const OUTCOMES: Record<ResultOutcome, Meaning> = {
  passed: { word: 'passed', colour: 'ok' },
  failed: FAILED,
  error: FAILED,
  skipped: { word: 'skipped', colour: 'off' },
  unfinished: { word: 'unfinished', colour: 'unmade' },
  running: { word: 'on now', colour: 'live' },
};

/** Those of them that some results have, always in the same order. */
export const meaningsOf = (results: Array<{ outcome: ResultOutcome }>): Meaning[] => [
  ...new Set(Object.values(OUTCOMES).filter((look) => results.some(({ outcome }) => OUTCOMES[outcome] === look))),
];

/** Whether a test failed or stopped on an error. */
export const fails = ({ outcome }: Pick<Result, 'outcome'>): boolean => outcome === 'failed' || outcome === 'error';

/** A result with what tells it from the others of its test run. */
export interface Keyed {
  /** The test; each time but the first that it ran, with a number behind it. No test has a line break in its name. */
  key: string;
  result: Result;
}

/** In the order they ran. A test that ran more than once is there each time. */
export function inOrder(results: Result[]): Keyed[] {
  const times = new Map<string, number>();
  return [...results]
    .sort((a, b) => a.order - b.order)
    .map((result) => {
      const time = (times.get(result.test) ?? 0) + 1;
      times.set(result.test, time);
      return { key: time === 1 ? result.test : `${result.test}\n${String(time)}`, result };
    });
}

/** How many tests have been carried out or skipped; one that is on, or was cut off, is not among them. */
export const done = (results: Result[]): number =>
  results.filter(({ outcome }) => outcome !== 'running' && outcome !== 'unfinished').length;

/** How far a test run is: "14 of 31", or "14 done" while nobody has said how many there are. */
export function progress({ results, total }: TestRun): string {
  if (!results) return 'not recorded';
  return total === null ? `${String(done(results))} done` : `${String(done(results))} of ${String(total)}`;
}

/** How long a test took, or has been on. */
export const took = (result: Result, now: number): number | null =>
  result.outcome === 'running' ? since(result.startedAt, now) : result.ms;

/** Whether a test that ended so was carried out, so that it took a time. */
export const timed = (outcome: ResultOutcome): boolean => outcome !== 'skipped' && outcome !== 'unfinished';

/** How a test ended and how long it took; the outcome alone for one that was not carried out. */
export const endedIn = (outcome: ResultOutcome, ms: number | null): string[] =>
  timed(outcome) ? [outcome, duration(ms)] : [outcome];

/** How long a test took, or has been on; the outcome itself for one that was not carried out. */
export const timeOf = (result: Result, now: number): string =>
  timed(result.outcome) ? duration(took(result, now)) : result.outcome;
