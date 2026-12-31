/** Builds the one Service from environment variables. Credentials are read here and go no further. */
import { env } from '$env/dynamic/private';
import { Bakery } from './bakery';
import { Jenkins } from './jenkins';
import { Service } from './service';

let service: Service | null = null;

function required(name: string): string {
	const v = env[name];
	if (!v) throw new Error(`${name} is not set`);
	return v;
}

export function getService(): Service {
	if (service) return service;
	const jenkins = new Jenkins({ url: required('JENKINS_URL'), user: required('JENKINS_USER'), password: required('JENKINS_PASSWORD') });
	const bakery = env.BAKERY_URL
		? new Bakery({
				url: env.BAKERY_URL,
				org: required('BAKERY_ORG'),
				projects: (env.BAKERY_PROJECTS ?? '').split(',').map((p) => p.trim()).filter(Boolean),
				devLogin: env.BAKERY_DEV_LOGIN === '1'
			})
		: null;
	service = new Service(
		{
			boardLabelPrefix: env.BOARD_LABEL_PREFIX ?? 'board-',
			jenkinsPublicUrl: env.JENKINS_PUBLIC_URL ?? env.JENKINS_URL!,
			historyDepth: Number(env.HISTORY_DEPTH ?? 30)
		},
		jenkins,
		bakery
	);
	return service;
}
