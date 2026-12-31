import { error, json } from '@sveltejs/kit';
import { getHub } from '$lib/server';

export const GET = async ({ params }) => {
	const detail = await getHub().junitCase(params.job, Number(params.number), Number(params.index));
	if (!detail) error(404, 'No such test');
	return json(detail);
};
