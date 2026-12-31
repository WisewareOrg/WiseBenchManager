import { error, redirect, type LoadEvent } from '@sveltejs/kit';
import { buildHref, testHref } from '#lib/format';
import { ask } from '#lib/records';
import type { Snapshot } from '#lib/types';

/** A Jenkins run has no page. It sends you to its first failed test run, else its running part, else its build. */
export const load = async ({ params }: LoadEvent<{ job: string; number: string }>): Promise<never> => {
  const core = await ask<Snapshot>('/api/now?t=core');
  const mine = (x: { job: string; number: number }): boolean =>
    x.job === params.job && String(x.number) === params.number;
  const tests = core?.tests.filter((x) => mine(x)) ?? [];
  const build = core?.builds.find((x) => mine(x));
  const test =
    tests.find((x) => x.state === 'failed') ??
    tests.find((x) => x.state === 'running') ??
    (build ? undefined : tests.at(0));
  if (test) redirect(307, testHref(test.job, test.number, test.board, test.dir));
  if (build) redirect(307, buildHref(build.job, build.number, build.board));
  error(404, `${params.job} #${params.number} is not here`);
};
