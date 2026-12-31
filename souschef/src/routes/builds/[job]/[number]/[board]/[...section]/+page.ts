import type { LoadEvent } from '@sveltejs/kit';
import { ask } from '#lib/ask';
import { getBuild, type BuildPage } from '#lib/boundary';

/** One board's build page, and the topic that keeps it current. */
export const load = async ({
  params,
}: LoadEvent<{ job: string; number: string; board: string }>): Promise<{ page: BuildPage | null; topic: string }> => {
  const topic = `build:${params.job}#${params.number}:${params.board}`;
  return { page: await ask(getBuild(params.job, Number(params.number), params.board)), topic };
};
