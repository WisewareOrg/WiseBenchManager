import { getService } from '$lib/server';

export const load = async ({ depends }) => {
	depends('app:poll');
	const o = await getService().overview();
	return { refreshMs: 4000, now: Date.now(), ...o };
};
