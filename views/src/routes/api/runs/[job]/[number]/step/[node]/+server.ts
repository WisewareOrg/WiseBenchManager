import { error, json } from '@sveltejs/kit';
import { getHub } from '$lib/server';

/** A step with the bulk text the run page leaves out: test output, failure sections, warnings. */
export const GET = async ({ params }) => {
	const step = await getHub().stepDetail(params.job, Number(params.number), Number(params.node));
	if (!step) error(404, 'No such step');
	return json(step);
};
