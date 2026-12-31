#!/bin/sh
# Builds the pages if needed and serves the app on 127.0.0.1:18090; arguments go to the server (-listen, -pages).
# Settings are environment variables (see example.env); SOUSCHEF_ENV_FILE names a file of them to load first.
set -eu
cd "$(dirname "$0")"
if [ -n "${SOUSCHEF_ENV_FILE:-}" ]; then
  set -a
  # shellcheck source=/dev/null
  . "$SOUSCHEF_ENV_FILE"
  set +a
fi
[ -f src/lib/boundary.ts ] || sh generate.sh
[ -d build ] || npm run build
exec go -C backend run . -pages "$PWD/build" "$@"
