import { getService } from '$lib/server';

export const load = async ({ depends }) => {
	depends('app:poll');
	const s = getService();
	const [caches, rows] = await Promise.all([s.caches(), s.rows()]);
	return { refreshMs: 30000, now: Date.now(), caches, rows };
};
