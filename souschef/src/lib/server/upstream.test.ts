import { describe, expect, it } from 'vitest';
import { fetchMock } from './fetch-mock';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { Store } from './store';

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
