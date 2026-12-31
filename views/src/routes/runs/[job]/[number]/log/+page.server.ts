import { error } from '@sveltejs/kit';
import { segment } from '$lib/parse/console';
import { getService } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

const SHOWN = 4000;

export const load = async ({ params, url, depends }) => {
	depends('app:poll');
	const number = Number(params.number);
	const stage = url.searchParams.get('stage');
	const step = url.searchParams.get('step');
	const all = url.searchParams.get('all') === '1';
	try {
		const text = await getService().rawLog(params.job, number);
		if (text === null) error(404, `${params.job} #${number} does not exist`);
		let lines = text.split('\n').map((l) => l.replace(/^\[\d{4}-[^\]]+\] ?/, ''));
		let scope = 'whole console';
		if (stage !== null && step !== null) {
			const log = segment(text);
			const found = log.stages[Number(stage)]?.steps[Number(step)];
			if (found) {
				lines = found.lines.map((l) => l.text);
				scope = `${log.stages[Number(stage)].name} / ${found.command}`;
			}
		}
		const total = lines.length;
		return {
			now: Date.now(), refreshMs: 0, failure: null as string | null,
			scope, total, truncated: !all && total > SHOWN,
			text: (all ? lines : lines.slice(-SHOWN)).join('\n')
		};
	} catch (e) {
		if (!(e instanceof UpstreamError)) throw e;
		return { now: Date.now(), refreshMs: 0, failure: e.message, scope: '', total: 0, truncated: false, text: '' };
	}
};
