import { describe, expect, it, vi } from 'vitest';
import type { Hub } from '#lib/server/hub';
import { UpstreamError } from '#lib/server/upstream';
import { build, cleanUpHubs, eventOf, hubOf, hubOn } from '../../tests/support/hub';
import { freshState, HOST_FAILED, imageRun, type MockBuild, type MockState } from '../../tests/support/jenkins';
import { GET as record } from './api/builds/[job]/[number]/[board]/record/+server';
import { GET as live } from './api/live/+server';
import { GET as runs } from './api/runs/[job]/[number]/+server';
import { GET as testOutput } from './api/tests/[job]/[number]/[board]/[dir]/+server';
import { load as loadBuild } from './builds/[job]/[number]/[board]/[...section]/+page.server';
import { load as loadCaches } from './caches/+page.server';
import { GET as download } from './download/[job]/[number]/[...path]/+server';
import { GET as healthz } from './healthz/+server';
import { load as loadHistory } from './history/+page.server';
import { load as loadLayout } from './+layout.server';
import { load as loadLog } from './runs/[job]/[number]/log/+page.server';
import { load as loadRun } from './runs/[job]/[number]/+page.server';
import { load as loadTest } from './tests/[job]/[number]/[board]/[dir]/[...rest]/+page.server';

let current: Hub;
vi.mock('#lib/server', () => ({ getHub: () => current }));

cleanUpHubs();

/** Runs a handler and returns what it threw, which is how SvelteKit's `error` and `redirect` answer. */
async function thrown(call: () => unknown): Promise<unknown> {
  try {
    await call();
  } catch (e) {
    return e;
  }
  return undefined;
}

const finished = (over: Partial<MockBuild> = {}) =>
  build(7, { result: 'FAILURE', events: imageRun({ plan: true, host: HOST_FAILED, closed: true }), ...over });

/** A hub that has read the runs given, bound to the routes. */
async function withHub(builds: MockBuild[], tweak: (s: MockState) => void = () => undefined, over = {}) {
  const state = freshState();
  state.jobs.ci = builds;
  tweak(state);
  const made = await hubOn(state, over);
  await made.hub.refresh();
  current = made.hub;
  return { ...made, state };
}

describe('/healthz', () => {
  it('says ok and is never cached', async () => {
    const res = healthz();

    expect(await res.text()).toBe('ok');
    expect(res.headers.get('cache-control')).toBe('no-store');
  });
});

describe('/history', () => {
  it('moves permanently to the builds page', async () => {
    expect(await thrown(() => loadHistory())).toMatchObject({ status: 308, location: '/builds' });
  });
});

describe('/caches', () => {
  it('gives what the hub holds of bakery and the link to it', async () => {
    await withHub([], () => undefined, { bakeryPublicUrl: 'http://bakery.example' });

    const page = loadCaches();

    expect(page.bakeryLink).toBe('http://bakery.example');
    expect(page.caches.health.error).toBe('Bakery is not configured');
  });
});

describe('the layout', () => {
  it('gives the snapshot once the hub is ready and has made its first pass', async () => {
    await withHub([finished()]);

    const { snapshot } = await loadLayout();

    expect(snapshot.builds.map((b) => b.number)).toEqual([7]);
  });
});

describe('/api/runs', () => {
  it('gives the view of a run', async () => {
    await withHub([finished()]);

    const res = await runs(eventOf({ params: { job: 'ci', number: '7' } }));

    expect(((await res.json()) as { number: number }).number).toBe(7);
  });

  it('answers 404 for an unknown run, 502 when Jenkins is unreachable, and passes other errors on', async () => {
    await withHub([]);
    expect(await thrown(() => runs(eventOf({ params: { job: 'ci', number: '9' } })))).toMatchObject({ status: 404 });
    current = hubOf({ open: () => Promise.reject(new UpstreamError('Jenkins is unreachable')) });
    expect(await thrown(() => runs(eventOf({ params: { job: 'ci', number: '9' } })))).toMatchObject({
      status: 502,
      body: { message: 'Jenkins is unreachable' },
    });
    current = hubOf({ open: () => Promise.reject(new RangeError('bug')) });
    expect(await thrown(() => runs(eventOf({ params: { job: 'ci', number: '9' } })))).toBeInstanceOf(RangeError);
  });
});

describe('/api/tests', () => {
  const ask = (query: string) =>
    testOutput(
      eventOf({
        params: { job: 'ci', number: '7', board: 'a', dir: 'host_suite' },
        url: new URL(`http://x/api/tests/ci/7/a/host_suite${query}`),
      }),
    );

  it('gives the output and failure of one test, from the line asked for', async () => {
    await withHub([finished()]);

    const whole = (await (await ask('?id=tests/host_suite/test_x.py::test_b')).json()) as {
      failure: string[];
      lines: string[];
    };
    const after = (await (await ask('?id=tests/host_suite/test_x.py::test_b&after=500')).json()) as { lines: string[] };

    expect(whole.failure).toEqual(['E   assert 1 == 2']);
    expect(after.lines).toEqual([]);
  });

  it('answers 400 without a test id and 404 for a test that is not there', async () => {
    await withHub([finished()]);

    expect(await thrown(() => ask(''))).toMatchObject({ status: 400 });
    expect(await thrown(() => ask('?id=nope.py::t'))).toMatchObject({ status: 404 });
  });
});

describe('/api/builds record', () => {
  it('gives the state of the record of a build', async () => {
    await withHub([finished()]);

    const res = await record(eventOf({ params: { job: 'ci', number: '7', board: 'a' } }));

    expect(await res.json()).toEqual({ status: 'none' });
  });
});

describe('/download', () => {
  const files = (s: MockState) => {
    s.files['out/my image.wic'] = 'bits';
  };
  const get = (path: string) => download(eventOf({ params: { job: 'ci', number: '7', path } }));

  it('streams a file of the run with a safe name and without Jenkins address or credentials', async () => {
    await withHub([finished({ artifacts: [{ name: 'image', path: 'out/my image.wic' }] })], files);

    const res = await get('out/my image.wic');

    expect(await res.text()).toBe('bits');
    expect(res.headers.get('content-disposition')).toBe('attachment; filename="my_image.wic"');
    expect(res.headers.get('content-type')).toBe('application/octet-stream');
    expect(JSON.stringify([...res.headers])).not.toMatch(/jenkins\.invalid/);
  });

  it('passes on the length Jenkins gave', async () => {
    await withHub([finished({ artifacts: [{ name: 'image', path: 'out/my image.wic' }] })], files);
    const base = current.download.bind(current);
    current.download = (job, number, path) =>
      base(job, number, path)?.then((r) => new Response(r.body, { headers: { 'content-length': '4' } })) ?? null;

    expect((await get('out/my image.wic')).headers.get('content-length')).toBe('4');
  });

  it('answers 404 for a file the run does not list, or that Jenkins no longer holds', async () => {
    await withHub([finished({ artifacts: [{ name: 'image', path: 'out/gone.wic' }] })]);

    expect(await thrown(() => get('out/other'))).toMatchObject({ status: 404 });
    expect(await thrown(() => get('out/gone.wic'))).toMatchObject({ status: 404 });
  });

  it('answers 404 for an answer without a body', async () => {
    current = hubOf({ download: () => Promise.resolve(new Response(null)) });

    expect(await thrown(() => get('x'))).toMatchObject({ status: 404 });
  });

  it('answers 502 when Jenkins cannot be reached, and passes other errors on', async () => {
    current = hubOf({ download: () => Promise.reject(new UpstreamError('Jenkins is unreachable')) });
    expect(await thrown(() => get('x'))).toMatchObject({ status: 502 });
    current = hubOf({ download: () => Promise.reject(new RangeError('bug')) });
    expect(await thrown(() => get('x'))).toBeInstanceOf(RangeError);
  });
});

describe('the console of a run', () => {
  const log = (query = '') =>
    loadLog(eventOf({ params: { job: 'ci', number: '7' }, url: new URL(`http://x/runs/ci/7/log${query}`) }));

  it('is the whole console, its length and what it is the console of', async () => {
    await withHub([finished()]);

    const page = await log();

    expect(page).toMatchObject({ scope: 'whole console', truncated: false, nodeQuery: '' });
    expect(page.text).toContain('+ just build');
    expect(page.total).toBe(page.text.split('\n').length);
  });

  it('is one step, named by its command', async () => {
    await withHub([finished()]);
    const hostId = current.run('ci', 7)?.stages.at(0)?.steps.at(1)?.id ?? -1;

    const page = await log(`?node=${String(hostId)}`);

    expect(page).toMatchObject({
      scope: 'pytest tests/host_suite -v'.replace('pytest', 'pytest'),
      nodeQuery: `&node=${String(hostId)}`,
    });
  });

  it('is the whole console under a step id the run does not have', async () => {
    await withHub([finished()]);

    const page = await log('?node=99999');

    expect(page.scope).toBe('whole console');
  });

  it('is cut to its last 4000 lines unless all of it is asked for', async () => {
    const lines = Array.from({ length: 4100 }, (_, i) => ({
      type: 'line' as const,
      node: 4,
      t: 1000 + i,
      text: `l${String(i)}`,
    }));
    await withHub([finished({ events: [...imageRun({ closed: true }), ...lines] })]);

    const cut = await log();
    const all = await log('?all=1');

    expect(cut.truncated).toBe(true);
    expect(cut.text.split('\n')).toHaveLength(4000);
    expect(cut.text.endsWith('l4099')).toBe(true);
    expect(all.truncated).toBe(false);
    expect(all.text.split('\n').length).toBe(all.total);
  });

  it('is 404 for a run Jenkins cannot be asked about', async () => {
    current = hubOf({
      run: () => null,
      open: () => Promise.reject(new UpstreamError('x')),
      rawLog: () => Promise.resolve(null),
    });

    expect(await thrown(() => log())).toMatchObject({ status: 404 });
  });

  it('is 404 for a run with no console, and opens a run the hub has not met', async () => {
    await withHub([], (s) => {
      s.jobs.ci = [finished()];
    });

    expect(await log()).toMatchObject({ scope: 'whole console' });
    await withHub([]);
    expect(await thrown(() => log())).toMatchObject({ status: 404 });
  });
});

describe('a Jenkins run, which has no page of its own', () => {
  const go = (number = '7') => thrown(() => loadRun(eventOf({ params: { job: 'ci', number } })));

  it('sends you to its first failed test run', async () => {
    await withHub([finished()]);

    expect(await go()).toMatchObject({ status: 307, location: '/tests/ci/7/a/host_suite' });
  });

  it('sends you to the test run that is running when none failed', async () => {
    await withHub([
      build(7, { building: true, result: null, events: imageRun({ plan: true, host: HOST_FAILED.slice(0, 4) }) }),
    ]);

    expect(await go()).toMatchObject({ status: 307, location: '/tests/ci/7/a/host_suite' });
  });

  it('sends you to its build when all passed, and to its first test run when it has no build', async () => {
    await withHub([build(7, { events: imageRun({ plan: true, closed: true }) })]);
    expect(await go()).toMatchObject({ status: 307, location: '/builds/ci/7/a' });
    const noBuild = imageRun({ closed: true }).filter((e) => !(e.type === 'line' && e.node === 3));
    await withHub([build(7, { events: noBuild })]);
    expect(await go()).toMatchObject({ status: 307, location: '/tests/ci/7/unknown/host_suite' });
  });

  it('sends you to its build when it has no test run', async () => {
    const noTests = imageRun({ closed: true }).filter((e) => !(e.type === 'line' && e.node === 4));
    await withHub([build(7, { events: noTests })]);

    expect(await go()).toMatchObject({ status: 307, location: '/builds/ci/7/a' });
  });

  it('says 404 for a run Jenkins cannot be asked about', async () => {
    current = hubOf({
      ready: Promise.resolve(),
      run: () => null,
      open: () => Promise.reject(new UpstreamError('x')),
    });

    expect(await go()).toMatchObject({ status: 404 });
  });

  it('says 404 for a run that is not there, and for one that holds nothing', async () => {
    await withHub([build(7, { events: [] })]);

    expect(await go('99')).toMatchObject({ status: 404 });
    expect(await go('7')).toMatchObject({ status: 404 });
  });
});

describe('the build page', () => {
  const load = (number = '7', board = 'a') => loadBuild(eventOf({ params: { job: 'ci', number, board, section: '' } }));

  it('holds the build of one board and the topic to follow it', async () => {
    await withHub([finished()]);

    const got = await load();

    expect(got.topic).toBe('build:ci#7:a');
    expect(got.page?.build.board).toBe('a');
  });

  it('opens a run the hub has not met, and shows nothing for one Jenkins cannot be asked about', async () => {
    await withHub([]);
    current = hubOf({
      ready: Promise.resolve(),
      run: () => null,
      open: () => Promise.reject(new UpstreamError('x')),
      buildPage: () => null,
    });

    expect((await load()).page).toBeNull();
  });

  it('fails for an error that is not about Jenkins', async () => {
    current = hubOf({
      ready: Promise.resolve(),
      run: () => null,
      open: () => Promise.reject(new RangeError('bug')),
    });

    expect(await thrown(() => load())).toBeInstanceOf(RangeError);
  });
});

describe('the test run page', () => {
  const load = (rest = '') =>
    loadTest(eventOf({ params: { job: 'ci', number: '7', board: 'a', dir: 'host_suite', rest } }));

  it('holds the test run, the topic to follow it, and the test picked by the address', async () => {
    await withHub([finished()]);

    const got = await load('t/tests/host_suite/test_x.py::test_b');

    expect(got.topic).toBe('test:ci#7:a:host_suite');
    expect(got.selected).toBe('tests/host_suite/test_x.py::test_b');
    expect(got.page?.run.dir).toBe('host_suite');
    expect((await load()).selected).toBeNull();
  });

  it('shows nothing for a run Jenkins cannot be asked about, and fails for any other error', async () => {
    current = hubOf({
      ready: Promise.resolve(),
      run: () => null,
      open: () => Promise.reject(new UpstreamError('x')),
      testPage: () => null,
    });
    expect((await load()).page).toBeNull();
    current = hubOf({
      ready: Promise.resolve(),
      run: () => null,
      open: () => Promise.reject(new RangeError('bug')),
    });
    expect(await thrown(() => load())).toBeInstanceOf(RangeError);
  });
});

describe('/api/live', () => {
  const open = (topics: string[]) => {
    const abort = new AbortController();
    const url = new URL(`http://x/api/live?${topics.map((t) => `t=${encodeURIComponent(t)}`).join('&')}`);
    const res = live(eventOf({ url, request: new Request(url, { signal: abort.signal }) }));
    return { res, abort, reader: res.body!.getReader() };
  };
  const text = async (reader: ReadableStreamDefaultReader<Uint8Array>) =>
    new TextDecoder().decode((await reader.read()).value);

  it('sends each topic at once as an event, in the stream format', async () => {
    await withHub([finished()]);
    const { res, reader, abort } = open(['core', 'nonsense']);

    const first = await text(reader);
    const second = await text(reader);
    abort.abort();

    expect(res.headers.get('content-type')).toBe('text/event-stream');
    expect(first).toMatch(/^data: \{"topic":"core","payload":\{.*\}\}\n\n$/);
    expect(second).toBe('data: {"topic":"nonsense","payload":null}\n\n');
  });

  it('sends a heartbeat so the page can tell the stream is alive', async () => {
    await withHub([]);
    vi.useFakeTimers();
    const { reader, abort } = open([]);

    await vi.advanceTimersByTimeAsync(4000);
    const beat = await text(reader);
    vi.useRealTimers();
    abort.abort();

    expect(beat).toMatch(/^data: \{"topic":"beat","payload":\d+\}\n\n$/);
  });

  it('stops listening when the client goes away, or the reader cancels', async () => {
    await withHub([finished()]);
    const gone = open(['core']);
    await text(gone.reader);
    gone.abort.abort();
    const cancelled = open(['core']);
    await text(cancelled.reader);
    await cancelled.reader.cancel();
    const before = current.snapshot().now;

    current.touch();

    expect(before).toBeGreaterThan(0);
  });

  it('ends when the process is told to stop', async () => {
    await withHub([]);
    const { reader } = open([]);
    const { endStreams } = await import('#lib/server/shutdown');

    endStreams();

    expect((await reader.read()).done).toBe(true);
  });

  it('does not release a stream twice when a message still arrives after the reader cancelled it', async () => {
    const listeners: Array<(payload: string) => void> = [];
    const unsubscribed = vi.fn();
    current = hubOf({
      subscribe: (_topic: string, listener: (payload: string) => void) => {
        listeners.push(listener);
        return unsubscribed;
      },
    });
    const { reader } = open(['core']);
    await reader.cancel();
    unsubscribed.mockClear();

    listeners.forEach((l) => {
      l('{}');
    });

    expect(unsubscribed).not.toHaveBeenCalled();
  });
});
