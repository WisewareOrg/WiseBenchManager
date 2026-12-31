/** Read-only Jenkins client. Credentials stay here; nothing returned to callers contains them. */
import { request, UpstreamError } from './upstream';

export interface JenkinsConfig {
	url: string;
	user: string;
	password: string;
}

export class Jenkins {
	/** Job full name to its path under the Jenkins root, as Jenkins itself reports it (branch names may hold encoded slashes). */
	private paths = new Map<string, string>();

	constructor(
		private cfg: JenkinsConfig,
		private fetchImpl: typeof fetch = fetch
	) {}

	private headers(extra: HeadersInit = {}): HeadersInit {
		const token = Buffer.from(`${this.cfg.user}:${this.cfg.password}`).toString('base64');
		return { Authorization: `Basic ${token}`, ...extra };
	}

	private base(): string {
		return this.cfg.url.replace(/\/+$/, '');
	}

	/** Remembers where a job lives, from the absolute URL Jenkins gave for it. */
	register(job: string, absoluteUrl: string): void {
		const root = new URL(this.base()).pathname.replace(/\/+$/, '');
		const path = new URL(absoluteUrl).pathname.replace(/\/+$/, '');
		this.paths.set(job, path.startsWith(root) ? path.slice(root.length) : path);
	}

	jobPath(job: string): string {
		return this.paths.get(job) ?? job.split('/').map((p) => `/job/${encodeURIComponent(p)}`).join('');
	}

	async fetch(path: string, headers: HeadersInit = {}): Promise<Response> {
		const res = await request('Jenkins', `${this.base()}${path}`, { headers: this.headers(headers), method: 'GET' }, this.fetchImpl);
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
	 * The annotated console from byte offset `start`. The annotator state Jenkins returns must be handed back with the
	 * next request so the pipeline node markers continue where they stopped.
	 */
	async consoleHtml(job: string, number: number, start: number, annotator: string | null): Promise<{ html: string; next: number; more: boolean; annotator: string | null } | null> {
		const res = await this.fetch(`${this.jobPath(job)}/${number}/logText/progressiveHtml?start=${start}`, annotator ? { 'X-ConsoleAnnotator': annotator } : {});
		if (res.status === 404) return null;
		const html = await res.text();
		return { html, next: Number(res.headers.get('x-text-size') ?? start), more: res.headers.get('x-more-data') === 'true', annotator: res.headers.get('x-consoleannotator') };
	}
}
