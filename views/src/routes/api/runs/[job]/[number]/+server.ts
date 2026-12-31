import { error, json } from '@sveltejs/kit';
import { getService } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

/** The same view model the run page renders, for checks and scripts. */
export const GET = async ({ params }) => {
	try {
		const build = await getService().build(params.job, Number(params.number));
		if (!build) error(404, 'No such build');
		return json(build);
	} catch (e) {
		if (e instanceof UpstreamError) error(502, e.message);
		throw e;
	}
};
