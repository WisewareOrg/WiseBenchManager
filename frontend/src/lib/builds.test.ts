import { expect, it } from 'vitest';
import { ticks } from './builds';

const SECOND = 1000;
const HOUR = 3600 * SECOND;

it.each([
  ['nothing', 0, SECOND, []],
  ['a build of 200 s', 200, SECOND, [0, 30, 60, 90, 120, 150, 180]],
  ['eight times 5 s', 40, SECOND, [0, 5, 10, 15, 20, 25, 30, 35]],
  ['just more than that', 40.001, SECOND, [0, 15, 30]],
  ['eight times 5 h', 40, HOUR, [0, 5, 10, 15, 20, 25, 30, 35]],
  ['just more than that, in hours', 40.001, HOUR, [0, 12, 24, 36]],
  ['eight days', 192, HOUR, [0, 24, 48, 72, 96, 120, 144, 168]],
  ['more than eight days', 193, HOUR, [0]],
])('writes at most eight times that are easy to read under an axis: %s', (_name, length, unit, times) => {
  expect(ticks(length * unit)).toEqual(times.map((time) => time * unit));
});
