# Build from the repository root: docker build -f souschef/Dockerfile .
# The node and go versions are the ones mise.toml pins.
FROM node:24.19.0-alpine@sha256:d32cdf619f63fe0471182d08996dd516c6275bb5fd31ae06e55a570bd9e1ad43 AS pages
WORKDIR /app
COPY package.json package-lock.json ./
COPY souschef/package.json souschef/
RUN npm ci --ignore-scripts --workspace souschef
COPY souschef souschef
RUN npm run build --workspace souschef

FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS server
WORKDIR /src
COPY souschef/backend ./
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -o /souschef .

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=server /souschef /usr/local/bin/souschef
COPY --from=pages /app/souschef/build /srv/souschef
USER 1000:100
EXPOSE 18090
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
	CMD ["wget", "-q", "-T", "2", "-O", "/dev/null", "http://127.0.0.1:18090/healthz"]
ENTRYPOINT ["/usr/local/bin/souschef", "-listen", ":18090", "-pages", "/srv/souschef"]
