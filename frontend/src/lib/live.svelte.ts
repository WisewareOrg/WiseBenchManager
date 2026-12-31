/** What every open page takes from Souschef's event stream, and whether that stream is still heard. */
import { getContext, setContext } from 'svelte';
import { getGetProjectsUrl, type Status } from './boundary';

const KEY = Symbol('live');
/** The server sends something at least every 5 s; this long without any message counts as no answer. */
const SILENT_MS = 15000;
/** How long the page waits before it opens a stream that was refused again. */
const RETRY_MS = 5000;

/** The page's copy of the server's status and the event stream that keeps it current. */
export class Live {
  status: Status | null = $state(null);
  /** When the last message of any kind arrived. */
  heard: number = $state(Date.now());

  /** False while the stream is down. */
  private connected: boolean = $state(true);
  /** Wall clock, ticked once a second. */
  private now: number = $state(Date.now());

  /** Souschef does not answer: what is shown may be out of date. */
  get lost(): boolean {
    return !this.connected || this.now - this.heard > SILENT_MS;
  }

  /** A number that changes when the past has: a page of the past that asks for it in an effect is run again. */
  history(): number | undefined {
    return this.status?.history;
  }

  /** Starts to listen, for as long as the page is open. */
  listen(): void {
    setInterval(() => {
      this.now = Date.now();
    }, 1000);
    this.open();
  }

  private open(): void {
    const source = new EventSource('/api/live?t=status');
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
      if (topic === 'status') this.status = payload as Status;
    };
  }

  /** The server refused the stream: without a session the page makes way for the sign-in, otherwise it asks again. */
  private async refused(): Promise<void> {
    const answer = await fetch(getGetProjectsUrl(), { method: 'HEAD' }).catch(() => null);
    if (answer?.status === 401) {
      location.reload();
    } else {
      setTimeout(() => {
        this.open();
      }, RETRY_MS);
    }
  }
}

/** Makes the page's copy available to every component below the layout. */
export const provideLive = (): Live => setContext(KEY, new Live());
/** The page's copy, as the layout made it available. */
export const getLive = (): Live => getContext(KEY);
