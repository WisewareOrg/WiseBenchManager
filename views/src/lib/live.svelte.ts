/**
 * The browser's copy of what the server holds, kept current by one event stream.
 * Pages read from it, so moving between them needs no request, and a change redraws only what it touches.
 */
import { getContext, setContext } from 'svelte';
import type { BuildPage, CacheSnapshot, Snapshot, TestPage } from './types';

const KEY = Symbol('live');
/** The server sends something at least every 5 s; this long without any message and the page says it is not updating. */
const SILENT_MS = 15000;

export class Live {
	core = $state<Snapshot | null>(null);
	caches = $state<CacheSnapshot | null>(null);
	pages = $state<Record<string, TestPage | BuildPage | null>>({});
	/** False while the stream is down. */
	connected = $state(true);
	/** When the last message of any kind arrived. */
	heard = $state(Date.now());
	/** Wall clock, ticked once a second so elapsed times move without any request; it stops when the data is old. */
	now = $state(Date.now());
	/** The one sentence for the live region: a run finishing. */
	announcement = $state('');

	private wanted = new Map<string, number>();
	private source: EventSource | null = null;
	private pending = false;

	constructor(initial: Snapshot) {
		this.core = initial;
		this.wanted.set('core', 1);
	}

	/** The page has lost its connection or has heard nothing for too long. */
	get lost(): boolean {
		return !this.connected || this.now - this.heard > SILENT_MS;
	}

	/** Jenkins is not answering the service, or this page is not hearing the service: the data shown is old. */
	get old(): boolean {
		return this.lost || (this.core !== null && !this.core.jenkins.ok);
	}

	/** Asks for a topic until the returned function is called. */
	use(topic: string): () => void {
		this.wanted.set(topic, (this.wanted.get(topic) ?? 0) + 1);
		this.reconnect();
		return () => {
			const n = (this.wanted.get(topic) ?? 1) - 1;
			if (n > 0) this.wanted.set(topic, n);
			else {
				this.wanted.delete(topic);
				delete this.pages[topic];
			}
			this.reconnect();
		};
	}

	private reconnect(): void {
		if (this.pending) return;
		this.pending = true;
		queueMicrotask(() => {
			this.pending = false;
			this.open();
		});
	}

	open(): void {
		this.close();
		if (typeof document === 'undefined' || document.hidden) return;
		const query = [...this.wanted.keys()].map((t) => `t=${encodeURIComponent(t)}`).join('&');
		const source = new EventSource(`/api/live?${query}`);
		source.onopen = () => {
			this.connected = true;
			this.heard = Date.now();
		};
		source.onerror = () => (this.connected = false);
		source.onmessage = (e) => {
			const { topic, payload } = JSON.parse(e.data);
			this.heard = Date.now();
			this.now = Date.now();
			if (topic === 'beat') return;
			if (topic === 'core') this.accept(payload as Snapshot);
			else if (topic === 'caches') this.caches = payload;
			else this.pages[topic] = payload;
		};
		this.source = source;
	}

	/** Takes a new snapshot and says so when something that was running has finished. */
	private accept(next: Snapshot): void {
		const running = new Set([...(this.core?.builds ?? []), ...(this.core?.tests ?? [])].filter((x) => x.state === 'running').map((x) => `${x.job}#${x.number}:${x.board}:${'dir' in x ? x.dir : ''}`));
		for (const x of [...next.builds, ...next.tests]) {
			if (x.state !== 'running' && running.has(`${x.job}#${x.number}:${x.board}:${'dir' in x ? x.dir : ''}`)) this.announcement = `${x.job} #${x.number} ${'dir' in x ? 'tests' : 'build'} finished: ${x.verdict}`;
		}
		this.core = next;
	}

	close(): void {
		this.source?.close();
		this.source = null;
	}

	/** Runs for the life of the layout: reconnects when the tab returns; the clock stands still while the data is old. */
	attach(): () => void {
		const onVisible = () => {
			if (document.hidden) this.close();
			else {
				this.now = Date.now();
				this.open();
			}
		};
		const tick = setInterval(() => {
			if (document.hidden) return;
			if (!this.old) this.now = Date.now();
			else if (this.connected) this.now = Date.now();
		}, 1000);
		document.addEventListener('visibilitychange', onVisible);
		this.open();
		return () => {
			clearInterval(tick);
			document.removeEventListener('visibilitychange', onVisible);
			this.close();
		};
	}
}

export const provideLive = (initial: Snapshot): Live => setContext(KEY, new Live(initial));
export const getLive = (): Live => getContext(KEY);
