import { afterEach, expect, it, vi } from 'vitest';
import { ask, recordUrl } from './records';

afterEach(() => vi.unstubAllGlobals());

it('gives what the server answers, and null for a refusal or no answer', async () => {
  const answers = [Response.json({ a: 1 }), new Response('no', { status: 502 })];
  const mock = vi.fn(() => (answers.length ? Promise.resolve(answers.shift()!) : Promise.reject(new Error('down'))));
  vi.stubGlobal('fetch', mock);

  expect([await ask('/x'), await ask('/x'), await ask('/x')]).toEqual([{ a: 1 }, null, null]);
});

it('addresses a build in a folder, of a target that is not known', () => {
  expect(recordUrl('folder/job', 3, null)).toBe('/api/builds/folder%2Fjob/3/unknown/record');
});
