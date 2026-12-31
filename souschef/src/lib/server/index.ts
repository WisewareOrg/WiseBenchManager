/** Builds the one Hub from environment variables. Credentials are read here and go no further. */
import { Bakery } from './bakery';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { endStreams, exitWhenTold } from './shutdown';
import { Store } from './store';

let hub: Hub | null = null;

/** How long the process lingers after a termination signal. */
const SHUTDOWN_GRACE_MS = 3000;

/** An environment variable as set, empty or not. */
function raw(name: string): string | undefined {
  return process.env[name];
}

/** An environment variable that is set to something, or undefined when it is unset or empty. */
function filled(name: string): string | undefined {
  const v = raw(name);
  return v === undefined || v === '' ? undefined : v;
}

function required(name: string): string {
  const v = raw(name);
  if (!v) throw new Error(`${name} is not set`);
  return v;
}

/** The one Hub of the process, built from the environment on first use. */
export function getHub(): Hub {
  if (hub) return hub;
  const jenkins = new Jenkins({
    url: required('JENKINS_URL'),
    user: required('JENKINS_USER'),
    password: required('JENKINS_PASSWORD'),
  });
  const bakeryUrl = filled('BAKERY_URL');
  const bakery = bakeryUrl
    ? new Bakery({
        url: bakeryUrl,
        org: required('BAKERY_ORG'),
        projects: (raw('BAKERY_PROJECTS') ?? '')
          .split(',')
          .map((p) => p.trim())
          .filter(Boolean),
        devLogin: raw('BAKERY_DEV_LOGIN') === '1',
      })
    : null;
  hub = new Hub(
    {
      jenkinsPublicUrl: filled('JENKINS_PUBLIC_URL') ?? required('JENKINS_URL'),
      bakeryPublicUrl: filled('BAKERY_PUBLIC_URL') ?? bakeryUrl ?? '',
      historyDepth: Number(raw('HISTORY_DEPTH') ?? 30),
      watchedMs: Number(raw('WATCHED_POLL_MS') ?? 3000),
      idleMs: Number(raw('IDLE_POLL_MS') ?? 30000),
      cachesMs: 60000,
      recordsDir: filled('SOUSCHEF_RECORDS_DIR'),
    },
    jenkins,
    bakery,
    new Store(raw('SOUSCHEF_DATA_DIR') ?? 'data'),
  );
  const built = hub;
  exitWhenTold(
    process,
    () => {
      endStreams();
      built.dispose();
    },
    SHUTDOWN_GRACE_MS,
  );
  return hub;
}
