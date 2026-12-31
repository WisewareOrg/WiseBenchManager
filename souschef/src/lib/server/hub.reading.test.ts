import { describe, expect, it } from 'vitest';
import { freshState, HOST_FAILED, imageRun, type MockBuild, type MockState } from '../../../tests/support/jenkins';
import { build, cleanUpHubs, hubOn } from '../../../tests/support/hub';

cleanUpHubs();

describe('the queue shows a job inside folders by its full name', () => {
  const item = (id: number, task: object) => ({ id, why: 'Waiting', inQueueSince: id, stuck: false, task });

  it('takes it from the address of the queued task, else from the task name', async () => {
    const state = freshState();
    state.queue = [
      item(1, { name: 'app', url: 'http://jenkins.invalid/job/team/job/app/' }),
      item(2, { name: 'plain' }),
      item(3, { name: 'odd', url: 'http://jenkins.invalid/queue/item/3/' }),
    ];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().queue.map((q) => q.job)).toEqual(['team/app', 'plain', 'odd']);
  });
});

describe('agents and the queue', () => {
  const computer = (over: Record<string, unknown> & { displayName?: string }) => ({
    displayName: 'box',
    offline: false,
    numExecutors: 1,
    assignedLabels: [{ name: over.displayName ?? 'box' }, { name: 'builder' }],
    executors: [{ currentExecutable: null }],
    ...over,
  });

  it('shows each agent with its labels without its own name, its state and the run it works on', async () => {
    const state = freshState();
    state.computers = [
      computer({}),
      computer({
        displayName: 'busy',
        executors: [
          { currentExecutable: null },
          {
            currentExecutable: {
              url: 'http://jenkins.invalid/job/folder/job/ci/12/',
              fullDisplayName: 'folder » ci #12',
            },
          },
        ],
      }),
      computer({ displayName: 'off', offline: true, offlineCauseReason: 'cable out' }),
      computer({ displayName: 'off2', offline: true }),
      computer({ displayName: 'master', numExecutors: 0 }),
      computer({
        displayName: 'odd',
        executors: [{ currentExecutable: { url: 'http://jenkins.invalid/queue/item/3/' } }],
      }),
      computer({
        displayName: 'bare',
        executors: [{ currentExecutable: { url: 'http://jenkins.invalid/job/ci/7/' } }],
      }),
    ];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().agents).toEqual([
      { name: 'box', labels: ['builder'], state: 'idle', offlineReason: null, running: null },
      {
        name: 'busy',
        labels: ['builder'],
        state: 'busy',
        offlineReason: null,
        running: { job: 'folder/ci', number: 12, display: 'folder » ci #12' },
      },
      { name: 'off', labels: ['builder'], state: 'offline', offlineReason: 'cable out', running: null },
      { name: 'off2', labels: ['builder'], state: 'offline', offlineReason: null, running: null },
      { name: 'odd', labels: ['builder'], state: 'busy', offlineReason: null, running: null },
      {
        name: 'bare',
        labels: ['builder'],
        state: 'busy',
        offlineReason: null,
        running: { job: 'ci', number: 7, display: 'ci #7' },
      },
    ]);
  });

  it('lists the queue with the reason, the time and whether it is stuck', async () => {
    const state = freshState();
    state.queue = [
      { id: 1, why: 'Waiting for an executor', inQueueSince: 5, stuck: true, task: { name: 'ci' } },
      { id: 2, why: null, inQueueSince: 6, stuck: false, task: { name: 'ci' } },
    ];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(hub.snapshot().queue).toEqual([
      { id: 1, job: 'ci', why: 'Waiting for an executor', since: 5, stuck: true },
      { id: 2, job: 'ci', why: '', since: 6, stuck: false },
    ]);
  });
});

const asked = (state: MockState, part: string): number => state.asked.filter((p) => p.includes(part)).length;

describe('a running build', () => {
  const running = (over: Partial<MockBuild> = {}) =>
    build(5, { building: true, result: null, events: imageRun({ plan: true, t0: 50_000 }), ...over });

  it('shows what it has built and run so far and what the plan says is still to come', async () => {
    const state = freshState();
    state.jobs.ci = [running()];
    const { hub } = await hubOn(state);

    await hub.refresh();

    const snap = hub.snapshot();
    expect(snap.jenkins).toEqual({ ok: true, error: null, at: null });
    expect(snap.builds.map((b) => [b.job, b.number, b.board, b.label, b.verdict])).toEqual([
      ['ci', 5, 'a', 'Build', 'Built, 90% from the cache'],
    ]);
    expect(snap.tests.map((t) => [t.label, t.dir, t.state, t.verdict])).toEqual([
      ['Host tests', 'host_suite', 'passed', '2 tests passed'],
    ]);
    expect(snap.coming.map((c) => [c.step, c.holder])).toEqual([
      ['board', { kind: 'turn', text: 'Waits for a machine labelled rig' }],
    ]);
  });

  it('is asked about again only while someone is looking', async () => {
    const state = freshState();
    state.jobs.ci = [running()];
    const { hub } = await hubOn(state);
    await hub.refresh();
    const first = asked(state, '/job/ci/5/api/json');

    await hub.refresh();
    const unwatched = asked(state, '/job/ci/5/api/json');
    hub.touch();
    await hub.refresh();
    const watched = asked(state, '/job/ci/5/api/json');

    expect([unwatched - first, watched - unwatched]).toEqual([0, 1]);
  });

  it('tells those who subscribed only when what they see changed', async () => {
    const state = freshState();
    state.jobs.ci = [running({ events: imageRun({ plan: true, t0: 50_000, host: HOST_FAILED.slice(0, 4) }) })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    const heard: string[] = [];
    hub.subscribe('core', (p) => heard.push(p));
    await hub.refresh();
    const settled = heard.length;

    await hub.refresh();
    const unchanged = heard.length;
    state.jobs.ci = [running({ events: imageRun({ plan: true, t0: 50_000, host: HOST_FAILED }) })];
    await hub.refresh();

    expect([unchanged - settled, heard.length - unchanged]).toEqual([0, 1]);
    expect((JSON.parse(heard.at(-1) ?? '') as { tests: Array<{ state: string }> }).tests.at(0)?.state).toBe('failed');
  });

  it('reads only what the console added since the last pass', async () => {
    const state = freshState();
    state.jobs.ci = [running()];
    const { hub } = await hubOn(state);
    await hub.refresh();
    hub.touch();

    await hub.refresh();

    const starts = state.asked.filter((p) => p.includes('progressiveHtml')).map((p) => /start=(\d+)/.exec(p)?.at(1));
    expect(starts.at(0)).toBe('0');
    expect(starts.slice(1).every((s) => s !== '0')).toBe(true);
  });

  it('asks for the archive listing again only when the stages moved on', async () => {
    const state = freshState();
    const stage = { id: '2', name: 'image (a)', status: 'IN_PROGRESS', startTimeMillis: 1, durationMillis: 1 };
    state.jobs.ci = [running({ stages: [stage], artifacts: [{ name: 'a.wic', path: 'out/a.wic', size: 3 }] })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    hub.touch();
    await hub.refresh();
    const same = asked(state, 'wfapi/artifacts');

    state.jobs.ci = [
      running({ stages: [{ ...stage, status: 'SUCCESS' }], artifacts: [{ name: 'a.wic', path: 'out/a.wic' }] }),
    ];
    hub.touch();
    await hub.refresh();

    expect([same, asked(state, 'wfapi/artifacts')]).toEqual([1, 2]);
    expect(hub.run('ci', 5)?.artifacts).toEqual([{ name: 'a.wic', path: 'out/a.wic', size: null }]);
  });

  it('shows no test report while it runs, and keeps working without stage data or an archive listing', async () => {
    const state = freshState();
    state.jobs.ci = [running({ stages: null, artifacts: null })];
    const { hub } = await hubOn(state);

    await hub.refresh();

    expect(asked(state, 'testReport')).toBe(0);
    expect(hub.run('ci', 5)?.artifacts).toEqual([]);
    expect(hub.run('ci', 5)?.junit).toBeNull();
  });
});

describe('a finished build', () => {
  const finished = (over: Partial<MockBuild> = {}) =>
    build(7, { events: imageRun({ plan: true, host: HOST_FAILED, closed: true }), result: 'FAILURE', ...over });

  it('is read once, written to disk and not asked for again', async () => {
    const state = freshState();
    state.jobs.ci = [finished()];
    const { hub, store } = await hubOn(state);

    await hub.refresh();
    const first = asked(state, '/job/ci/7/');
    await hub.refresh();
    hub.touch();
    await hub.refresh();

    expect(hub.run('ci', 7)?.state).toBe('failed');
    expect(asked(state, '/job/ci/7/')).toBe(first);
    expect((await store.load('ci', 7))?.view.state).toBe('failed');
    expect(await store.loadJunit('ci', 7)).toBeNull();
  });

  it('keeps the test report it was given', async () => {
    const state = freshState();
    state.jobs.ci = [
      finished({
        junit: {
          suites: [
            {
              cases: [
                {
                  className: 'tests.host_suite.test_x',
                  name: 'test_a',
                  status: 'PASSED',
                  duration: 1,
                  errorDetails: null,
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
    const { hub, store } = await hubOn(state);

    await hub.refresh();

    expect(hub.run('ci', 7)?.junit).toEqual({ total: 1, failed: 0, skipped: 0 });
    expect((await store.loadJunit('ci', 7))?.suites).toHaveLength(1);
    expect((await store.load('ci', 7))?.hasJunit).toBe(true);
  });
});

describe('Jenkins failing while a build is read', () => {
  it('reports what is unreachable, keeps the last data and forgets a build it never read', async () => {
    const state = freshState();
    state.jobs.ci = [build(1), build(2, { building: true, result: null })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    const had = hub.run('ci', 2);
    state.jobs.ci = [build(1), build(2, { building: true, result: null }), build(3, { building: true, result: null })];
    state.unreachable = ['/job/ci/3/api/json', '/job/ci/2/api/json'];
    hub.touch();

    await hub.refresh();

    expect(hub.snapshot().jenkins.error).toBe('Jenkins is unreachable');
    expect(hub.snapshot().jenkins.at).not.toBeNull();
    expect(hub.run('ci', 2)).toBe(had);
    expect(hub.run('ci', 3)).toBeNull();
  });

  it('reports a job list it cannot read, and keeps the agents it had', async () => {
    const state = freshState();
    state.computers = [{ displayName: 'box', offline: false, numExecutors: 1, assignedLabels: [], executors: [] }];
    const { hub } = await hubOn(state);
    await hub.refresh();
    state.unreachable = ['tree=jobs'];

    await hub.refresh();

    expect(hub.snapshot().jenkins.ok).toBe(false);
    expect(hub.snapshot().agents.map((a) => a.name)).toEqual(['box']);
  });

  it('does not take one "not found" for the deletion of a build it holds, and shows none it never saw', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { building: true, result: null }), build(2, { gone: true })];
    const { hub } = await hubOn(state);
    await hub.refresh();
    expect(hub.run('ci', 1)).not.toBeNull();
    expect(hub.run('ci', 2)).toBeNull();
    state.jobs.ci = [build(1, { gone: true, building: true, result: null }), build(2, { gone: true })];
    hub.touch();

    await hub.refresh();

    expect(hub.run('ci', 1)).not.toBeNull();
  });

  it('keeps the builds a pass could not read for the next pass, and forgets those the job no longer lists', async () => {
    const state = freshState();
    state.jobs.ci = [build(1), build(2)];
    const { hub, store } = await hubOn(state);
    await hub.refresh();
    state.jobs.ci = [build(2)];

    await hub.refresh();

    expect(hub.run('ci', 1)).toBeNull();
    expect(await store.load('ci', 1)).toBeNull();
    expect(hub.run('ci', 2)).not.toBeNull();
  });

  it('does not forget anything when the job lists no builds at all', async () => {
    const state = freshState();
    state.jobs.ci = [build(1)];
    const { hub } = await hubOn(state);
    await hub.refresh();
    state.jobs.ci = [];

    await hub.refresh();

    expect(hub.run('ci', 1)).not.toBeNull();
  });
});
