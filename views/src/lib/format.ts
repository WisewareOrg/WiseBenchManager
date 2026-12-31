export function duration(ms: number | null | undefined): string {
	if (ms === null || ms === undefined || !Number.isFinite(ms)) return '–';
	const s = Math.max(0, Math.round(ms / 1000));
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	if (h) return `${h}h ${String(m).padStart(2, '0')}m`;
	if (m) return `${m}m ${String(s % 60).padStart(2, '0')}s`;
	return `${s}s`;
}

export function bytes(n: number | null | undefined): string {
	if (n === null || n === undefined) return '–';
	const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
	let v = n;
	let i = 0;
	while (v >= 1024 && i < units.length - 1) {
		v /= 1024;
		i++;
	}
	return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

export function percent(x: number | null | undefined, digits = 1): string {
	return x === null || x === undefined ? '–' : `${(x * 100).toFixed(digits)}%`;
}

export function ago(at: number, now: number): string {
	const s = Math.round((now - at) / 1000);
	if (s < 5) return 'just now';
	if (s < 60) return `${s}s ago`;
	if (s < 3600) return `${Math.floor(s / 60)}m ago`;
	if (s < 86400) return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m ago`;
	return `${Math.floor(s / 86400)}d ago`;
}

export function clock(at: number | null): string {
	if (at === null) return '–';
	return new Date(at).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
}

export function short(sha: string | null): string {
	return sha ? sha.slice(0, 7) : '–';
}

/** Bakery's Go durations such as "2160h0m0s": whole days when they divide evenly, else the non-zero parts. */
export function goDuration(text: string | null): string {
	if (!text) return 'none';
	const part = (u: string) => +(new RegExp(`(\\d+)${u}`).exec(text)?.[1] ?? 0);
	const [h, m, sec] = [part('h'), part('m'), part('s')];
	if (h >= 24 && h % 24 === 0 && !m && !sec) return `${h / 24} day${h === 24 ? "" : "s"}`;
	return [h && `${h}h`, m && `${m}m`, sec && `${sec}s`].filter(Boolean).join(' ') || '0s';
}



/** Addresses of the pages that show one build or one test run. The job is one encoded segment. */
export const buildHref = (job: string, number: number, board: string | null) => `/builds/${encodeURIComponent(job)}/${number}/${encodeURIComponent(board ?? 'unknown')}`;
export const testHref = (job: string, number: number, board: string | null, dir: string, test?: string) =>
	`/tests/${encodeURIComponent(job)}/${number}/${encodeURIComponent(board ?? 'unknown')}/${encodeURIComponent(dir)}${test ? `/t/${encodeURIComponent(test)}` : ''}`;
