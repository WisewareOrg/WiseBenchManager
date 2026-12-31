import { json } from '@sveltejs/kit';
import { getHub } from '$lib/server';

/** What the build's run archived for it, or why there is nothing yet. */
export const GET = async ({ params }) => json(await getHub().record(params.job, Number(params.number), params.board));
