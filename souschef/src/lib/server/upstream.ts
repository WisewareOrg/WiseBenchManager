/** Shared plumbing for the two read-only upstreams: bounded requests and errors that carry no address or credential. */
/** A failure reaching or reading an upstream, worded so it can be shown to a visitor. */
export class UpstreamError extends Error {}

/** How long one upstream request may take before it is given up. */
export const TIMEOUT_MS = 8000;

/** Maps any fetch failure to a message that names no address and carries no credential. */
export function describeFailure(name: string, e: unknown): string {
  if (e instanceof UpstreamError) return e.message;
  if (e instanceof DOMException && (e.name === 'TimeoutError' || e.name === 'AbortError')) {
    return `${name} did not answer in time`;
  }
  return `${name} is unreachable`;
}

/** Fetches `url`, bounded by `TIMEOUT_MS`; a failure becomes an `UpstreamError` that names no address. */
export async function request(
  name: string,
  url: string,
  init: RequestInit,
  fetchImpl: typeof fetch = fetch,
): Promise<Response> {
  let res: Response;
  try {
    res = await fetchImpl(url, { ...init, signal: AbortSignal.timeout(TIMEOUT_MS) });
  } catch (e) {
    throw new UpstreamError(describeFailure(name, e));
  }
  return res;
}
