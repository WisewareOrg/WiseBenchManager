import { describe, expect, it } from 'vitest';
import {
  clock,
  cap,
  collapse,
  dur,
  n,
  pct,
  plural,
  short,
  size,
  stageLabel,
  stepName,
  suiteName,
  testName,
} from './words';

describe('words', () => {
  it('upper-cases the first letter only', () => {
    expect(cap('host suite')).toBe('Host suite');
    expect(cap('')).toBe('');
  });

  it('groups thousands', () => {
    expect(n(1234567)).toBe('1,234,567');
  });

  it('makes the noun plural unless the count is one', () => {
    expect(plural(1, 'run')).toBe('1 run');
    expect(plural(0, 'run')).toBe('0 runs');
    expect(plural(1200, 'test')).toBe('1,200 tests');
  });

  it('takes a percentage and answers zero for an empty whole', () => {
    expect(pct(1, 4)).toBe(25);
    expect(pct(3, 0)).toBe(0);
  });

  it('cuts a commit id to seven characters and answers empty when unknown', () => {
    expect(short('0123456789abcdef')).toBe('0123456');
    expect(short(null)).toBe('');
    expect(short(undefined)).toBe('');
  });

  it('writes durations at every scale and empty when unknown', () => {
    expect(dur(null)).toBe('');
    expect(dur(undefined)).toBe('');
    expect(dur(Number.NaN)).toBe('');
    expect(dur(28_000)).toBe('28 s');
    expect(dur(2_283_000)).toBe('38 m 03 s');
    expect(dur(4_320_000)).toBe('1 h 12 m');
    expect(dur(-5_000)).toBe('0 s');
  });

  it('writes a timestamp as a two-digit time of day', () => {
    expect(clock(new Date(2026, 0, 2, 9, 5).getTime())).toBe('09:05');
  });

  it('writes sizes in GiB from two GiB up to the unit and in MiB below, empty when unknown', () => {
    expect(size(null)).toBe('');
    expect(size(3 * 2 ** 30)).toBe('3.0 GiB');
    expect(size(5 * 2 ** 20)).toBe('5.0 MiB');
  });

  it('splits a test id into suite, name and tag', () => {
    expect(testName('tests/x/test_a_b.py::TestC::test_d_e[TST001]')).toEqual({
      suite: 'A b',
      name: 'D e',
      tag: 'TST001',
    });
  });

  it('gives no tag to a test id without one', () => {
    expect(testName('test_a.py::test_b')).toEqual({ suite: 'A', name: 'B', tag: null });
  });

  it('humanises a test directory and drops the repeat suffix', () => {
    expect(suiteName('host_suite')).toBe('Host suite');
    expect(suiteName('host_suite~2')).toBe('Host suite');
  });

  it('names a step by what follows the last wrapper separator', () => {
    expect(stepName('ssh bench -- cd work -- make image')).toBe('make image');
  });

  it('names a pytest step for the directory it was pointed at', () => {
    expect(stepName('ssh bench -- pytest -v -x tests/host_suite/')).toBe('Host suite');
  });

  it('names a step that is not pytest by its command', () => {
    expect(stepName('make image')).toBe('make image');
  });

  it('drops the lane from a stage name', () => {
    expect(stageLabel('image (lane-a)')).toBe('Image');
    expect(stageLabel('unit')).toBe('Unit');
  });

  it('folds repeated lines into one with a count and marks emphasis and errors', () => {
    expect(collapse(['a', 'a', '== done ==', 'E   boom', 'E boom', 'b'])).toEqual([
      { text: 'a', times: 2, kind: 'plain' },
      { text: '== done ==', times: 1, kind: 'strong' },
      { text: 'E   boom', times: 1, kind: 'error' },
      { text: 'E boom', times: 1, kind: 'plain' },
      { text: 'b', times: 1, kind: 'plain' },
    ]);
  });
});
