import { error } from '@sveltejs/kit';
import { UpstreamError } from '$lib/server/upstream';
import { getService } from '$lib/server';

export const load = async ({ params, depends }) => {
	depends('app:poll');
	const number = Number(params.number);
	if (!Number.isInteger(number) || number < 1) error(404, 'Not a build number');
	const service = getService();
	try {
		const build = await service.build(params.job, number);
		if (!build) error(404, `${params.job} #${number} does not exist (Jenkins may have discarded it)`);
		return {
			now: Date.now(),
			refreshMs: build.state === 'running' ? 3000 : 0,
			build,
			jenkinsLink: service.jenkinsLink(params.job, number),
			failure: null as string | null
		};
	} catch (e) {
		if (!(e instanceof UpstreamError)) throw e;
		return { now: Date.now(), refreshMs: 5000, build: null, jenkinsLink: null, failure: e.message };
	}
};
