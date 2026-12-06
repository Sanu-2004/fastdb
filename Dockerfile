ARG DEBIAN_BASE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
ARG GO_BASE=golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34
ARG NODE_BASE=node:24.21.0-bookworm-slim@sha256:d6aa754f16b3197301076f047b5def2f02ea1dbbc2ca920407d46d7ec7f87b20
ARG FASTDB_ENABLE_LZ4=OFF
ARG FASTDB_ENABLE_ZSTD=OFF
FROM ${DEBIAN_BASE} AS build
ARG FASTDB_ENABLE_LZ4
ARG FASTDB_ENABLE_ZSTD
RUN apt-get update \
    && apt-get install -y --no-install-recommends cmake gcc libc6-dev make python3-jsonschema \
    && if [ "${FASTDB_ENABLE_LZ4}" = "ON" ]; then apt-get install -y --no-install-recommends liblz4-dev pkg-config; fi \
    && if [ "${FASTDB_ENABLE_ZSTD}" = "ON" ]; then apt-get install -y --no-install-recommends libzstd-dev; fi \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY CMakeLists.txt ./
COPY cmake/ cmake/
COPY configs/ configs/
COPY cli/ cli/
COPY benchmarks/ benchmarks/
COPY include/ include/
COPY examples/c/ examples/c/
COPY src/core/ src/core/
COPY src/storage/ src/storage/
COPY tests/ tests/
RUN cmake -S . -B /build -DCMAKE_BUILD_TYPE=Release \
        -DFASTDB_ENABLE_LZ4="${FASTDB_ENABLE_LZ4}" \
        -DFASTDB_ENABLE_ZSTD="${FASTDB_ENABLE_ZSTD}" \
        -DCMAKE_INSTALL_PREFIX=/usr/local -DCMAKE_INSTALL_LIBDIR=lib \
    && cmake --build /build --parallel \
    && ctest --test-dir /build --output-on-failure \
    && DESTDIR=/stage cmake --install /build

FROM ${GO_BASE} AS go-toolchain

FROM go-toolchain AS go-deps
ENV GOTOOLCHAIN=local GOMODCACHE=/go/pkg/mod
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify

FROM build AS server-build
COPY --from=go-toolchain /usr/local/go/ /usr/local/go/
COPY --from=go-deps /go/pkg/mod/ /go/pkg/mod/
ENV PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=1 GOMODCACHE=/go/pkg/mod \
    CGO_CFLAGS=-I/stage/usr/local/include CGO_LDFLAGS=-L/stage/usr/local/lib \
    LD_LIBRARY_PATH=/stage/usr/local/lib
COPY go.mod go.sum ./
COPY bindings/go/ bindings/go/
COPY server/registry/ server/registry/
COPY server/namespace/ server/namespace/
COPY server/collections/ server/collections/
COPY server/kv/ server/kv/
COPY server/documents/ server/documents/
COPY server/httpapi/ server/httpapi/
COPY cmd/fastdb-server/ cmd/fastdb-server/
RUN --network=none go build -trimpath -o /usr/local/bin/fastdb-server ./cmd/fastdb-server

FROM server-build AS go-test
RUN --network=none test -z "$(gofmt -l bindings/go/*.go server/*/*.go cmd/*/*.go)" \
    && go vet ./... \
    && go test -count=1 -v ./... \
    && go test -race -count=5 ./... \
    && GOEXPERIMENT=cgocheck2 go test -count=1 ./...

FROM go-test AS api-examples
RUN apt-get update \
    && apt-get install -y --no-install-recommends openjdk-17-jdk-headless nodejs \
    && rm -rf /var/lib/apt/lists/*
COPY examples/ examples/
RUN --network=none test -z "$(gofmt -l examples/go)" \
    && python3 tests/openapi_contract.py server/httpapi/openapi.json \
    && python3 tests/api_examples.py /stage/usr/local

FROM api-examples AS docs-browser
RUN apt-get update \
    && apt-get install -y --no-install-recommends chromium node-ws \
    && rm -rf /var/lib/apt/lists/*
RUN --network=none node tests/docs_browser.mjs

FROM ${NODE_BASE} AS studio-deps
WORKDIR /studio
COPY studio/package.json studio/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund

FROM docs-browser AS studio-browser
WORKDIR /studio
COPY --from=studio-deps /usr/local/bin/node /usr/local/bin/node
COPY --from=studio-deps /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
COPY --from=studio-deps /studio/node_modules node_modules/
COPY studio/ ./
ENV FASTDB_CHROMIUM=/usr/bin/chromium
RUN --network=none node /usr/local/lib/node_modules/npm/bin/npm-cli.js run lint \
    && node /usr/local/lib/node_modules/npm/bin/npm-cli.js test \
    && node /usr/local/lib/node_modules/npm/bin/npm-cli.js run build \
    && node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser

FROM studio-deps AS studio-build
COPY studio/index.html studio/tsconfig.json studio/vite.config.ts ./
COPY studio/src/ src/
RUN --network=none npm run build

FROM server-build AS release-tools
COPY --from=studio-build /studio/dist/ /release/studio/
COPY --from=studio-deps /studio/node_modules/react/LICENSE /release/notices/react/LICENSE
COPY --from=studio-deps /studio/node_modules/react-dom/LICENSE /release/notices/react-dom/LICENSE
COPY --from=studio-deps /studio/node_modules/scheduler/LICENSE /release/notices/scheduler/LICENSE

FROM ${DEBIAN_BASE} AS runtime-files
ARG FASTDB_ENABLE_LZ4
ARG FASTDB_ENABLE_ZSTD
RUN set -eu; set --; \
    if [ "${FASTDB_ENABLE_LZ4}" = "ON" ]; then set -- "$@" liblz4-1; fi; \
    if [ "${FASTDB_ENABLE_ZSTD}" = "ON" ]; then set -- "$@" libzstd1; fi; \
    if [ "$#" -gt 0 ]; then \
        apt-get update && apt-get install -y --no-install-recommends "$@" \
        && rm -rf /var/lib/apt/lists/*; \
    fi
RUN groupadd --gid 10001 fastdb \
    && useradd --uid 10001 --gid 10001 --home-dir /data --no-create-home \
        --no-log-init --shell /usr/sbin/nologin fastdb \
    && install -d -m 0700 -o fastdb -g fastdb /data
COPY --from=build /stage/usr/local/ /usr/local/
RUN ldconfig
WORKDIR /data
VOLUME ["/data"]

FROM runtime-files AS server-runtime
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl openssl \
    && rm -rf /var/lib/apt/lists/* \
    && install -d -m 0700 -o fastdb -g fastdb /var/lib/fastdb-local/credentials /run/fastdb
COPY --from=server-build /usr/local/bin/fastdb-server /usr/local/bin/fastdb-server
COPY --from=studio-build /studio/dist/ /usr/local/share/fastdb/studio/
COPY --chmod=0555 deploy/local-setup.sh /usr/local/bin/fastdb-local-setup
ENV FASTDB_DATA_ROOT=/data FASTDB_STUDIO_DIR=/usr/local/share/fastdb/studio
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s \
    CMD ["curl", "--fail", "--silent", "--show-error", "--max-time", "2", "http://127.0.0.1:8080/ready"]
ENTRYPOINT ["/usr/local/bin/fastdb-server"]

FROM runtime-files AS runtime
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/fastdb-cli"]
CMD ["--lsm", "/data"]
