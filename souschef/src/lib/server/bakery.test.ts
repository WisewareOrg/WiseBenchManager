import { describe, expect, it } from 'vitest';
import { Bakery, type BakeryConfig } from './bakery';
import { fetchMock } from './fetch-mock';
import { UpstreamError } from './upstream';

const cfg: BakeryConfig = { url: 'http://bakery.invalid/', org: 'my org', projects: [], devLogin: true };
const session = (cookie = 'bakery_session=abc; Path=/; HttpOnly') =>
  new Response('{}', { headers: { 'set-cookie': cookie } });
const list = (...items: unknown[]) => new Response(JSON.stringify({ items }));

/** A bakery that answers by path and remembers what it was asked and with which cookie. */
function bakeryAnswering(answer: (path: string, cookie: string | null) => Response, over: Partial<BakeryConfig> = {}) {
  const asked: Array<{ path: string; method: string; cookie: string | null }> = [];
  const impl = ((url: string, init?: RequestInit) => {
    const path = new URL(url).pathname + new URL(url).search;
    const cookie = new Headers(init?.headers).get('cookie');
    asked.push({ path, method: init?.method ?? 'GET', cookie });
    return Promise.resolve(path.endsWith('/auth/dev-login') ? session() : answer(path, cookie));
  }) as unknown as typeof fetch;
  return { bakery: new Bakery({ ...cfg, ...over }, impl), asked };
}

describe('signing in to bakery', () => {
  it('signs in once with the dev login and sends the session on every read', async () => {
    const { bakery, asked } = bakeryAnswering(() => list({ slug: 'p', name: 'P' }));

    await bakery.projects();
    await bakery.projects();

    expect(asked.filter((a) => a.path.endsWith('/auth/dev-login'))).toEqual([
      { path: '/api/v1/auth/dev-login', method: 'POST', cookie: null },
    ]);
    expect(asked.filter((a) => !a.path.endsWith('/auth/dev-login')).map((a) => a.cookie)).toEqual([
      'bakery_session=abc',
      'bakery_session=abc',
    ]);
  });

  it('signs in again when the session lapses, once, and then reads', async () => {
    let first = true;
    const { bakery, asked } = bakeryAnswering(() => {
      if (first) {
        first = false;
        return new Response('', { status: 401 });
      }
      return list({ slug: 'p', name: 'P' });
    });

    expect(await bakery.projects()).toEqual([{ slug: 'p', name: 'P' }]);
    expect(asked.filter((a) => a.path.endsWith('/auth/dev-login'))).toHaveLength(2);
  });

  it('gives up when the session is refused again', async () => {
    const { bakery } = bakeryAnswering(() => new Response('', { status: 401 }));

    await expect(bakery.projects()).rejects.toThrow(new UpstreamError('Bakery keeps refusing the session'));
  });

  it('does not sign in when the app is not configured for it', async () => {
    const { bakery, asked } = bakeryAnswering(() => list(), { devLogin: false });

    await expect(bakery.projects()).rejects.toThrow('Bakery needs a sign-in this app is not configured for');
    expect(asked).toEqual([]);
  });

  it('says so when bakery refuses the sign-in, or sends no session', async () => {
    const refused = new Bakery(
      cfg,
      fetchMock(() => new Response('', { status: 403 })),
    );
    const none = new Bakery(
      cfg,
      fetchMock(() => new Response('{}', { headers: { 'set-cookie': 'other=1' } })),
    );

    await expect(refused.instance()).rejects.toThrow('Bakery refused the sign-in (HTTP 403)');
    await expect(none.instance()).rejects.toThrow('Bakery sent no session');
  });

  it('can be made without a fetch of its own', async () => {
    await expect(new Bakery({ ...cfg, devLogin: false }).instance()).rejects.toThrow('not configured for');
  });
});

describe('what bakery is asked', () => {
  it('reads the projects of the org, with the org encoded, only those wanted when some are named', async () => {
    const all = () => list({ slug: 'a', name: 'A' }, { slug: 'b', name: 'B' });
    const every = bakeryAnswering(all);
    const some = bakeryAnswering(all, { projects: ['b'] });

    expect((await every.bakery.projects()).map((p) => p.slug)).toEqual(['a', 'b']);
    expect((await some.bakery.projects()).map((p) => p.slug)).toEqual(['b']);
    expect(every.asked.at(1)?.path).toBe('/api/v1/orgs/my%20org/projects');
  });

  it('asks for what each part holds, by its address', async () => {
    const { bakery, asked } = bakeryAnswering(() => list({ x: 1 }));

    await bakery.usage('p q');
    await bakery.backends('p');
    await bakery.gcActivity();
    await bakery.gcRuns();

    expect(
      asked
        .slice(1)
        .filter((a) => !a.path.endsWith('dev-login'))
        .map((a) => a.path),
    ).toEqual([
      '/api/v1/orgs/my%20org/projects/p%20q/usage',
      '/api/v1/orgs/my%20org/projects/p/backends',
      '/api/v1/orgs/my%20org/gc/activity?limit=20',
      '/api/v1/gc/runs?limit=20',
    ]);
  });

  it('reads the instance settings', async () => {
    const { bakery } = bakeryAnswering(() => new Response(JSON.stringify({ version: '1' })));

    expect(await bakery.instance()).toEqual({ version: '1' });
  });

  it('answers none for what this account cannot see or that does not exist, never an outage', async () => {
    for (const status of [403, 404]) {
      const { bakery } = bakeryAnswering(() => new Response('', { status }));

      expect(await bakery.usage('p')).toBeNull();
      expect(await bakery.backends('p')).toBeNull();
      expect(await bakery.gcActivity()).toBeNull();
      expect(await bakery.gcRuns()).toBeNull();
      expect(await bakery.instance()).toBeNull();
      expect(await bakery.projects()).toEqual([]);
    }
  });

  it('fails with the status only for any other error', async () => {
    const { bakery } = bakeryAnswering(() => new Response('', { status: 500 }));

    await expect(bakery.instance()).rejects.toThrow(new UpstreamError('Bakery answered HTTP 500'));
  });
});
