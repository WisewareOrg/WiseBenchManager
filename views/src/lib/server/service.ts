/** What the pages ask for: Jenkins and bakery data shaped into view models, cached so polling stays gentle. */
import { analyse, junitCases, type JenkinsBuild, type WorkflowStage } from '../analyse';
import { countOutcomes } from '../parse/pytest';
import type { AgentView, Artifact, BuildRow, BuildView, QueueItem, Source } from '../types';
import { Bakery, type BackendConfig, type BackendUsage, type GcActivityRun, type GcRun, type Instance } from './bakery';
import { Jenkins, jobPath } from './jenkins';
import { cachedSource, pool } from './upstream';

export interface ServiceConfig {
	/** Agents carrying a label with this prefix are board benches. */
	boardLabelPrefix: string;
	/** Where to link a build in Jenkins itself; empty means no link. */
	jenkinsPublicUrl: string;
	historyDepth: number;
}

const BUILD_TREE =
	'number,result,building,timestamp,duration,estimatedDuration,actions[parameters[name,value],causes[shortDescription],lastBuiltRevision[SHA1]]';
const MAX_CACHED = 60;

interface LogBuffer {
	text: string;
	at: number;
	/** The build had finished when this was read, so the text is complete. */
	done: boolean;
	inflight?: Promise<string>;
}

/** A running build's log is fetched whole; reuse it for this long so several pages share one fetch. */
const LIVE_LOG_TTL_MS = 3000;

export interface Overview {
	agents: AgentView[];
	queue: QueueItem[];
	running: BuildView[];
	recent: BuildRow[];
}

export interface CacheView {
	instance: Instance | null;
	projects: Array<{ slug: string; name: string; usage: BackendUsage[] | null; backends: BackendConfig[] | null }>;
	gcActivity: GcActivityRun[] | null;
	gcRuns: GcRun[] | null;
}

export class Service {
	private logs = new Map<string, LogBuffer>();
	private finished = new Map<string, BuildView>();
	private numbersCache = new Map<string, () => Promise<Source<number[]>>>();
	private nodes = cachedSource('Jenkins', 3000, () => this.loadNodes());
	private jobs = cachedSource('Jenkins', 10000, () => this.loadJobs());
	private cache = cachedSource('Bakery', 60000, () => this.loadCaches());

	constructor(
		readonly cfg: ServiceConfig,
		private jenkins: Jenkins,
		private bakery: Bakery | null
	) {}

	jenkinsLink(job: string, number?: number): string | null {
		if (!this.cfg.jenkinsPublicUrl) return null;
		return `${this.cfg.jenkinsPublicUrl.replace(/\/+$/, '')}${jobPath(job)}${number ? `/${number}/` : '/'}`;
	}

	private async loadJobs(): Promise<string[]> {
		type Item = { fullName?: string; name: string; jobs?: Item[] };
		const tree = 'jobs[name,fullName,jobs[name,fullName,jobs[name,fullName]]]';
		const root = await this.jenkins.json<{ jobs: Item[] }>(`/api/json?tree=${tree}`);
		const leaves = (items: Item[]): string[] => items.flatMap((i) => (i.jobs ? leaves(i.jobs) : [i.fullName ?? i.name]));
		return leaves(root?.jobs ?? []);
	}

	jobNames = () => this.jobs();

	private async loadNodes(): Promise<{ agents: AgentView[]; queue: QueueItem[] }> {
		const computers = await this.jenkins.json<{
			computer: Array<{
				displayName: string;
				offline: boolean;
				offlineCauseReason?: string;
				numExecutors: number;
				assignedLabels: Array<{ name: string }>;
				executors: Array<{ currentExecutable: { url?: string; fullDisplayName?: string } | null }>;
			}>;
		}>(
			'/computer/api/json?tree=computer[displayName,offline,offlineCauseReason,numExecutors,assignedLabels[name],executors[currentExecutable[url,fullDisplayName]]]'
		);
		const agents: AgentView[] = (computers?.computer ?? [])
			.filter((c) => c.numExecutors > 0)
			.map((c) => {
				const exec = c.executors.map((e) => e.currentExecutable).find(Boolean) ?? null;
				const m = exec?.url ? /\/((?:job\/[^/]+\/)+)(\d+)\/?$/.exec(new URL(exec.url, 'http://x').pathname) : null;
				const job = m ? m[1].split('/').filter((p, i) => i % 2 === 1).map(decodeURIComponent).join('/') : null;
				return {
					name: c.displayName,
					labels: c.assignedLabels.map((l) => l.name).filter((l) => l !== c.displayName),
					state: c.offline ? 'offline' : exec ? 'busy' : 'idle',
					offlineReason: c.offline ? c.offlineCauseReason || null : null,
					running: job && m ? { job, number: +m[2], display: exec?.fullDisplayName ?? `${job} #${m[2]}` } : null
				};
			});
		const q = await this.jenkins.json<{
			items: Array<{ id: number; why: string | null; inQueueSince: number; stuck: boolean; task: { name: string } }>;
		}>('/queue/api/json?tree=items[id,why,inQueueSince,stuck,task[name]]');
		const queue = (q?.items ?? []).map((i) => ({ id: i.id, job: i.task.name, why: i.why ?? '', since: i.inQueueSince, stuck: i.stuck }));
		return { agents, queue };
	}

	nodeState = () => this.nodes();

	numbers(job: string): Promise<Source<number[]>> {
		let source = this.numbersCache.get(job);
		if (!source) {
			source = cachedSource('Jenkins', 4000, async () => {
				const r = await this.jenkins.json<{ builds: Array<{ number: number }> }>(`${jobPath(job)}/api/json?tree=builds[number]{0,${this.cfg.historyDepth}}`);
				if (!r) throw new Error('job is gone');
				return r.builds.map((b) => b.number);
			});
			this.numbersCache.set(job, source);
		}
		return source();
	}

	private async log(job: string, number: number, building: boolean): Promise<string> {
		const key = `${job}#${number}`;
		const buf = this.logs.get(key);
		if (buf?.done) return buf.text;
		if (buf?.inflight) return buf.inflight;
		if (buf && Date.now() - buf.at < LIVE_LOG_TTL_MS) return buf.text;
		const entry: LogBuffer = buf ?? { text: '', at: 0, done: false };
		entry.inflight = this.jenkins
			.consoleText(job, number)
			.then((text) => {
				entry.text = text ?? '';
				entry.at = Date.now();
				entry.done = !building;
				return entry.text;
			})
			.finally(() => {
				entry.inflight = undefined;
			});
		this.logs.set(key, entry);
		this.evict(this.logs);
		return entry.inflight;
	}

	private evict<T>(map: Map<string, T>) {
		while (map.size > MAX_CACHED) map.delete(map.keys().next().value as string);
	}

	rawLog = async (job: string, number: number): Promise<string | null> => {
		const b = await this.jenkins.json<{ building: boolean }>(`${jobPath(job)}/${number}/api/json?tree=building`);
		return b ? this.log(job, number, b.building) : null;
	};

	async build(job: string, number: number): Promise<BuildView | null> {
		const key = `${job}#${number}`;
		const done = this.finished.get(key);
		if (done) return done;

		const base = jobPath(job);
		const build = await this.jenkins.json<JenkinsBuild>(`${base}/${number}/api/json?tree=${BUILD_TREE}`);
		if (!build) return null;
		const [log, wf, arts, report] = await Promise.all([
			this.log(job, number, build.building),
			this.jenkins.json<{ stages: WorkflowStage[] }>(`${base}/${number}/wfapi/describe`).catch(() => null),
			this.jenkins.json<Array<{ name: string; path: string; size: number }>>(`${base}/${number}/wfapi/artifacts`).catch(() => null),
			build.building ? null : this.jenkins.json<Parameters<typeof junitCases>[0]>(`${base}/${number}/testReport/api/json?tree=suites[cases[className,name,status,duration,errorDetails,errorStackTrace,stdout,stderr]]`).catch(() => null)
		]);
		const artifacts: Artifact[] = (arts ?? []).map((a) => ({ name: a.name, path: a.path, size: a.size ?? null }));
		const { view } = analyse({ job, build, log, stages: wf?.stages ?? null, artifacts, junit: report ? junitCases(report) : null });
		if (!build.building) {
			this.finished.set(key, view);
			this.evict(this.finished);
		}
		return view;
	}

	/** Rows for the history and image pages: every recent build of every job, newest first. */
	rows = cachedSource('Jenkins', 5000, async () => {
		const jobs = await this.jobs();
		if (!jobs.ok) throw new Error(jobs.error);
		const nodes = await this.nodes();
		const agents = (nodes.ok ? nodes.data : nodes.stale?.data)?.agents ?? [];
		const boards = new Set(agents.filter((a) => a.labels.some((l) => l.startsWith(this.cfg.boardLabelPrefix))).map((a) => a.name));
		const refs: Array<[string, number]> = [];
		for (const job of jobs.data) {
			const n = await this.numbers(job);
			const list = n.ok ? n.data : (n.stale?.data ?? []);
			for (const number of list) refs.push([job, number]);
		}
		const views = await pool(refs, 2, ([job, number]) => this.build(job, number));
		return views
			.filter((v): v is BuildView => v !== null)
			.map((v) => toRow(v, boards))
			.sort((a, b) => b.startedAt - a.startedAt);
	});

	async overview(): Promise<{ nodes: Source<{ agents: AgentView[]; queue: QueueItem[] }>; running: BuildView[]; rows: Source<BuildRow[]> }> {
		const [nodes, rows] = await Promise.all([this.nodes(), this.rows()]);
		const live = new Map<string, [string, number]>();
		const candidates = nodes.ok ? nodes.data : nodes.stale?.data;
		for (const a of candidates?.agents ?? []) if (a.running) live.set(`${a.running.job}#${a.running.number}`, [a.running.job, a.running.number]);
		for (const r of (rows.ok ? rows.data : rows.stale?.data) ?? []) if (r.state === 'running') live.set(`${r.job}#${r.number}`, [r.job, r.number]);
		const running = (await pool([...live.values()], 2, ([j, n]) => this.build(j, n))).filter((v): v is BuildView => v !== null);
		return { nodes, running, rows };
	}

	private async loadCaches(): Promise<CacheView> {
		if (!this.bakery) throw new Error('Bakery is not configured');
		const projects = await this.bakery.projects();
		const withData = await Promise.all(
			projects.map(async (p) => ({ ...p, usage: await this.bakery!.usage(p.slug), backends: await this.bakery!.backends(p.slug) }))
		);
		const [gcActivity, gcRuns, instance] = await Promise.all([this.bakery.gcActivity(), this.bakery.gcRuns(), this.bakery.instance()]);
		return { projects: withData, gcActivity, gcRuns, instance };
	}

	caches = () => (this.bakery ? this.cache() : Promise.resolve({ ok: false, error: 'Bakery is not configured', stale: null } as Source<CacheView>));

	/** Only files Jenkins lists as archived for that build are served; any other path is a 404. */
	async download(job: string, number: number, path: string): Promise<Response | null> {
		const build = await this.build(job, number);
		if (!build?.artifacts.some((a) => a.path === path)) return null;
		return this.jenkins.fetch(`${jobPath(job)}/${number}/artifact/${path.split('/').map(encodeURIComponent).join('/')}`);
	}
}

export function toRow(v: BuildView, boardAgents: Set<string>): BuildRow {
	const stageMs: Record<string, number | null> = {};
	const stageState: BuildRow['stageState'] = {};
	let boardState: BuildRow['boardState'] = null;
	const tests = { passed: 0, failed: 0, skipped: 0, planned: 0 };
	let any = false;
	for (const s of v.stages) {
		stageMs[s.name] = s.durationMs;
		stageState[s.name] = s.state;
		if (s.agent && boardAgents.has(s.agent)) boardState = s.state === 'skipped' ? null : s.state;
		for (const step of s.steps) {
			if (!step.pytest) continue;
			any = true;
			const c = countOutcomes(step.pytest);
			tests.passed += c.passed + c.xfailed;
			tests.failed += c.failed + c.error + c.xpassed;
			tests.skipped += c.skipped;
			tests.planned += step.pytest.selected ?? 0;
		}
	}
	return {
		job: v.job, number: v.number, state: v.state, startedAt: v.startedAt, durationMs: v.durationMs,
		machine: v.machine, commit: v.commit, commitMessage: v.commitMessage,
		stageMs, stageState, cache: v.cache,
		tests: any ? tests : null, artifacts: v.artifacts, boardState
	};
}
