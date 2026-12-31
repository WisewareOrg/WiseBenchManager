import { error, redirect } from '@sveltejs/kit';
import { buildHref, testHref } from '$lib/format';
import { getHub } from '$lib/server';

/** A Jenkins run has no page. It sends you to its first failed test run, else its running part, else its build. */
export const load = async ({ params }) => {
	const number = Number(params.number);
	const hub = getHub();
	await hub.ready;
	const view = hub.run(params.job, number) ?? (await hub.open(params.job, number).catch(() => null));
	if (!view) error(404, `${params.job} #${number} is not here`);
	const mine = (x: { job: string; number: number }) => x.job === params.job && x.number === number;
	const snap = hub.snapshot();
	const tests = snap.tests.filter(mine);
	const t = tests.find((x) => x.state === 'failed') ?? tests.find((x) => x.state === 'running');
	if (t) redirect(307, testHref(t.job, t.number, t.board, t.dir));
	const b = snap.builds.filter(mine)[0] ?? undefined;
	if (b) redirect(307, buildHref(b.job, b.number, b.board));
	if (tests[0]) redirect(307, testHref(tests[0].job, tests[0].number, tests[0].board, tests[0].dir));
	error(404, `${params.job} #${number} holds no build or test run`);
};
