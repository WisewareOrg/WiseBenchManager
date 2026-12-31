/** Read-only Jenkins client. Credentials stay here; nothing returned to callers contains them. */
import { request, UpstreamError } from './upstream';

/** Where Jenkins is and who asks. */
export interface JenkinsConfig {
  url: string;
  user: string;
  password: string;
}

/** The Jenkins reads this app makes. */
export class Jenkins {
  /** A job full name to its path under the Jenkins root, as Jenkins gives it (branch names may hold encoded slashes). */
  private paths = new Map<string, string>();

  private readonly cfg: JenkinsConfig;
  private readonly fetchImpl: typeof fetch;

  /** `fetchImpl` is replaced only by tests. */
  constructor(cfg: JenkinsConfig, fetchImpl: typeof fetch = fetch) {
    this.cfg = cfg;
    this.fetchImpl = fetchImpl;
  }

  private headers(extra: HeadersInit = {}): Headers {
    const token = Buffer.from(`${this.cfg.user}:${this.cfg.password}`).toString('base64');
    const headers = new Headers(extra);
    headers.set('authorization', `Basic ${token}`);
    return headers;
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

  /** The full name of the job an address names, `folder/job`, as `register` was given it; null when it names none. */
  nameOf(absoluteUrl: string): string | null {
    const segments = new URL(absoluteUrl).pathname.split('/').filter(Boolean);
    const names: string[] = [];
    for (let i = 0; i + 1 < segments.length; i++) {
      if (segments[i] === 'job') {
        names.push(decodeURIComponent(segments[i + 1] ?? ''));
        i++;
      }
    }
    return names.length ? names.join('/') : null;
  }

  /** Where a job lives under the Jenkins root. */
  jobPath(job: string): string {
    return (
      this.paths.get(job) ??
      job
        .split('/')
        .map((p) => `/job/${encodeURIComponent(p)}`)
        .join('')
    );
  }

  /** A GET of `path` under the Jenkins root; anything but success or 404 is an `UpstreamError`. */
  async fetch(path: string, headers: HeadersInit = {}): Promise<Response> {
    const res = await request(
      'Jenkins',
      `${this.base()}${path}`,
      { headers: this.headers(headers), method: 'GET' },
      this.fetchImpl,
    );
    if (!res.ok && res.status !== 404) throw new UpstreamError(`Jenkins answered HTTP ${String(res.status)}`);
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
  async consoleHtml(
    job: string,
    number: number,
    start: number,
    annotator: string | null,
  ): Promise<{ html: string; next: number; more: boolean; annotator: string | null } | null> {
    const res = await this.fetch(
      `${this.jobPath(job)}/${String(number)}/logText/progressiveHtml?start=${String(start)}`,
      annotator ? { 'X-ConsoleAnnotator': annotator } : {},
    );
    if (res.status === 404) return null;
    const html = await res.text();
    return {
      html,
      next: Number(res.headers.get('x-text-size') ?? start),
      more: res.headers.get('x-more-data') === 'true',
      annotator: res.headers.get('x-consoleannotator'),
    };
  }
}
