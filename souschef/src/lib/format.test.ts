import { describe, expect, it } from 'vitest';
import { ago, bytes, duration, goDuration, percent } from './format';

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
});
