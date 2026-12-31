/** A duration as `1h 02m`, `3m 04s` or `28s`; a dash when unknown. */
export function duration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '–';
  const s = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h) return `${String(h)}h ${String(m).padStart(2, '0')}m`;
  if (m) return `${String(m)}m ${String(s % 60).padStart(2, '0')}s`;
  return `${String(s)}s`;
}

/** A byte count in the largest binary unit that keeps it readable; a dash when unknown. */
export function bytes(n: number | null | undefined): string {
  if (n === null || n === undefined) return '–';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? String(Math.round(v)) : v.toFixed(1)} ${units.at(i) ?? ''}`;
}

/** A fraction as a percentage with the given digits; a dash when unknown. */
export function percent(x: number | null | undefined, digits = 1): string {
  return x === null || x === undefined ? '–' : `${(x * 100).toFixed(digits)}%`;
}

/** How long before `now` the time `at` was, in words such as `5m ago`. */
export function ago(at: number, now: number): string {
  const s = Math.round((now - at) / 1000);
  if (s < 5) return 'just now';
  if (s < 60) return `${String(s)}s ago`;
  if (s < 3600) return `${String(Math.floor(s / 60))}m ago`;
  if (s < 86400) return `${String(Math.floor(s / 3600))}h ${String(Math.floor((s % 3600) / 60))}m ago`;
  return `${String(Math.floor(s / 86400))}d ago`;
}

/** Bakery's Go durations such as "2160h0m0s": whole days when they divide evenly, else the non-zero parts. */
export function goDuration(text: string | null): string {
  if (!text) return 'none';
  const part = (u: string): number => Number(new RegExp(`(\\d+)${u}`).exec(text)?.at(1) ?? 0);
  const [h, m, sec] = [part('h'), part('m'), part('s')];
  if (h >= 24 && h % 24 === 0 && !m && !sec) return `${String(h / 24)} day${h === 24 ? '' : 's'}`;
  return (
    [h ? `${String(h)}h` : '', m ? `${String(m)}m` : '', sec ? `${String(sec)}s` : ''].filter(Boolean).join(' ') || '0s'
  );
}

/** Addresses of the pages that show one build or one test run. The job is one encoded segment. */
export const buildHref = (job: string, number: number, board: string | null): string =>
  `/builds/${encodeURIComponent(job)}/${String(number)}/${encodeURIComponent(board ?? 'unknown')}`;
/** The address of the page that shows one test run, or one test of it when `test` is given. */
export const testHref = (job: string, number: number, board: string | null, dir: string, test?: string): string => {
  const run = `${encodeURIComponent(dir)}${test ? `/t/${encodeURIComponent(test)}` : ''}`;
  return `/tests/${encodeURIComponent(job)}/${String(number)}/${encodeURIComponent(board ?? 'unknown')}/${run}`;
};
