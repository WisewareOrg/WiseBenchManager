import type { LoadEvent } from '@sveltejs/kit';
import { ask } from '#lib/records';
import type { TestPage } from '#lib/types';

/** One test run's page and the topic that keeps it current; `t/<id>` after the directory picks a test. */
export const load = async ({
  params,
}: LoadEvent<{ job: string; number: string; board: string; dir: string; rest: string }>): Promise<{
  page: TestPage | null;
  topic: string;
  selected: string | null;
}> => {
  const topic = `test:${params.job}#${params.number}:${params.board}:${params.dir}`;
  const selected = params.rest.startsWith('t/') ? params.rest.slice(2) : null;
  return { page: await ask<TestPage>(`/api/now?t=${encodeURIComponent(topic)}`), topic, selected };
};
