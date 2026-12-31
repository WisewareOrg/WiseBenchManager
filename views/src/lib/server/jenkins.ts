/** Read-only Jenkins client. Credentials stay here; nothing returned to callers contains them. */
import { request, UpstreamError } from './upstream';

export interface JenkinsConfig {
	url: string;
	user: string;
	password: string;
}

export class Jenkins {
	constructor(
		private cfg: JenkinsConfig,
		private fetchImpl: typeof fetch = fetch
	) {}

	private headers(): HeadersInit {
		const token = Buffer.from(`${this.cfg.user}:${this.cfg.password}`).toString('base64');
		return { Authorization: `Basic ${token}` };
	}

	private base(): string {
		return this.cfg.url.replace(/\/+$/, '');
	}

	async fetch(path: string): Promise<Response> {
		const res = await request('Jenkins', `${this.base()}${path}`, { headers: this.headers(), method: 'GET' }, this.fetchImpl);
		if (!res.ok && res.status !== 404) throw new UpstreamError(`Jenkins answered HTTP ${res.status}`);
		return res;
	}

	/** Null on 404 (a build that was discarded, a report that does not exist). */
	async json<T>(path: string): Promise<T | null> {
		const res = await this.fetch(path);
		if (res.status === 404) return null;
		try {
			return (await res.json()) as T;
		} catch {
			throw new UpstreamError('Jenkins sent a reply that is not JSON');
		}
	}

	/**
	 * The whole console including the `[Pipeline]` markers. The incremental `progressiveText` endpoint
	 * leaves those markers out, and the stage structure is read from them, so this one is used.
	 */
	async consoleText(job: string, number: number): Promise<string | null> {
		const res = await this.fetch(`${jobPath(job)}/${number}/consoleText`);
		return res.status === 404 ? null : res.text();
	}
}

/** `folder/job` becomes `/job/folder/job/job`. */
export function jobPath(fullName: string): string {
	return fullName.split('/').map((p) => `/job/${encodeURIComponent(p)}`).join('');
}
