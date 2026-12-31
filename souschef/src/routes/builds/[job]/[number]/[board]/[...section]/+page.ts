import type { LoadEvent } from '@sveltejs/kit';
import { ask } from '#lib/records';
import type { BuildPage } from '#lib/types';

/** One board's build page, and the topic that keeps it current. */
export const load = async ({
  params,
}: LoadEvent<{ job: string; number: string; board: string }>): Promise<{ page: BuildPage | null; topic: string }> => {
  const topic = `build:${params.job}#${params.number}:${params.board}`;
  return { page: await ask<BuildPage>(`/api/now?t=${encodeURIComponent(topic)}`), topic };
};
