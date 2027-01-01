/** What keeps other websites, and scripts in what a build wrote, from using somebody's sign-in. */
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { type BrowserContext, expect, type Page, test } from '@playwright/test';
import { fileOf } from '../support/addresses';
import { PAGES, signIn } from './pages';

/** Another website, by the name of its host: that of Souschef, or another one. Both are this computer. */
const HOSTS = { 'under the host name of Souschef': '127.0.0.1', 'under another host name': 'localhost' };

const website = createServer((_, response) => {
  response.writeHead(200, { 'content-type': 'text/html' }).end('<!doctype html><title>Another website</title>');
});
test.beforeAll(() => new Promise<void>((resolve) => void website.listen(0, '127.0.0.1', resolve)));
test.afterAll(() => {
  website.closeAllConnections();
  website.close();
});

const portOf = (): string => String((website.address() as AddressInfo).port);

/** Lists the scripts that run from now on in any page of a browser, by what each says. */
function scriptsIn(context: BrowserContext): string[] {
  const ran: string[] = [];
  context.on('dialog', (dialog) => {
    ran.push(dialog.message());
    void dialog.dismiss();
  });
  return ran;
}

/** What the website that a page is of gets when it asks for some addresses, in each way a browser has for that. */
const taken = (page: Page, addresses: string[]): Promise<string[]> =>
  page.evaluate(async (all) => {
    const got: string[] = [];
    for (const address of all) {
      for (const mode of ['cors', 'no-cors'] as const) {
        const body = await fetch(address, { mode, credentials: 'include' }).then(
          (response) => response.text(),
          () => '',
        );
        if (body !== '') got.push(address);
      }
    }
    return [...new Set(got)];
  }, addresses);

/** What the website that a page is of gets from the stream before it breaks off; empty for nothing. */
const streamed = (page: Page, address: string): Promise<string> =>
  page.evaluate(
    (at) =>
      new Promise<string>((resolve) => {
        const stream = new EventSource(at, { withCredentials: true });
        const ends = (text: string) => (): void => {
          stream.close();
          resolve(text);
        };
        stream.onmessage = ends('a message');
        stream.onerror = ends('');
      }),
    address,
  );

/** Whether the only frame in a page has come to its end: it shows Souschef, or the browser has refused to fill it. */
async function filled(page: Page): Promise<boolean> {
  const refused = page.frames().some((frame) => frame.url().startsWith('chrome-error:'));
  return (
    refused ||
    (await page
      .frameLocator('iframe')
      .getByRole('button', { name: /^(Sign out|Use the)/ })
      .isVisible())
  );
}

for (const [where, host] of Object.entries(HOSTS)) {
  test(`another website ${where} gets no data and no file, and cannot sign the person out`, async ({
    context,
    baseURL,
  }) => {
    const souschef = baseURL ?? '';
    const addresses = ['/api/projects', '/api/runs/market/1/log', fileOf('market', '1', 'notes.txt')].map(
      (path) => souschef + path,
    );
    const stream = `${souschef}/api/live?t=status`;
    const own = await context.newPage();
    await signIn(own);
    await expect.poll(() => taken(own, addresses), 'what Souschef itself gets').toEqual(addresses);
    expect(await streamed(own, stream), 'what Souschef itself gets from the stream').toBe('a message');
    const other = await context.newPage();
    await other.goto(`http://${host}:${portOf()}/`);

    expect(await taken(other, addresses), 'what the other website gets').toEqual([]);
    expect(await streamed(other, stream), 'what the other website gets from the stream').toBe('');
    await other.evaluate(
      (at) => fetch(at, { method: 'POST', mode: 'no-cors', credentials: 'include' }),
      `${souschef}/auth/logout`,
    );
    await other.setContent(`<form method="post" action="${souschef}/auth/logout"><button>Win a prize</button></form>`);
    const answered = other.waitForResponse(`${souschef}/auth/logout`);
    await other.evaluate(() => {
      document.querySelector('form')?.submit();
    });
    await answered;

    await own.goto('/');
    await expect(own.getByRole('button', { name: 'Sign out' }), 'the person is still signed in').toBeVisible();
  });

  for (const { name, at } of PAGES) {
    test(`another website ${where} that hides a page in its own gets nobody signed out by a press: ${name}`, async ({
      context,
      baseURL,
    }) => {
      const own = await context.newPage();
      await signIn(own);
      await own.goto(at);
      const button = await own.getByRole('button', { name: 'Sign out' }).boundingBox();
      if (!button) throw new Error('the page has no place to sign out');
      const other = await context.newPage();
      await other.goto(`http://${host}:${portOf()}/`);
      await other.setContent(
        `<style>body { margin: 0 } iframe { position: fixed; top: 0; left: 0; width: 100vw; height: 100vh; border: 0; opacity: 0 }</style>
        <p>Press here</p><iframe src="${baseURL ?? ''}${at}"></iframe>`,
      );
      await expect.poll(() => filled(other), 'the browser has filled the frame, or refused to').toBe(true);

      await other.mouse.click(button.x + button.width / 2, button.y + button.height / 2);

      await own.goto('/');
      await expect(own.getByRole('button', { name: 'Sign out' }), 'the person is still signed in').toBeVisible();
    });
  }
}

test('no script runs in a log or in a file that is opened at its own address', async ({ context }) => {
  const names = ['report.html', 'report.xhtml', 'report.xml', 'picture.svg', 'notes.txt', 'no-ending'];
  const addresses = ['/api/runs/market/1/log', ...names.map((name) => fileOf('market', '1', name))];
  await signIn(await context.newPage());
  for (const address of addresses) {
    await expect
      .poll(async () => (await context.request.get(address)).text(), `${address} holds a script`)
      .toContain('<script');
  }
  const ran = scriptsIn(context);

  for (const address of addresses) {
    const page = await context.newPage();
    await page.goto('/healthz');
    const opened = Promise.race([page.waitForEvent('download'), page.waitForEvent('load')]);
    await page.evaluate((at) => {
      location.assign(at);
    }, address);
    await opened;
    await page.close();
  }

  expect(ran, 'the scripts that ran').toEqual([]);
});
