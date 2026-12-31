# Build from the repository root: docker build -f souschef/Dockerfile .
# The node version is the one mise.toml pins.
FROM node:24.24.0-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY souschef/package.json souschef/
RUN npm ci --ignore-scripts --workspace souschef
COPY souschef souschef
RUN npm run build --workspace souschef

FROM node:24.24.0-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f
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
