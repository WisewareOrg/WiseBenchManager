import { getHub } from '#lib/server';
import type { Snapshot } from '#lib/types';

/** Runs once per visit: later navigation is served from the live store, not from the server. */
export const load = async (): Promise<{ snapshot: Snapshot }> => {
  const hub = getHub();
  await hub.ready;
  hub.touch();
  await hub.firstPass(1500);
  return { snapshot: hub.snapshot() };
};
