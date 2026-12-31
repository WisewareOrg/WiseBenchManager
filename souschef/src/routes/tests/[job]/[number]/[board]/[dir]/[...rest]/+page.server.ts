import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

export const load = async ({ params }) => {
	const hub = getHub();
	await hub.ready;
	const number = Number(params.number);
	const topic = `test:${params.job}#${number}:${params.board}:${params.dir}`;
	const selected = params.rest?.startsWith('t/') ? params.rest.slice(2) : null;
	try {
		if (!hub.run(params.job, number)) await hub.open(params.job, number);
	} catch (e) {
		if (!(e instanceof UpstreamError)) throw e;
	}
	return { page: hub.testPage(params.job, number, params.board, params.dir), topic, selected };
};
