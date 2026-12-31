import { describe, expect, it, vi } from 'vitest';
import { fetchMock } from './fetch-mock';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { Store } from './store';
import { request, UpstreamError } from './upstream';

const config = {
  jenkinsPublicUrl: '',
  bakeryPublicUrl: '',
  historyDepth: 30,
  watchedMs: 1e9,
  idleMs: 1e9,
  cachesMs: 1e9,
};

describe('an upstream that goes away and comes back', () => {
  it('keeps the last good data, says what is unreachable with no address or credential, then recovers', async () => {
    let up = true;
    const mock = fetchMock((url) => {
      if (!up) throw new TypeError('fetch failed: connect ECONNREFUSED 192.0.2.7:8080');
      if (url.includes('/computer/')) {
        return new Response(
          JSON.stringify({
            computer: [
              {
                displayName: 'agent-1',
                offline: false,
                numExecutors: 1,
                assignedLabels: [],
                executors: [{ currentExecutable: null }],
              },
            ],
          }),
        );
      }
      if (url.includes('/queue/')) return new Response(JSON.stringify({ items: [] }));
      return new Response(JSON.stringify({ jobs: [] }));
    });
    const hub = new Hub(
      config,
      new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'secret-pw' }, mock),
      null,
      new Store('/nonexistent-dir-for-test'),
    );
    await hub.ready;
    hub.dispose();

    await hub.refresh();
    expect(hub.snapshot().jenkins.ok).toBe(true);
    expect(hub.snapshot().agents.map((a) => a.name)).toEqual(['agent-1']);

    up = false;
    await hub.refresh();
    const down = hub.snapshot();
    expect(down.jenkins).toMatchObject({ ok: false, error: 'Jenkins is unreachable' });
    expect(JSON.stringify(down)).not.toMatch(/10\.1\.2\.3|secret-pw|ECONNREFUSED/);
    expect(down.agents.map((a) => a.name)).toEqual(['agent-1']);

    up = true;
    await hub.refresh();
    expect(hub.snapshot().jenkins.ok).toBe(true);
  });

  it('maps an HTTP error to a message with the status only', async () => {
    const j = new Jenkins(
      { url: 'http://jenkins.invalid', user: 'u', password: 'p' },
      fetchMock(() => new Response('', { status: 503 })),
    );
    await expect(j.json('/x')).rejects.toThrow('Jenkins answered HTTP 503');
  });
});

describe('requesting an upstream', () => {
  it('returns the answer and passes the request on with a time limit', async () => {
    let seen: RequestInit | undefined;
    const impl = ((_url: string, init?: RequestInit) => {
      seen = init;
      return Promise.resolve(new Response('ok'));
    }) as unknown as typeof fetch;

    const res = await request('Jenkins', 'http://x.invalid/a', { method: 'GET' }, impl);

    expect(await res.text()).toBe('ok');
    expect(seen?.method).toBe('GET');
    expect(seen?.signal).toBeInstanceOf(AbortSignal);
  });

  it('uses the global fetch when none is given', async () => {
    const global = vi.fn(() => Promise.resolve(new Response('global')));
    vi.stubGlobal('fetch', global);

    const res = await request('Jenkins', 'http://x.invalid/a', {});
    vi.unstubAllGlobals();

    expect(await res.text()).toBe('global');
  });

  it.each([
    ['a timeout', new DOMException('t', 'TimeoutError'), 'Jenkins did not answer in time'],
    ['an abort', new DOMException('a', 'AbortError'), 'Jenkins did not answer in time'],
    ['a refused connection', new TypeError('connect ECONNREFUSED 192.0.2.7:8080'), 'Jenkins is unreachable'],
    ['another DOM failure', new DOMException('d', 'DataCloneError'), 'Jenkins is unreachable'],
    ['an upstream error', new UpstreamError('Jenkins answered HTTP 502'), 'Jenkins answered HTTP 502'],
  ])('words %s without an address', async (_name, failure, message) => {
    const impl = (() => Promise.reject(failure)) as unknown as typeof fetch;

    const outcome = request('Jenkins', 'http://secret.invalid/a', {}, impl);

    await expect(outcome).rejects.toThrow(new UpstreamError(message));
    await expect(outcome).rejects.toBeInstanceOf(UpstreamError);
  });
});
