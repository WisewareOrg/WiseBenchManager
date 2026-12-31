# Build from the repository root: docker build -f souschef/Dockerfile .
# The node version is the one mise.toml pins.
FROM node:24.19.0-alpine@sha256:d32cdf619f63fe0471182d08996dd516c6275bb5fd31ae06e55a570bd9e1ad43 AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY souschef/package.json souschef/
RUN npm ci --ignore-scripts --workspace souschef
COPY souschef souschef
RUN npm run build --workspace souschef

FROM node:24.19.0-alpine@sha256:d32cdf619f63fe0471182d08996dd516c6275bb5fd31ae06e55a570bd9e1ad43
ENV NODE_ENV=production HOST=0.0.0.0 PORT=18090 SOUSCHEF_DATA_DIR=/data
WORKDIR /app
COPY --from=build /app/souschef/package.json ./
COPY --from=build /app/souschef/build ./build
# What the app keeps between restarts. The mounted volume must be writable by 1000:100; the root filesystem can be read-only.
RUN mkdir /data && chown 1000:100 /data
USER 1000:100
VOLUME /data
EXPOSE 18090
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
	CMD ["node", "-e", "fetch(`http://127.0.0.1:${process.env.PORT}/healthz`).then((r) => process.exit(r.ok ? 0 : 1), () => process.exit(1))"]
CMD ["node", "build"]
