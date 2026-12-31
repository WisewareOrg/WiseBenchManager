import { getHub } from '$lib/server';

export const load = () => ({ caches: getHub().caches(), bakeryLink: getHub().bakeryLink() });
