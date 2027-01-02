/** Answers in which every text that a build, a test or a person could choose holds a script. */
import type { Body, Payload, Souschef } from './souschef';

/** A script in each way in which a text could get out of its place: out of an attribute, and as an element. */
const SCRIPT = `"'><img src onerror=alert(1)>`;

/** What Souschef itself says: its own words, the ways to other servers, and what it calls a run. */
const OWN = new Set([...['state', 'outcome', 'standing', 'kind', 'log'], ...['links', 'jenkins'], ...['run', 'next']]);
/** The pieces of an address that are the same whatever is asked for. */
const FIXED = new Set([
  ...['', 'api', 'projects', 'machines', 'builds', 'tests', 'images', 'of', 'products', 'rebuilt', 'latest'],
  ...['insights', 'runs', 'output', 'dependencies', 'live', 'caches', 'why', 'software', 'warnings', '0', '7'],
]);

/** A text with a script behind it. */
const scripted = (text: string): string => `${text}${SCRIPT}`;

/** A body with a script in each of its texts. */
function throughout(body: unknown): unknown {
  if (typeof body === 'string') return scripted(body);
  if (Array.isArray(body)) return body.map((one) => throughout(one));
  if (typeof body !== 'object' || body === null) return body;
  return Object.fromEntries(Object.entries(body).map(([key, of]) => [key, OWN.has(key) ? of : throughout(of)]));
}

/** An address of what such answers name. */
export const scriptedAt = (address: string): string =>
  address
    .split('/')
    .map((piece) => (FIXED.has(piece) ? piece : encodeURIComponent(scripted(decodeURIComponent(piece)))))
    .join('/');

/** Souschef's server, whose answers and topics get a script in every text. */
export const withScripts = (souschef: Souschef): Souschef =>
  Object.assign(Object.create(souschef) as Souschef, {
    answers: (bodies: Record<string, Body>) => {
      for (const [address, body] of Object.entries(bodies)) {
        souschef.answers({ [scriptedAt(address)]: throughout(body) as Body });
      }
    },
    send: (topic: string, payload: Payload) => {
      const end = topic.lastIndexOf('/');
      const of = topic.startsWith('run:') ? `run:${scripted(topic.slice(4, end))}${topic.slice(end)}` : topic;
      souschef.send(of, throughout(payload) as Payload);
    },
  });
