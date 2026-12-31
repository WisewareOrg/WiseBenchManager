import { error, type LoadEvent } from '@sveltejs/kit';
import { ask } from '#lib/records';

/** The console text of a run, or of one step of it, cut to its last lines unless `?all=1` asks for the whole. */
export const load = async ({
  params,
  url,
}: LoadEvent<{ job: string; number: string }>): Promise<{
  scope: string;
  total: number;
  text: string;
  cut: boolean;
  node: string | null;
}> => {
  const log = await ask<{ scope: string; total: number; text: string }>(
    `/api/runs/${encodeURIComponent(params.job)}/${params.number}/log${url.search}`,
  );
  if (!log) error(404, `No log of ${params.job} #${params.number}`);
  return {
    ...log,
    cut: !url.searchParams.has('all') && log.text.split('\n').length < log.total,
    node: url.searchParams.get('node'),
  };
};
