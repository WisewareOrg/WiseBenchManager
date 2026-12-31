import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ConsoleModel } from '../parse/console';
import { HtmlLogParser } from '../parse/html';
import type { BuildView } from '../types';
import { build, cleanUpHubs, config, hubOn } from '../../../tests/support/hub';
import {
  consoleHtml as consoleHtmlOf,
  mockJenkins,
  freshState,
  HOST_FAILED,
  imageRun,
  stoppedStage,
} from '../../../tests/support/jenkins';

import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { MODEL_VERSION, PARSER_VERSION, Store, type StoredBuild } from './store';

cleanUpHubs();

const dirs: string[] = [];
afterEach(async () => {
  await Promise.all(dirs.splice(0).map((d) => rm(d, { recursive: true, force: true })));
});

const savedModel = () => {
  const model = new ConsoleModel();
  model.apply(new HtmlLogParser().feed(consoleHtmlOf(imageRun({ host: HOST_FAILED, closed: true }))));
  return model.save();
};
const meta = (number: number) => ({
  build: { number, result: 'FAILURE', building: false, timestamp: 1, duration: 1, actions: [] },
  stages: null,
  artifacts: [],
});
const stored = (number: number, over: Partial<StoredBuild> = {}): StoredBuild => ({
  parser: PARSER_VERSION,
  model: MODEL_VERSION,
  meta: meta(number),
  view: {
    job: 'ci',
    number,
    state: 'unknown',
    startedAt: 1,
    stages: [],
    lanes: [],
    artifacts: [],
    plan: null,
  } as unknown as BuildView,
  hasJunit: false,
  ...over,
});

/** A hub over a store that already holds builds, with nothing to read from Jenkins. */
async function restoredFrom(fill: (store: Store, dir: string) => Promise<void>) {
  const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
  dirs.push(dir);
  const store = new Store(dir);
  await fill(store, dir);
  const hub = new Hub(
    config,
    new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mockJenkins(freshState())),
    null,
    store,
  );
  await hub.ready;
  hub.dispose();
  return { hub, store };
}

describe('builds kept on disk when the process starts', () => {
  it('drops a build whose stored console was split another way, and one with no readable build file', async () => {
    const { hub, store } = await restoredFrom(async (s) => {
      await s.save('ci', 1, stored(1, { model: MODEL_VERSION - 1 }), savedModel(), null);
      await s.save('ci', 2, stored(2), savedModel(), null);
      await s.saveRecord('ci', 3, 'a', '{}');
    });

    expect(hub.run('ci', 1)).toBeNull();
    expect(await store.load('ci', 1)).toBeNull();
    expect(hub.run('ci', 2)).not.toBeNull();
    expect(hub.run('ci', 3)).toBeNull();
  });

  it('reads again a build the parsers have since changed, with its test report when it had one', async () => {
    const { hub, store } = await restoredFrom(async (s) => {
      const junit = { suites: [] };
      await s.save('ci', 4, stored(4, { parser: PARSER_VERSION - 1, hasJunit: true }), savedModel(), junit);
      await s.save('ci', 5, stored(5, { parser: PARSER_VERSION - 1, hasJunit: true }), savedModel(), null);
    });

    expect(hub.run('ci', 4)?.stages.length).toBeGreaterThan(0);
    expect(hub.run('ci', 5)?.stages.length).toBeGreaterThan(0);
    expect((await store.load('ci', 4))?.parser).toBe(PARSER_VERSION);
  });

  it('skips a build the parsers changed for when its stored console is gone', async () => {
    const { hub, store } = await restoredFrom(async (s, dir) => {
      await s.save('ci', 6, stored(6, { parser: PARSER_VERSION - 1 }), savedModel(), null);
      await rm(join(dir, 'ci', '6', 'model.json.gz'));
    });

    expect(hub.run('ci', 6)).toBeNull();
    expect((await store.load('ci', 6))?.parser).toBe(PARSER_VERSION - 1);
  });
});

describe('a build whose record is already on disk when it settles', () => {
  it('does not fetch the record again', async () => {
    const state = freshState();
    const artifacts = [{ name: 'build-a.json', path: 'records/build-a.json' }];
    state.jobs.ci = [build(6, { artifacts })];
    state.files['records/build-a.json'] = '{"schema":1}';
    const { hub, store } = await hubOn(state);
    await store.saveRecord('ci', 6, 'a', '{"schema":1,"kept":true}');

    await hub.refresh();
    await vi.waitFor(() => {
      expect(hub.run('ci', 6)).not.toBeNull();
    });

    expect(state.asked.filter((p) => p.includes('/artifact/'))).toEqual([]);
    expect(await store.loadRecord('ci', 6, 'a')).toBe('{"schema":1,"kept":true}');
  });
});

describe('the steps and log of a build', () => {
  const settledHub = async () => {
    const state = freshState();
    state.jobs.ci = [
      build(3, { result: 'FAILURE', events: imageRun({ plan: true, host: HOST_FAILED, closed: true }) }),
    ];
    const made = await hubOn(state);
    await made.hub.refresh();
    return made;
  };
  const hostStep = (hub: Hub) => hub.run('ci', 3)?.stages.at(0)?.steps.at(1)?.id ?? -1;

  it('gives one step in full, from the console on disk, with the output of every test', async () => {
    const { hub } = await settledHub();

    const step = await hub.stepDetail('ci', 3, hostStep(hub));

    expect(step?.pytest?.tests.map((t) => t.id.split('::')[1])).toEqual(['test_a', 'test_b']);
    expect(step?.pytest?.tests.at(1)?.failure.length).toBeGreaterThan(0);
  });

  it('applies the stored test report to a finished build', async () => {
    const state = freshState();
    state.jobs.ci = [
      build(3, {
        result: 'FAILURE',
        events: imageRun({ host: HOST_FAILED, closed: true }),
        junit: {
          suites: [
            {
              cases: [
                {
                  className: 'tests.host_suite.test_x',
                  name: 'test_a',
                  status: 'PASSED',
                  duration: 2,
                  errorDetails: null,
                  errorStackTrace: null,
                  stdout: null,
                  stderr: null,
                },
                {
                  className: 'tests.host_suite.test_x',
                  name: 'test_b',
                  status: 'FAILED',
                  duration: 1,
                  errorDetails: 'reported',
                  errorStackTrace: null,
                  stdout: null,
                  stderr: null,
                },
              ],
            },
          ],
        },
      }),
    ];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const step = await hub.stepDetail('ci', 3, hub.run('ci', 3)?.stages.at(0)?.steps.at(1)?.id ?? -1);

    expect(step?.pytest?.tests.map((t) => t.ms)).toEqual([2000, 1000]);
  });

  it('is nothing for a step or a build that is not there', async () => {
    const { hub } = await settledHub();

    expect(await hub.stepDetail('ci', 3, 9999)).toBeNull();
    expect(await hub.stepDetail('ci', 99, 1)).toBeNull();
  });

  it('gives the raw log of one step or of the whole build, without timestamps', async () => {
    const { hub } = await settledHub();

    const one = await hub.rawLog('ci', 3, hostStep(hub));
    const everything = await hub.rawLog('ci', 3);

    expect(one?.split('\n').at(0)).toBe('+ pytest tests/host_suite -v');
    expect(everything).toContain('+ just build');
    expect(everything).toContain('assert 1 == 2');
    expect(await hub.rawLog('ci', 99)).toBeNull();
  });

  it('keeps at most three stored consoles in memory and reads one again after it was let go', async () => {
    const state = freshState();
    state.jobs.ci = [1, 2, 3, 4].map((n) => build(n));
    const { hub } = await hubOn(state);
    await hub.refresh();

    for (const n of [1, 2, 3, 4, 1]) expect(await hub.rawLog('ci', n)).toContain('+ just build');
  });
});

describe('the output of one test', () => {
  const failing = async (junit = false) => {
    const state = freshState();
    state.jobs.ci = [
      build(3, {
        result: 'FAILURE',
        events: imageRun({ plan: true, host: HOST_FAILED, closed: true }),
        junit: junit
          ? {
              suites: [
                {
                  cases: [
                    {
                      className: 'tests.host_suite.test_x',
                      name: 'test_b',
                      status: 'FAILED',
                      duration: 1,
                      errorDetails: null,
                      errorStackTrace: 'trace one\ntrace two',
                      stdout: null,
                      stderr: null,
                    },
                  ],
                },
              ],
            }
          : null,
      }),
    ];
    const made = await hubOn(state);
    await made.hub.refresh();
    return made.hub;
  };
  const testB = 'tests/host_suite/test_x.py::test_b';

  it('gives the lines of the test from where the page last stopped, how many there are and why it failed', async () => {
    const hub = await failing();

    const got = await hub.testOutput('ci', 3, 'a', 'host_suite', testB, 0);

    expect(got?.failure).toEqual(['E   assert 1 == 2']);
    expect(got).toMatchObject({ lines: expect.any(Array) as string[], total: expect.any(Number) as number });
    expect((await hub.testOutput('ci', 3, 'a', 'host_suite', testB, 99))?.lines).toEqual([]);
  });

  it('takes the failure from the stored test report when the console held none', async () => {
    const hub = await failing(true);

    const got = await hub.testOutput('ci', 3, 'a', 'host_suite', testB, 0);

    expect(got?.failure.length).toBeGreaterThan(0);
  });

  it('is nothing for a test, suite, board or build that is not there', async () => {
    const hub = await failing();

    expect(await hub.testOutput('ci', 3, 'a', 'host_suite', 'x.py::nope', 0)).toBeNull();
    expect(await hub.testOutput('ci', 3, 'a', 'other', testB, 0)).toBeNull();
    expect(await hub.testOutput('ci', 99, 'a', 'host_suite', testB, 0)).toBeNull();
  });

  it('is empty-handed for a stage that stopped before pytest', async () => {
    const state = freshState();
    state.jobs.ci = [build(3, { events: [...imageRun({ plan: true, closed: true }), ...stoppedStageEvents()] })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    const dir = hub.snapshot().tests.find((t) => t.stepId === null)?.dir ?? '';

    expect(await hub.testOutput('ci', 3, 'a', dir, testB, 0)).toBeNull();
  });
});

function stoppedStageEvents() {
  return stoppedStage({ base: 20, lane: 'a' });
}

describe('the loop that keeps the pages current', () => {
  it('reads Jenkins on its own while it runs, and stops when told', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
    dirs.push(dir);
    const hub = new Hub(
      { ...config, watchedMs: 5, idleMs: 5 },
      new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mockJenkins(state)),
      null,
      new Store(dir),
    );

    await vi.waitFor(() => {
      expect(hub.run('ci', 1)).not.toBeNull();
    });
    state.jobs.ci = [build(1), build(2)];
    await vi.waitFor(() => {
      expect(hub.run('ci', 2)).not.toBeNull();
    });
    hub.dispose();
    const stopped = state.asked.length;
    await new Promise((r) => setTimeout(r, 30));

    expect(state.asked.length).toBe(stopped);
  });

  it('refreshes at once for a request when its data is older than the poll period, and never in parallel', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
    dirs.push(dir);
    const hub = new Hub(
      { ...config, watchedMs: 1, idleMs: 1e9 },
      new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mockJenkins(state)),
      null,
      new Store(dir),
    );
    await hub.ready;
    await vi.waitFor(() => {
      expect(hub.run('ci', 1)).not.toBeNull();
    });
    state.jobs.ci = [build(1), build(2)];

    await new Promise((r) => setTimeout(r, 5));
    hub.touch();

    await vi.waitFor(() => {
      expect(hub.run('ci', 2)).not.toBeNull();
    });
    hub.dispose();
  });

  it('waits for the first pass only when there is nothing to show', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const { hub } = await hubOn(state);

    await hub.firstPass(1000);
    const after = state.asked.length;
    await hub.firstPass(1000);

    expect(hub.run('ci', 1)).not.toBeNull();
    expect(state.asked.length).toBe(after);
  });

  it('gives up waiting for a Jenkins that does not answer in time', async () => {
    const state = freshState();
    const slow = mockJenkins(state);
    const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
    dirs.push(dir);
    const hub = new Hub(
      config,
      new Jenkins(
        { url: 'http://jenkins.invalid', user: 'u', password: 'p' },
        (u, i) =>
          new Promise((r) =>
            setTimeout(() => {
              r(slow(u, i));
            }, 200),
          ),
      ),
      null,
      new Store(dir),
    );
    await hub.ready;
    hub.dispose();

    const began = Date.now();
    await hub.firstPass(10);

    expect(Date.now() - began).toBeLessThan(150);
  });
});

describe('a build the loop has not met', () => {
  it('is read on request, kept, and not read again', async () => {
    const state = freshState();
    state.jobs.ci = [build(8)];
    const { hub } = await hubOn(state);
    state.jobs.other = [];

    const view = await hub.open('ci', 8);
    const asked = state.asked.length;
    const again = await hub.open('ci', 8);

    expect(view?.number).toBe(8);
    expect(again).toBe(view);
    expect(state.asked.length).toBe(asked);
  });

  it('is nothing when Jenkins does not know it', async () => {
    const { hub } = await hubOn(freshState());

    expect(await hub.open('ci', 404)).toBeNull();
    expect(hub.run('ci', 404)).toBeNull();
  });

  it('fails the request, and holds nothing, when Jenkins cannot be reached', async () => {
    const state = freshState();
    state.jobs.ci = [build(8)];
    state.unreachable = ['/job/ci/8/'];
    const { hub } = await hubOn(state);

    await expect(hub.open('ci', 8)).rejects.toThrow('Jenkins is unreachable');
    expect(hub.run('ci', 8)).toBeNull();
  });
});

describe('downloading what a run archived', () => {
  it('fetches only a file the run lists, by its encoded path', async () => {
    const state = freshState();
    state.jobs.ci = [build(2, { artifacts: [{ name: 'a b.txt', path: 'out/a b.txt', size: 3 }] })];
    state.files['out/a b.txt'] = 'abc';
    const { hub } = await hubOn(state);
    await hub.refresh();

    const res = await hub.download('ci', 2, 'out/a b.txt');

    expect(await res?.text()).toBe('abc');
    expect(state.asked.some((p) => p.includes('/artifact/out/a%20b.txt'))).toBe(true);
    expect(hub.download('ci', 2, 'out/other')).toBeNull();
    expect(hub.download('ci', 99, 'out/a b.txt')).toBeNull();
  });
});

describe('topics', () => {
  it('gives each subscriber what its topic shows at once, and null for a topic it does not know', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { events: imageRun({ plan: true, host: HOST_FAILED, closed: true }) })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    const got = new Map<string, string>();

    for (const topic of ['core', 'caches', 'test:ci#1:a:host_suite', 'build:ci#1:a', 'nonsense']) {
      hub.subscribe(topic, (p) => got.set(topic, p))();
    }

    expect(JSON.parse(got.get('core') ?? '')).toHaveProperty('builds');
    expect(JSON.parse(got.get('caches') ?? '')).toMatchObject({ health: { error: 'Bakery is not configured' } });
    expect(JSON.parse(got.get('test:ci#1:a:host_suite') ?? '')).toMatchObject({ run: { dir: 'host_suite' } });
    expect(JSON.parse(got.get('build:ci#1:a') ?? '')).toMatchObject({ build: { board: 'a' } });
    expect(got.get('nonsense')).toBe('null');
  });

  it('stops telling a subscriber that has left, and keeps the others', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { building: true, result: null })];
    const { hub } = await hubOn(state);
    const kept: string[] = [];
    const left: string[] = [];
    hub.subscribe('core', (p) => kept.push(p));
    const leave = hub.subscribe('core', (p) => left.push(p));
    leave();

    await hub.refresh();

    expect(kept.length).toBeGreaterThan(1);
    expect(left).toHaveLength(1);
  });
});
