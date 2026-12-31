import { mkdtemp, readdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { build } from '../../../tests/support/hub';
import { freshState, mockJenkins } from '../../../tests/support/jenkins';
import type { Hub } from './hub';

const shutdown = vi.hoisted(() => ({ endStreams: vi.fn(), exitWhenTold: vi.fn() }));
vi.mock('./shutdown', () => shutdown);

const NAMES = [
  'JENKINS_URL',
  'JENKINS_USER',
  'JENKINS_PASSWORD',
  'JENKINS_PUBLIC_URL',
  'BAKERY_URL',
  'BAKERY_PUBLIC_URL',
  'BAKERY_ORG',
  'BAKERY_PROJECTS',
  'BAKERY_DEV_LOGIN',
  'HISTORY_DEPTH',
  'WATCHED_POLL_MS',
  'IDLE_POLL_MS',
  'SOUSCHEF_DATA_DIR',
  'SOUSCHEF_RECORDS_DIR',
];
let dir = '';
const made: Hub[] = [];

beforeEach(async () => {
  vi.resetModules();
  shutdown.endStreams.mockClear();
  shutdown.exitWhenTold.mockClear();
  for (const n of NAMES) vi.stubEnv(n, undefined as unknown as string);
  dir = await mkdtemp(join(tmpdir(), 'souschef-'));
  vi.stubEnv('SOUSCHEF_DATA_DIR', dir);
  vi.stubGlobal('fetch', mockJenkins(freshState()));
});
afterEach(async () => {
  for (const h of made.splice(0)) h.dispose();
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  await rm(dir, { recursive: true, force: true });
});

const jenkinsEnv = () => {
  vi.stubEnv('JENKINS_URL', 'http://jenkins.invalid');
  vi.stubEnv('JENKINS_USER', 'u');
  vi.stubEnv('JENKINS_PASSWORD', 'p');
};
const hubFromEnv = async (): Promise<Hub> => {
  const { getHub } = await import('./index');
  const hub = getHub();
  made.push(hub);
  return hub;
};

describe('the hub of the process', () => {
  it.each(['JENKINS_URL', 'JENKINS_USER', 'JENKINS_PASSWORD'])('cannot be made without %s', async (name) => {
    jenkinsEnv();
    vi.stubEnv(name, '');
    const { getHub } = await import('./index');

    expect(() => getHub()).toThrow(`${name} is not set`);
  });

  it('takes the defaults the README gives', async () => {
    jenkinsEnv();
    vi.stubEnv('SOUSCHEF_DATA_DIR', undefined as unknown as string);

    const hub = await hubFromEnv();

    expect(hub.cfg).toEqual({
      jenkinsPublicUrl: 'http://jenkins.invalid',
      bakeryPublicUrl: '',
      historyDepth: 30,
      watchedMs: 3000,
      idleMs: 30000,
      cachesMs: 60000,
      recordsDir: undefined,
    });
    expect(hub.hasBakery).toBe(false);
  });

  it('takes each setting from its variable', async () => {
    jenkinsEnv();
    vi.stubEnv('JENKINS_PUBLIC_URL', 'http://jenkins.example');
    vi.stubEnv('BAKERY_URL', 'http://bakery.invalid');
    vi.stubEnv('BAKERY_PUBLIC_URL', 'http://bakery.example');
    vi.stubEnv('BAKERY_ORG', 'org');
    vi.stubEnv('HISTORY_DEPTH', '7');
    vi.stubEnv('WATCHED_POLL_MS', '11');
    vi.stubEnv('IDLE_POLL_MS', '22');
    vi.stubEnv('SOUSCHEF_RECORDS_DIR', '/records');

    const hub = await hubFromEnv();

    expect(hub.cfg).toEqual({
      jenkinsPublicUrl: 'http://jenkins.example',
      bakeryPublicUrl: 'http://bakery.example',
      historyDepth: 7,
      watchedMs: 11,
      idleMs: 22,
      cachesMs: 60000,
      recordsDir: '/records',
    });
    expect(hub.hasBakery).toBe(true);
  });

  it('links to bakery by its own address without a public one, and has none when its address is empty', async () => {
    jenkinsEnv();
    vi.stubEnv('BAKERY_URL', 'http://bakery.invalid');
    vi.stubEnv('BAKERY_ORG', 'org');
    expect((await hubFromEnv()).bakeryLink()).toBe('http://bakery.invalid');

    vi.resetModules();
    vi.stubEnv('BAKERY_URL', '');

    expect((await hubFromEnv()).hasBakery).toBe(false);
  });

  it('cannot use a bakery without its org', async () => {
    jenkinsEnv();
    vi.stubEnv('BAKERY_URL', 'http://bakery.invalid');
    const { getHub } = await import('./index');

    expect(() => getHub()).toThrow('BAKERY_ORG is not set');
  });

  it('reads the projects wanted from a list with spaces and empty parts, and signs in only when told to', async () => {
    const asked: string[] = [];
    vi.stubGlobal('fetch', (url: string) => {
      asked.push(new URL(url).pathname);
      return Promise.resolve(
        url.endsWith('/dev-login')
          ? new Response('{}', { headers: { 'set-cookie': 'bakery_session=s' } })
          : new Response(
              JSON.stringify({
                items: [
                  { slug: 'a', name: 'A' },
                  { slug: 'b', name: 'B' },
                  { slug: 'c', name: 'C' },
                ],
              }),
            ),
      );
    });
    jenkinsEnv();
    vi.stubEnv('BAKERY_URL', 'http://bakery.invalid');
    vi.stubEnv('BAKERY_ORG', 'org');
    vi.stubEnv('BAKERY_PROJECTS', ' a, ,c ,');
    vi.stubEnv('BAKERY_DEV_LOGIN', '1');
    const hub = await hubFromEnv();
    hub.dispose();

    await hub.refreshCaches();

    expect(hub.caches().data?.projects.map((p) => p.slug)).toEqual(['a', 'c']);
    expect(asked).toContain('/api/v1/auth/dev-login');
  });

  it('does not sign in to bakery unless BAKERY_DEV_LOGIN is 1', async () => {
    jenkinsEnv();
    vi.stubEnv('BAKERY_URL', 'http://bakery.invalid');
    vi.stubEnv('BAKERY_ORG', 'org');
    vi.stubEnv('BAKERY_DEV_LOGIN', 'yes');
    const hub = await hubFromEnv();
    hub.dispose();

    await hub.refreshCaches();

    expect(hub.caches().health.error).toBe('Bakery needs a sign-in this app is not configured for');
  });

  it('is one hub for the whole process', async () => {
    jenkinsEnv();
    const { getHub } = await import('./index');
    const first = getHub();
    made.push(first);

    expect(getHub()).toBe(first);
    expect(shutdown.exitWhenTold).toHaveBeenCalledTimes(1);
  });

  it('keeps finished builds in the data folder it is given', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    vi.stubGlobal('fetch', mockJenkins(state));
    jenkinsEnv();
    const hub = await hubFromEnv();
    hub.dispose();

    await hub.refresh();

    expect(await readdir(dir)).toEqual(['ci']);
  });

  it('ends the live streams and stops its loop when the process is told to stop', async () => {
    jenkinsEnv();
    const hub = await hubFromEnv();
    const [proc, stop, grace] = shutdown.exitWhenTold.mock.calls.at(0) as [unknown, () => void, number];
    const dispose = vi.spyOn(hub, 'dispose');

    stop();

    expect(proc).toBe(process);
    expect(grace).toBe(3000);
    expect(shutdown.endStreams).toHaveBeenCalledOnce();
    expect(dispose).toHaveBeenCalledOnce();
  });
});
