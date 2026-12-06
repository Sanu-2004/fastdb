# FastDB

FastDB is a native C17 key-value storage engine with in-memory,
persistent-memory, and LSM modes. All three support binary keys and
values, revisions, conditional atomic batches, per-record TTL, bounded
range and prefix scans, and immutable snapshots.
Native LSM callers can enable a background flush worker through the
[configuration API](docs/CONFIGURATION.md).

## Learn FastDB

- [User guide](docs/USER_GUIDE.md) covers your first database and collection,
  CRUD in Studio and REST, filters, sorting, pagination, aggregation and indexes.
- [Operator guide](docs/OPERATIONS_GUIDE.md) covers modes, configuration,
  schema changes, access, maintenance, recovery and troubleshooting.
- [Engineering guide](docs/ENGINEERING_GUIDE.md) traces requests through
  the native tree, WAL, snapshots, SSTables and crash recovery.

## Build and test

On Linux, install a C17 compiler (GCC or Clang), CMake 3.20 or newer, GNU Make,
and POSIX development headers.

```sh
make test
```

The build produces `build/libfastdb.a`, `build/libfastdb.so`, and
`build/fastdb-cli`. An equivalent standalone CMake build is available.

```sh
cmake -S . -B build -DCMAKE_BUILD_TYPE=Debug
cmake --build build --parallel
ctest --test-dir build --output-on-failure
```

## CLI quickstart

```sh
printf 'put 6b 76616c7565\nget 6b\nput 6d -\nscan\ndelete 6b\nget 6b\n' | build/fastdb-cli
```

The CLI reads hex keys and values. Use `-` for an empty value. Commands are
limited to 65,535 bytes per line. The default database discards its records
on process exit.

```sh
mkdir lsm-data memory-data
printf 'put 6b 76616c7565\nflush\ncompact\n' | build/fastdb-cli --lsm lsm-data
printf 'get 6b\n' | build/fastdb-cli --lsm lsm-data
printf 'put 6b -\ncheckpoint\n' | build/fastdb-cli --memory-persistent memory-data
printf 'scan\n' | build/fastdb-cli --memory-persistent memory-data
```

Each persistent database holds an exclusive directory lock. Run
`build/fastdb-cli --help` for commands. See [migration](docs/MIGRATION.md)
for the offline exporter for supported legacy logs.

## Docker

```sh
docker build -t fastdb-native .
printf 'put 6b 76616c7565\nflush\ncompact\n' | docker run --rm -i -v fastdb-data:/data fastdb-native
printf 'get 6b\n' | docker run --rm -i -v fastdb-data:/data fastdb-native
```

The image runs the native suite during the build. It includes the CLI,
benchmark, legacy exporter, C headers, and static and shared libraries. The default
command opens LSM storage under `/data` as UID and GID 10001. A named volume
persists data between runs. For another storage mode, override the arguments
with `--memory-persistent /data`, or use `--help` to list commands. Use a
separate volume per database. For a bind mount, give UID 10001 permission to
write its directory. Run the offline exporter with
`--entrypoint /usr/local/bin/fastdb-legacy-export` and separate source and
destination mounts. The Docker `go-test` target builds and tests the
[loopback development server](server/httpapi/README.md).

The [Studio development package](studio/README.md) provides a browser
workspace for server readiness and database discovery.

### Server and Studio image

Build the `server-runtime` target for the Go server and its same-origin
Studio bundle. It runs as UID/GID 10001, stores its registry and databases
in `/data`, and checks `/ready` on the default internal loopback listener.
Set `FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256` using the
[server authentication setup](server/httpapi/README.md#bootstrap-administrator-access).

```sh
docker build --target server-runtime -t fastdb-server-local .
docker volume create fastdb-server-data
docker run --detach --rm --name fastdb-server-local --network none --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --env FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256 \
  --mount type=volume,source=fastdb-server-data,target=/data fastdb-server-local
docker exec fastdb-server-local curl --fail http://127.0.0.1:8080/ready
docker stop --time 20 fastdb-server-local
```

This example keeps the listener inside the container. A non-loopback
listener requires explicit TLS configuration and a matching readiness
probe. Keep the named volume when replacing a container, then open its
durable registrations through the API. Run
`node tests/server_container_smoke.mjs fastdb-server-local` to verify
authentication, Studio assets, shutdown, and persistence in disposable
containers and a temporary volume.

### Local Studio and REST API

```sh
docker compose -f compose.local.yaml up --build --wait
```

FastDB creates local TLS and an administrator key. Follow the
[local Compose quickstart](deploy/LOCAL_COMPOSE.md) to trust the
generated CA, retrieve the key, and access Studio and the REST API on
`https://127.0.0.1:8443`. A named volume persists the databases.

### Docker Compose with operator-provided TLS

Provision the four files described in the [Compose deployment guide](docs/DEPLOYMENT.md)
and point `FASTDB_SECRETS_DIR` at their directory. Run
`docker compose up --build --wait`, then open
`https://127.0.0.1:8443/studio/` with the configured CA trusted by your
browser. Compose publishes only on host loopback, validates its HTTPS
readiness probe, and stores data in a named volume.

## Benchmarks

```sh
make benchmark BUILD_TYPE=Release BENCH_ARGS='--workload mixed --threads 2 --format json'
docker run --rm --network none --entrypoint /usr/local/bin/fastdb-bench \
  fastdb-native --mode lsm --workload negative --format json
```

The native benchmark creates its own temporary database. See
[benchmark commands, metrics and baselines](docs/BENCHMARKS.md).

## C applications

```sh
cmake --install build --prefix "$PWD/build/install"
cmake -S examples/c -B build/example -DCMAKE_PREFIX_PATH="$PWD/build/install"
cmake --build build/example
build/example/fastdb-example-static
build/example/fastdb-example-shared
```

The installed targets are `FastDB::static` and `FastDB::shared`. See
[the native example](examples/c/hello.c),
[ownership and concurrency](docs/CONCURRENCY.md), and
[configuration limits](docs/CONFIGURATION.md).

The SDK's relative library, header and CMake directories can move to a
new prefix together. With the tools present at their configured install
directory, CMake also exposes `FastDB::fastdb-cli`,
`FastDB::fastdb-legacy-export` and `FastDB::fastdb-bench`. A C application
can load the SDK while an absolute tools directory is staged separately.

## Go applications

The [Go package](bindings/go/README.md) links to the native shared library
and exposes binary CRUD, revisions, compare-and-swap, atomic conditional
batches and persistent reopen. The guide covers local builds, the Docker
test target and handle ownership.

The initial [database registration catalog](docs/adr/0013-registry-catalog.md)
persists names, stable IDs and validated settings for the server.

## Project status

The [implementation ledger](PROGRESS.md) records verified milestones and
remaining work on persistent storage, the server and Studio.
[Durability](docs/DURABILITY.md) describes current storage guarantees.
[Third-party licenses](docs/THIRD_PARTY.md) lists the pinned dependency
sources and where to find their notices.
[CI and release candidates](docs/RELEASE_WORKFLOW.md) describes the workflow
matrix and how to recreate the versioned Linux archives.
[Engineering report](docs/ENGINEERING_REPORT.md) summarizes the tested
system and the risks under final review.
`make test-baseline` uses disposable files to reproduce the
[original prototype defects](docs/INITIAL_AUDIT.md).
