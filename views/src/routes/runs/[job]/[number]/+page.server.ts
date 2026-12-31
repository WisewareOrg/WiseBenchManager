import { error } from '@sveltejs/kit';
import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

export const load = async ({ params }) => {
	const number = Number(params.number);
	if (!Number.isInteger(number) || number < 1) error(404, 'Not a build number');
	const hub = getHub();
	try {
		const build = hub.run(params.job, number) ?? (await hub.open(params.job, number));
		if (!build) error(404, `${params.job} #${number} does not exist (Jenkins may have discarded it)`);
		return { build, topic: `run:${params.job}#${number}`, jenkinsLink: hub.jenkinsLink(params.job, number), failure: null as string | null };
	} catch (e) {
		if (!(e instanceof UpstreamError)) throw e;
		return { build: null, topic: `run:${params.job}#${number}`, jenkinsLink: null, failure: e.message };
	}
};
