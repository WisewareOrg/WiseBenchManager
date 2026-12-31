/**
 * The browser's copy of what the server holds, kept current by one event stream.
 * Pages read from it, so moving between them needs no request, and a change redraws only what it touches.
 */
import { getContext, setContext } from 'svelte';
import type { BuildView, CacheSnapshot, Snapshot } from './types';

const KEY = Symbol('live');

export class Live {
	core = $state<Snapshot | null>(null);
	caches = $state<CacheSnapshot | null>(null);
	runs = $state<Record<string, BuildView | null>>({});
	/** False while the stream is down; the data shown may then be old. */
	connected = $state(true);
	/** Wall clock, ticked once a second so elapsed times move without any request. */
	now = $state(Date.now());

	private wanted = new Map<string, number>();
	private source: EventSource | null = null;
	private pending = false;

	constructor(initial: Snapshot) {
		this.core = initial;
		this.wanted.set('core', 1);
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
				delete this.runs[topic];
			}
			this.reconnect();
		};
	}

	/** Coalesces several changes in one tick into one connection. */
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
		source.onopen = () => (this.connected = true);
		source.onerror = () => (this.connected = false);
		source.onmessage = (e) => {
			const { topic, payload } = JSON.parse(e.data);
			if (topic === 'core') this.core = payload;
			else if (topic === 'caches') this.caches = payload;
			else this.runs[topic] = payload;
		};
		this.source = source;
	}

	close(): void {
		this.source?.close();
		this.source = null;
	}

	/** Runs for the life of the layout: reconnects when the tab returns, ticks the clock only while it is visible. */
	attach(): () => void {
		const onVisible = () => {
			if (document.hidden) this.close();
			else {
				this.now = Date.now();
				this.open();
			}
		};
		const tick = setInterval(() => {
			if (!document.hidden) this.now = Date.now();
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
