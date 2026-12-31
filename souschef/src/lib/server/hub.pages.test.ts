import { describe, expect, it } from 'vitest';
import { build, cleanUpHubs, hubOn } from '../../../tests/support/hub';
import {
  freshState,
  HOST_FAILED,
  HOST_PASSED,
  imageRun,
  stoppedStage,
  type MockBuild,
} from '../../../tests/support/jenkins';

cleanUpHubs();

const FAILED_B_AND_C = [
  ...HOST_FAILED.slice(0, 4),
  'tests/host_suite/test_x.py::test_c FAILED [100%]',
  '= FAILURES =',
  '___ test_b ___',
  'E   assert 1 == 2',
  '___ test_c ___',
  'E   assert 3 == 4',
  '= short test summary info =',
  'FAILED tests/host_suite/test_x.py::test_b - assert 1 == 2',
  'FAILED tests/host_suite/test_x.py::test_c - assert 3 == 4',
  '= 2 failed, 1 passed in 2s =',
];

/** Builds 5 (all passed), 6 (b failed) and 7 (b and c failed) of one job, two board types each. */
const history = (): MockBuild[] => {
  const run = (number: number, host: string[]): MockBuild =>
    build(number, {
      result: 'FAILURE',
      events: [
        ...imageRun({ t0: number * 10_000, plan: true, host, closed: true }),
        ...imageRun({ t0: number * 10_000, base: 20, lane: 'b', host: HOST_PASSED, closed: true }),
      ],
    });
  return [run(5, HOST_PASSED), run(6, HOST_FAILED), run(7, FAILED_B_AND_C)];
};

describe('the page of a test run', () => {
  it('holds the run, its step, its build and the other parts of the run', async () => {
    const state = freshState();
    state.jobs.ci = history();
    const { hub } = await hubOn(state, { jenkinsPublicUrl: 'http://jenkins.example/ci/' });
    await hub.refresh();

    const page = hub.testPage('ci', 7, 'a', 'host_suite');

    expect(page?.run).toMatchObject({ job: 'ci', number: 7, board: 'a', dir: 'host_suite', state: 'failed' });
    expect(page?.step?.kind).toBe('pytest');
    expect(page?.build?.board).toBe('a');
    expect(page?.others.map((o) => [o.kind, o.board, o.dir])).toEqual([
      ['build', 'b', null],
      ['test', 'b', 'host_suite'],
    ]);
    expect(page?.jenkinsLink).toBe('http://jenkins.example/ci/job/ci/7/');
  });

  it('says how the newest earlier run that ran each failed test went, and nothing for a test none ran', async () => {
    const state = freshState();
    state.jobs.ci = history();
    const { hub } = await hubOn(state);
    await hub.refresh();

    const tests = hub.testPage('ci', 7, 'a', 'host_suite')?.step?.pytest?.tests;

    expect(tests?.map((t) => [t.id.split('::')[1], t.earlier])).toEqual([
      ['test_a', undefined],
      ['test_b', { job: 'ci', number: 6, failed: true }],
      ['test_c', null],
    ]);
  });

  it('says nothing of earlier runs when there are none', async () => {
    const state = freshState();
    const earlier = history().slice(2);
    state.jobs.ci = earlier;
    const { hub } = await hubOn(state);
    await hub.refresh();

    const tests = hub.testPage('ci', 7, 'a', 'host_suite')?.step?.pytest?.tests;

    expect(tests?.map((t) => t.earlier)).toEqual([undefined, null, null]);
  });

  it('leaves a step whose tests all passed as it is', async () => {
    const state = freshState();
    state.jobs.ci = history().slice(0, 1);
    const { hub } = await hubOn(state);
    await hub.refresh();

    const tests = hub.testPage('ci', 5, 'a', 'host_suite')?.step?.pytest?.tests;

    expect(tests?.every((t) => t.earlier === undefined)).toBe(true);
  });

  it('has no step for a test run that stopped before pytest, and no link without a public address', async () => {
    const state = freshState();
    state.jobs.ci = [
      build(9, {
        result: 'FAILURE',
        events: [...imageRun({ plan: true, closed: true }), ...stoppedStage({ base: 20, lane: 'a' })],
      }),
    ];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const dirs = hub.snapshot().tests.map((t) => t.dir);
    const page = hub.testPage('ci', 9, 'a', dirs.find((d) => d.startsWith('board')) ?? '');

    expect(page?.step).toBeNull();
    expect(page?.jenkinsLink).toBeNull();
  });

  it('is nothing for a run, a board or a suite that is not there', async () => {
    const state = freshState();
    state.jobs.ci = history().slice(0, 1);
    const { hub } = await hubOn(state);
    await hub.refresh();

    expect(hub.testPage('ci', 99, 'a', 'host_suite')).toBeNull();
    expect(hub.testPage('ci', 5, 'zzz', 'host_suite')).toBeNull();
    expect(hub.testPage('ci', 5, 'a', 'other_suite')).toBeNull();
  });
});

describe('the page of a test run whose board has no build', () => {
  it('holds no build', async () => {
    const state = freshState();
    const noBuild = imageRun({ closed: true }).filter((e) => !(e.type === 'line' && e.node === 3));
    state.jobs.ci = [build(9, { events: noBuild })];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const page = hub.testPage('ci', 9, 'unknown', 'host_suite');

    expect(page?.run.dir).toBe('host_suite');
    expect(page?.build).toBeNull();
  });
});

describe('the page of a build', () => {
  it('holds the build, its steps, its test runs, what is to come for it and the other parts of the run', async () => {
    const state = freshState();
    state.jobs.ci = [{ ...history().at(2)!, building: true, result: null }];
    const { hub } = await hubOn(state);
    await hub.refresh();

    const page = hub.buildPage('ci', 7, 'a');

    expect(page?.build).toMatchObject({ board: 'a', job: 'ci' });
    expect(page?.steps).toHaveLength(1);
    expect(page?.tests.map((t) => t.dir)).toEqual(['host_suite']);
    expect(page?.coming.map((c) => c.step)).toEqual(['board']);
    expect(page?.others.map((o) => [o.kind, o.board])).toEqual([
      ['build', 'b'],
      ['test', 'a'],
      ['test', 'b'],
    ]);
    expect(page?.jenkinsLink).toBeNull();
  });

  it('is nothing for a run or a board that is not there', async () => {
    const state = freshState();
    state.jobs.ci = history().slice(0, 1);
    const { hub } = await hubOn(state);
    await hub.refresh();

    expect(hub.buildPage('ci', 99, 'a')).toBeNull();
    expect(hub.buildPage('ci', 5, 'zzz')).toBeNull();
    expect(hub.buildPage('ci', 5, 'unknown')).toBeNull();
  });
});

describe('the links to Jenkins and bakery', () => {
  it('is the public address of the job or the run, none when nothing is configured', async () => {
    const { hub } = await hubOn(freshState(), {
      jenkinsPublicUrl: 'http://jenkins.example/',
      bakeryPublicUrl: 'http://bakery.example',
    });
    const none = await hubOn(freshState());

    expect(hub.jenkinsLink('folder/ci')).toBe('http://jenkins.example/job/folder/job/ci/');
    expect(hub.jenkinsLink('ci', 4)).toBe('http://jenkins.example/job/ci/4/');
    expect(hub.bakeryLink()).toBe('http://bakery.example');
    expect(none.hub.jenkinsLink('ci')).toBeNull();
    expect(none.hub.bakeryLink()).toBeNull();
    expect(none.hub.hasBakery).toBe(false);
  });
});
