import type { RequestEvent } from '@sveltejs/kit';
import { getHub } from '#lib/server';

/** What the build's run archived for it, or why there is nothing yet. */
export const GET = async ({
  params,
}: RequestEvent<
  { job: string; number: string; board: string },
  '/api/builds/[job]/[number]/[board]/record'
>): Promise<Response> => Response.json(await getHub().record(params.job, Number(params.number), params.board));
