#!/bin/sh
# Installs what the pages need and generates the types of both sides from boundary/openapi.yaml.
set -eu
cd "$(dirname "$0")"
npm ci --ignore-scripts --prefix ..
npm run generate
