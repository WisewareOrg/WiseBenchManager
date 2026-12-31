import type { ServerLoadEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';
import { UpstreamError } from '$lib/server/upstream';
import type { BuildPage } from '$lib/types';

/** One board's build page, opening the run from Jenkins when the hub does not hold it yet. */
export const load = async ({
  params,
}: ServerLoadEvent<
  { job: string; number: string; board: string; section: string },
  Record<string, never>,
  '/builds/[job]/[number]/[board]/[...section]'
>): Promise<{
  page: BuildPage | null;
  topic: string;
}> => {
  const hub = getHub();
  await hub.ready;
  const number = Number(params.number);
  try {
    if (!hub.run(params.job, number)) await hub.open(params.job, number);
  } catch (e) {
    if (!(e instanceof UpstreamError)) throw e;
  }
  return {
    page: hub.buildPage(params.job, number, params.board),
    topic: `build:${params.job}#${String(number)}:${params.board}`,
  };
};
