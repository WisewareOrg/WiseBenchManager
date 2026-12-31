import { error, redirect, type ServerLoadEvent } from '@sveltejs/kit';
import { buildHref, testHref } from '$lib/format';
import { getHub } from '$lib/server';

/** A Jenkins run has no page. It sends you to its first failed test run, else its running part, else its build. */
export const load = async ({
  params,
}: ServerLoadEvent<{ job: string; number: string }, Record<string, never>, '/runs/[job]/[number]'>): Promise<never> => {
  const number = Number(params.number);
  const hub = getHub();
  await hub.ready;
  const view = hub.run(params.job, number) ?? (await hub.open(params.job, number).catch(() => null));
  if (!view) error(404, `${params.job} #${String(number)} is not here`);
  const mine = (x: { job: string; number: number }): boolean => x.job === params.job && x.number === number;
  const snap = hub.snapshot();
  const tests = snap.tests.filter((x) => mine(x));
  const t = tests.find((x) => x.state === 'failed') ?? tests.find((x) => x.state === 'running');
  if (t) redirect(307, testHref(t.job, t.number, t.board, t.dir));
  const b = snap.builds.find((x) => mine(x));
  if (b) redirect(307, buildHref(b.job, b.number, b.board));
  const first = tests.at(0);
  if (first) redirect(307, testHref(first.job, first.number, first.board, first.dir));
  error(404, `${params.job} #${String(number)} holds no build or test run`);
};
