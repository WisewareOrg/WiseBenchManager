#!/bin/sh
# Builds if needed and serves the app on 127.0.0.1:18090.
# Settings are environment variables (see example.env); VIEWS_ENV_FILE names a file of them to load first.
set -eu
cd "$(dirname "$0")"
if [ -n "${VIEWS_ENV_FILE:-}" ]; then
	set -a
	. "$VIEWS_ENV_FILE"
	set +a
fi
[ -d node_modules ] || npm ci
[ -d build ] || npm run build
export HOST="${HOST:-127.0.0.1}" PORT="${PORT:-18090}"
exec node build
