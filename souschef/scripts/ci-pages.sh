#!/bin/sh
# Builds the app, starts it against the mock Jenkins and bakery, and opens every page in a browser.
# Run `npm ci` at the repository root first. Needs node, and a Chromium that playwright-core finds.
set -eu
cd "$(dirname "$0")/../.."

mock=""
app=""
data=""
cleanup() {
  [ -z "$app" ] || kill "$app" 2>/dev/null || true
  [ -z "$mock" ] || kill "$mock" 2>/dev/null || true
  [ -z "$data" ] || rm -rf "$data"
}
trap cleanup EXIT

npm run build --workspace souschef
data=$(mktemp -d)
cd souschef

MOCK_PORT=18191 node scripts/mock-upstream.mjs &
mock=$!

JENKINS_URL=http://127.0.0.1:18191/jenkins JENKINS_USER=ci JENKINS_PASSWORD=ci \
  BAKERY_URL=http://127.0.0.1:18191/bakery BAKERY_ORG=org BAKERY_PROJECTS=proj BAKERY_DEV_LOGIN=1 \
  SOUSCHEF_DATA_DIR="$data" HOST=127.0.0.1 PORT=18193 WATCHED_POLL_MS=1000 \
  node build &
app=$!

# The first read of the mock settles within a few seconds; the sweep must see the runs, not an empty app.
node -e '
  const until = Date.now() + 60000;
  (async () => {
    while (Date.now() < until) {
      try {
        const r = await fetch("http://127.0.0.1:18193/api/live?t=core", { signal: AbortSignal.timeout(3000) });
        const text = await r.body.getReader().read().then((x) => new TextDecoder().decode(x.value));
        if (text.includes("\"number\":3")) return;
      } catch {
        // Not up yet.
      }
      await new Promise((r) => setTimeout(r, 1000));
    }
    console.error("the app never showed the mock runs");
    process.exit(1);
  })();
'

APP_URL=http://127.0.0.1:18193 MIN_PAGES=15 node scripts/check-pages.mjs
