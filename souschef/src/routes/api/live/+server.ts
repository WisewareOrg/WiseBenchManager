import type { RequestEvent } from '@sveltejs/kit';
import { getHub } from '#lib/server';
import { trackStream } from '#lib/server/shutdown';

/** The page treats 15 s without a message as a lost connection, so something is sent at least every 5 s. */
const HEARTBEAT_MS = 4000;

/** One event stream of the topics asked for in `?t=`: `core`, `caches`, `run:<job>#<n>`. A change is sent once. */
export const GET = ({ url, request }: RequestEvent<Record<string, never>, '/api/live'>): Response => {
  const hub = getHub();
  const topics = url.searchParams.getAll('t');
  const encoder = new TextEncoder();
  let cleanup = (): void => {
    // Nothing is held until the stream has started.
  };
  const stream = new ReadableStream({
    start(controller): void {
      const send = (text: string): void => {
        try {
          controller.enqueue(encoder.encode(text));
        } catch {
          cleanup();
        }
      };
      const unsubscribe = topics.map((topic) =>
        hub.subscribe(topic, (payload) => {
          send(`data: {"topic":${JSON.stringify(topic)},"payload":${payload}}\n\n`);
        }),
      );
      const beat = setInterval(() => {
        send(`data: {"topic":"beat","payload":${String(Date.now())}}\n\n`);
      }, HEARTBEAT_MS);
      const untrack = trackStream(() => {
        cleanup();
        try {
          controller.close();
        } catch {
          // Already closed by the client.
        }
      });
      cleanup = (): void => {
        untrack();
        clearInterval(beat);
        for (const u of unsubscribe) u();
        cleanup = (): void => {
          // Already released.
        };
      };
      request.signal.addEventListener('abort', () => {
        cleanup();
      });
    },
    cancel(): void {
      cleanup();
    },
  });
  return new Response(stream, {
    headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-cache', 'x-accel-buffering': 'no' },
  });
};
