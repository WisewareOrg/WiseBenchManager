/** Read-only bakery client. Signs in with the dev login the instance offers, and again when the session lapses. */
import { request, UpstreamError } from './upstream';

/** Where bakery is and which projects to show. */
export interface BakeryConfig {
  url: string;
  org: string;
  /** Empty means every project in the org. */
  projects: string[];
  devLogin: boolean;
}

/** What one backend of a project holds. */
export interface BackendUsage {
  kind: string;
  objects_count: number | null;
  logical_bytes: number | null;
  measured_at: string | null;
  quota_bytes: number | null;
  retention_window: string | null;
}

/** How one backend of a project is set up. */
export interface BackendConfig {
  kind: string;
  enabled: boolean;
  retention_window: string | null;
  quota_bytes: number | null;
  deleting_at: string | null;
}

/** One run as the site-wide listing reports it (site admins only). */
export interface GcRun {
  id: number;
  status: string;
  trigger: string;
  dry_run: boolean;
  started_at: string;
  finished_at: string | null;
  error?: string;
  objects_deleted: number;
  hashserv_rows_deleted: number;
  blobs_deleted: number;
  bytes_reclaimed: number;
}

/** One run as the org's own activity listing reports it. */
export interface GcActivityRun {
  run_id: number;
  started_at: string;
  finished_at: string | null;
  status: string;
  backends: Array<{ project_slug: string; kind: string; objects_deleted: number; bytes_freed: number }>;
}

/** The bakery instance's own settings. */
export interface Instance {
  version: string;
  gc_enabled: boolean;
  gc_interval: string;
  gc_grace_period: string;
  usage_freshness: string;
  storage_driver: string;
}

interface List<T> {
  items: T[];
  next_cursor?: string | null;
}

/** The bakery reads this app makes. */
export class Bakery {
  private cookie: string | null = null;
  private readonly cfg: BakeryConfig;
  private readonly fetchImpl: typeof fetch;

  /** `fetchImpl` is replaced only by tests. */
  constructor(cfg: BakeryConfig, fetchImpl: typeof fetch = fetch) {
    this.cfg = cfg;
    this.fetchImpl = fetchImpl;
  }

  private base(): string {
    return this.cfg.url.replace(/\/+$/, '');
  }

  private async login(): Promise<string> {
    if (!this.cfg.devLogin) throw new UpstreamError('Bakery needs a sign-in this app is not configured for');
    const res = await request('Bakery', `${this.base()}/api/v1/auth/dev-login`, { method: 'POST' }, this.fetchImpl);
    if (!res.ok) throw new UpstreamError(`Bakery refused the sign-in (HTTP ${String(res.status)})`);
    const set = res.headers.getSetCookie().find((c) => c.startsWith('bakery_session='));
    if (!set) throw new UpstreamError('Bakery sent no session');
    const cookie = set.split(';')[0] ?? set;
    this.cookie = cookie;
    return cookie;
  }

  /** Null on 404 and 403: an endpoint this account cannot see is "unavailable", not an outage. */
  async get<T>(path: string): Promise<T | null> {
    for (let attempt = 0; attempt < 2; attempt++) {
      const cookie = this.cookie ?? (await this.login());
      const res = await request('Bakery', `${this.base()}/api/v1${path}`, { headers: { cookie } }, this.fetchImpl);
      if (res.status === 401) {
        this.cookie = null;
        continue;
      }
      if (res.status === 404 || res.status === 403) return null;
      if (!res.ok) throw new UpstreamError(`Bakery answered HTTP ${String(res.status)}`);
      return (await res.json()) as T;
    }
    throw new UpstreamError('Bakery keeps refusing the session');
  }

  /** The projects of the org to show. */
  async projects(): Promise<Array<{ slug: string; name: string }>> {
    const all =
      (await this.get<List<{ slug: string; name: string }>>(`/orgs/${enc(this.cfg.org)}/projects`))?.items ?? [];
    return this.cfg.projects.length ? all.filter((p) => this.cfg.projects.includes(p.slug)) : all;
  }

  /** What each backend of a project holds. */
  async usage(project: string): Promise<BackendUsage[] | null> {
    return (
      (await this.get<List<BackendUsage>>(`/orgs/${enc(this.cfg.org)}/projects/${enc(project)}/usage`))?.items ?? null
    );
  }

  /** How each backend of a project is set up. */
  async backends(project: string): Promise<BackendConfig[] | null> {
    return (
      (await this.get<List<BackendConfig>>(`/orgs/${enc(this.cfg.org)}/projects/${enc(project)}/backends`))?.items ??
      null
    );
  }

  /** The org's recent garbage-collection runs. */
  async gcActivity(): Promise<GcActivityRun[] | null> {
    return (await this.get<List<GcActivityRun>>(`/orgs/${enc(this.cfg.org)}/gc/activity?limit=20`))?.items ?? null;
  }

  /** The site's recent garbage-collection runs (site admins only). */
  async gcRuns(): Promise<GcRun[] | null> {
    return (await this.get<List<GcRun>>('/gc/runs?limit=20'))?.items ?? null;
  }

  /** The instance's settings. */
  async instance(): Promise<Instance | null> {
    return this.get<Instance>('/instance');
  }
}

const enc = encodeURIComponent;
