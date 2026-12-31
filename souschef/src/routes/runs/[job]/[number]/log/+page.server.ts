import { error, type ServerLoadEvent } from '@sveltejs/kit';
import { getHub } from '$lib/server';

const SHOWN = 4000;

/** The console text of a run, or of one step of it, cut to its last lines unless `?all=1` asks for the whole. */
export const load = async ({
  params,
  url,
}: ServerLoadEvent<{ job: string; number: string }, Record<string, never>, '/runs/[job]/[number]/log'>): Promise<{
  nodeQuery: string;
  scope: string;
  total: number;
  truncated: boolean;
  text: string;
}> => {
  const number = Number(params.number);
  const node = url.searchParams.get('node');
  const all = url.searchParams.get('all') === '1';
  const hub = getHub();
  if (!hub.run(params.job, number)) await hub.open(params.job, number).catch(() => null);
  const text = await hub.rawLog(params.job, number, node === null ? undefined : Number(node));
  if (text === null) error(404, `No log held for ${params.job} #${String(number)}`);
  const lines = text.split('\n');
  const step =
    node === null
      ? null
      : hub
          .run(params.job, number)
          ?.stages.flatMap((s) => s.steps)
          .find((s) => s.id === Number(node));
  return {
    nodeQuery: node === null ? '' : `&node=${node}`,
    scope: step ? step.command : 'whole console',
    total: lines.length,
    truncated: !all && lines.length > SHOWN,
    text: (all ? lines : lines.slice(-SHOWN)).join('\n'),
  };
};
