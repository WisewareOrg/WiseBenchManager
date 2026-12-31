import { error, type RequestEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';

/** One test's output from line `after`, and its failure text. Only the selected test is ever asked for. */
export const GET = async ({
  params,
  url,
}: RequestEvent<
  { job: string; number: string; board: string; dir: string },
  '/api/tests/[job]/[number]/[board]/[dir]'
>): Promise<Response> => {
  const id = url.searchParams.get('id');
  if (!id) error(400, 'No test id');
  const out = await getHub().testOutput(
    params.job,
    Number(params.number),
    params.board,
    params.dir,
    id,
    Number(url.searchParams.get('after') ?? 0),
  );
  if (!out) error(404, 'No such test');
  return Response.json(out);
};
