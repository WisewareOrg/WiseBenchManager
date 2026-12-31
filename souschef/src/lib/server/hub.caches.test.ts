import { describe, expect, it, vi } from 'vitest';
import { cleanUpHubs, hubOn } from '../../../tests/support/hub';
import { freshState } from '../../../tests/support/jenkins';
import type { Bakery } from './bakery';

cleanUpHubs();

/** A bakery that answers from the values given; each read is counted. */
function bakeryMock(over: Partial<Record<keyof Bakery, () => unknown>> = {}) {
  const reads = vi.fn();
  const answer = (name: string, value: unknown) => () => {
    reads(name);
    return Promise.resolve(value);
  };
  const mock = {
    projects: over.projects ?? answer('projects', [{ slug: 'p', name: 'P' }]),
    usage: answer('usage', [{ kind: 'sstate' }]),
    backends: answer('backends', [{ kind: 's3' }]),
    gcActivity: answer('gcActivity', []),
    gcRuns: answer('gcRuns', null),
    instance: answer('instance', { version: '1' }),
  } as unknown as Bakery;
  return { mock, reads };
}

describe('what bakery holds', () => {
  it('is read with each project, and shown with the health of bakery', async () => {
    const { mock } = bakeryMock();
    const { hub } = await hubOn(freshState(), { cachesMs: 0 }, mock);

    await hub.refreshCaches();

    expect(hub.hasBakery).toBe(true);
    expect(hub.snapshot().bakery).toEqual({ ok: true, error: null, at: null });
    expect(hub.caches()).toEqual({
      health: { ok: true, error: null, at: null },
      data: {
        projects: [{ slug: 'p', name: 'P', usage: [{ kind: 'sstate' }], backends: [{ kind: 's3' }] }],
        gcActivity: [],
        gcRuns: null,
        instance: { version: '1' },
      },
    });
  });

  it('is not read again within the period, and a second request while one is going shares it', async () => {
    const { mock, reads } = bakeryMock();
    const { hub } = await hubOn(freshState(), { cachesMs: 60_000 }, mock);

    await Promise.all([hub.refreshCaches(), hub.refreshCaches()]);
    await hub.refreshCaches();

    expect(reads.mock.calls.filter(([n]) => n === 'instance')).toHaveLength(1);
  });

  it('is asked for again by a request once it is older than the period', async () => {
    const { mock, reads } = bakeryMock();
    const { hub } = await hubOn(freshState(), { cachesMs: 0 }, mock);

    hub.caches();
    await vi.waitFor(() => {
      expect(reads).toHaveBeenCalledWith('instance');
    });
    const first = hub.caches().health.ok;

    expect(first).toBe(true);
  });

  it('keeps the last data when bakery cannot be reached, and says since when', async () => {
    let up = true;
    const { mock } = bakeryMock({
      projects: () => (up ? Promise.resolve([]) : Promise.reject(new TypeError('connect ECONNREFUSED 192.0.2.7'))),
    });
    const { hub } = await hubOn(freshState(), { cachesMs: 0 }, mock);
    await hub.refreshCaches();
    const good = hub.caches().data;
    up = false;

    await hub.refreshCaches();

    const snap = hub.caches();
    expect(snap.health).toMatchObject({ ok: false, error: 'Bakery is unreachable' });
    expect(snap.health.at).not.toBeNull();
    expect(snap.data).toBe(good);
    expect(JSON.stringify(snap)).not.toContain('192.0.2.7');
  });

  it('tells those who watch the caches, and a pass over Jenkins reads them while someone looks', async () => {
    const { mock, reads } = bakeryMock();
    const { hub } = await hubOn(freshState(), { cachesMs: 0 }, mock);
    const heard: string[] = [];

    hub.subscribe('caches', (p) => heard.push(p));
    await vi.waitFor(() => {
      expect(heard.length).toBeGreaterThan(1);
    });
    reads.mockClear();
    await hub.refresh();

    await vi.waitFor(() => {
      expect(reads).toHaveBeenCalledWith('instance');
    });
  });

  it('is nothing to read when no bakery is set up', async () => {
    const { hub } = await hubOn(freshState());

    await hub.refreshCaches();

    expect(hub.caches().health.error).toBe('Bakery is not configured');
    expect(hub.snapshot().bakery).toBeNull();
  });
});
