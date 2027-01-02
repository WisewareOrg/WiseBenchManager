/** Souschef's server, mocked for the tests of the pages. */
import { randomUUID } from 'node:crypto';
import { writeFile } from 'node:fs/promises';
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { join } from 'node:path';
import {
  test as base,
  type BrowserContext,
  expect,
  type Page,
  type PlaywrightTestArgs,
  type PlaywrightTestOptions,
  type PlaywrightWorkerArgs,
  type PlaywrightWorkerOptions,
  type TestType,
} from '@playwright/test';
import type * as contract from '../../src/lib/boundary';
import { getGetProjectsUrl, type Now, type Run, type Status } from '../../src/lib/boundary';
import { at, status } from './views';

/** When every test takes place. */
const NOW = new Date(at('12:00:00'));

/** What the server sends in place of a page to a browser that is not signed in. */
const SIGN_IN = '<!doctype html><h1>Souschef</h1><button>Sign in</button>';

/** The functions of the contract that ask the server for something. */
type Asking = Extract<(typeof contract)[keyof typeof contract], (...of: never[]) => Promise<{ status: number }>>;
/** What the server answers when all is well, by the contract. */
export type Body = Extract<Awaited<ReturnType<Asking>>, { status: 200 }>['data'];

/** What the server streams, by the contract: a topic, or the time of its beat. */
export type Payload = Now | Run | Status | number | null;

/** The server: it knows no project, answers what a test tells it to, and streams what a test sends. */
export class Souschef {
  private readonly bodies = new Map<string, Body>([[getGetProjectsUrl(), []]]);
  private readonly failures = new Map<string, number | 'no answer'>();
  private readonly held = new Map<string, { body: Promise<Body>; every: boolean }>();
  private readonly topics = new Map<string, Payload>([['status', status()]]);
  private readonly requests: string[] = [];
  private readonly unanswered: string[] = [];
  private readonly streams = new Map<ServerResponse, string>();
  private refusal: number | null = null;
  private down = false;
  private away = 0;

  /** Answers these addresses with these bodies from now on. */
  answers(bodies: Record<string, Body>): void {
    for (const [address, body] of Object.entries(bodies)) {
      this.bodies.set(address, body);
      this.failures.delete(address);
    }
  }

  /** Keeps the next request for one address waiting, until the function it gives is called with the body. */
  holds(address: string): (body: Body) => void {
    return this.hold(address, false);
  }

  /** Keeps every request for one address waiting, until the function it gives is called with the body for all. */
  holdsAll(address: string): (body: Body) => void {
    return this.hold(address, true);
  }

  /** Answers one address with an error status, or not at all, until it is given a body. */
  fails(address: string, how: number | 'no answer'): void {
    this.failures.set(address, how);
  }

  /** Sends a topic to every open stream, and to each that opens later. */
  send(topic: string, payload: Payload): void {
    this.topics.set(topic, payload);
    for (const stream of this.streams.keys()) write(stream, topic, payload);
  }

  /** Breaks every stream off, and each new one, until `resume` is called. */
  drop(): void {
    this.down = true;
    for (const stream of this.streams.keys()) stream.destroy();
  }

  /** Undoes `drop` and `refuse`. */
  resume(): void {
    this.down = false;
    this.refusal = null;
  }

  /** Breaks every stream off, and answers everything with an error status; 401 is a sign-in that ended. */
  refuse(status: number): void {
    this.refusal = status;
    for (const stream of this.streams.keys()) stream.destroy();
  }

  /** Every request so far, as "<method> <address>". */
  asked(): string[] {
    return [...this.requests];
  }

  /** The addresses of the streams that are open. */
  watching(): string[] {
    return [...this.streams.values()];
  }

  /** The requests that the test gave no answer for. */
  missed(): string[] {
    return [...this.unanswered];
  }

  /** How many requests met a server that was dropped or refused. */
  turnedAway(): number {
    return this.away;
  }

  /** Whether the browser is taken for one that is not signed in. */
  signedOut(): boolean {
    return this.refusal === 401;
  }

  /** Answers one request. */
  answer(request: IncomingMessage, response: ServerResponse): void {
    const address = request.url ?? '';
    this.requests.push(`${request.method ?? ''} ${address}`);
    const held = this.held.get(address);
    const failure = this.failures.get(address);
    if (failure === 'no answer') {
      response.destroy();
    } else if (this.refusal !== null) {
      this.away += 1;
      const page = this.signedOut() && request.headers.accept?.includes('text/html');
      response.writeHead(this.refusal, { 'content-type': 'text/html' }).end(page ? SIGN_IN : '');
    } else if (address === '/auth/logout') {
      this.refuse(401);
      response.writeHead(303, { location: '/' }).end();
    } else if (address.startsWith('/api/live?')) {
      this.stream(address, response);
    } else if (held) {
      if (!held.every) this.held.delete(address);
      void held.body.then((body) => {
        json(response, body);
      });
    } else if (failure !== undefined) {
      response.writeHead(failure).end();
    } else if (this.bodies.has(address)) {
      json(response, this.bodies.get(address));
    } else {
      this.unanswered.push(address);
      response.writeHead(404).end();
    }
  }

  private hold(address: string, every: boolean): (body: Body) => void {
    const { promise, resolve } = Promise.withResolvers<Body>();
    this.held.set(address, { body: promise, every });
    return resolve;
  }

  private stream(address: string, response: ServerResponse): void {
    if (this.down) {
      this.away += 1;
      response.destroy();
      return;
    }
    response.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
    this.streams.set(response, address);
    response.on('close', () => this.streams.delete(response));
    const topics = new URLSearchParams(address.slice(address.indexOf('?'))).getAll('t');
    for (const topic of topics) if (this.topics.has(topic)) write(response, topic, this.topics.get(topic));
  }
}

function json(response: ServerResponse, body: unknown): void {
  response.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify(body));
}

function write(stream: ServerResponse, topic: string, payload: unknown): void {
  stream.write(`data: ${JSON.stringify({ topic, payload })}\n\n`);
}

async function listening(server: Server): Promise<string> {
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return `http://127.0.0.1:${String((server.address() as AddressInfo).port)}`;
}

/** Leads what the pages ask of Souschef to the mock, by the browser's own network, so that a stream is a real one. */
async function connect(context: BrowserContext, souschef: Souschef, at: string): Promise<void> {
  const its = /^\/(api|auth|download)\//;
  await context.route(
    ({ pathname }) => souschef.signedOut() || its.test(pathname),
    async (route) => {
      const { pathname, search } = new URL(route.request().url());
      await route.continue({ url: at + pathname + search });
    },
  );
}

/** A page that `vite-plugin-istanbul` measures. */
interface Measured {
  // eslint-disable-next-line @typescript-eslint/naming-convention -- Istanbul's own name
  __coverage__?: object;
  keepCoverage: (coverage: string) => Promise<void>;
}

/** Keeps what each page covered, before it is left and at the end of the test, where the shared checks look for it. */
async function measured(context: BrowserContext, folder: string): Promise<() => Promise<void>> {
  const keep = async (coverage: string): Promise<void> => {
    if (coverage) await writeFile(join(folder, `${randomUUID()}.json`), coverage);
  };
  await context.exposeFunction('keepCoverage', keep);
  await context.addInitScript(() => {
    const at = window as unknown as Measured;
    window.addEventListener(
      'beforeunload',
      () => void at.keepCoverage(at.__coverage__ ? JSON.stringify(at.__coverage__) : ''),
    );
  });
  const read = (page: Page): Promise<string> =>
    page.evaluate(() => {
      const { __coverage__: coverage } = window as unknown as Measured;
      return coverage ? JSON.stringify(coverage) : '';
    });
  return async () => {
    for (const page of context.pages()) await keep(await read(page));
  };
}

interface Fixtures {
  souschef: Souschef;
}

/** Playwright's test, with Souschef's server mocked and the browser's clock standing at `NOW`. */
export const test: TestType<
  PlaywrightTestArgs & PlaywrightTestOptions & Fixtures,
  PlaywrightWorkerArgs & PlaywrightWorkerOptions
> = base.extend<Fixtures>({
  souschef: [
    async ({ context }, use) => {
      const souschef = new Souschef();
      const server = createServer((request, response) => {
        souschef.answer(request, response);
      });
      await connect(context, souschef, await listening(server));
      await context.clock.setFixedTime(NOW);
      const folder = process.env['ISTANBUL_TEMP_DIR'];
      const finish = folder === undefined ? () => Promise.resolve() : await measured(context, folder);

      await use(souschef);

      await finish();
      server.closeAllConnections();
      server.close();
      expect(souschef.missed(), 'the page asked for addresses that the test gives no answer for').toEqual([]);
    },
    { auto: true },
  ],
});

export { expect } from '@playwright/test';
