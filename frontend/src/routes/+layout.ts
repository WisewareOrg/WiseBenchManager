import { ask } from '#lib/ask';
import { getOverview, type Snapshot } from '#lib/boundary';
import { error } from '@sveltejs/kit';

/** The pages are drawn in the browser from what the Go server answers. */
export const ssr = false;

/** Runs once per visit: later pages are drawn from the live store. */
export const load = async (): Promise<{ snapshot: Snapshot }> => {
  const snapshot = await ask(getOverview());
  if (!snapshot) error(502, 'Souschef is not answering');
  return { snapshot };
};
