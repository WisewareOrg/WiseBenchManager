# Build from the repository root: docker build -f souschef/Dockerfile .
# mise installs the node and go of the root mise file, so the image is built by the versions everything else uses.
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS build
COPY --from=jdxcode/mise:2026.12.20@sha256:9ca62459bad917fc9f84a46fd2fcd75bdc289c68ed64b043688b93eeb8821f72 /usr/local/bin/mise /usr/local/bin/mise
RUN apk add --no-cache bash libstdc++
ENV MISE_TRUSTED_CONFIG_PATHS=/src PATH=/root/.local/share/mise/shims:$PATH
WORKDIR /src
COPY mise.toml mise.lock ./
RUN mise --no-hooks install node go
COPY package.json package-lock.json ./
COPY souschef souschef
RUN sh souschef/generate.sh && npm run build --workspace souschef
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go -C souschef/backend build -o /souschef .

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=build /souschef /usr/local/bin/souschef
COPY --from=build /src/souschef/build /srv/souschef
USER 1000:100
EXPOSE 18090
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
	CMD ["wget", "-q", "-T", "2", "-O", "/dev/null", "http://127.0.0.1:18090/healthz"]
ENTRYPOINT ["/usr/local/bin/souschef", "-listen", ":18090", "-pages", "/srv/souschef"]
