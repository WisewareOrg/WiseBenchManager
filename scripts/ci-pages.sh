#!/bin/sh
# Builds the app, starts it against the mock Jenkins and bakery, and opens every page in a browser.
# Run generate.sh first. Needs node, go, a Chromium that playwright-core finds, and in DB_URL an empty PostgreSQL database.
set -eu
: "${DB_URL:?names the database}"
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

npm run build --prefix frontend
go -C backend build -o "$out/" ./cmd ./internal/mock/serve

"$out/serve" 127.0.0.1:18191 &
mock=$!
JENKINS_URL=http://127.0.0.1:18191/jenkins JENKINS_USER=reader JENKINS_PASSWORD=secret \
  BAKERY_URL=http://127.0.0.1:18191/bakery BAKERY_ORG=org BAKERY_PROJECTS=orchard SOUSCHEF_DEV_LOGIN=1 \
  "$out/cmd" -listen 127.0.0.1:18194 -pages frontend/build &
app=$!

tries=0
until curl -sf "http://127.0.0.1:18194/healthz" >/dev/null; do
  tries=$((tries + 1))
  [ "$tries" -lt 50 ]
  sleep 0.2
done
APP_URL=http://127.0.0.1:18194 MIN_PAGES=15 node frontend/scripts/check-pages.mjs
