import { error, type LoadEvent } from '@sveltejs/kit';
import { ask } from '#lib/ask';
import { getLog, type Log } from '#lib/boundary';

/** How many of the last lines are shown until all are asked for. */
const SHOWN = 4000;

/** The console text of a run, or of one step of it, cut to its last lines unless `?all=1` asks for the whole. */
export const load = async ({
  params,
  url,
}: LoadEvent<{ job: string; number: string }>): Promise<Log & { cut: boolean; node: string | null }> => {
  const node = url.searchParams.get('node');
  const all = url.searchParams.has('all');
  const log = await ask(getLog(params.job, Number(params.number), Number(node), all ? 0 : SHOWN));
  if (!log) error(404, `No log of ${params.job} #${params.number}`);
  return {
    ...log,
    cut: !all && log.text.split('\n').length < log.total,
    node,
  };
};
