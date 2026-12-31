/** A hub reading a fake Jenkins, with the folder it keeps finished builds in. */
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach } from 'vitest';
import { Bakery } from '../../src/lib/server/bakery';
import { Hub, type HubConfig } from '../../src/lib/server/hub';
import { Jenkins } from '../../src/lib/server/jenkins';
import { Store } from '../../src/lib/server/store';
import { fakeJenkins, imageRun, type FakeBuild, type FakeState } from './jenkins';

export const config: HubConfig = {
  jenkinsPublicUrl: '',
  bakeryPublicUrl: '',
  historyDepth: 30,
  watchedMs: 1e9,
  idleMs: 1e9,
  cachesMs: 1e9,
};

const dirs: string[] = [];

/** Removes the folders `hubOn` made; call once at the top of a test file. */
export function cleanUpHubs(): void {
  afterEach(async () => {
    await Promise.all(dirs.splice(0).map((d) => rm(d, { recursive: true, force: true })));
  });
}

/** A hub reading a fake Jenkins, its loop stopped so the test decides when a pass happens. */
export async function hubOn(state: FakeState, over: Partial<HubConfig> = {}, bakery: Bakery | null = null) {
  const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
  dirs.push(dir);
  const store = new Store(dir);
  const hub = new Hub(
    { ...config, ...over },
    new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, fakeJenkins(state)),
    bakery,
    store,
  );
  await hub.ready;
  hub.dispose();
  return { hub, store, dir };
}

/** A finished build of the standard image run, numbered `number` and started at `number` times ten seconds. */
export const build = (number: number, over: Partial<FakeBuild> = {}): FakeBuild => ({
  number,
  building: false,
  result: 'SUCCESS',
  timestamp: number * 10_000,
  duration: 5000,
  events: imageRun({ t0: number * 10_000, closed: true }),
  ...over,
});
