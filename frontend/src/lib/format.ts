/** The words the pages use for times, shares, sizes and counts. Pure. */

const LARGER_UNITS = ['KiB', 'MiB', 'GiB', 'TiB'];

/** A time as a time of day. */
export const clock = (at: number): string =>
  new Date(at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

/** A time as a time of day with its seconds. */
export const clockToTheSecond = (at: number): string => new Date(at).toLocaleTimeString('en-GB');

/** A time as a day and a time of day. */
export const moment = (at: number): string =>
  new Date(at).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' });

/** A time as a day without its year: "14 Jan". */
const day = (at: number): string => new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' });

/** The days that some times lie on, in the order given, each with how many of the times do. */
export function daysOf(times: number[]): Array<{ name: string; times: number }> {
  const days: Array<{ name: string; times: number }> = [];
  for (const name of times.map((at) => day(at))) {
    const last = days.at(-1);
    if (last?.name === name) last.times++;
    else days.push({ name, times: 1 });
  }
  return days;
}

/** How many milliseconds have passed since a time; null when that is not known. */
export const since = (from: number | null, now: number): number | null =>
  from === null ? null : Math.max(0, now - from);

const two = (n: number): string => String(n).padStart(2, '0');

/** How long something took: "47 s", "7 m 46 s" or "1 h 17 m". */
export function duration(ms: number | null): string {
  if (ms === null) return 'not recorded';
  const seconds = Math.round(ms / 1000);
  const minutes = Math.floor(seconds / 60);
  if (minutes === 0) return `${String(seconds)} s`;
  if (minutes < 60) return `${String(minutes)} m ${two(seconds % 60)} s`;
  return `${String(Math.floor(minutes / 60))} h ${two(minutes % 60)} m`;
}

/** How long something took that took some time, however little: "under 1 s" or "4 m 59 s". */
export const average = (ms: number): string => (ms < 1000 ? 'under 1 s' : duration(ms));

/** How long something has been silent, in whole minutes: "34 m" or "1 h 17 m". */
const silence = (ms: number | null): string => duration(ms).replace(/ m \d\d s$/, ' m');

/** What is said of a part that has written nothing since a time: "silent for 34 m". */
export const silentFor = (lastOutputAt: number | null, now: number): string =>
  `silent for ${silence(since(lastOutputAt, now))}`;

/** A part of a whole in per cent, rounded down, so that 100 % is the whole; an error in binary is no lack. */
export const share = (part: number, whole: number): string =>
  `${String(Math.floor((part * 100) / whole + 1e-9)).replace('-', '−')} %`;

/** A size: "512 B", "821 MiB" or "8.7 GiB". What would round to 1024 of a unit is 1 of the next. */
export function size(bytes: number): string {
  let n = bytes;
  let unit = 'B';
  let text = String(bytes);
  for (const larger of LARGER_UNITS) {
    if (Number(text) < 1024) break;
    n /= 1024;
    unit = larger;
    text = n.toFixed(unit === 'GiB' || unit === 'TiB' ? 1 : 0);
  }
  return `${text} ${unit}`;
}

/** How much larger something is than it was: "+20 MiB", "−60 KiB" or "the same". */
export function growth(bytes: number | null): string {
  if (bytes === null) return 'not recorded';
  if (bytes === 0) return 'the same';
  return `${bytes > 0 ? '+' : '−'}${size(Math.abs(bytes))}`;
}

/** How the version of something differs from before: "1.2 to 1.3", "added 1.3", "removed 1.2" or "same version". */
export function versions({ was, now }: { was: string | null; now: string | null }): string {
  if (was === null) return ['added', now].join(' ');
  if (now === null) return `removed ${was}`;
  return was === now ? 'same version' : `${was} to ${now}`;
}

/** A count with its thousands apart: "5,297". */
export const count = (n: number): string => n.toLocaleString('en');
