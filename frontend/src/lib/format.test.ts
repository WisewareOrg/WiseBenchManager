import { expect, it } from 'vitest';
import { duration, share, size } from './format';

it.each([
  [0, '0 s'],
  [47_000, '47 s'],
  [59_600, '1 m 00 s'],
  [62_000, '1 m 02 s'],
  [466_000, '7 m 46 s'],
  [3_599_900, '1 h 00 m'],
  [4_679_000, '1 h 17 m'],
  [null, 'not recorded'],
])('writes %j ms as %s', (ms, text) => {
  expect(duration(ms)).toBe(text);
});

it.each([
  [0, 5, '0 %'],
  [29, 100, '29 %'],
  [999, 1000, '99 %'],
  [1000, 1000, '100 %'],
  [0.29, 1, '29 %'],
  [0.57, 1, '57 %'],
])('writes %f of %i as %s', (part, whole, text) => {
  expect(share(part, whole)).toBe(text);
});

it.each([
  [0, '0 B'],
  [812, '812 B'],
  [640 * 2 ** 10, '640 KiB'],
  [2 ** 20 - 1, '1 MiB'],
  [330 * 2 ** 20, '330 MiB'],
  [2 ** 30 - 1, '1.0 GiB'],
  [8.7 * 2 ** 30, '8.7 GiB'],
  [4 * 2 ** 30, '4.0 GiB'],
  [2 ** 40 - 1, '1.0 TiB'],
  [1.5 * 2 ** 40, '1.5 TiB'],
])('writes %f bytes as %s', (bytes, text) => {
  expect(size(bytes)).toBe(text);
});
