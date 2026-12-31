import { getService } from '$lib/server';

export const load = async ({ depends }) => {
	depends('app:poll');
	return { refreshMs: 15000, now: Date.now(), rows: await getService().rows() };
};
