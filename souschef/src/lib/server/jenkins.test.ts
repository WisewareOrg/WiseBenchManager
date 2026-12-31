import { describe, expect, it, vi } from 'vitest';
import { fetchMock } from './fetch-mock';
import { Jenkins } from './jenkins';
import { UpstreamError } from './upstream';

const cfg = { url: 'http://jenkins.invalid/ci/', user: 'u', password: 'p' };

/** A fetch that answers and remembers what it was asked. */
interface Asked {
  url: string;
  init: RequestInit | undefined;
}

function recording(answer: () => Response): { fetch: typeof fetch; asked: Asked[] } {
  const asked: Asked[] = [];
  const impl = ((url: string, init?: RequestInit) => {
    asked.push({ url, init });
    return Promise.resolve(answer());
  }) as unknown as typeof fetch;
  return { fetch: impl, asked };
}

describe('Jenkins requests', () => {
  it('asks with basic credentials under the root, without doubling its slash, plus the headers given', async () => {
    const r = recording(() => new Response('{}'));
    const jenkins = new Jenkins(cfg, r.fetch);

    await jenkins.fetch('/api/json', { 'x-extra': '1' });

    const headers = new Headers(r.asked.at(0)?.init?.headers);
    expect(r.asked.at(0)?.url).toBe('http://jenkins.invalid/ci/api/json');
    expect(headers.get('authorization')).toBe(`Basic ${Buffer.from('u:p').toString('base64')}`);
    expect(headers.get('x-extra')).toBe('1');
    expect(r.asked.at(0)?.init?.method).toBe('GET');
  });

  it('uses the global fetch when none is given', async () => {
    const global = vi.fn(() => Promise.resolve(new Response('{"a":1}')));
    vi.stubGlobal('fetch', global);

    const body = await new Jenkins(cfg).json<{ a: number }>('/x');
    vi.unstubAllGlobals();

    expect(body).toEqual({ a: 1 });
  });

  it('hands back a 404 and fails any other error with the status only', async () => {
    const answer = (status: number) =>
      new Jenkins(
        cfg,
        fetchMock(() => new Response('', { status })),
      );

    expect((await answer(404).fetch('/x')).status).toBe(404);
    await expect(answer(500).fetch('/x')).rejects.toThrow(new UpstreamError('Jenkins answered HTTP 500'));
  });

  it('reads JSON, null for a missing page, and fails a reply that is not JSON', async () => {
    const reply = (res: Response) =>
      new Jenkins(
        cfg,
        fetchMock(() => res),
      );

    expect(await reply(new Response('{"a":1}')).json('/x')).toEqual({ a: 1 });
    expect(await reply(new Response('', { status: 404 })).json('/x')).toBeNull();
    await expect(reply(new Response('<html>')).json('/x')).rejects.toThrow(
      new UpstreamError('Jenkins sent a reply that is not JSON'),
    );
  });
});

describe('where a job lives', () => {
  it('is one /job/ segment per part of its name, encoded', () => {
    expect(new Jenkins(cfg).jobPath('folder/my job')).toBe('/job/folder/job/my%20job');
  });

  it('is the path Jenkins gave when the job was registered, below the root', () => {
    const jenkins = new Jenkins(cfg);

    jenkins.register('f/b', 'http://jenkins.invalid/ci/job/f/job/feature%2Fx/');

    expect(jenkins.jobPath('f/b')).toBe('/job/f/job/feature%2Fx');
  });

  it('is the whole path when Jenkins gave one outside the root', () => {
    const jenkins = new Jenkins(cfg);

    jenkins.register('j', 'http://other.invalid/elsewhere/job/j/');

    expect(jenkins.jobPath('j')).toBe('/elsewhere/job/j');
  });
});

describe('the annotated console', () => {
  const html = (headers: Record<string, string>) => new Response('<b>x</b>', { headers });

  it('returns the text with the offset, whether more is coming and the annotator to hand back', async () => {
    const r = recording(() => html({ 'x-text-size': '42', 'x-more-data': 'true', 'x-consoleannotator': 'state' }));

    const got = await new Jenkins(cfg, r.fetch).consoleHtml('j', 7, 10, 'prev');

    expect(got).toEqual({ html: '<b>x</b>', next: 42, more: true, annotator: 'state' });
    expect(r.asked.at(0)?.url).toBe('http://jenkins.invalid/ci/job/j/7/logText/progressiveHtml?start=10');
    expect(new Headers(r.asked.at(0)?.init?.headers).get('x-consoleannotator')).toBe('prev');
  });

  it('stays at the offset it asked from when Jenkins gives none, and sends no annotator the first time', async () => {
    const r = recording(() => html({}));

    const got = await new Jenkins(cfg, r.fetch).consoleHtml('j', 7, 10, null);

    expect(got).toEqual({ html: '<b>x</b>', next: 10, more: false, annotator: null });
    expect(new Headers(r.asked.at(0)?.init?.headers).has('x-consoleannotator')).toBe(false);
  });

  it('is null for a build Jenkins no longer has', async () => {
    const jenkins = new Jenkins(
      cfg,
      fetchMock(() => new Response('', { status: 404 })),
    );

    expect(await jenkins.consoleHtml('j', 7, 0, null)).toBeNull();
  });
});

describe('the full name of the job an address names', () => {
  const jenkins = new Jenkins(cfg);

  it.each([
    ['a job', 'http://jenkins.invalid/ci/job/app/', 'app'],
    ['a job inside folders', 'http://jenkins.invalid/ci/job/team/job/sub/job/app/12/', 'team/sub/app'],
    ['names that are percent-encoded', 'http://jenkins.invalid/ci/job/my%20team/job/feature%2Fx/', 'my team/feature/x'],
  ])('is read from %s', (_name, url, expected) => {
    expect(jenkins.nameOf(url)).toBe(expected);
  });

  it.each([
    ['an address with no job segment', 'http://jenkins.invalid/ci/queue/item/3/'],
    ['the root', 'http://jenkins.invalid/'],
    ['a job segment with no name after it', 'http://jenkins.invalid/ci/job'],
  ])('is none for %s', (_name, url) => {
    expect(jenkins.nameOf(url)).toBeNull();
  });
});
