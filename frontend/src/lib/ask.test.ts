import { expect, it } from 'vitest';
import { ask, askPages, type Rows } from './ask';

it.each([
  ['what the server answers', () => Promise.resolve({ status: 200, data: 'x' }), 'x'],
  ['null for a refusal', () => Promise.resolve({ status: 502, data: 'x' }), null],
  ['null for no answer', () => Promise.reject(new Error('down')), null],
])('gives %s', async (_name, answer, given) => {
  expect(await ask(answer())).toBe(given);
});

const PAGES = new Map<string, Rows<string>>([
  ['0', { rows: ['a'], next: 'b' }],
  ['b', { rows: ['b'], next: 'c' }],
]);
const shown = { rows: ['older'], next: null };
it.each([
  ['the pages that were asked for as one', 2, undefined, { rows: ['a', 'b'], next: 'c' }],
  ['what was last shown where a later page cannot be read', 3, shown, shown],
  ['null where a later page cannot be read and nothing was shown', 3, undefined, null],
])('gives %s', async (_name, count, last, given) => {
  const page = (before: string): Promise<{ status: 200; data: Rows<string> } | { status: 503; data: null }> => {
    const data = PAGES.get(before);
    return Promise.resolve(data ? { status: 200, data } : { status: 503, data: null });
  };

  expect(await askPages(page, count, last)).toEqual(given);
});
