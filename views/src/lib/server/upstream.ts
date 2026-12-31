/** Shared plumbing for the two read-only upstreams: bounded requests, errors without detail, last-good fallback. */
import type { Source } from '../types';

export class UpstreamError extends Error {}

export const TIMEOUT_MS = 8000;

/** Maps any fetch failure to a message that names no address and carries no credential. */
export function describeFailure(name: string, e: unknown): string {
	if (e instanceof UpstreamError) return e.message;
	if (e instanceof DOMException && (e.name === 'TimeoutError' || e.name === 'AbortError')) return `${name} did not answer in time`;
	return `${name} is unreachable`;
}

export async function request(name: string, url: string, init: RequestInit, fetchImpl: typeof fetch = fetch): Promise<Response> {
	let res: Response;
	try {
		res = await fetchImpl(url, { ...init, signal: AbortSignal.timeout(TIMEOUT_MS) });
	} catch (e) {
		throw new UpstreamError(describeFailure(name, e));
	}
	return res;
}

interface Entry<T> {
	at: number;
	data?: T;
	inflight?: Promise<Source<T>>;
	last?: { data: T; at: number };
}

/**
 * Wraps a loader so concurrent callers share one request, results are reused for `ttlMs`,
 * and a failure falls back to the last good value (marked stale) instead of throwing.
 */
export function cachedSource<T>(name: string, ttlMs: number, load: () => Promise<T>): () => Promise<Source<T>> {
	const entry: Entry<T> = { at: 0 };
	let current: Source<T> | null = null;
	return () => {
		if (current && Date.now() - entry.at < ttlMs) return Promise.resolve(current);
		entry.inflight ??= load().then(
			(data) => {
				entry.last = { data, at: Date.now() };
				entry.at = Date.now();
				return (current = { ok: true, data, at: entry.at } as Source<T>);
			},
			(e) => {
				entry.at = Date.now();
				return (current = { ok: false, error: describeFailure(name, e), stale: entry.last ?? null } as Source<T>);
			}
		).finally(() => { entry.inflight = undefined; });
		return entry.inflight;
	};
}

/** Runs `fn` over `items` with at most `limit` in flight. */
export async function pool<T, R>(items: T[], limit: number, fn: (item: T) => Promise<R>): Promise<R[]> {
	const out: R[] = new Array(items.length);
	let next = 0;
	await Promise.all(
		Array.from({ length: Math.min(limit, items.length) }, async () => {
			while (next < items.length) {
				const i = next++;
				out[i] = await fn(items[i]);
			}
		})
	);
	return out;
}
