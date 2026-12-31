import { error } from '@sveltejs/kit';
import { getHub } from '$lib/server';

const SHOWN = 4000;

export const load = async ({ params, url }) => {
	const number = Number(params.number);
	const node = url.searchParams.get('node');
	const all = url.searchParams.get('all') === '1';
	const hub = getHub();
	if (!hub.run(params.job, number)) await hub.open(params.job, number).catch(() => null);
	const text = await hub.rawLog(params.job, number, node === null ? undefined : Number(node));
	if (text === null) error(404, `No log held for ${params.job} #${number}`);
	const lines = text.split('\n');
	const step = node === null ? null : hub.run(params.job, number)?.stages.flatMap((s) => s.steps).find((s) => s.id === Number(node));
	return {
		nodeQuery: node === null ? '' : `&node=${node}`,
		scope: step ? step.command : 'whole console',
		total: lines.length,
		truncated: !all && lines.length > SHOWN,
		text: (all ? lines : lines.slice(-SHOWN)).join('\n')
	};
};
