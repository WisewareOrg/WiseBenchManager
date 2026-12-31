/** Builds the one Hub from environment variables. Credentials are read here and go no further. */
import { env } from '$env/dynamic/private';
import { Bakery } from './bakery';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { Store } from './store';

let hub: Hub | null = null;

function required(name: string): string {
	const v = env[name];
	if (!v) throw new Error(`${name} is not set`);
	return v;
}

export function getHub(): Hub {
	if (hub) return hub;
	const jenkins = new Jenkins({ url: required('JENKINS_URL'), user: required('JENKINS_USER'), password: required('JENKINS_PASSWORD') });
	const bakery = env.BAKERY_URL
		? new Bakery({
				url: env.BAKERY_URL,
				org: required('BAKERY_ORG'),
				projects: (env.BAKERY_PROJECTS ?? '').split(',').map((p) => p.trim()).filter(Boolean),
				devLogin: env.BAKERY_DEV_LOGIN === '1'
			})
		: null;
	hub = new Hub(
		{
			boardLabelPrefix: env.BOARD_LABEL_PREFIX ?? 'board-',
			jenkinsPublicUrl: env.JENKINS_PUBLIC_URL || env.JENKINS_URL!,
			bakeryPublicUrl: env.BAKERY_PUBLIC_URL || env.BAKERY_URL || '',
			historyDepth: Number(env.HISTORY_DEPTH ?? 30),
			watchedMs: Number(env.WATCHED_POLL_MS ?? 3000),
			idleMs: Number(env.IDLE_POLL_MS ?? 30000),
			cachesMs: 60000,
			recordsDir: env.SOUSCHEF_RECORDS_DIR || undefined
		},
		jenkins,
		bakery,
		new Store(env.SOUSCHEF_DATA_DIR ?? 'data')
	);
	return hub;
}
