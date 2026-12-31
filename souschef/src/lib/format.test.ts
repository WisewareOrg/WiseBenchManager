import { describe, expect, it } from 'vitest';
import { ago, buildHref, bytes, duration, goDuration, percent, testHref } from './format';

describe('format', () => {
  it('formats durations at every scale and the unknown case', () => {
    expect(duration(null)).toBe('–');
    expect(duration(4_000)).toBe('4s');
    expect(duration(337_593)).toBe('5m 38s');
    expect(duration(847_103)).toBe('14m 07s');
    expect(duration(3_900_000)).toBe('1h 05m');
  });
  it('formats sizes', () => {
    expect(bytes(104766175)).toBe('99.9 MiB');
    expect(bytes(8234307557)).toBe('7.7 GiB');
    expect(bytes(0)).toBe('0 B');
    expect(bytes(null)).toBe('–');
  });
  it('formats ratios', () => {
    expect(percent(629 / 637)).toBe('98.7%');
    expect(percent(null)).toBe('–');
  });
  it('says how long ago', () => {
    expect(ago(1000, 1000)).toBe('just now');
    expect(ago(0, 125_000)).toBe('2m ago');
  });
  it("reads bakery's retention windows", () => {
    expect(goDuration('2160h0m0s')).toBe('90 days');
    expect(goDuration(null)).toBe('none');
    expect(goDuration('6h0m0s')).toBe('6h');
    expect(goDuration('24h0m0s')).toBe('1 day');
  });

  it('answers a dash for a duration that is not a number', () => {
    expect(duration(Number.NaN)).toBe('–');
  });
  it('says how long ago at every scale', () => {
    expect(ago(0, 30_000)).toBe('30s ago');
    expect(ago(0, 7_500_000)).toBe('2h 5m ago');
    expect(ago(0, 3 * 86_400_000)).toBe('3d ago');
  });
  it('writes only the non-zero parts of a retention window that is not whole days', () => {
    expect(goDuration('1h30m0s')).toBe('1h 30m');
    expect(goDuration('45s')).toBe('45s');
    expect(goDuration('0h0m0s')).toBe('0s');
    expect(goDuration('25h0m0s')).toBe('25h');
  });
  it('writes whole days in the plural from two', () => {
    expect(goDuration('48h0m0s')).toBe('2 days');
  });
  it('addresses a build and encodes each segment', () => {
    expect(buildHref('a b', 7, 'board/1')).toBe('/builds/a%20b/7/board%2F1');
    expect(buildHref('job', 7, null)).toBe('/builds/job/7/unknown');
  });
  it('addresses a test run, and one test of it', () => {
    expect(testHref('job', 3, 'b', 'host_suite')).toBe('/tests/job/3/b/host_suite');
    expect(testHref('job', 3, null, 'host_suite', 'test a')).toBe('/tests/job/3/unknown/host_suite/t/test%20a');
  });
});
