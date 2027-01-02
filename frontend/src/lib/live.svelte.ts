/** What the open page takes from Souschef's event stream, and whether that stream is still heard. */
import { getContext, setContext } from 'svelte';
import { getGetProjectsUrl, type Status } from './boundary';

const KEY = Symbol('live');
/** This long without any message counts as no answer. The server sends one every `beat` (backend/internal/web/web.go). */
const SILENT_MS = 15000;
/** How long the page waits before it opens a stream that was refused again. */
const RETRY_MS = 5000;

/** What is taken from the stream beside the status, and who is told of it. */
interface Taken {
  topic: string;
  hear: (payload: unknown) => void;
}

/** The page's copy of the server's status and the event stream that keeps it current. */
export class Live {
  status: Status | null = $state(null);
  /** When the last message of any kind arrived. */
  heard: number = $state(Date.now());

  private taken: Taken | null = $state.raw(null);
  /** Goes up when a stream that was refused is to be opened again. */
  private attempt: number = $state(0);
  /** False while the stream is down. */
  private connected: boolean = $state(true);
  /** Goes up when the stream is there again after it was down. */
  private returns: number = $state(0);
  /** Wall clock, ticked once a second. */
  private now: number = $state(Date.now());
  /** How far the server's clock is ahead of this one, in milliseconds. */
  private ahead: number = $state(0);
  /** The status says it each time, and only another number is a change. */
  private readonly past: number | undefined = $derived(this.status?.history);

  /** Souschef does not answer: what is shown may be out of date. */
  get lost(): boolean {
    return !this.connected || this.now - this.heard > SILENT_MS;
  }

  /** What goes on is not known at present, so nothing that is shown of it may move. */
  get still(): boolean {
    return this.lost || this.status?.jenkins.ok === false;
  }

  /** The time that what is shown is of, by the server's clock: now, or when it was last read. */
  get time(): number {
    return this.status?.jenkins.at ?? (this.lost ? this.heard : this.now) + this.ahead;
  }

  /**
   * What changes when the past has, and when the server is back, since it may not have answered before: a page of the
   * past that asks for it in an effect is run again.
   */
  history(): ReadonlyArray<number | undefined> {
    return [this.past, this.returns];
  }

  private attempts(): number {
    return this.attempt;
  }

  /**
   * Takes a topic from the stream for as long as the component that asks is there. One stream serves the whole page, so
   * only one component of a page may ask. `latest` is undefined until the server has said something of the topic, and
   * null when it knows no such thing.
   */
  take(topic: () => string): { readonly latest: unknown } {
    let latest = $state.raw<unknown>();
    $effect(() => {
      latest = undefined;
      this.taken = {
        topic: topic(),
        hear: (payload) => {
          latest = payload;
        },
      };
      return () => {
        this.taken = null;
      };
    });
    return {
      get latest() {
        return latest;
      },
    };
  }

  /**
   * Asks something of the past for as long as the component that asks is there, and again whenever the past or what the
   * question reads has changed, or the server is back. A question gives null when it fails, and undefined where there is
   * nothing to ask yet. `latest` is undefined until there is an answer, and null only when none was ever given: one that
   * there was stays until there is a newer. It is no answer to a question `about` something else.
   */
  ask<T>(
    question: () => Promise<T | null> | undefined,
    about: () => string = () => '',
  ): { readonly latest: T | null | undefined } {
    let last = $state.raw<{ about: string; answer: T | null }>();
    const subject = $derived(about());
    const latest = $derived(last?.about === subject ? last.answer : undefined);
    $effect(() => {
      void this.history();
      const asked = subject;
      let current = true;
      void question()?.then((answer) => {
        if (current) last = { about: asked, answer: answer ?? latest ?? null };
      });
      return () => {
        current = false;
      };
    });
    return {
      get latest() {
        return latest;
      },
    };
  }

  /** Starts to listen, for as long as the page is open. */
  listen(): void {
    setInterval(() => {
      this.now = Date.now();
    }, 1000);
    $effect(() => {
      void this.attempts();
      const source = this.open(this.taken);
      return () => {
        source.close();
      };
    });
  }

  private open(taken: Taken | null): EventSource {
    const topics = taken ? ['status', taken.topic] : ['status'];
    const source = new EventSource(`/api/live?${topics.map((topic) => `t=${encodeURIComponent(topic)}`).join('&')}`);
    source.onopen = () => {
      if (!this.connected) this.returns += 1;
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
      if (topic === 'beat') this.ahead = (payload as number) - this.heard;
      if (topic === 'status') this.status = payload as Status;
      if (topic === taken?.topic) taken.hear(payload);
    };
    return source;
  }

  /** The server refused the stream: without a session the page makes way for the sign-in, otherwise it asks again. */
  private async refused(): Promise<void> {
    const answer = await fetch(getGetProjectsUrl(), { method: 'HEAD' }).catch(() => null);
    if (answer?.status === 401) {
      location.reload();
    } else {
      setTimeout(() => {
        this.attempt += 1;
      }, RETRY_MS);
    }
  }
}

/** Makes the page's copy available to every component below the layout. */
export const provideLive = (): Live => setContext(KEY, new Live());
/** The page's copy, as the layout made it available. */
export const getLive = (): Live => getContext(KEY);
