import type { ServerLoadEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';
import type { TestPage } from '$lib/types';

/** One test run's page, opening the run from Jenkins if the hub lacks it; `t/<id>` after the directory picks a test. */
export const load = async ({
  params,
}: ServerLoadEvent<
  { job: string; number: string; board: string; dir: string; rest: string },
  Record<string, never>,
  '/tests/[job]/[number]/[board]/[dir]/[...rest]'
>): Promise<{
  page: TestPage | null;
  topic: string;
  selected: string | null;
}> => {
  const hub = getHub();
  await hub.ready;
  const number = Number(params.number);
  const topic = `test:${params.job}#${String(number)}:${params.board}:${params.dir}`;
  const selected = params.rest.startsWith('t/') ? params.rest.slice(2) : null;
  try {
    if (!hub.run(params.job, number)) await hub.open(params.job, number);
  } catch (e) {
    if (!(e instanceof UpstreamError)) throw e;
  }
  return { page: hub.testPage(params.job, number, params.board, params.dir), topic, selected };
};
