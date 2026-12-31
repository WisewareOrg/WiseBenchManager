import { error, type RequestEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';

/** Streams a build's archived file from Jenkins, so the browser never sees Jenkins' address or credentials. */
export const GET = async ({
  params,
}: RequestEvent<
  { job: string; number: string; path: string },
  '/download/[job]/[number]/[...path]'
>): Promise<Response> => {
  try {
    const res = await getHub().download(params.job, Number(params.number), params.path);
    if (!res || res.status === 404 || !res.body) error(404, 'Jenkins no longer holds this file');
    const headers = new Headers({ 'content-type': 'application/octet-stream' });
    const length = res.headers.get('content-length');
    if (length) headers.set('content-length', length);
    const name = params.path.split('/').at(-1) ?? '';
    headers.set('content-disposition', `attachment; filename="${name.replace(/[^\w.-]/g, '_')}"`);
    return new Response(res.body, { headers });
  } catch (e) {
    if (e instanceof UpstreamError) error(502, e.message);
    throw e;
  }
};
