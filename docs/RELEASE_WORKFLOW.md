# CI and release candidates

The [GitHub Actions workflow](../.github/workflows/native.yml) runs eight
native profiles on Ubuntu amd64. GCC 13 and Clang 18 each run Debug and
Release with both codecs enabled and with both disabled. Every profile
runs the full CTest suite. One profile repeats the recovery, fault and
benchmark smoke suites and reproduces the original baseline defects.
Address, undefined-behavior and leak checks run in a separate build
from ThreadSanitizer. The TSan job disables ASLR for the test process
using `setarch`.

The Docker integration job checks Go formatting, vet, the eight tested
packages with and without the race detector, and cgo pointer rules. It
validates OpenAPI and the installed language examples. Studio runs ESLint,
strict TypeScript checks, its production build, client tests and Playwright
against the real server. The same job builds the runtime and runs the
trusted-TLS Compose restart smoke test.

Every Monday at 03:23 UTC, and on manual workflow dispatch, two additional
jobs run the seeded 1.2-million-step differential model, sustained LSM
stress and the large streaming merge on isolated 512 MiB tmpfs. The
mandatory fault and recovery jobs still use the runner filesystem. The
extended jobs also run two 20,000-round
native seed campaigns under sanitizers and two Go fuzz campaigns targeting
20,000 executions each. The Go fuzz job prints any saved reproducer
from the disposable container when a campaign fails.

## Versioned archives

The packaging job builds and tests two gzip tar archives with the native
build's version and platform in their names. The SDK contains the C headers,
CMake package, static and shared libraries, CLI, benchmark and migration
tools, and C client source. The server archive contains the cgo server,
shared library, production Studio bundle, OpenAPI, and dependency notices.
Both contain `BUILD-INFO` with the source commit and native codec profile.
The default candidates have both optional codecs disabled and use Debian
12's glibc ABI.

Reproduce staging from the source checkout on Linux with Docker:

```sh
out=$(mktemp -d)
docker build --target release-tools -t fastdb-release:local .
docker run --rm --network none --user "$(id -u):$(id -g)" \
  --mount "type=bind,source=$PWD,target=/checkout,readonly" \
  --mount "type=bind,source=$out,target=/artifacts" \
  fastdb-release:local sh -ec '
    bash /checkout/scripts/package-release.sh /checkout /artifacts "$1" "$2"
    python3 /checkout/tests/release_artifacts.py /checkout /artifacts "$1"
  ' sh "$(git rev-parse HEAD)" "$(git show -s --format=%ct HEAD)"
(cd "$out" && sha256sum --check SHA256SUMS)
```

For a C application, extract the SDK and set `CMAKE_PREFIX_PATH` to the
extracted directory. For the server, extract the server archive, put its
`lib` directory on `LD_LIBRARY_PATH`, and run `bin/fastdb-server` with
`-studio-dir` pointing to `share/fastdb/studio` inside the extracted
directory. Use your own secure server configuration and private data
directory as described in the [deployment guide](DEPLOYMENT.md).

Push and pull-request runs stage and verify candidates after the mandatory
jobs pass. Manual and scheduled runs also require the extended suites to
pass. The upload step is limited to an owner-enabled manual run on
`main` after an owner adds the project `LICENSE` and sets
`FASTDB_ARTIFACT_UPLOAD` to `enabled`. That step stores a short-lived
Actions artifact. Publishing a release requires separate authorization and
the final release gates in [PROGRESS.md](../PROGRESS.md#4-release-verification-gates).

## Local Docker bundle

The workstation deployment uses the same native engine, REST server and
Studio in one versioned Docker image. Run these commands to build, test
and save the image locally.

```sh
docker compose -f compose.local.yaml build fastdb
node tests/compose_local_smoke.mjs fastdb-server:0.1.0
docker save -o fastdb-server-0.1.0-linux-x86_64.tar fastdb-server:0.1.0
```

On a machine with Docker, load that image and start it with
`compose.local.yaml` and `--no-build`. The portable bundle includes the
Compose file and [local quickstart](../deploy/LOCAL_COMPOSE.md).
Credentials, TLS keys and data are generated into Docker volumes on
first use.
