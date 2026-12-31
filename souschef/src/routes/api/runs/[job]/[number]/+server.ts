import { error, type RequestEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

/** The same view model the run page renders, for checks and scripts. */
export const GET = async ({
  params,
}: RequestEvent<{ job: string; number: string }, '/api/runs/[job]/[number]'>): Promise<Response> => {
  try {
    const build = await getHub().open(params.job, Number(params.number));
    if (!build) error(404, 'No such build');
    return Response.json(build);
  } catch (e) {
    if (e instanceof UpstreamError) error(502, e.message);
    throw e;
  }
};
