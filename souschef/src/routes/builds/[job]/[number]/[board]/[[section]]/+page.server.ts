import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

export const load = async ({ params }) => {
	const hub = getHub();
	await hub.ready;
	const number = Number(params.number);
	try {
		if (!hub.run(params.job, number)) await hub.open(params.job, number);
	} catch (e) {
		if (!(e instanceof UpstreamError)) throw e;
	}
	return { page: hub.buildPage(params.job, number, params.board), topic: `build:${params.job}#${number}:${params.board}` };
};
