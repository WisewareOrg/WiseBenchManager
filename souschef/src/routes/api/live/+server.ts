import { getHub } from '$lib/server';

/** The page treats 15 s without a message as a lost connection, so something is sent at least every 5 s. */
const HEARTBEAT_MS = 4000;

/** One event stream carrying the topics asked for in `?t=`: `core`, `caches`, `run:<job>#<n>`. A change is sent once. */
export const GET = ({ url, request }) => {
	const hub = getHub();
	const topics = url.searchParams.getAll('t');
	const encoder = new TextEncoder();
	let cleanup = () => {};
	const stream = new ReadableStream({
		start(controller) {
			const send = (text: string) => {
				try {
					controller.enqueue(encoder.encode(text));
				} catch {
					cleanup();
				}
			};
			const unsubscribe = topics.map((topic) =>
				hub.subscribe(topic, (payload) => send(`data: {"topic":${JSON.stringify(topic)},"payload":${payload}}\n\n`))
			);
			const beat = setInterval(() => send(`data: {"topic":"beat","payload":${Date.now()}}\n\n`), HEARTBEAT_MS);
			cleanup = () => {
				clearInterval(beat);
				unsubscribe.forEach((u) => u());
				cleanup = () => {};
			};
			request.signal.addEventListener('abort', () => cleanup());
		},
		cancel() {
			cleanup();
		}
	});
	return new Response(stream, { headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-cache', 'x-accel-buffering': 'no' } });
};
