import { getHub } from '$lib/server';

/** Runs once per visit: later navigation is served from the live store, not from the server. */
export const load = async () => {
	const hub = getHub();
	await hub.ready;
	hub.touch();
	await hub.firstPass(1500);
	return { snapshot: hub.snapshot(), boardPrefix: hub.cfg.boardLabelPrefix };
};
