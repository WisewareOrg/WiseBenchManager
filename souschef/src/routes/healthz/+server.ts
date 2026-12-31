/** Says the app itself is up. It asks neither Jenkins nor bakery, so their state never changes the answer. */
export const GET = (): Response =>
  new Response('ok', { headers: { 'content-type': 'text/plain', 'cache-control': 'no-store' } });
