/**
 * Ending the process when it is told to. The adapter stops listening on a termination signal and then waits for every
 * open connection; the live streams never end by themselves and the polling loop keeps the process alive, so without
 * this the process stays up with nothing listening.
 */

const streams = new Set<() => void>();

/** What the process object offers to this module. */
export interface Terminable {
  once(event: string, listener: () => void): unknown;
  exit(code: number): unknown;
}

/**
 * Registers a live stream so that shutdown can end it.
 * @param end Ends the stream.
 * @returns Forgets the stream; call it when the stream is over.
 */
export function trackStream(end: () => void): () => void {
  streams.add(end);
  return (): void => {
    streams.delete(end);
  };
}

/** Ends every live stream still open. */
export function endStreams(): void {
  for (const end of [...streams]) end();
}

/**
 * Makes the process exit shortly after a termination signal: streams end and the loop stops at once, the process exits
 * when the adapter reports the server closed, and in any case after `graceMs`.
 * @param proc The process.
 * @param stop Ends the streams and the polling loop.
 * @param graceMs The longest the process lingers after the signal.
 */
export function exitWhenTold(proc: Terminable, stop: () => void, graceMs: number): void {
  const end = (): void => {
    stop();
    setTimeout(() => proc.exit(0), graceMs).unref();
  };
  proc.once('SIGTERM', end);
  proc.once('SIGINT', end);
  proc.once('sveltekit:shutdown', () => proc.exit(0));
}
