/** What the pages say of the results of a test run. Pure. */
import type { Result, TestRun } from './boundary';
import { duration, since } from './format';

/** Whether a test failed or stopped on an error. */
export const fails = ({ outcome }: Result): boolean => outcome === 'failed' || outcome === 'error';

/** How many tests have been carried out or skipped; one that is on, or was cut off, is not among them. */
export const done = (results: Result[]): number =>
  results.filter(({ outcome }) => outcome !== 'running' && outcome !== 'unfinished').length;

/** How far a test run is: "14 of 31", or "14 done" while nobody has said how many there are. */
export function progress({ results, total }: TestRun): string {
  if (!results) return 'not recorded';
  return total === null ? `${String(done(results))} done` : `${String(done(results))} of ${String(total)}`;
}

/** How long a test took, or has been on; the outcome itself for one that was not carried out. */
export function timeOf(result: Result, now: number): string {
  if (result.outcome === 'skipped' || result.outcome === 'unfinished') return result.outcome;
  return duration(result.outcome === 'running' ? since(result.startedAt, now) : result.ms);
}
