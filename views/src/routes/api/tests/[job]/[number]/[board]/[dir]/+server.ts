import { error, json } from '@sveltejs/kit';
import { getHub } from '$lib/server';

/** One test's output from line `after`, and its failure text. Only the selected test is ever asked for. */
export const GET = async ({ params, url }) => {
	const id = url.searchParams.get('id');
	if (!id) error(400, 'No test id');
	const out = await getHub().testOutput(params.job, Number(params.number), params.board, params.dir, id, Number(url.searchParams.get('after') ?? 0));
	if (!out) error(404, 'No such test');
	return json(out);
};
