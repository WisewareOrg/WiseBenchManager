#!/bin/sh
# Builds the app, starts it against the mock Jenkins and bakery, and opens every page in a browser.
# Run `npm ci` at the repository root first. Needs node, go, and a Chromium that playwright-core finds.
set -eu
cd "$(dirname "$0")/.."

out=$(mktemp -d)
mock=""
app=""
cleanup() {
  [ -z "$app" ] || kill "$app" 2>/dev/null || true
  [ -z "$mock" ] || kill "$mock" 2>/dev/null || true
  rm -rf "$out"
}
trap cleanup EXIT

npm run build
go -C backend build -o "$out/" . ./internal/mock/serve

"$out/serve" 127.0.0.1:18191 &
mock=$!
JENKINS_URL=http://127.0.0.1:18191/jenkins JENKINS_USER=reader JENKINS_PASSWORD=secret \
  BAKERY_URL=http://127.0.0.1:18191/bakery BAKERY_ORG=org BAKERY_PROJECTS=orchard \
  "$out/backend" -listen 127.0.0.1:18194 -pages build &
app=$!

# The server answers its first question once it has read Jenkins, so the sweep sees the runs.
tries=0
until curl -sf "http://127.0.0.1:18194/api/now?t=core" >/dev/null; do
  tries=$((tries + 1))
  [ "$tries" -lt 50 ]
  sleep 0.2
done
APP_URL=http://127.0.0.1:18194 MIN_PAGES=15 node scripts/check-pages.mjs
