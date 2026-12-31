import { ask } from '#lib/records';
import type { Snapshot } from '#lib/types';
import { error } from '@sveltejs/kit';

/** The pages are drawn in the browser from what the Go server answers. */
export const ssr = false;

/** Runs once per visit: later pages are drawn from the live store. */
export const load = async (): Promise<{ snapshot: Snapshot }> => {
  const snapshot = await ask<Snapshot>('/api/now?t=core');
  if (!snapshot) error(502, 'Souschef is not answering');
  return { snapshot };
};
