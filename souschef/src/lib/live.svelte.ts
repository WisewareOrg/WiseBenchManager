/**
 * The browser's copy of what the server holds, kept current by one event stream.
 * Pages read from it, so moving between them needs no request, and a change redraws only what it touches.
 */
import { getContext, setContext } from 'svelte';
import type { BuildPage, CacheSnapshot, Snapshot, TestPage } from './boundary';

const KEY = Symbol('live');
/** The server sends something at least every 5 s; this long without any message and the page says it is not updating. */
const SILENT_MS = 15000;
/** How long the page waits before it opens a stream that was refused again. */
const RETRY_MS = 5000;

/** One build or test run's key among the runs the pages list. */
function runKey(x: Snapshot['builds'][number] | Snapshot['tests'][number]): string {
  return `${x.job}#${String(x.number)}:${String(x.board)}:${'dir' in x ? x.dir : ''}`;
}

/** The page's copy of the server's data and the event stream that keeps it current. */
export class Live {
  core: Snapshot | null = $state(null);
  caches: CacheSnapshot | null = $state(null);
  pages: Record<string, TestPage | BuildPage | null> = $state({});
  /** False while the stream is down. */
  connected: boolean = $state(true);
  /** When the last message of any kind arrived. */
  heard: number = $state(Date.now());
  /** Wall clock, ticked once a second so elapsed times move without any request; it stops when the data is old. */
  now: number = $state(Date.now());
  /** The one sentence for the live region: a run finishing. */
  announcement: string = $state('');

  /** How many pages ask for each topic. Plain, not reactive: `use` runs inside page effects, which must not re-run. */
  private wanted: Record<string, number> = {};
  private source: EventSource | null = null;
  private pending = false;
  private again: ReturnType<typeof setTimeout> | undefined;

  constructor(initial: Snapshot) {
    this.core = initial;
    this.wanted = { core: 1 };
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
    this.wanted[topic] = (this.wanted[topic] ?? 0) + 1;
    this.reconnect();
    return () => {
      const n = (this.wanted[topic] ?? 1) - 1;
      if (n > 0) this.wanted[topic] = n;
      else {
        Reflect.deleteProperty(this.wanted, topic);
        Reflect.deleteProperty(this.pages, topic);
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
    const query = Object.keys(this.wanted)
      .map((t) => `t=${encodeURIComponent(t)}`)
      .join('&');
    const source = new EventSource(`/api/live?${query}`);
    source.onopen = () => {
      this.connected = true;
      this.heard = Date.now();
    };
    source.onerror = () => {
      this.connected = false;
      // A browser tries again by itself, except after an answer that refuses.
      if (source.readyState === EventSource.CLOSED) void this.refused();
    };
    source.onmessage = (e: MessageEvent<string>) => {
      const { topic, payload } = JSON.parse(e.data) as { topic: string; payload: unknown };
      this.heard = Date.now();
      this.now = Date.now();
      if (topic === 'beat') return;
      if (topic === 'core') this.accept(payload as Snapshot);
      else if (topic === 'caches') this.caches = payload as CacheSnapshot | null;
      else this.pages[topic] = payload as TestPage | BuildPage | null;
    };
    this.source = source;
  }

  /** The server refused the stream: without a session the page makes way for the sign-in, otherwise it asks again. */
  private async refused(): Promise<void> {
    const answer = await fetch('/api/overview', { method: 'HEAD' }).catch(() => null);
    if (answer?.status === 401) {
      location.reload();
    } else {
      this.again = setTimeout(() => {
        this.open();
      }, RETRY_MS);
    }
  }

  /** Takes a new snapshot and says so when something that was running has finished. */
  private accept(next: Snapshot): void {
    const running = [...(this.core?.builds ?? []), ...(this.core?.tests ?? [])]
      .filter((x) => x.state === 'running')
      .map((x) => runKey(x));
    for (const x of [...next.builds, ...next.tests]) {
      if (x.state !== 'running' && running.includes(runKey(x))) {
        this.announcement = `${x.job} #${String(x.number)} ${'dir' in x ? 'tests' : 'build'} finished: ${x.verdict}`;
      }
    }
    this.core = next;
  }

  close(): void {
    clearTimeout(this.again);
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

/** Makes the page's copy available to every component below the layout. */
export const provideLive = (initial: Snapshot): Live => setContext(KEY, new Live(initial));
/** The page's copy, as the layout made it available. */
export const getLive = (): Live => getContext(KEY);
