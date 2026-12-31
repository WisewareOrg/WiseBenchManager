import { rm } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import { ConsoleModel } from '../parse/console';
import { build, cleanUpHubs, config, hubOn } from '../../../tests/support/hub';
import { freshState, HOST_FAILED, imageRun } from '../../../tests/support/jenkins';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { Store } from './store';
import { mockJenkins } from '../../../tests/support/jenkins';

cleanUpHubs();

describe('the job listing', () => {
  const entry = (over: object) => ({ name: 'ci', url: 'http://jenkins.invalid/job/ci/', builds: [], ...over });

  it('walks folders to the jobs inside them, and reads a build of one by the address Jenkins gave', async () => {
    const state = freshState();
    state.jobs['team/ci'] = [build(1)];
    const { hub } = await hubOn(state, { jenkinsPublicUrl: 'http://jenkins.invalid' });

    await hub.refresh();

    expect(hub.run('team/ci', 1)?.state).toBe('passed');
    expect(hub.jenkinsLink('team/ci', 1)).toBe('http://jenkins.invalid/job/team/job/ci/1/');
  });

  it('remembers where a job lives only when Jenkins gives an address; a job without builds is a folder', async () => {
    const state = freshState();
    state.listing = { jobs: [entry({ url: undefined, builds: [] }), { name: 'folder' }] };
    const { hub } = await hubOn(state, { jenkinsPublicUrl: 'http://jenkins.invalid' });

    await hub.refresh();

    expect(hub.jenkinsLink('ci')).toBe('http://jenkins.invalid/job/ci/');
  });

  it('shows nothing when Jenkins has no listing, no agents and no queue to give', async () => {
    const state = freshState();
    state.missing = ['tree=jobs', '/computer/', '/queue/'];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot()).toMatchObject({ builds: [], agents: [], queue: [], jenkins: { ok: true } });
  });
});

describe('a build whose parts Jenkins cannot give', () => {
  it.each([
    ['stage data', 'wfapi/describe'],
    ['an archive listing', 'wfapi/artifacts'],
    ['a test report', 'testReport'],
  ])('is still read when %s cannot be fetched', async (_name, path) => {
    const state = freshState();
    state.jobs.ci = [build(1, { artifacts: [{ name: 'a', path: 'a' }], stages: [], junit: { suites: [] } })];
    state.unreachable = [path];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().jenkins.ok).toBe(true);
    expect(hub.run('ci', 1)?.state).toBe('passed');
  });

  it('is read without a console when Jenkins has none', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { events: imageRun() })];
    state.missing = ['progressiveHtml'];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.run('ci', 1)?.stages).toEqual([]);
  });

  it('is forgotten when only it fails to be read, while the builds that were read stay', async () => {
    const state = freshState();
    state.jobs.ci = [build(3, { building: true, result: null }), build(1)];
    state.unreachable = ['/job/ci/3/api/json'];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().jenkins.error).toBe('Jenkins is unreachable');
    expect(hub.run('ci', 3)).toBeNull();
  });
});

describe('the order of what is listed', () => {
  it('puts a run not yet started first, and those started together by their number', async () => {
    const state = freshState();
    const waiting = (n: number) =>
      build(n, {
        building: true,
        result: null,
        events: [{ type: 'node', id: 2, startId: 2, enclosingId: null, label: 'image (a)', name: '{ (image (a))' }],
      });
    state.jobs.ci = [waiting(1), waiting(2)];
    state.computers = [];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().builds.map((b) => b.number)).toEqual([2, 1]);
  });
});

describe('the steps of a build that is running', () => {
  it('are read from the live console, which is not on disk yet', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { building: true, result: null, events: imageRun({ plan: true, host: HOST_FAILED }) })];
    const { hub, store } = await hubOn(state);
    await hub.refresh();
    const hostId = hub.run('ci', 1)?.stages.at(0)?.steps.at(1)?.id ?? -1;

    const step = await hub.stepDetail('ci', 1, hostId);
    const log = await hub.rawLog('ci', 1, hostId);
    const out = await hub.testOutput('ci', 1, 'a', 'host_suite', 'tests/host_suite/test_x.py::test_b', 0);

    expect(step?.pytest?.tests).toHaveLength(2);
    expect(log).toContain('test_b FAILED');
    expect(out?.failure).toEqual(['E   assert 1 == 2']);
    expect(await store.loadModel('ci', 1)).toBeNull();
  });
});

describe('a finished build whose console on disk is missing or different', () => {
  const settled = async () => {
    const state = freshState();
    state.jobs.ci = [
      build(1, { events: imageRun({ plan: true, host: HOST_FAILED, closed: true }), result: 'FAILURE' }),
    ];
    const made = await hubOn(state);
    await made.hub.refresh();
    return made;
  };

  it('has no step and no log to show when the console file is gone', async () => {
    const { hub, dir } = await settled();
    await rm(join(dir, 'ci', '1', 'model.json.gz'));

    expect(await hub.stepDetail('ci', 1, 4)).toBeNull();
    expect(await hub.rawLog('ci', 1)).toBeNull();
    expect(await hub.testOutput('ci', 1, 'a', 'host_suite', 'x.py::t', 0)).toBeNull();
  });

  it('has no test output when its console does not hold the step the page names', async () => {
    const { hub, store } = await settled();
    const stored = await store.load('ci', 1);
    await store.save('ci', 1, stored!, new ConsoleModel().save(), null);

    expect(await hub.testOutput('ci', 1, 'a', 'host_suite', 'tests/host_suite/test_x.py::test_b', 0)).toBeNull();
  });
});

describe('the record of a build when the records folder does not hold it', () => {
  it('goes on to what Jenkins archived', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { artifacts: [{ name: 'build-a.json', path: 'records/build-a.json' }] })];
    state.files['records/build-a.json'] = JSON.stringify({ schema: 1, calls: [] });
    const { hub, store } = await hubOn(state, { recordsDir: '/nonexistent-records-folder' });
    await hub.refresh();
    await vi.waitFor(async () => {
      expect(await store.loadRecord('ci', 1, 'a')).not.toBeNull();
    });

    expect((await hub.record('ci', 1, 'a')).status).toBe('ready');
  });
});

describe('the loop', () => {
  it('does not start when it was stopped before it began', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const { hub } = await hubOn(state);
    hub.dispose();
    const asked = state.asked.length;

    hub.touch();
    await new Promise((r) => setTimeout(r, 10));

    expect(state.asked.length).toBe(asked);
  });

  it('never starts when it is stopped as soon as it is made', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const hub = new Hub(
      config,
      new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mockJenkins(state)),
      null,
      new Store('/nonexistent-dir-for-test'),
    );

    hub.dispose();
    await hub.ready;
    await new Promise((r) => setTimeout(r, 10));

    expect(state.asked).toEqual([]);
  });

  it('is not asked to refresh again by a request when the data is fresh', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const { hub } = await hubOn(state);
    await hub.firstPass(1000);
    const asked = state.asked.length;

    hub.touch();
    await new Promise((r) => setTimeout(r, 10));

    expect(state.asked.length).toBe(asked);
  });
});

describe('the failure text of a test', () => {
  const noSection = HOST_FAILED.filter((l) => !['= FAILURES =', '___ test_b ___', 'E   assert 1 == 2'].includes(l));
  const reporting = async (trace: string | null) => {
    const state = freshState();
    state.jobs.ci = [
      build(1, {
        result: 'FAILURE',
        events: imageRun({ plan: true, host: noSection, closed: true }),
        junit: {
          suites: [
            {
              cases: [
                {
                  className: 'tests.host_suite.test_x',
                  name: 'test_b',
                  status: 'FAILED',
                  duration: 1,
                  errorDetails: null,
                  errorStackTrace: trace,
                  stdout: null,
                  stderr: null,
                },
              ],
            },
          ],
        },
      }),
    ];
    const made = await hubOn(state);
    await made.hub.refresh();
    return made.hub;
  };

  it('comes from the stored report when the console printed none', async () => {
    const hub = await reporting('from report\nline two');

    const failed = await hub.testOutput('ci', 1, 'a', 'host_suite', 'tests/host_suite/test_x.py::test_b', 0);

    expect(failed?.failure).toEqual(['from report', 'line two']);
  });

  it('is empty when the report has nothing to say of it either', async () => {
    const hub = await reporting(null);

    const failed = await hub.testOutput('ci', 1, 'a', 'host_suite', 'tests/host_suite/test_x.py::test_b', 0);

    expect(failed?.failure).toEqual([]);
  });

  it('is empty for a test with none on the console when the build has no stored report', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { events: imageRun({ plan: true, closed: true }) })];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const got = await hub.testOutput('ci', 1, 'a', 'host_suite', 'tests/host_suite/test_x.py::test_a', 0);

    expect(got?.failure).toEqual([]);
  });
});

describe('earlier runs of a suite that never ran it', () => {
  it('says nothing for a failed test when the earlier runs held no such suite on the board', async () => {
    const state = freshState();
    state.jobs.ci = [
      build(4, { events: imageRun({ t0: 40_000, lane: 'b', closed: true }) }),
      build(5, { result: 'FAILURE', events: imageRun({ t0: 50_000, host: HOST_FAILED, closed: true }) }),
    ];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const tests = hub.testPage('ci', 5, 'a', 'host_suite')?.step?.pytest?.tests;

    expect(tests?.map((t) => t.earlier)).toEqual([undefined, null]);
  });
});
