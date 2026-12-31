import { getHub } from '$lib/server';
import type { CacheSnapshot } from '$lib/types';

/** The cache view held by the hub, and the address of bakery's own page. */
export const load = (): { caches: CacheSnapshot; bakeryLink: string | null } => ({
  caches: getHub().caches(),
  bakeryLink: getHub().bakeryLink(),
});
