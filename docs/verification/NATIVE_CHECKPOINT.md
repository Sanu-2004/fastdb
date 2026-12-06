# Native verification, 2026-11-25

Runs used the Debian Linux x86-64 environment described in
[the initial audit](../INITIAL_AUDIT.md). The checkout was mounted read-only
at `/repo` in `fastdb-local-toolchain:bookworm` and the container used
`--network none --workdir /repo`. Each run started in a fresh container
and wrote its build and fixtures under `/tmp`. All builds used project
warnings as errors. The initial baseline fixture and toolchain evidence
are V001–V002 in the ledger.

## GCC and Clang

```sh
CC=gcc cmake -S /repo -B /tmp/fastdb-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/fastdb-gcc --parallel
ctest --test-dir /tmp/fastdb-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/fastdb-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/fastdb-clang --parallel
ctest --test-dir /tmp/fastdb-clang --output-on-failure
```

Both runs passed 7 of 7 tests with GCC 12.2.0 and Clang 14.0.6
(V003–V004). The corresponding earlier Make wrapper smoke
`make test BUILD_DIR=/tmp/fastdb-gcc` passed during the P1 and filesystem
checkpoints. The native suites include a 65,536-operation red-black tree
model check with xorshift32 seed `0x420e5b19`, 6,000 concurrent CAS
increments, 2,000 paired writes with coherent scan checks, and allocation
failure at each of the three allocation sites in the exercised batch commit.

Filesystem and recovery tests exercise cross-process directory locking,
large sparse offsets, short reads/writes, EINTR, ENOSPC, fsync/rename failures,
exclusive WAL file creation, segment capacity, sequence continuity, complete
batch replay after uncertain sync, torn headers/payloads and checksum rejection.

## Sanitizers

```sh
CC=gcc cmake -S /repo -B /tmp/fastdb-asan -DFASTDB_SANITIZER=address -DCMAKE_BUILD_TYPE=Debug -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/fastdb-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/fastdb-asan --output-on-failure

CC=gcc cmake -S /repo -B /tmp/fastdb-tsan -DFASTDB_SANITIZER=thread -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/fastdb-tsan --parallel
ctest --test-dir /tmp/fastdb-tsan -L concurrency --output-on-failure
```

With `-no-pie`, ASan/UBSan/LSan passed 7 of 7 tests (V005). An earlier
ASan/UBSan/LSan PIE run passed four native tests but the CLI script timed
out at 15 seconds. ThreadSanitizer compiled. Its original concurrency test
exited with `FATAL: ThreadSanitizer: unexpected memory mapping`. A retry
configured with `-DCMAKE_EXE_LINKER_FLAGS=-no-pie` ended with SIGSEGV and
provided no race-check result (V006). The GitHub Actions workflow and
release-scale verification have not yet run.

## Install and export

```sh
cmake -S /repo -B /tmp/fastdb-pkg -DBUILD_TESTING=OFF
cmake --build /tmp/fastdb-pkg --parallel
cmake --install /tmp/fastdb-pkg --prefix /tmp/fastdb-install
cmake -S /repo/examples/c -B /tmp/fastdb-example -DCMAKE_PREFIX_PATH=/tmp/fastdb-install
cmake --build /tmp/fastdb-example --parallel
/tmp/fastdb-example/fastdb-example-static
/tmp/fastdb-example/fastdb-example-shared
```

Installation and both consumers of the installed CMake package passed.
Both consumers printed `hello` (V007).

## Persistence checkpoint

The same read-only Docker setup verified the expanded suite after the
manifest, WAL set, SSTables, Bloom filters, serial flush and internal
recovery were integrated.

```sh
make test BUILD_DIR=/tmp/fastdb-gcc
ctest --test-dir /tmp/fastdb-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/fastdb-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/fastdb-clang --parallel
ctest --test-dir /tmp/fastdb-clang --output-on-failure

CC=gcc cmake -S /repo -B /tmp/fastdb-asan -DFASTDB_SANITIZER=address -DCMAKE_BUILD_TYPE=Debug -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/fastdb-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/fastdb-asan --output-on-failure
```

GCC Debug, Clang Release, and GCC ASan/UBSan/LSan passed 13 of 13 tests
each (V008–V010). Storage fixtures verified the following behavior.

- File-ID reservations survive reopen. Failed catalog publication leaves
  the original WAL recoverable and the orphaned ID is skipped.
- Sealed segment damage or absence fails recovery. Only the active segment
  can repair a torn tail.
- SSTable tests check binary bounds, ordering, oversized blocks, cross-block
  revisions, malformed checksummed offsets, short files and injected I/O.
  A Bloom filter found every one of 2,048 inserted binary keys. A corrupt
  partition fell back to the actual block and exposed a corruption count.
- A failed table rename preserved the tree and recoverable WAL. A failed
  directory sync after manifest rename returned an uncertain outcome and
  retained the WAL. Recovery verified SSTables and synced the catalog before
  reclaiming reserved orphan files. A missing referenced table prevented
  reclamation.
- A child process acknowledged a sync batch, then was killed with SIGKILL
  during the next frame. Reopen replayed the complete acknowledged batch,
  discarded the partial frame, and accepted new writes. This covers one
  process-crash boundary.

```sh
cmake -S /repo -B /tmp/fastdb-pkg
cmake --build /tmp/fastdb-pkg --parallel
ctest --test-dir /tmp/fastdb-pkg -L recovery --output-on-failure
cmake --install /tmp/fastdb-pkg --prefix /tmp/fastdb-install
cmake -S /repo/examples/c -B /tmp/fastdb-example -DCMAKE_PREFIX_PATH=/tmp/fastdb-install
cmake --build /tmp/fastdb-example --parallel
/tmp/fastdb-example/fastdb-example-static
/tmp/fastdb-example/fastdb-example-shared
```

The recovery label passed 5 of 5 tests and both installed consumers again
printed `hello` (V011).

Clang 14 static analysis completed without diagnostics for the new native
core, storage and CLI sources (V012). The first invocation used a malformed
command-line version macro. The corrected analyzer run used a string-valued
built-in for that macro.

```sh
for file in src/core/*.c src/storage/*.c cli/*.c; do
  clang --analyze -Xanalyzer -analyzer-output=text -std=c17 \
    -D_POSIX_C_SOURCE=200809L -D_FILE_OFFSET_BITS=64 \
    -DFASTDB_VERSION_STRING=__FILE__ -Iinclude -Isrc/core "$file"
done
```

## Public persistence and merge checkpoint

The next session verified the unchanged checkpoint first. In the same
Debian container with a read-only repository mount and working directory
`/repo`, `make test BUILD_DIR=/tmp/fastdb-resume` passed 13 of 13 tests
(V013). GCC and Clang each passed 15 of 15 after the initial public LSM
integration (V014–V015). A subsequent build exposed the new disk header
resolving the archived SSTable header. Qualifying the internal include
fixed the build and preserved the separation from the legacy sources.

After adding persistent memory, the exporter and the publication crash
fixtures, all three configurations passed 18 of 18 tests (V016–V018).
The final native run includes streaming merge and output splitting.
GCC Debug, Clang Release, and GCC ASan/UBSan/LSan each passed 19 of 19
tests (V019–V021).

```sh
CC=gcc cmake -S /repo -B /tmp/fastdb-storage-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/fastdb-storage-gcc --parallel
ctest --test-dir /tmp/fastdb-storage-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/fastdb-storage-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/fastdb-storage-clang --parallel
ctest --test-dir /tmp/fastdb-storage-clang --output-on-failure

CC=gcc cmake -S /repo -B /tmp/fastdb-storage-asan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/fastdb-storage-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/fastdb-storage-asan --output-on-failure
```

- Native LSM tests cover locks, multiple WAL segments, revision checks and
  deletes across disk and the active tree, flush, and reopen. Injected
  read errors propagate as I/O failures. A failed WAL sync poisons the
  handle and recovery sees the batch as a unit.
- Persistent-memory tests cover automatic checkpoints before rotation,
  restore plus ordered WAL replay, an empty checkpoint with a nonzero
  revision, a missing referenced checkpoint, and no implicit eviction.
- The public recovery fixture killed a child at nine publication or
  reclamation boundaries in each persistent mode. All 18 cases retained
  the acknowledged batch, preserved tombstone masking, and accepted a
  subsequent mutation with the next revision. The earlier partial-WAL
  kill fixture also ran. These process-kill cases exercise filesystem
  call boundaries and the kernel's retained state.
- The exporter round-trips a canonical single-WAL fixture into a fresh
  database, checks the source bytes, and refuses multi-WAL, table-based,
  malformed, and incomplete input without publishing an output.
- Two-way and three-way merge tests retain key history, tombstones and
  expiration timestamps, deduplicate matching revisions, and reject a
  conflicting revision or read failure. Split outputs keep all versions
  of a key together. Tests exercise exact workspace and fan-in limits,
  an output-count limit, and a group that exceeds hard metadata capacity.

```sh
for file in /repo/src/core/*.c /repo/src/storage/*.c /repo/cli/*.c; do
  clang --analyze -Xanalyzer -analyzer-output=text -std=c17 \
    -D_POSIX_C_SOURCE=200809L -D_FILE_OFFSET_BITS=64 \
    -DFASTDB_VERSION_STRING=__FILE__ -I/repo/include -I/repo/src \
    -I/repo/src/core -I/repo/src/storage "$file"
done

cmake -S /repo -B /tmp/fastdb-native-pkg -DBUILD_TESTING=OFF
cmake --build /tmp/fastdb-native-pkg --parallel
cmake --install /tmp/fastdb-native-pkg --prefix /tmp/fastdb-install
cmake -S /repo/examples/c -B /tmp/fastdb-example -DCMAKE_PREFIX_PATH=/tmp/fastdb-install
cmake --build /tmp/fastdb-example --parallel
/tmp/fastdb-example/fastdb-example-static
/tmp/fastdb-example/fastdb-example-shared
```

The analyzer's first run flagged the null backing pointer for an empty
checkpoint's key bounds. Allocating a minimum one-byte backing removed
that path. The final analyzer completed without diagnostics (V022).
Both installed CMake consumers printed `hello` (V023). The existing local
ThreadSanitizer runtime failure remains open.

## Serial compaction, WAL prefix flush, and the native Docker image

GCC reran the starting 19-test checkpoint in `/tmp/resume` (V024).
After compaction was wired into the native library and CLI, the intermediate
GCC suite passed 21 of 21 tests (V025). GCC Debug, Clang Release, and GCC
ASan/UBSan/LSan each passed 21 of 21 with the compaction failure and process
kill cases (V026–V028). The read-only Debian toolchain container used
`/tmp/fastdb-compact-$profile` for those builds. The final rerun, including the
sealed WAL prefix, used the same profiles in `/tmp/fastdb-final-$profile`
and passed 21 of 21 in each case (V031). The V022 Clang static analysis
command completed on the final sources with no diagnostics (V033).

```sh
# In the Debian toolchain container, with /repo mounted read-only.
export ASAN_OPTIONS=detect_leaks=1
for profile in gcc clang asan; do
  compiler=gcc
  type=Debug
  set --
  if test "$profile" = clang; then compiler=clang; type=Release; fi
  if test "$profile" = asan; then
    set -- -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
  fi
  CC="$compiler" cmake -S /repo -B "/tmp/fastdb-final-$profile" -DCMAKE_BUILD_TYPE="$type" "$@"
  cmake --build "/tmp/fastdb-final-$profile" --parallel
  ctest --test-dir "/tmp/fastdb-final-$profile" --output-on-failure
done
```

The compaction planner and integration tests exercise closed binary key
ranges, a two-input staged closure across multiple destination files,
range selection, auto-cascading, disabled mode and workspace exhaustion.
Recovery checks include active WAL continuity through a compaction catalog
edit and tombstone masking after reopen. Fault injection before manifest
rename and at its final directory sync preserved the inputs. A child process
was killed before nine filesystem call boundaries in each of flush,
checkpoint and compaction. All 27 recoveries retained the acknowledged
batch, including its tombstone, and accepted the next revision. These tests
exercise process failure and the kernel's retained state.

The WAL prefix test rotates after revisions 2 and 4, writes revision 5 into
the newer active segment, and flushes only through revision 2. It checks a
failed rotation retry, refusal of an interior segment cut, successful
publication and an uncertain final directory sync. Both successful and
uncertain publication cases reopen with two newer WALs, keep the catalog
high-water, and accept revision 6. The resulting table contains the frozen
prefix and the replay tree contains the later overwrite and tombstone.

Docker Desktop built `fastdb-native:local` for Linux amd64 and passed 21 of
21 Release tests in the image build (V029 and V032). At runtime the
image used UID and GID 10001 and contained the CLI, legacy exporter, header,
static and shared libraries, and CMake package. These are the POSIX shell
equivalents of the Windows smoke commands, using short-lived containers and
two disposable named volumes.

```sh
docker build --progress=plain -t fastdb-native:local .
set -eu
image=fastdb-native:local
lsm=$(docker volume create)
persistent=$(docker volume create)
trap 'docker volume rm "$lsm" "$persistent"' EXIT
test "$(docker run --rm --network none --entrypoint /usr/bin/id "$image" -u)" = 10001
test "$(docker run --rm --network none --entrypoint /usr/bin/id "$image" -g)" = 10001
docker run --rm --network none --entrypoint /bin/sh "$image" -ec 'test -w /data && test -x /usr/local/bin/fastdb-cli && test -x /usr/local/bin/fastdb-legacy-export && test -f /usr/local/include/fastdb/fastdb.h && test -f /usr/local/lib/libfastdb.a && test -f /usr/local/lib/libfastdb.so && test -f /usr/local/lib/cmake/FastDB/FastDBConfig.cmake'
test "$(printf 'put 6b 76616c7565\nflush\ncompact\n' | docker run --rm -i --network none -v "$lsm:/data" "$image")" = "$(printf 'OK\nOK\nOK')"
test "$(printf 'get 6b\n' | docker run --rm -i --network none -v "$lsm:/data" "$image")" = 'VALUE 1 76616c7565'
test "$(printf 'put 6b 00ff\ncheckpoint\nput 77616c -\n' | docker run --rm -i --network none -v "$persistent:/data" "$image" --memory-persistent /data)" = "$(printf 'OK\nOK\nOK')"
test "$(printf 'get 6b\nget 77616c\n' | docker run --rm -i --network none -v "$persistent:/data" "$image" --memory-persistent /data)" = "$(printf 'VALUE 1 00ff\nVALUE 2 -')"
```

## Background flush worker

V034 reran the starting checkpoint in `/tmp/fastdb-resume` with GCC Debug
and passed 21 of 21. V035 initially failed the memory-mode 512-byte budget
test because every handle carried the worker state. A separate allocation
on enabled LSM handles restored the previous test behavior without changing
the assertions. V036 used the same GCC, Clang and ASan/UBSan/LSan commands
above with `fastdb-bg-$profile` as the build directory. Each profile passed
22 of 22.

`fastdb_background_flush` pauses the worker at SSTable construction while
the foreground checks a frozen revision with CAS, writes a tombstone, and
rotates the newer WAL. It also checks saturation at one frozen tree,
explicit retry after ENOSPC, safe active-tree retention after a failed WAL
rotation, and clean close during output construction. A subprocess case
acknowledges both WAL ranges, kills the process during construction and
reopens with all seven revisions and the tombstone intact.

## Pinned SSTable reads

V037 used the same compiler and sanitizer matrix in `/tmp/fastdb-pin-$profile`.
Each profile passed 23 of 23. The pinned reads paused before opening the
referenced table. Compaction replaced the catalog, but obsolete names
remained available until the read released its view and maintenance resumed.
Both an old value and a masking tombstone were covered. A separate case
verified that a background flush publishes while a reader is pinned and
that subsequent background work waits for the pin to release.

```sh
ctest --test-dir /tmp/fastdb-pin-gcc -L concurrency --repeat until-fail:20 --output-on-failure
CC=gcc cmake -S /repo -B /tmp/fastdb-pin-tsan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=thread
cmake --build /tmp/fastdb-pin-tsan --parallel
ctest --test-dir /tmp/fastdb-pin-tsan -L concurrency --output-on-failure
```

V038 completed 20 repetitions of each of the three concurrency suites.
V039 built the TSan binaries, but the runtime aborted before test code with
`unexpected memory mapping` for every suite. The first invocation of the
matrix and TSan commands used a regular expression that Windows argument
marshalling split. The corrected commands use the CTest label.

V040 rebuilt the native image and reran the volume restart checks above.
The image ran as UID/GID 10001. Release CTest passed 23 of 23. Both LSM and
persistent memory recovered the expected values from fresh containers.

## Compaction output ID reservation

V041 reran the GCC Debug, Clang Release and GCC ASan/UBSan/LSan matrix in
`/tmp/fastdb-reserve-$profile`. All three passed 23 of 23. The manifest
fixture checks refusal of an empty reservation, failure before rename,
uncertainty after rename, the next allocation after reopen and exhaustion
at the unsigned 64-bit boundary. A native compaction with a one-byte soft
output target creates three tables, advances the manifest by one reservation
and one installation, and recovers all three values across reopen.

V042 rebuilt the native image with 23 of 23 tests passing. The same
temporary LSM volume was mounted by separate `docker run --rm -i --network
none` invocations. The first ran `put 6b 6f6c64`, `flush`, `put 6b 6e6577`,
`flush`, and `compact`. The second ran `get 6b` and returned
`VALUE 2 6e6577`. The image ran as UID/GID 10001.

V043 ran the V022 Clang analysis command over the final core, storage and
CLI sources. It exited successfully with no diagnostics.

## Detached manual compaction merge

V044 ran GCC and CTest from the previous checkpoint in `/tmp/resume` and
passed 23 of 23. V045 reran the compiler and sanitizer matrix above with
`/tmp/p36-$profile` as the build directory and passed 23 of 23 per profile.
The new concurrency case stops before the first output-table write,
performs a disk lookup, writes enough to rotate the WAL, and verifies
`FASTDB_BUSY` for competing flush, compaction and close. It resumes the
merge, writes again, and reopens to verify the new WAL data and masking
tombstone.

## Background compaction scheduling

V046 rebuilt the clean `b8b3a71` starting checkpoint with GCC Debug and passed
23 of 23 tests. V047 ran the full GCC Debug, Clang Release, and GCC
ASan/UBSan/LSan matrix in a single disposable
`fastdb-local-toolchain:bookworm` container with the repository bind-mounted
read-only. Each configuration passed 23 of 23 tests. The expanded
`fastdb_background_flush` case waits for the worker's completed sealed
sequence, triggers compaction with an L0 threshold of two, checks one L0 and
one L1 table after the single automatic pass, then reads the same values after
reopen. The existing shutdown fixture checks close during flush output
construction. At V047, direct close during queued/running compaction had not
yet been tested; V050 adds a gated close during an active detached merge.
Queued-before-start cancellation still lacks a dedicated deterministic test.
TSan was not rerun because B004 remains active; this result is not a
race-detector result.

V048 ran `ctest --test-dir /tmp/p36-repeat -L concurrency --repeat
until-fail:20 --output-on-failure` after a GCC Debug build. Each of the three
concurrency-labeled suites passed 20 consecutive repetitions.

V049 reran the full GCC Debug build and CTest after a final guard adjustment
in the new fixture. All 23 tests passed.

## Concurrent L0 publication during background compaction

V050 ran the full native matrix from a disposable Linux container with the
source tree mounted read-only. GCC 12.2 Debug, Clang 14 Release, and GCC
ASan/UBSan/LSan each configured and built with the project CMake files, then
passed all 23 CTest cases. The expanded background fixture gates the worker
after it releases the database mutex, publishes a new L0 table while the
merge is detached, and checks catalog/data after close and reopen. It also
injects output EIO, checks that source tables remain authoritative, retries
maintenance, and verifies recovery after reopen. The test exercises the
close path while an active background merge drains. It does not separately
gate cancellation while a compaction is queued but has not started.

V051 ran
`ctest --test-dir /tmp/p36-repeat -L concurrency --repeat until-fail:20 --output-on-failure`.
All three concurrency-labeled suites passed 20 consecutive repetitions
(60 suite executions total).

V052 ran Clang static analysis over `src/core/*.c`, `src/storage/*.c`, and
`cli/*.c` with `-std=c17`, the POSIX and 64-bit-offset defines, and project
include paths (`include`, `src`, `src/core`, `src/storage`). It exited 0 with
no diagnostics.

V053 built `fastdb-native:local` with
`docker build --progress=plain -t fastdb-native:local .`. The image build's
Release CTest passed 23/23. A temporary named volume was shared by separate
containers: one performed `put 6b 76616c7565`, `flush`, and `compact`; the
next returned `VALUE 1 76616c7565` for `get 6b`. The image ran as UID/GID
10001. The volume was removed after the check. Image ID:
`sha256:5599f0b9eb81ca2d942324a3eebd525b17468954d78c1d2b889fc6b2184ab77c`
(linux/amd64).

These tests establish the exercised interleavings and process-level restart
behavior only. They do not establish TSan, physical power-loss behavior,
quota-aware free-space reservation, or release-scale resource bounds.

## Configurable free-space admission (initial P3.7 slice)

V054 ran `docker build -t fastdb-native:local .` with the legacy Docker
builder. GCC 12.2 configured and compiled the Release image, and all 23 CTest
cases passed. The filesystem fixture exercises an injected `statvfs`
availability value and EIO. The public persistent LSM fixture sets a 1 KiB
`min_free_bytes`, verifies a failed query returns `FASTDB_IO_ERROR` without
advancing the revision, verifies insufficient headroom returns
`FASTDB_LIMIT_EXCEEDED` without a mutation, verifies the write succeeds once
headroom is restored, then verifies flush refusal preserves the value and
flush retry succeeds. The estimate includes frame bytes, rotation segment
header and max manifest image for WAL admission; record-based table estimate
and max manifest image for flush/checkpoint; twice selected input bytes and
max manifest image for compaction.

During development, one Docker build failed under warnings-as-errors because
test fault structs had partial positional initializers after being extended.
The next CTest run exposed an EIO fixture that had not set its failure call
count. Both fixture defects were corrected; the final complete build/test
command above passed. Clang, ASan/UBSan/LSan, TSan, and headroom arithmetic
boundary tests were not run for V054. The query is advisory and does not
reserve blocks or account for all quotas/metadata or concurrent outside
writers.

## Headroom boundary and compaction admission

V055 ran the GCC Debug, Clang Release, and GCC ASan/UBSan/LSan matrix in the
local `fastdb-local-toolchain:bookworm` container, with the repository mounted
read-only at `/repo`; each build and complete CTest passed 23/23. The same
working tree was built into `fastdb-native:local`; its GCC 12.2 Release CTest
also passed 23/23.

The expanded `fastdb_lsm_fault` case verifies that low-space compaction
returns `FASTDB_LIMIT_EXCEEDED` while keeping the published SSTable file count
unchanged, and that compaction succeeds after the injected available space is
restored. It also configures `min_free_bytes=UINT64_MAX` and confirms a write
is rejected without advancing the sequence. The test was first placed before
the initial SSTable flush, where the engine correctly had no compaction work;
the assertion was moved after flush. Source review also found an uninitialized
reservation local when `fdb_wal_frame_size` returned an error; it is now
initialized only from a successful result.

Exact matrix commands (all build directories were inside the disposable
container):

```sh
CC=gcc cmake -S /repo -B /tmp/p37-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-gcc --parallel
ctest --test-dir /tmp/p37-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/p37-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37-clang --parallel
ctest --test-dir /tmp/p37-clang --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37-asan --output-on-failure
```

## Per-database compaction descriptor budget

V056 began from commit `2963f5c`. The source tree was mounted read-only at
`/repo` in `fastdb-local-toolchain:bookworm`; GCC 12.2 Debug, Clang 14
Release, and GCC ASan/UBSan/LSan each built and passed the full 23-test
CTest suite. Build directories were `/tmp/p37fd-gcc`, `/tmp/p37fd-clang`,
and `/tmp/p37fd-asan` respectively. The `fastdb_lsm_fault` regression checks
that persistent-memory `max_open_files` 3 is rejected and 4 accepted, LSM 7
is rejected and 8 accepted, and fan-in is clamped correctly after six
reserved descriptors.

The final source tree was also built with `docker build -t
fastdb-native:local .`. The Dockerfile's GCC 12.2 Release CTest passed 23/23
before the image was installed. The build succeeded; Docker reported a
non-fatal warning that `git.exe` was unavailable for build metadata. The
six-slot reservation is documented in `docs/CONFIGURATION.md`; the option
limits compaction readers per database and is not a process-wide descriptor
limit. TSan remains unavailable as recorded under blocker B004.

## Background compaction error on close

V057 added a deterministic fault-injection case to
`tests/native/background_flush.c`. It creates two L0 tables, blocks the
background merge at output write, injects EIO, then leaves the error
unretried. `fastdb_close` must return `FASTDB_IO_ERROR`; a subsequent open
must read values from the original L0 files. This validates the documented
consuming-close/error-reporting behavior and recovery of authoritative
inputs.

The focused GCC Debug run of `fastdb_background_flush` passed 1/1. The full
GCC 12.2 Debug, Clang 14 Release, and GCC ASan/UBSan/LSan suites passed 23/23
each in the read-only `fastdb-local-toolchain:bookworm` container. The same
working tree built with `docker build -t fastdb-native:local .`; the
Dockerfile's GCC 12.2 Release CTest passed 23/23. Build paths inside the
Linux container were `/tmp/p37-close-error`, `/tmp/p37c-gcc`,
`/tmp/p37c-clang`, and `/tmp/p37c-asan`. No engine code change was needed;
this adds evidence for the existing error and recovery contract. TSan was
not rerun because B004 remains open.

## Concurrent compaction and foreground-flush descriptor budget

V058 added descriptor counting to the gated overlap in
`tests/native/background_flush.c`. The test counts `/proc/self/fd` entries,
excludes the enumeration handle, subtracts the post-open baseline, and adds
the three base descriptors owned by the database (directory, lock and active
WAL). It runs background compaction while publishing a foreground L0 flush
with `max_open_files=10` and asserts the observed per-database high-water
stays within that budget.

The first run used a budget of 8 and measured 10 descriptors. The missing
slots were a replacement WAL during rotation and a temporary manifest during
catalog publication, which can overlap compaction readers/output and the
foreground flush writer. The reservation is now eight descriptors, and LSM
rejects budgets below 10 so a two-reader merge remains possible. The setting
is still a compaction fan-in budget, not a hard cap across every recovery or
open path and not a process-wide cap.

Focused GCC Debug runs of `fastdb_background_flush` and `fastdb_lsm_fault`
passed 1/1 each. GCC 12.2 Debug, Clang 14 Release and GCC ASan/UBSan/LSan
full CTest passed 23/23 each using `/tmp/p37fd2-gcc`, `/tmp/p37fd2-clang`,
and `/tmp/p37fd2-asan` in the read-only toolchain container. The Docker
Release build also passed 23/23. The failed 8-FD assertion was reproduced
before the correction; all post-correction checks passed.

## Frozen-slot backpressure retry

V059 extends `tests/native/background_flush.c`: while the immutable slot is
occupied, the existing gated writer observes `FASTDB_BUSY`; after flush
publication releases the slot, `concurrent_build` successfully writes key
`q` at revision 8, deletes it, and confirms that it remains absent after
close/reopen. The fixture's injected ENOSPC mode additionally exercises the
successful retry route after the failed maintenance attempt. This adds
verification for the admission boundary; it did not require an engine code
change.

Focused command (Linux toolchain image, source mounted read-only at `/repo`):

```sh
CC=gcc cmake -S /repo -B /tmp/p37-queue-retry -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-queue-retry --parallel
ctest --test-dir /tmp/p37-queue-retry -R fastdb_background_flush --output-on-failure
```

Focused result: 1/1 passed. Full GCC Debug (`/tmp/p37q-gcc`), Clang Release
(`/tmp/p37q-clang`), and GCC ASan/UBSan/LSan (`/tmp/p37q-asan`, leak
detection enabled) each passed 23/23. These were run in
`fastdb-local-toolchain:bookworm` with:

```sh
set -e
CC=gcc cmake -S /repo -B /tmp/p37q-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37q-gcc --parallel
ctest --test-dir /tmp/p37q-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p37q-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37q-clang --parallel
ctest --test-dir /tmp/p37q-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p37q-asan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37q-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37q-asan --output-on-failure
```

Finally, `docker build -t fastdb-native:local .` succeeded and the Dockerfile's
GCC 12.2 Release CTest passed 23/23. TSan was not run; see blocker B004 in
`PROGRESS.md`.

## Frozen-slot atomic batch backpressure

V060 extends `tests/native/background_flush.c`. While the immutable slot is
occupied and the active tree is at the flush threshold, a two-mutation batch
(put `q`, put `r`) returns `FASTDB_BUSY`; both keys are checked absent and the
existing stats assertion confirms the prior seven-record/revision-7 view is
unchanged. The fixture retains that same batch handle across `fastdb_flush`,
retries it successfully after the frozen slot is released, verifies revisions
8 and 9, deletes `q`, and checks after reopen that `q` remains absent and `r`
remains at revision 9. Both normal worker publication and the injected ENOSPC
retry path execute this sequence. No engine change was needed; no partial
batch commit was observed.

Focused GCC Debug test: `fastdb_background_flush`, 1/1 passed. Full GCC Debug,
Clang Release, and GCC ASan/UBSan/LSan CMake builds and CTest each passed 23/23
in `fastdb-local-toolchain:bookworm`, using source mounted read-only at `/repo`
and build directories `/tmp/p37b-gcc`, `/tmp/p37b-clang`, `/tmp/p37b-asan`.
The command sequence was:

```sh
set -e
CC=gcc cmake -S /repo -B /tmp/p37b-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37b-gcc --parallel
ctest --test-dir /tmp/p37b-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p37b-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37b-clang --parallel
ctest --test-dir /tmp/p37b-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p37b-asan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37b-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37b-asan --output-on-failure
```

`docker build -t fastdb-native:local .` succeeded. Its GCC 12.2 Release build
and CTest passed 23/23. Docker emitted only the known warning that `git.exe`
was unavailable for build metadata. TSan was not run due to B004.

## Aggregate active/frozen memory accounting assertion

V061 strengthens `tests/native/background_flush.c` during the gated worker flush.
While the immutable and active trees both hold records, it checks exact reported
charged bytes against the handle, active tree, frozen tree, iterator allocation,
and reserved disk workspace. The existing budget assertion also requires total
charged bytes to remain at or below 128 KiB. This is an accounting consistency
check, not a proof of process RSS or an actual max-budget saturation test.

Using `fastdb-local-toolchain:bookworm` with the repository mounted read-only:
GCC Debug configure/build in `/tmp/p37mem-gcc` succeeded; focused
`fastdb_background_flush` passed 1/1 and full CTest passed 23/23. Two initial
compile attempts failed while constructing the internal accounting expression:
one lacked the `disk.h` declaration and the next could not resolve that header's
storage-relative include. The test was simplified to the active/frozen/workspace
components directly observable through its existing headers; the final build
and both test runs passed. Clang, sanitizers, Docker, and TSan were not run on
this V061 source change. TSan remains blocked by B004.

## ThreadSanitizer Docker ASLR workaround (V062)

The default Docker invocation reproduced `FATAL: ThreadSanitizer: unexpected
memory mapping`. `setarch x86_64 -R` was denied with Docker's default seccomp
profile (`Operation not permitted`). Rebuilding/running in a disposable
container with `--security-opt seccomp=unconfined` allowed the process
personality change; with ASLR disabled for the process, the TSan test ran
successfully. No project source or compiler flags were changed to obtain this
result.

Exact command (GCC 12.2, read-only source mount):

```sh
docker run --rm --network none --security-opt seccomp=unconfined \
  -v D:/codex/fastdb:/repo:ro --workdir /repo fastdb-local-toolchain:bookworm \
  sh -lc 'set -e; CC=gcc cmake -S /repo -B /tmp/tsan-p37 -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie; cmake --build /tmp/tsan-p37 --parallel; setarch x86_64 -R ctest --test-dir /tmp/tsan-p37 -L concurrency --output-on-failure'
```

Result: build passed; `fastdb_concurrency`, `fastdb_background_flush`, and
`fastdb_read_view` passed under TSan, 3/3. Initial baseline behavior and the
seccomp restriction were also reproduced. This resolves the local runtime
blocker for this Linux x86-64 Docker setup. It does not constitute a full TSan
run of every non-concurrency test or coverage on other hosts/platforms.

V063 repeated the same three concurrency-labeled CTests 20 times each under
the workaround using `/tmp/tsan-repeat`:

```sh
docker run --rm --network none --security-opt seccomp=unconfined \
  -v D:/codex/fastdb:/repo:ro --workdir /repo fastdb-local-toolchain:bookworm \
  sh -lc 'set -e; CC=gcc cmake -S /repo -B /tmp/tsan-repeat -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie >/dev/null; cmake --build /tmp/tsan-repeat --parallel >/dev/null; setarch x86_64 -R ctest --test-dir /tmp/tsan-repeat -L concurrency --repeat until-fail:20 --output-on-failure'
```

Build passed; all three suites completed 20 repetitions (60/60 suite runs)
with no TSan diagnostics. This is repeatability evidence for the same host and
runtime setup, not cross-platform race-safety proof.

## Live memory saturation and compaction fan-in (V064)

`aggregate_memory_limit` gates the worker with three frozen records and sets
the memory limit to the empty handle's accounted bytes plus four nodes and
one WAL frame. The first active write fits that boundary. A second write and
a two-operation batch return `FASTDB_LIMIT_EXCEEDED` while the active tree is
below its flush threshold. The revision, record count, charged bytes and
visibility stay unchanged on refusal. Publication releases three nodes, the
same batch succeeds, and reopen verifies the committed keys and revisions.

`workspace_limits_fan_in` opens one L0 table overlapping two L1 tables with
`max_working_bytes` one byte below the budget for three inputs and their
selection arrays. The original planner chose three inputs and
`fastdb_compact` returned `FASTDB_LIMIT_EXCEEDED` in
`/tmp/p37-plan-repro`. Charging the index and file ID per input before
planning lets the two-input stages publish and reopen with the new value
and the tombstone intact.

The Linux commands below ran inside `fastdb-local-toolchain:bookworm` with
`--network none` and the D: workspace bind mounted read-only at `/repo`.

```sh
CC=gcc cmake -S /repo -B /tmp/p37-plan-repro -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-plan-repro --target fastdb_compaction --parallel
ctest --test-dir /tmp/p37-plan-repro -R '^fastdb_compaction$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-plan-fixed -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-plan-fixed --parallel
ctest --test-dir /tmp/p37-plan-fixed -R '^fastdb_compaction$' --output-on-failure
ctest --test-dir /tmp/p37-plan-fixed -R '^fastdb_background_flush$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-final-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-final-gcc --parallel
ctest --test-dir /tmp/p37-final-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/p37-final-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37-final-clang --parallel
ctest --test-dir /tmp/p37-final-clang --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-final-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-final-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37-final-asan --output-on-failure
```

The two focused tests passed 1/1 each after the fix. GCC Debug, Clang Release,
and GCC ASan/UBSan with leak detection each passed 23/23. The first combined
focused regex was rejected by the container shell after Windows argument
quoting. The two separate CTest invocations above passed.

Using the disposable container and V062's `--security-opt seccomp=unconfined`
setting, GCC TSan also passed the concurrency label 3/3:

```sh
CC=gcc cmake -S /repo -B /tmp/p37-final-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-final-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p37-final-tsan -L concurrency --output-on-failure
```

`docker build -t fastdb-native:local .` succeeded with GCC Release CTest
23/23. Docker warned that `git.exe` was unavailable for build metadata.

## Persistent memory descriptor minimum (V065)

The fault fixture samples Linux `/proc/self/fd` from filesystem callbacks,
subtracting the pre-open baseline and excluding the enumeration descriptor.
With a 410-byte segment limit, two 181-byte frames fit after the 40-byte
header. The third write rotates the WAL. The fixture observed five
descriptors at rotation, then the original validation accepted a
four-descriptor configuration when the regression expected rejection.
An earlier fixture with 128-byte values rotated on the second write.
Changing to 120-byte values aligned the rotation with the probe reset.

The corrected setting rejects 3 and 4 and accepts 5. The probe checks that
checkpoint, new WAL append and reopen stay within five descriptors, and
that close returns to the pre-open count. Reopen checks both checkpoint
values and the latest WAL write. The fixture covers persistent memory on
Linux and samples the filesystem callback boundaries.

These commands ran in the V064 toolchain container with the source mounted
read-only:

```sh
CC=gcc cmake -S /repo -B /tmp/p37-fd-repro -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-fd-repro --target fastdb_lsm_fault --parallel
ctest --test-dir /tmp/p37-fd-repro -R '^fastdb_lsm_fault$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-fd-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-fd-gcc --parallel
ctest --test-dir /tmp/p37-fd-gcc -R '^fastdb_lsm_fault$' --output-on-failure
ctest --test-dir /tmp/p37-fd-gcc --output-on-failure

CC=clang cmake -S /repo -B /tmp/p37-fd-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37-fd-clang --parallel
ctest --test-dir /tmp/p37-fd-clang --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-fd-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-fd-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37-fd-asan --output-on-failure
```

The focused test passed 1/1 with the fix. GCC Debug, Clang Release and
GCC ASan/UBSan with leak detection passed 23/23 each.
`docker build -t fastdb-native:local .` succeeded and its Release CTest
passed 23/23. GCC TSan passed the concurrency label 3/3 with the V062
container settings:

```sh
CC=gcc cmake -S /repo -B /tmp/p37-fd-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-fd-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p37-fd-tsan -L concurrency --output-on-failure
```

## P3.7 completion: LSM descriptor peaks (V066)

The recovery test reopens a table plus sealed and active WALs with an orphan
temporary SSTable. The filesystem callback samples four database descriptors
with the directory stream open during cleanup. Reads find the table and all
WAL records at their original revisions. Close returns to the FD baseline.

The overlap test seeds an L1 table and two L0 tables so automatic compaction
holds two inputs and one output open. A point read pauses after opening its
table. Foreground puts then rotate the WAL and flush a fresh L0. The probe
samples at least nine and at most ten descriptors. While the read is pinned,
a second flush returns BUSY because reclamation is pending. Close drains the
compaction after the reader is released, and reopen verifies the newest
values. An earlier fixture selected a merge with one input and failed the
overlap lower-bound assertion. The two-input fixture passed both focused
tests 1/1 each.

Commands ran with the V064 Docker toolchain and read-only source mount:

```sh
CC=gcc cmake -S /repo -B /tmp/p37-close -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-close --parallel
ctest --test-dir /tmp/p37-close -R '^fastdb_background_flush$' --output-on-failure
ctest --test-dir /tmp/p37-close -R '^fastdb_lsm_fault$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p37-done-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p37-done-gcc --parallel
ctest --test-dir /tmp/p37-done-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p37-done-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p37-done-clang --parallel
ctest --test-dir /tmp/p37-done-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p37-done-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-done-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p37-done-asan --output-on-failure
```

Each full suite passed 23/23. `docker build -t fastdb-native:local .`
passed its Release tests 23/23. With the V062 TSan setup, the three concurrency
tests passed five repetitions each (15 executions):

```sh
CC=gcc cmake -S /repo -B /tmp/p37-done-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p37-done-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p37-done-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## First P3.8 snapshot checkpoint (V067)

The shared-library integration test captures point-read snapshots in both
memory modes. It checks binary keys and empty values across a subsequent
atomic batch and checkpoint, then reopens to verify current data. In memory
mode it checks capture at the exact memory boundary and refusal one byte
below it, slot exhaustion, write backpressure, release accounting and 512
atomic pair captures alongside a batch writer. LSM capture explicitly
reports `FASTDB_UNSUPPORTED`. The wrapped-allocation test injects failure
at the snapshot handle, each of two copied nodes, and the owned GET result.

The commands ran in the V064 toolchain container with a read-only bind.

```sh
CC=gcc cmake -S /repo -B /tmp/p38-first -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p38-first --parallel
ctest --test-dir /tmp/p38-first -R '^fastdb_snapshot$' --output-on-failure
ctest --test-dir /tmp/p38-first -R '^fastdb_alloc_failure$' --output-on-failure
ctest --test-dir /tmp/p38-first --output-on-failure
CC=clang cmake -S /repo -B /tmp/p38-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p38-clang --parallel
ctest --test-dir /tmp/p38-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p38-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p38-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p38-asan --output-on-failure
```

Both focused tests passed 1/1. Each full suite passed 24/24.
`docker build -t fastdb-native:local .` passed its Release tests 24/24.
With the V062 TSan setup, all four concurrency tests passed five repetitions
each (20 executions).

```sh
CC=gcc cmake -S /repo -B /tmp/p38-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p38-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p38-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## P3.9 TTL and purge checkpoint (V069)

`fastdb_ttl` failed to link against the pre-TTL engine in `/tmp/p39-red`.
The new case passed in `/tmp/p39-green`, but the initial full run failed
`fastdb_memory` because test clock fields increased every handle's size.
Moved the controlled clock to the test binary via linker wrapping and
preserved the existing 512-byte fixture. Also corrected a test symbol
collision with the C library's `clock` and updated the fault fixture to check
the WAL's conservative uncertain result after an append error.

The final suite verifies the exact expiration boundary, no resurrection of
older LSM values, retained snapshot time, batch deadline calculation and
overflow rollback, clock errors, WAL replay and checkpoint preservation.
An injected failure on the second purge append reports one confirmed
deletion. Reopen checks the first deletion and the retained second record
before retrying. The test uses disposable data directories.

```sh
CC=gcc cmake -S /repo -B /tmp/p39-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p39-red --target fastdb_ttl --parallel

CC=gcc cmake -S /repo -B /tmp/p39-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p39-gcc --parallel
ctest --test-dir /tmp/p39-gcc -R '^fastdb_ttl$' --output-on-failure
ctest --test-dir /tmp/p39-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p39-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p39-clang --parallel
ctest --test-dir /tmp/p39-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p39-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p39-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p39-asan --output-on-failure
```

The commands ran inside the V064 toolchain container. The focused TTL
test passed 1/1 and the final full profiles passed 25/25 each. `docker build
-t fastdb-native:local .` succeeded with Release CTest 25/25. The V062
TSan setup ran all four concurrency tests five times each (20 executions).

```sh
CC=gcc cmake -S /repo -B /tmp/p39-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p39-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p39-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## P3.9 completion with opt-in FIFO, LRU and LFU (V070)

The eviction tests were added before implementing the engine API. Building
`fastdb_eviction` in `/tmp/p39-eviction-red` compiled the new fixture and
failed to link the missing `fastdb_options_set_eviction` symbol.

The final cases verify policy order, replacement behavior, persistent-mode
rejection, snapshot retention, live capacity limits, hard staging memory
admission and allocation failure on the second replacement node. All
existing assertions, including the 512-byte default memory fixture, pass.
The commands ran in the V064 Docker toolchain with a read-only source bind.

```sh
CC=gcc cmake -S /repo -B /tmp/p39-eviction-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p39-eviction-red --target fastdb_ttl fastdb_eviction --parallel
CC=gcc cmake -S /repo -B /tmp/p39-eviction-green -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p39-eviction-green --parallel
ctest --test-dir /tmp/p39-eviction-green -R '^fastdb_eviction$' --output-on-failure
ctest --test-dir /tmp/p39-eviction-green -R '^fastdb_alloc_failure$' --output-on-failure
ctest --test-dir /tmp/p39-eviction-green -R '^fastdb_ttl$' --output-on-failure
ctest --test-dir /tmp/p39-eviction-green --output-on-failure
CC=clang cmake -S /repo -B /tmp/p39-eviction-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p39-eviction-clang --parallel
ctest --test-dir /tmp/p39-eviction-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p39-eviction-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p39-eviction-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p39-eviction-asan --output-on-failure
```

Each focused case passed 1/1 and each full profile passed 26/26. The
Docker image rebuilt with `docker build -t fastdb-native:local .` and its
Release suite passed 26/26. GCC TSan with the V062 Docker workaround passed
four concurrency suites five times each.

```sh
CC=gcc cmake -S /repo -B /tmp/p39-eviction-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p39-eviction-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p39-eviction-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## First P3.10 checkpoint with shadowed PUT collection (V071)

The new regression held a pre-update snapshot through compaction, checked
the live tombstone, released the snapshot, and inspected the finished
table. The original engine failed the assertion for three output records.
The revised output contains the newest PUT, the unaffected key and the
tombstone. It retains the highest input sequence of 5. Reopen still
masks the deleted key and reinsertion receives revision 6.

The first implementation build required a designated initializer for the
new internal merge option. The existing merge fixture still checks its
original history-retaining behavior. These commands ran in the V064
toolchain container with the source mounted read-only.

```sh
CC=gcc cmake -S /repo -B /tmp/p310-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p310-red --target fastdb_compaction --parallel
ctest --test-dir /tmp/p310-red -R '^fastdb_compaction$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p310-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p310-gcc --parallel
ctest --test-dir /tmp/p310-gcc -R '^fastdb_compaction$' --output-on-failure
ctest --test-dir /tmp/p310-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p310-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p310-clang --parallel
ctest --test-dir /tmp/p310-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p310-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p310-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p310-asan --output-on-failure
```

The final focus test passed 1/1. Each full profile passed 26/26, as did
the Release tests in `docker build -t fastdb-native:local .`. GCC TSan using
the V062 Docker workaround passed four concurrency suites five times each.

```sh
CC=gcc cmake -S /repo -B /tmp/p310-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p310-tsan --parallel
setarch x86_64 -R ctest --test-dir /tmp/p310-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## P3.10 completion with safe bottom-level DELETE reclamation (V072)

Starting at `8eeaee2`, the test-first GCC Debug compaction run failed
the exact output-count assertion. A full merge containing the older PUT
still kept its eligible DELETE. The final cases verify that the range job
keeps a DELETE while an unselected SSTable can contain the older value,
and that the full merge reclaims the whole key group. A three-DELETE
input leaves the highest revision as the sole output record and allocates
the next revision after reopen. Tests also hold a snapshot before the job
and capture another during detached output. Those snapshots preserve the
original visibility and the latter snapshot keeps the original files
through publication.

The focused `fastdb_compaction`, `fastdb_read_view`, and
`fastdb_public_crash` targets each passed 1/1. The public crash target
exercised 27 process-kill cases across flush, checkpoint, and compaction,
including a compaction with a reclaimable DELETE. This exercises process
termination and restart on the Docker filesystem.

The following full profiles ran in the V064 toolchain container with the
source mounted read-only. GCC Debug, Clang Release and ASan/UBSan with leak
detection each passed 26/26. The native Dockerfile Release build passed
26/26 and produced `fastdb-native:local`. TSan with the V062 Docker
workaround passed four concurrency targets five times each.

```sh
CC=gcc cmake -S /repo -B /tmp/p310-mask-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p310-mask-red --target fastdb_compaction --parallel
ctest --test-dir /tmp/p310-mask-red -R '^fastdb_compaction$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p310-mask-green -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p310-mask-green --parallel
ctest --test-dir /tmp/p310-mask-green -R '^fastdb_compaction$' --output-on-failure
ctest --test-dir /tmp/p310-mask-green -R '^fastdb_read_view$' --output-on-failure
ctest --test-dir /tmp/p310-mask-green -R '^fastdb_public_crash$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p310-mask-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p310-mask-gcc --parallel 6
ctest --test-dir /tmp/p310-mask-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p310-mask-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p310-mask-clang --parallel 6
ctest --test-dir /tmp/p310-mask-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p310-mask-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p310-mask-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p310-mask-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p310-mask-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p310-mask-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p310-mask-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

On the host, `docker build -t fastdb-native:local .` ran the release
suite in the Dockerfile.

## P3.11 multilevel compaction under a fixed engine memory cap (V073)

Starting at `281405e`, `merge_larger_than_memory` wrote 140 distinct
binary keys with 2 KiB values and one overlapping marker key. It flushed
ten runs to L0 and promoted them through L1 into a growing L2 run. An
additional PUT and DELETE built an overlapping L1 run. The fixture checked
the installed catalog, then paused the final L1/L2 merge on an output write
while a separate thread read, overwrote a key, and deleted another.

The selected inputs totalled 300,067 bytes and the final L2 file contained
295,577 bytes. Against a 262,144-byte engine memory limit, the GCC Debug
fixture measured 81,963 charged bytes before merge, 253,327 during merge,
and 253,497 with both foreground mutations staged in the active tree. These
are samples of the engine's reserved and allocated bytes. Process RSS and
release-scale measurement are tracked separately in P8.3. The pre-merge
snapshot retained the old update and deleted value. Live reads reflected
the foreground changes. Reopen validated all keys and the final revision.
`fastdb_public_crash` reran the existing process-kill publication fixtures.

```sh
CC=gcc cmake -S /repo -B /tmp/p311-focus -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p311-focus --parallel 6
ctest --test-dir /tmp/p311-focus -R '^fastdb_read_view$' --timeout 30 -V
CC=gcc cmake -S /repo -B /tmp/p311-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p311-gcc --parallel 6
ctest --test-dir /tmp/p311-gcc -R '^fastdb_read_view$' -V
ctest --test-dir /tmp/p311-gcc -R '^fastdb_compaction$' --output-on-failure
ctest --test-dir /tmp/p311-gcc -R '^fastdb_public_crash$' --output-on-failure
ctest --test-dir /tmp/p311-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p311-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p311-clang --parallel 6
ctest --test-dir /tmp/p311-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p311-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p311-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p311-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p311-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p311-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p311-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The focused cases passed 1/1 each. The full profiles and the host's
`docker build -t fastdb-native:local .` passed 26/26 each. The TSan profile
ran four concurrency targets five times each with the V062 workaround.

## P4.1 optional LSM memtable arena (V074)

Starting at `6d16f88`, the test-first GCC Debug build failed on the
missing `fastdb_options_set_lsm_arena` declaration. The first implementation
passed focused LSM, allocation-fault, internal tree, and snapshot tests.
The first full profiles found that enlarging the common database handle
made an existing 230-byte value fail admission under a 512-byte memory
limit. The corrected design restored the original fixed handle charge and
moved persistent allocation policy and key-byte accounting into disk state.
The 512-byte fixture then passed with its original assertions.

The final LSM cases verify full chunk charges, reuse after overwrites,
charged-memory admission, retained snapshot reads after arena release and
reopen with the arena disabled. Injected allocation failures leave both a
new chunk and a reused chunk's cursor unpublished. The retry fits in the
same chunk and persists the next revision. The worker cases charge active
and frozen chunks together, validate a snapshot through an ENOSPC flush
retry, and recover both trees' WAL records after a SIGKILL during output.
The fixed-cap compaction fixture also passed with 300,067 input bytes and
253,521 charged bytes observed after foreground writes under its
262,144-byte cap.

```sh
CC=gcc cmake -S /repo -B /tmp/p41-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p41-red --target fastdb_lsm fastdb_alloc_failure --parallel 6
CC=gcc cmake -S /repo -B /tmp/p41-compat -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p41-compat --parallel 6
ctest --test-dir /tmp/p41-compat -R '^fastdb_memory$' --output-on-failure
ctest --test-dir /tmp/p41-compat -R '^fastdb_lsm$' --output-on-failure
ctest --test-dir /tmp/p41-compat -R '^fastdb_alloc_failure$' --output-on-failure
ctest --test-dir /tmp/p41-compat -R '^fastdb_background_flush$' --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p41-final-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p41-final-gcc --parallel 6
ctest --test-dir /tmp/p41-final-gcc -R '^fastdb_read_view$' -V
ctest --test-dir /tmp/p41-final-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p41-final-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p41-final-clang --parallel 6
ctest --test-dir /tmp/p41-final-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p41-final-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p41-final-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p41-final-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p41-final-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p41-final-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p41-final-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The corrected focused cases passed 1/1 each. GCC Debug, Clang Release,
ASan/UBSan with leak detection, and `docker build -t fastdb-native:local .`
passed 26/26 each. The V062 TSan workaround ran four concurrency targets
five times each. Arena throughput and release-scale memory remain for
benchmark runs.

## P4.2 bounded LSM block cache (V075)

At `85b18ce`, GCC Debug passed all 26 baseline tests. Adding the public
read-view tests before implementation caused the expected build failure
at `fastdb_options_set_lsm_block_cache` and `fastdb_block_cache_stats`.

After implementation, a filesystem probe counted one data-block read on
a cold GET. A warm GET and a prefix scan completed with data-block reads
disabled. The first failed cold read propagated `FASTDB_IO_ERROR` and
left the cache empty. The SSTable cases verify checksum and row-offset
corruption leave the cache empty, and a cache hit stays valid while a
second iterator reads a different block with a full cache. The unit
fixture verifies LRU ordering and byte accounting, repeated pins, bypass
when all entries are pinned, and allocation failure. Two readers of one
database accounted for 200 hits after its first miss. A second database
stored a different value at the matching key and file offset. The pinned
snapshot retained its historical value through compaction and cold reopen
served the latest value. The bounded compaction test observed 253,601
charged bytes with foreground mutations under its 262,144-byte cap.

```sh
CC=gcc cmake -S /repo -B /tmp/p42-base -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p42-base --parallel 6
ctest --test-dir /tmp/p42-base --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p42-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p42-red --target fastdb_read_view --parallel 6
CC=gcc cmake -S /repo -B /tmp/p42-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p42-gcc --parallel 6
ctest --test-dir /tmp/p42-gcc -R '^fastdb_sstable_reader$' --output-on-failure
ctest --test-dir /tmp/p42-gcc -R '^fastdb_read_view$' -V
ctest --test-dir /tmp/p42-gcc -R '^fastdb_block_cache$' --output-on-failure
ctest --test-dir /tmp/p42-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p42-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p42-clang --parallel 6
ctest --test-dir /tmp/p42-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p42-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p42-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p42-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p42-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p42-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p42-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The focused tests passed 1/1 per target. All final full profiles passed
27/27, including `docker build -t fastdb-native:local .`. Four TSan
concurrency targets passed five runs each with the V062 workaround.
The read probe measures data-block operations within the fixture. Cache
throughput and latency benchmarking remain open.

## P4.3 interval WAL sync checkpoint (V076)

At `7d84d05`, the test-first interval target failed to compile because
the interval durability policy and option setter were missing. The
corrected fixture gates the worker's filesystem sync after the caller
has received its write acknowledgement. It checks the custom 20 ms
interval in LSM and the default 100 ms interval in persistent memory.
An injected worker sync failure causes `FASTDB_COMMIT_UNCERTAIN` on the
next read, write and close. Reopen recovers the written frame on the
test filesystem and confirms the rejected follow-up write is absent.

A long configured interval lets the test stop the worker before its
deadline. Close syncs the pending frame, including a case that injects
failure into the close sync. A three-write fixture forces WAL rotation
before the deadline, observes foreground sync during rotation, confirms
one final sync on close, and checks all three revisions after reopen.
These fault tests exercise observed I/O and recovery behavior on Docker's
filesystem. They do not establish a power-loss window.

```sh
CC=gcc cmake -S /repo -B /tmp/p43-interval-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-interval-red --target fastdb_interval_sync --parallel 6
CC=gcc cmake -S /repo -B /tmp/p43-interval-green -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-interval-green --parallel 6
ctest --test-dir /tmp/p43-interval-green -R '^fastdb_interval_sync$' --repeat until-fail:10 --output-on-failure
ctest --test-dir /tmp/p43-interval-green -R '^fastdb_wal' --output-on-failure
ctest --test-dir /tmp/p43-interval-green -R '^fastdb_lsm_fault$' --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-interval-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-interval-gcc --parallel 6
ctest --test-dir /tmp/p43-interval-gcc -R '^fastdb_interval_sync$' --repeat until-fail:10 --output-on-failure
ctest --test-dir /tmp/p43-interval-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p43-interval-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p43-interval-clang --parallel 6
ctest --test-dir /tmp/p43-interval-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-interval-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p43-interval-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p43-interval-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-interval-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p43-interval-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p43-interval-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The focused interval target passed ten final executions. WAL and WAL set
passed 2/2 and LSM fault passed 1/1. Each full profile passed 28/28,
including the Release tests in `docker build -t fastdb-native:local .`.
The V062 TSan workaround passed five concurrency targets five times each.

## P4.3 bounded group commit (V077)

At `2836a4c`, all 28 GCC Debug baseline tests passed. The new fixture
first exposed a missing test include path, then failed to compile with
the group implementation absent. The initial implementation run reached
the CTest timeout because the gate intercepted startup directory sync.
Arming the gate after recovery isolated the intended WAL sync.

The final group fixture placed a PUT, dependent CAS, and dependent
atomic batch on one WAL in each persistent mode and observed one sync.
While sync was blocked, none of the callers had acknowledged, the engine
mutex still excluded live readers, and the queue rejected another writer.
Separate cases covered byte-cap admission, a no-sync failed condition,
rotation through a group, and recovery after killing the child after both
writers acknowledged. An injected sync failure protected the provisional
suffix, including a condition evaluated after its first provisional write.
The expired-key purge fixture verified that an uncertain deletion does not
increment the confirmed deletion count.

```sh
CC=gcc cmake -S /repo -B /tmp/p43-group-base -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-group-base --parallel 6
ctest --test-dir /tmp/p43-group-base --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-group-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-group-red --target fastdb_group_commit --parallel 6
CC=gcc cmake -S /repo -B /tmp/p43-group-green -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-group-green --parallel 6
ctest --test-dir /tmp/p43-group-green -R '^fastdb_group_commit$' --output-on-failure
ctest --test-dir /tmp/p43-group-green -R '^fastdb_interval_sync$' --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-group-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p43-group-gcc --parallel 6
ctest --test-dir /tmp/p43-group-gcc -R '^fastdb_group_commit$' --repeat until-fail:10 --output-on-failure
ctest --test-dir /tmp/p43-group-gcc -R '^fastdb_ttl$' --output-on-failure
ctest --test-dir /tmp/p43-group-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p43-group-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p43-group-clang --parallel 6
ctest --test-dir /tmp/p43-group-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-group-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p43-group-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p43-group-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p43-group-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p43-group-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p43-group-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The final group target passed ten consecutive executions. TTL passed 1/1.
Each full profile passed 29/29, including `docker build -t
fastdb-native:local .`. All six TSan concurrency targets passed five
executions each with the V062 workaround. The process-kill and injected
sync cases exercise recovery on the test filesystem.

## P4.4 bounded v1 Bloom reads (V078)

The archived `3572974` GCC Debug baseline passed 29/29. With the new
reader fixture added to that archive, it returned `FASTDB_LIMIT_EXCEEDED`
on a table whose four 20-byte Bloom partitions exceeded the 20-byte
aggregate reader cap. The updated reader holds one partition per iterator
in that case. The fixture still checks seeks across block boundaries and
older revisions. It also verifies error propagation and retry on injected
filter-read failure, and rejects a partition larger than the cap.

A checked table with a damaged partition falls back to its records and
reports one corrupt partition. The concurrent case shares the reader
between two iterators and sees the same tombstone and one diagnostic.
The public LSM fixture reopened an existing table under a 20-byte Bloom
cap, checked GET and scan results and the tombstone, compacted into four
bounded v1 outputs, and reopened to verify all values and revision 5 on
the next write. New writes still use the v1 layout and combined caps.

```sh
mkdir /tmp/p44-source
git -c safe.directory=/repo -C /repo archive 3572974 | tar -x -C /tmp/p44-source
CC=gcc cmake -S /tmp/p44-source -B /tmp/p44-archive -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p44-archive --parallel 6
ctest --test-dir /tmp/p44-archive --output-on-failure
cp /repo/tests/native/sstable_reader.c /repo/tests/native/compaction.c /tmp/p44-source/tests/native/
cmake --build /tmp/p44-archive --target fastdb_sstable_reader fastdb_compaction --parallel 6
ctest --test-dir /tmp/p44-archive -R '^fastdb_sstable_reader$' --output-on-failure

CC=gcc cmake -S /repo -B /tmp/p44-final-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p44-final-gcc --parallel 6
ctest --test-dir /tmp/p44-final-gcc -R '^fastdb_sstable_reader$' --repeat until-fail:10 --output-on-failure
ctest --test-dir /tmp/p44-final-gcc -R '^fastdb_compaction$' --output-on-failure
ctest --test-dir /tmp/p44-final-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p44-final-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p44-final-clang --parallel 6
ctest --test-dir /tmp/p44-final-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p44-final-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p44-final-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p44-final-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p44-final-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p44-final-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p44-final-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The final focused reader passed ten executions and the compaction target
passed 1/1. GCC Debug, Clang Release, ASan/UBSan with leak detection, and
the Release suite in `docker build -t fastdb-native:local .` each passed
29/29. Seven concurrency targets passed five TSan executions each using
the V062 Docker workaround. The first Docker launch was rejected because
automatic review had reached its usage limit. A later approved launch
restored Docker verification during the session.

## P4.4 partitioned SSTable v2 (V079)

The Docker GCC Debug baseline at `f1e3b7e` passed 29/29. The test-first
build stopped because `FDBSSTLimits` had no partitioned writer setting.
The final reader test writes repeated revisions across leaves and checks
lower-bound seeks, a second simultaneous cursor, corrupt leaf CRC, a
bad root offset with a new checksum, and Bloom fallback with one
reported corrupt partition. A separate 2,048-row table exceeds 2 MiB
with under 64 KiB of configured reader workspace. The writer test fills
its root directory, rejects another row and finishes a readable file.
The public compaction fixture publishes v1 and v2 inputs, compacts them
together, and reopens with v1 selected for new output.

```sh
cmake -S /repo -B /tmp/p44b-base -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p44b-base --parallel 6
ctest --test-dir /tmp/p44b-base --output-on-failure
cmake -S /repo -B /tmp/p44b-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p44b-red --target fastdb_sstable_reader fastdb_compaction --parallel 6
CC=gcc cmake -S /repo -B /tmp/p44b-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p44b-gcc --parallel 6
ctest --test-dir /tmp/p44b-gcc -R '^fastdb_sstable_reader$' --repeat until-fail:5 --output-on-failure
ctest --test-dir /tmp/p44b-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p44b-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p44b-clang --parallel 6
ctest --test-dir /tmp/p44b-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p44b-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p44b-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p44b-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p44b-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p44b-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p44b-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The focused writer, reader and compaction targets passed in
`/tmp/p44b-focused`. The final reader target passed five focused runs.
All full profiles passed 29/29, including `docker build -t
fastdb-native:local .`. The V062 TSan workaround ran seven targets five
times each. A temporary Docker test image derived from
`fastdb-local-toolchain:bookworm` installed `liblz4-dev` 1.9.4-1 and
`pkg-config` for the next task.

## P4.5 optional LZ4 SSTable blocks (V080)

At `f970678`, the test-first target failed on the missing compression enum.
With LZ4 enabled, the new target checks an encoded repeated payload, a raw
fallback block with deterministic pseudorandom data, decoded cache byte
charges and both cache hits. Checksum corruption and a malformed payload
with a valid checksum return `FASTDB_CORRUPTION`. A decoded length over
the configured cap returns `FASTDB_LIMIT_EXCEEDED`. A codec-disabled build
rejects selecting LZ4 and opening a table that declares it. The public
compaction test mixes plain v1 and compressed v2 inputs and reopens after
selecting plain output again.

```sh
cmake -S /repo -B /tmp/p45-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p45-red --target fastdb_sstable_codec --parallel 6
CC=gcc cmake -S /repo -B /tmp/p45-final-off -DCMAKE_BUILD_TYPE=Debug -DFASTDB_ENABLE_LZ4=OFF
cmake --build /tmp/p45-final-off --parallel 6
ctest --test-dir /tmp/p45-final-off --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p45-final-gcc -DCMAKE_BUILD_TYPE=Debug -DFASTDB_ENABLE_LZ4=ON
cmake --build /tmp/p45-final-gcc --parallel 6
ctest --test-dir /tmp/p45-final-gcc -R '^fastdb_sstable_codec$' --repeat until-fail:5 --output-on-failure
ctest --test-dir /tmp/p45-final-gcc --output-on-failure
cmake --install /tmp/p45-final-gcc --prefix /tmp/p45-install
cmake -S /repo/examples/c -B /tmp/p45-consumer -DCMAKE_PREFIX_PATH=/tmp/p45-install
cmake --build /tmp/p45-consumer --parallel 6
/tmp/p45-consumer/fastdb-example-static
/tmp/p45-consumer/fastdb-example-shared
CC=clang cmake -S /repo -B /tmp/p45-final-clang -DCMAKE_BUILD_TYPE=Release -DFASTDB_ENABLE_LZ4=ON
cmake --build /tmp/p45-final-clang --parallel 6
ctest --test-dir /tmp/p45-final-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p45-final-asan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_ENABLE_LZ4=ON \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p45-final-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p45-final-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p45-final-tsan -DCMAKE_BUILD_TYPE=Debug -DFASTDB_ENABLE_LZ4=ON \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p45-final-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p45-final-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

The CMake profiles ran in `fastdb-local-toolchain:lz4` with LZ4 1.9.4.
The focused codec test passed five final executions. The disabled and
enabled GCC Debug profiles and enabled Clang Release and ASan/UBSan with
leak detection passed 30/30 each. Both installed consumers printed `hello`.
Seven TSan targets passed five times each. The Debian LZ4 library itself
was not sanitizer-instrumented.

```sh
docker build -t fastdb-native:local .
docker build --build-arg FASTDB_ENABLE_LZ4=ON -t fastdb-native:lz4-local .
docker run --rm --network none fastdb-native:local --version
docker run --rm --network none fastdb-native:lz4-local --version
```

The two Docker Release suites passed 30/30 each and both runtime smoke
commands printed `0.1.0`.

## P4.5 Zstd and mixed codec verification (V081)

The starting commit was `b6d81c6`. The LZ4-enabled GCC Debug baseline
passed 30/30 in `fastdb-local-toolchain:lz4`. The test-first build below
then failed on the missing Zstd codec identifiers. The later two-level
headroom test reproduced a successful compressed-to-raw compaction when
only 4 KiB was reported free for an 8 KiB record. The red command uses
the implementation before the disk estimate fix.

```sh
cmake -S /repo -B /tmp/p45-zstd-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p45-zstd-red --target fastdb_sstable_codec --parallel 6
cmake -S /repo -B /tmp/p45-space-red -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p45-space-red --target fastdb_lsm_fault --parallel 6
ctest --test-dir /tmp/p45-space-red -R fastdb_lsm_fault --output-on-failure
```

The final native matrix used read-only source mounts in Debian Bookworm
containers with LZ4 1.9.4 and Zstd 1.5.4. The GCC Debug suite passed
30/30 in all four build combinations. Dual-codec Clang Release and
ASan/UBSan with leak detection also passed 30/30. After adding explicit
Zstd frame shape cases, the dual-codec GCC Debug suite passed 30/30
again, and the Clang Release and sanitizer codec case each passed five
repetitions. The packaged static and shared C examples each printed
`hello`. The shared library exports no defined Zstd symbols.
The prebuilt dependency libraries were outside sanitizer instrumentation.

```sh
for lz4 in OFF ON; do
  for zstd in OFF ON; do
    dir="/tmp/p45-gcc-${lz4}-${zstd}"
    CC=gcc cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE=Debug \
      -DFASTDB_ENABLE_LZ4="$lz4" -DFASTDB_ENABLE_ZSTD="$zstd"
    cmake --build "$dir" --parallel 3
    ctest --test-dir "$dir" --output-on-failure
  done
done
CC=clang cmake -S /repo -B /tmp/p45-final-clang -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p45-final-clang --parallel 3
ctest --test-dir /tmp/p45-final-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p45-final-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p45-final-asan --parallel 3
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p45-final-asan --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p45-final-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p45-final-tsan --parallel 3
setarch x86_64 -R ctest --test-dir /tmp/p45-final-tsan -L concurrency \
  --repeat until-fail:5 --output-on-failure
```

TSan passed 35 executions across seven concurrency targets using the
V062 Docker setup. The codec fixtures verify raw fallback, compressed
cache accounting, outer CRC, malformed payloads, decoded-size caps,
oversized Zstd windows, skippable and trailing frames, and disabled or
unknown codecs. The integration cases verify mixed plain/LZ4/Zstd
compaction and recover a Zstd checkpoint with plain writes selected
after a low-memory reopen is rejected.

```sh
docker build -t fastdb-native:p45-default .
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p45-dual .
docker run --rm --network none fastdb-native:p45-default --version
docker run --rm --network none fastdb-native:p45-dual --version
```

Both native Docker Release builds passed 30/30 and printed `0.1.0` in
their runtime smoke checks.

## P4.6 validated native storage profiles (V082)

At `ef96580`, the new `fastdb_profiles` target failed to build because
the native preset API and enum were absent. The implemented target
exercises the shared C ABI. It opens the cache preset and all five
persistent presets in each supported persistent mode. It checks mode
and path validation, path ownership, rollback on an invalid preset,
no cache persistence, acknowledged group writes and the LSM flush
worker, actual block cache hits, low-memory rejection without advancing
the revision, and data/revision survival across flush or checkpoint
and reopen.

```sh
cmake -S /repo -B /tmp/p46-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p46-red --target fastdb_profiles --parallel 6
for variant in plain dual clang asan; do
  cc=gcc; build=Debug; lz4=ON; zstd=ON; sanitizer=none; linker=
  case "$variant" in
    plain) lz4=OFF; zstd=OFF ;;
    clang) cc=clang; build=Release ;;
    asan) sanitizer=address; linker=-no-pie ;;
  esac
  dir="/tmp/p46-profiles-$variant"
  CC="$cc" cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE="$build" \
    -DFASTDB_ENABLE_LZ4="$lz4" -DFASTDB_ENABLE_ZSTD="$zstd" \
    -DFASTDB_SANITIZER="$sanitizer" -DCMAKE_EXE_LINKER_FLAGS="$linker"
  cmake --build "$dir" --parallel 4
  ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" -R fastdb_profiles --output-on-failure
  ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" --output-on-failure
done
```

All four profiles passed the focused case and 31/31 full tests in
`fastdb-local-toolchain:codecs`. The following TSan and Docker commands
also passed. There were 40 TSan executions across the profile and seven
concurrency targets. The Docker Release build passed 31/31 and the
runtime version check printed `0.1.0`.

```sh
CC=gcc cmake -S /repo -B /tmp/p46-profiles-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p46-profiles-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p46-profiles-tsan -R fastdb_profiles \
  --repeat until-fail:5 --output-on-failure
setarch x86_64 -R ctest --test-dir /tmp/p46-profiles-tsan -L concurrency \
  --repeat until-fail:5 --output-on-failure
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p46-profiles .
docker run --rm --network none fastdb-native:p46-profiles --version
```

## P4.6 size-tiered compaction (V083)

The baseline at `1028522` passed 31/31 in GCC Debug with both codecs.
The test-first planner build failed on the missing strategy and tiered
plan fields. Docker Desktop was restarted after its Linux daemon stopped.
Both builds used a read-only source mount in
`fastdb-local-toolchain:codecs`.

```sh
cmake -S /repo -B /tmp/p46-baseline -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p46-baseline --parallel 6
ctest --test-dir /tmp/p46-baseline --output-on-failure
cmake -S /repo -B /tmp/p46-tiered-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p46-tiered-red --target fastdb_compaction_plan --parallel 6
```

The focused compaction planner, compaction, TTL and public crash targets
passed. The final cases verify deterministic selection and fan-in, a
size overflow boundary, overlapping run reads by revision, snapshot and
TTL visibility, whole-file range selection, switching strategy on reopen,
a three-input two-output split, and retained inputs and retry when a
two-input job would need two outputs. A gated worker test holds two
compaction readers and a point-read descriptor during a foreground L0
publication and checks the descriptor cap and reopen. The public crash
test adds nine tiered compaction kill points and verifies the same
acknowledged data and revisions after each reopen.

```sh
for variant in plain dual clang asan tsan; do
  cc=gcc; build=Debug; codec=ON; sanitizer=none; linker=
  case "$variant" in
    plain) codec=OFF ;;
    clang) cc=clang; build=Release ;;
    asan) sanitizer=address; linker=-no-pie ;;
    tsan) sanitizer=thread; linker=-no-pie ;;
  esac
  dir="/tmp/p46-tiered-$variant"
  CC="$cc" cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE="$build" \
    -DFASTDB_ENABLE_LZ4="$codec" -DFASTDB_ENABLE_ZSTD="$codec" \
    -DFASTDB_SANITIZER="$sanitizer" -DCMAKE_EXE_LINKER_FLAGS="$linker"
  cmake --build "$dir" --parallel 4
  case "$variant" in
    tsan)
      setarch x86_64 -R ctest --test-dir "$dir" -L concurrency \
        --repeat until-fail:5 --output-on-failure
      setarch x86_64 -R ctest --test-dir "$dir" -R '^fastdb_compaction$' \
        --repeat until-fail:3 --output-on-failure
      ;;
    *) ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" --output-on-failure ;;
  esac
done
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p46-tiered .
docker run --rm --network none fastdb-native:p46-tiered --version
```

Both GCC builds, Clang Release, ASan/UBSan with leak detection, and the
Docker Release build each passed 31/31. TSan used the V062 setup and
passed 35 concurrency executions and three executions of the compaction
target. The Docker version command printed `0.1.0`.

## P4.7 native storage metrics (V084)

At `e553cb3`, building the test-first target failed because
`FastDBStorageStats` and `fastdb_storage_stats` did not exist. The
new fixture covers memory-only gauges, persistent-memory checkpoint
inventory, LSM WAL rotation and per-level inventory, and counter reset
on reopen. It verifies 623 referenced WAL bytes after three 181-byte
frames and two 40-byte segment headers, and compares live WAL, checkpoint,
and table byte totals with filesystem file lengths. A failed rename
leaves the old tables referenced. An injected unlink failure records
both the published merge and its cleanup error while the inventory
excludes physically retained files. A failed WAL sync clears stats on
the poisoned handle. The worker fixture checks the workspace charge and
current catalog while a detached compaction is paused.

```sh
cmake -S /repo -B /tmp/p47-storage-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p47-storage-red --target fastdb_storage_stats --parallel 6
for variant in plain dual clang asan tsan; do
  cc=gcc; build=Debug; codec=ON; sanitizer=none; linker=
  case "$variant" in
    plain) codec=OFF ;;
    clang) cc=clang; build=Release ;;
    asan) sanitizer=address; linker=-no-pie ;;
    tsan) sanitizer=thread; linker=-no-pie ;;
  esac
  dir="/tmp/p47-storage-$variant"
  CC="$cc" cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE="$build" \
    -DFASTDB_ENABLE_LZ4="$codec" -DFASTDB_ENABLE_ZSTD="$codec" \
    -DFASTDB_SANITIZER="$sanitizer" -DCMAKE_EXE_LINKER_FLAGS="$linker"
  cmake --build "$dir" --parallel 4
  case "$variant" in
    tsan)
      setarch x86_64 -R ctest --test-dir "$dir" -L concurrency \
        --repeat until-fail:5 --output-on-failure
      setarch x86_64 -R ctest --test-dir "$dir" -R '^fastdb_storage_stats$' \
        --repeat until-fail:3 --output-on-failure
      ;;
    *) ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" --output-on-failure ;;
  esac
done
nm -D --defined-only /tmp/p47-storage-dual/libfastdb.so | grep fastdb_storage_stats
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p47-storage .
docker run --rm --network none fastdb-native:p47-storage --version
```

The default and dual-codec GCC Debug, Clang Release, ASan/UBSan with
leak detection and Docker Release suites each passed 32/32. TSan passed
35 concurrency executions and three storage-stats executions using
V062. The shared library exported the new symbol. The container version
command printed `0.1.0`. These commands ran tests and verification
measurements for the metrics. Benchmark workloads remain open.

## P4.7 request metrics and native benchmarks (V085)

The GCC Debug baseline at `6a6d143` passed 32/32 with both optional
codecs. The first new stats build found the missing public API. The new
benchmark smoke test found the missing executable. The final cases
verify GET, PUT and DELETE histograms and result counters, per-handle
WAL sync successes and failures, a rejected group write while the sync
worker holds the engine lock, interval sync stats, and Bloom probes
and corruption observations. The benchmark checks seeded workload
counts, concurrent and time-limited runs, persistent reopen, option
rejection, JSON/CSV/text, and fixture cleanup.

```sh
cmake -S /repo -B /tmp/p47-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p47-red --target fastdb_storage_stats --parallel 6
sh /repo/tests/benchmark.sh /tmp/p47-red/fastdb-bench
for variant in plain dual clang asan tsan; do
  cc=gcc; build=Debug; codec=ON; sanitizer=none; linker=
  case "$variant" in
    plain) codec=OFF ;;
    clang) cc=clang; build=Release ;;
    asan) sanitizer=address; linker=-no-pie ;;
    tsan) sanitizer=thread; linker=-no-pie ;;
  esac
  dir="/tmp/p47-final-$variant"
  CC="$cc" cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE="$build" \
    -DFASTDB_ENABLE_LZ4="$codec" -DFASTDB_ENABLE_ZSTD="$codec" \
    -DFASTDB_SANITIZER="$sanitizer" -DCMAKE_EXE_LINKER_FLAGS="$linker"
  cmake --build "$dir" --parallel 4
  case "$variant" in
    tsan)
      setarch x86_64 -R ctest --test-dir "$dir" -L concurrency \
        --repeat until-fail:5 --output-on-failure
      setarch x86_64 -R ctest --test-dir "$dir" -R fastdb_storage_stats \
        --repeat until-fail:3 --output-on-failure
      ;;
    *) ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" --output-on-failure ;;
  esac
done
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p47-bench .
docker run --rm --network none fastdb-native:p47-bench --version
docker run --rm --network none --entrypoint /usr/local/bin/fastdb-bench \
  fastdb-native:p47-bench --operations 20 --records 10 --format json
```

The plain and dual-codec GCC Debug, Clang Release, ASan/UBSan with leak
detection and Docker Release suites each passed 33/33. TSan passed five
repetitions of eight concurrency targets plus three storage-stats runs
using V062. The installed CLI reported `0.1.0` and the installed
benchmark returned 20 operations, 16 reads and four writes. The
[measured native baselines](../BENCHMARKS.md#release-baseline) record
the actual configuration, environment and 12 results collected in
a separate Release container.

## P4.8 effective native configuration (V086)

At `aa50a6b`, the test-first shared-library target failed on the missing
`FastDBConfig` type and accessors. The resulting suite checks memory
defaults and low-memory admission with eviction and timing enabled.
It checks LSM worker, arena, cache and compaction options, and verifies
that later edits to options do not affect an open handle. A small
persistent-memory catalog resolves its checkpoint trigger to four
segments and activates the configured group commit budget.

```sh
cmake -S /repo -B /tmp/p48-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p48-red --target fastdb_config --parallel 6
for variant in plain dual clang asan tsan; do
  cc=gcc; build=Debug; codec=ON; sanitizer=none; linker=
  case "$variant" in
    plain) codec=OFF ;;
    clang) cc=clang; build=Release ;;
    asan) sanitizer=address; linker=-no-pie ;;
    tsan) sanitizer=thread; linker=-no-pie ;;
  esac
  dir="/tmp/p48-config-$variant"
  CC="$cc" cmake -S /repo -B "$dir" -DCMAKE_BUILD_TYPE="$build" \
    -DFASTDB_ENABLE_LZ4="$codec" -DFASTDB_ENABLE_ZSTD="$codec" \
    -DFASTDB_SANITIZER="$sanitizer" -DCMAKE_EXE_LINKER_FLAGS="$linker"
  cmake --build "$dir" --parallel 4
  case "$variant" in
    tsan)
      setarch x86_64 -R ctest --test-dir "$dir" -L concurrency \
        --repeat until-fail:5 --output-on-failure
      setarch x86_64 -R ctest --test-dir "$dir" -R fastdb_config \
        --repeat until-fail:3 --output-on-failure
      ;;
    *) ASAN_OPTIONS=detect_leaks=1 ctest --test-dir "$dir" --output-on-failure ;;
  esac
done
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p48-config .
docker run --rm --network none fastdb-native:p48-config --version
```

GCC Debug with both codecs disabled and enabled, Clang Release,
ASan/UBSan with leak detection and the Docker Release build each passed
34/34. TSan passed eight concurrency targets repeated five times and
three configuration runs. The Docker CLI reported `0.1.0`.

## P4.8 schema and resource-limit reopen (V087)

At `78ba241`, the GCC Debug dual-codec baseline passed 34/34. Before
changing recovery, `ctest --test-dir /tmp/p48-caps-red -R '^fastdb_config$'`
and the same command with `/tmp/p48-level-red` reproduced `corruption`
where lower configured key and level limits should return `limit exceeded`.
The separate `/tmp/p48-schema-red` run failed on the missing schema file.

The final runs used the V086 matrix above with `dir="/tmp/p48-final-$variant"`
and Debian Bookworm's Python 3 `jsonschema` 4.10.3 package installed for
the schema test. GCC Debug plain and dual-codec, Clang Release dual-codec
and ASan/UBSan with leak detection passed 35/35 each. TSan passed eight
concurrency tests five times and the two configuration tests three times.
The Docker build ran its Release tests and the runtime smoke verified that
the schema was readable and the CLI reported `0.1.0`.

```sh
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON \
  -t fastdb-native:p48-schema .
docker run --rm --network none --entrypoint sh fastdb-native:p48-schema -ec \
  'test -r /usr/local/share/fastdb/native.schema.json && fastdb-cli --version'
```

## P5.1 initial Go bridge (V088)

At `4c7f2f2`, `go test ./bindings/go` failed to build the new tests
because the package had no bridge types or entry points. After adding
the bridge, Go 1.27.4 on Docker Linux x86-64 passed five top-level tests
including persistent-memory checkpoint and LSM SSTable reopen subtests.
Both persistence tests replayed WAL records and checked revisions and
delete masking after reopening. The lifecycle tests covered competing
directory opens, an active handle pin and concurrent calls and closes.

The checks below use a temporary install of the GCC Debug dual-codec
library. `ldd` reported `/tmp/p51-install/lib/libfastdb.so.1`. Formatting
and vet passed, followed by regular tests, five race runs and cgo pointer
checking. Native CTest passed 35/35.

```sh
cmake -S /repo -B /tmp/p51-native -DCMAKE_BUILD_TYPE=Debug \
  -DCMAKE_INSTALL_PREFIX=/tmp/p51-install -DCMAKE_INSTALL_LIBDIR=lib \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p51-native --parallel 6
cmake --install /tmp/p51-native
cd /repo
export CGO_ENABLED=1 CGO_CFLAGS=-I/tmp/p51-install/include
export CGO_LDFLAGS=-L/tmp/p51-install/lib LD_LIBRARY_PATH=/tmp/p51-install/lib
test -z "$(gofmt -l bindings/go/*.go)"
go test -c -o /tmp/p51-bridge.test ./bindings/go
ldd /tmp/p51-bridge.test
go vet ./bindings/go
go test -count=1 -v ./bindings/go
go test -race -count=5 ./bindings/go
GOEXPERIMENT=cgocheck2 go test -count=1 ./bindings/go
ctest --test-dir /tmp/p51-native --output-on-failure
```

The Go Docker target passed the same Go profiles against the dual-codec
Release library. The Go race detector covers Go-side execution. V087
records separate ThreadSanitizer coverage for the native library.
The default image still runs the native CLI as UID 10001 and includes
the configuration schema.

```sh
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p51 .
docker build --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-native:p51 .
docker run --rm --network none --entrypoint sh fastdb-native:p51 -ec \
  'test "$(id -u)" = 10001 && test -r /usr/local/share/fastdb/native.schema.json && fastdb-cli --version'
```

## P5.1 Go CAS and conditional batches (V089)

On 2026-12-01, the unchanged `ed52b2d` checkpoint passed five Go
tests and 35/35 native tests in `fastdb-go-test:p51`. The test-first
build using the repository bind mount failed on the missing `Batch`,
`NewBatch`, `CompareAndSwap` and `ExpectAbsent` APIs.

```sh
docker run --rm --network none fastdb-go-test:p51 sh -ec \
  'go version; go test -count=1 -v ./bindings/go; ctest --test-dir /build --output-on-failure'
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p51 \
  sh -ec 'cd /repo; go test -count=1 ./bindings/go'
```

The final bridge passed 13 top-level tests with Go 1.27.4 on Linux x86-64.
Both persistent modes replayed the full conditional batch, and the
rejected retry added no WAL bytes. A separate final batch truncated by
one payload byte was discarded on reopen, preserving the earlier
record and its revision. This is a synthetic incomplete-tail fixture.

The Debug checks below ran in `fastdb-go-test:p51` with a read-only
repository mount and networking disabled. Formatting, vet, the regular
suite, five full race repetitions and cgo pointer checks passed. The
three focused tests passed 25 race repetitions each. Fresh native
GCC Debug CTest passed 35/35.

```sh
cmake -S /repo -B /tmp/p51-batch-debug -DCMAKE_BUILD_TYPE=Debug \
  -DCMAKE_INSTALL_PREFIX=/tmp/p51-batch-install -DCMAKE_INSTALL_LIBDIR=lib \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p51-batch-debug --parallel 6
cmake --install /tmp/p51-batch-debug
cd /repo
export CGO_ENABLED=1 CGO_CFLAGS=-I/tmp/p51-batch-install/include
export CGO_LDFLAGS=-L/tmp/p51-batch-install/lib LD_LIBRARY_PATH=/tmp/p51-batch-install/lib
test -z "$(gofmt -l bindings/go/*.go)"
go vet ./bindings/go
go test -count=1 -v ./bindings/go
go test -race -count=5 ./bindings/go
GOEXPERIMENT=cgocheck2 go test -count=1 ./bindings/go
go test -race -run "Test(CompetingConditionalBatches|BatchCommitAndClose|ConditionalBatchWALReopen)$" \
  -count=25 ./bindings/go
ctest --test-dir /tmp/p51-batch-debug --output-on-failure
```

The Go ASan suite passed with native ASan/UBSan and leak detection
in the same container environment, using a fresh codec-disabled build.

```sh
cmake -S /repo -B /tmp/p51-batch-asan -DCMAKE_BUILD_TYPE=Debug \
  -DCMAKE_INSTALL_PREFIX=/tmp/p51-asan-install -DCMAKE_INSTALL_LIBDIR=lib \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p51-batch-asan --parallel 5
cmake --install /tmp/p51-batch-asan
cd /repo
export CGO_ENABLED=1 CGO_CFLAGS=-I/tmp/p51-asan-install/include
export CGO_LDFLAGS=-L/tmp/p51-asan-install/lib LD_LIBRARY_PATH=/tmp/p51-asan-install/lib
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 go test -asan -count=1 ./bindings/go
```

The pinned Docker Go target ran formatting, vet, the regular suite,
five race runs and cgo pointer checks against the installed dual-codec
Release library. The native Release build layer was reused from the
unchanged native sources and its 35-test suite was rerun at the checkpoint.

```sh
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p51-batches .
```

## P5.1 Go TTL, configuration, stats and read views (V090)

The pinned Docker image for `97d3073` passed 13 Go tests and 35/35
native tests before changes. The test-first build failed on the
missing Go scan, snapshot and configuration types and entry points.

```sh
docker run --rm --network none fastdb-go-test:p51-batches sh -ec \
  'go version; go test -count=1 ./bindings/go; ctest --test-dir /build --output-on-failure'
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p51-batches \
  sh -ec 'cd /repo; go test -count=1 ./bindings/go'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p51-complete .
```

The final Docker build passed 35/35 native tests and 21 Go tests,
with formatting, vet, five full Go race repetitions and a cgo pointer
check. Native GCC Debug dual-codec, Clang Release dual-codec and
GCC Debug AddressSanitizer/UndefinedBehaviorSanitizer with leak detection
also passed 35/35 each. For GCC Debug and sanitizer bridge checks,
use the V089 commands with build directories `/tmp/p51-close` and
`/tmp/p51-complete-asan` and install directories `/tmp/p51-install`
and `/tmp/p51-asan-install`. The initial Debug bridge run passed 20
tests before the final concurrent read-view test. The sanitizer and
Release bridge runs included all 21 tests.

```sh
CC=clang cmake -S /repo -B /tmp/p51-clang -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p51-clang --parallel 5
ctest --test-dir /tmp/p51-clang --output-on-failure
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  ctest --test-dir /tmp/p51-complete-asan --output-on-failure
```

Reopen tests preserve expiry masks over older disk records. Read-view
tests check binary bounds, full and partial pages, original revisions
through compaction, copied values after native release, database BUSY
and concurrent iterator and snapshot close. Configuration tests check
effective settings, independent batch and scan limits, documented mode
restrictions and failure atomicity of complete config replacement.

## P5.2 durable registration catalog (V091)

The test-first build from `96bb420` failed on the missing `Registry` and
`Open` API. The first implementation run reported the expected private-root
permission check against fixtures created with group and other access.
The fixtures now create mode-0700 roots and also verify that an explicitly
public root is rejected.

All eight registry tests passed with Go 1.27.4 on Docker Linux x86-64.
They checked stable IDs and isolated configurations across reopen,
descriptor-relative I/O after a root rename, exclusive locking, bounds,
symlink and caller-path refusal, and recovery from a staged catalog file.
The registry passed 25 race-detector repetitions. The Docker test target
passed 21 bridge and eight registry tests, five full race repetitions,
formatting, vet and cgo pointer checks. The Docker build reused the
unchanged native Release layer from V090. A separate CTest run in the
final registry image passed all 35 native tests.

```sh
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p51-complete \
  sh -ec 'cd /repo; go test -count=1 -v ./server/registry; go test -race -count=25 ./server/registry'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p52-registry .
docker run --rm --network none fastdb-go-test:p52-registry \
  ctest --test-dir /build --output-on-failure
```

## P5.2 native registry lifecycle (V092)

Baseline `4a33eaf` passed 21 bridge, eight registry and 35 native tests.
The registry lifecycle tests compiled against the unchanged image first
and failed on the missing create, open, lease and delete APIs. A focused
regression then returned corruption when deleting a creation with no
native directory. Both failures were resolved in the final run.

The final Docker Go target passed 21 bridge and 17 registry tests, five
race repetitions, cgo pointer checks, formatting and vet. The registry
passed ten additional race repetitions as UID 10001. Native Release
CTest passed all 35 tests from the same image. Fixtures represent four
creation and three retirement restart boundaries, with real native
FastDB files. The catalog fault test injects an EIO after rename and
reopens to finish the observed creating state.

```sh
docker run --rm --network none fastdb-go-test:p52-registry \
  sh -ec 'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
docker run --rm --network none \
  -v D:/codex/fastdb/server/registry/lifecycle_test.go:/src/server/registry/lifecycle_test.go:ro \
  fastdb-go-test:p52-registry go test -count=1 ./server/registry
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p52-lifecycle .
docker run --rm --network none fastdb-go-test:p52-lifecycle \
  ctest --test-dir /build --output-on-failure
docker run --rm --network none --user 10001:10001 -e GOCACHE=/tmp/go-cache \
  fastdb-go-test:p52-lifecycle sh -ec 'id -u; go test -race -count=10 ./server/registry'
```

## P5.3 managed namespace codec (V093)

The test-first build from `bdd7a70` failed on the missing namespace API.
The final Docker target passed all 41 Go tests with vet, formatting, five
race repetitions and the cgo pointer check. The unchanged native build
layer was reused from V092.

The three new tests checked exact packed headers, byte preservation and
ownership, key length limits and malformed or foreign scope rejection.
After an LSM flush and reopen, identical binary suffixes stayed isolated
across five namespaces and two collection IDs. A managed raw scan with
an empty logical prefix returned only raw records.

```sh
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p52-lifecycle \
  sh -ec 'cd /repo; go test -count=1 ./server/namespace'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p53-namespace .
```

## P5.3 collection lifecycle and raw operations (V094)

The Docker checkpoint for `8235ca0` passed 41 Go and 35 native tests.
The test-first collection and raw packages failed to build on absent APIs.
The focused small-frame cleanup regression returned `LimitExceeded` before
adaptive batching. The final tests verify durable reincarnation, stale
mutation rejection, raw scan isolation, and cleanup across restart with
expired keys and values larger than the scan-page budget.

```sh
docker run --rm --network none fastdb-go-test:p53-namespace \
  sh -ec 'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p53-namespace \
  sh -ec 'cd /repo; go test -count=1 ./server/collections ./server/kv'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p53-complete .
```

The final Docker target passed 47 Go tests with formatting, vet, five
race runs and cgo pointer checking. Native GCC Release, Clang Release
dual-codec and GCC ASan/UBSan passed 35/35 each. The sanitizer shared
library also passed all Go tests with `go test -asan` and leak detection.
The sanitizer container mounted the repository at `/repo` and
installed a fresh build to `/tmp/p53-install`.

```sh
CC=clang cmake -S /repo -B /tmp/p53-clang -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p53-clang --parallel 6
ctest --test-dir /tmp/p53-clang --output-on-failure
cmake -S /repo -B /tmp/p53-asan -DCMAKE_BUILD_TYPE=Debug \
  -DCMAKE_INSTALL_PREFIX=/tmp/p53-install -DCMAKE_INSTALL_LIBDIR=lib \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p53-asan --parallel 6
cmake --install /tmp/p53-asan
export ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1
ctest --test-dir /tmp/p53-asan --output-on-failure
cd /repo
export CGO_CFLAGS=-I/tmp/p53-install/include
export CGO_LDFLAGS=-L/tmp/p53-install/lib LD_LIBRARY_PATH=/tmp/p53-install/lib
go test -asan -count=1 ./...
```

## P5.4 initial JSON document storage (V095)

The test-first build from `c79ca74` failed on the missing document API.
The final Go target passed 51 tests, including four new document tests,
with vet, formatting, five race runs and the cgo pointer check.
The tests verify exact integers above the floating-point precision
range, validation and key ownership, automatic IDs, competing insert,
collection recreation and persistent LSM reopen. The build reused the
unchanged native layer verified in V094.

```sh
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p53-complete \
  sh -ec 'cd /repo; go test -count=1 ./server/documents'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p54-documents .
```

## P5.4 revision-guarded document mutations (V096)

The Docker checkpoint for `0263ffb` passed 51 Go and 35 native tests.
The test-first build failed on the missing document replacement, deletion
and batch revision methods. The final Go target passed 55 Go tests with
vet, formatting, five race repetitions and the cgo pointer check.
Reopen fixtures kept an older table or checkpoint on disk to verify WAL
replacement and deletion masking. Concurrent callers with one shared
revision produced exactly one successful mutation. Grouped requests
returned their own revisions.

```sh
docker run --rm --network none fastdb-go-test:p54-documents \
  sh -ec 'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p54-documents \
  sh -ec 'cd /repo; go test -count=1 ./bindings/go ./server/documents'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p54-complete .
```

Native GCC Release, Clang Release and GCC ASan/UBSan with leak detection
each passed 35/35. The Clang and sanitizer runs used the V094 commands
with build directories `/tmp/p54-clang` and `/tmp/p54-asan` and the
install prefix `/tmp/p54-install`. The installed sanitizer library
also passed all Go tests with `go test -asan`. Native group commit passed
five ThreadSanitizer repetitions with the existing Docker ASLR workaround.

```sh
cmake -S /repo -B /tmp/p54-tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p54-tsan --parallel 6
setarch x86_64 -R ctest --test-dir /tmp/p54-tsan -R fastdb_group_commit \
  --repeat until-fail:5 --output-on-failure
```

## P5.5 Draft 2020-12 schema dry runs (V097)

The test-first build from `d5ed5b9` failed on the missing schema API. A
follow-up test reproduced non-JSON whitespace being accepted before a
boolean schema. The final parser rejected it.

All four schema tests passed, covering a local reference, exact integer
comparison, format assertions, bounded diagnostics and external
resource blocking. The HTTP test observed zero loopback requests, and
the compiler rejected a reference to a valid local fixture. Twenty
focused schema race runs passed. The Docker Go target passed all 59
tests with formatting, vet, five race runs and cgo pointer checking.
The test stage ran offline with verified module checksums. No native
sources changed after the 35/35 V096 suites.

```sh
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p54-complete \
  sh -ec 'cd /repo; go test -count=1 -run Schema ./server/documents'
docker run --rm --network none -v D:/codex/fastdb:/repo:ro fastdb-go-test:p55-schema \
  sh -ec 'cd /repo; go mod verify; go test -count=1 -run Schema -v ./server/documents; go test -race -count=20 -run Schema ./server/documents'
docker build --progress plain --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p55-schema-final .
```

The first module lookup in the slim test image lacked a trusted CA
bundle. The official pinned Go image resolved the dependency over TLS.
An offline tidy attempt needed the upstream validator's test-only
module. Tidy with the official Go image resolved its checksums, and
the project build and tests then ran in the offline test stage.

## P3.8 completion with retained catalog and merged scans (V068)

The new snapshot scan tests were added first. Building the new
`fastdb_snapshot` target in `/tmp/p38-red` failed to link the two missing
snapshot scan entry points. The first implementation build found a duplicate
internal snapshot type. After correcting it, the GCC Debug suite in
`/tmp/p38-green` passed 24/24.

The final cases verify stable pages after an atomic update and compaction,
snapshot reads from a frozen tree after publication and retry, SSTable pin
cleanup, binary prefix/range pagination, tombstone masking, independent
page lifetime, combined memory admission, and scan I/O error propagation.
The out-of-range prefix case verifies that the unrelated table reader is
never called. The tests use the V064 Docker toolchain and a read-only source
mount.

```sh
CC=gcc cmake -S /repo -B /tmp/p38-red -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p38-red --target fastdb_snapshot fastdb_lsm --parallel
CC=gcc cmake -S /repo -B /tmp/p38-gcc -DCMAKE_BUILD_TYPE=Debug
cmake --build /tmp/p38-gcc --parallel
ctest --test-dir /tmp/p38-gcc --output-on-failure
CC=clang cmake -S /repo -B /tmp/p38-clang -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/p38-clang --parallel
ctest --test-dir /tmp/p38-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p38-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p38-asan --parallel
ASAN_OPTIONS=detect_leaks=1 ctest --test-dir /tmp/p38-asan --output-on-failure
```

All final full CTest profiles passed 24/24. `docker build -t
fastdb-native:local .` succeeded with 24/24 Release tests. For the V062 TSan
setup, configuring `/tmp/p38-tsan` with GCC Debug,
`-DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie`, building in
parallel and running the command below passed 20 executions.

```sh
setarch x86_64 -R ctest --test-dir /tmp/p38-tsan -L concurrency --repeat until-fail:5 --output-on-failure
```

## P5.5 persistent schema policies (V098)

The Docker checkpoint for `339485a` passed all six Go packages (59 tests)
and 35/35 native tests. The test-first build against the same installed
library failed on the new schema types, write warnings and database
revision expectation before implementation.

The final dual-codec Docker Go target passed 35/35 native and 64 Go
tests, formatting, vet, five race repetitions and cgo pointer checking.
Clang Release passed 35/35. Fresh GCC ASan/UBSan with leak detection
passed 35/35 and all Go packages with `go test -asan`. All native tests
ran on Docker Linux x86-64. The Go toolchain was 1.27.4.

The added cases cover schema history across SSTable flush and WAL reopen,
strict rejection and warn-mode commits, stable pagination during review,
incompatible change and explicit override, collection recreation,
document commits staged under a previous policy and native revision
conflicts with atomic rollback.

```sh
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p55-complete .
CC=clang cmake -S /repo -B /tmp/p55-clang -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p55-clang --parallel 6
ctest --test-dir /tmp/p55-clang --output-on-failure
CC=gcc cmake -S /repo -B /tmp/p55-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p55-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  ctest --test-dir /tmp/p55-asan --output-on-failure
cmake --install /tmp/p55-asan --prefix /tmp/p55-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p55-install/include CGO_LDFLAGS=-L/tmp/p55-install/lib \
  LD_LIBRARY_PATH=/tmp/p55-install/lib go test -asan -count=1 ./...
```

## P5.6 atomic JSON Patch (V099)

Added four Go integration tests before implementation. The initial build
caught an invalid test option. After that correction the test build failed
on the missing `Store.Patch` method. The focused suite passed after
implementation, including exact numeric tests beyond float64 precision,
JSON Pointer escapes, nested array edits, copy independence, immutable
fields, rollback, strict and warn policies, concurrent writes and LSM
reopen. Bounds are tested for input size, operation count, amplified size
and depth. The final dual-codec Docker target reused the unchanged native
Release stage verified by V098 and passed all 68 Go tests, formatting, vet,
five full race repetitions and cgo pointer checking. Twenty extra patch
race repetitions passed. All six Go packages also passed with a freshly
built ASan/UBSan native library and leak detection.

```sh
# Run Go commands in the mounted checkout with Go 1.27.4.
go test -count=1 -run Patch ./server/documents
go test -race -count=20 -run Patch ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p56-patch .
cmake -S . -B /tmp/p56-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p56-asan --parallel 6
cmake --install /tmp/p56-asan --prefix /tmp/p56-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p56-install/include CGO_LDFLAGS=-L/tmp/p56-install/lib \
  LD_LIBRARY_PATH=/tmp/p56-install/lib go test -asan -count=1 ./...
```

## P5.6 typed and conditional updates (V100)

Reverified pushed `6cb66d7` on Docker Linux x86-64 using Go 1.27.4.
The unchanged checkpoint passed 68 Go tests and 35/35 native CTests.
The four new tests initially failed to compile on the missing Update API
and condition error. After implementation and correction of the shared
write path, the focused tests passed.

The final Docker Go target passed 72 tests, formatting, vet, five full
race repetitions and cgo pointer checks. Thirty extra typed-update race
repetitions passed. The Go suite passed with a fresh ASan/UBSan native
library and leak detection. The native Release layer was unchanged.

The new tests cover all six operators, escaped paths and nested arrays,
exact addition, decimal overflow, invalid and overlapping edits, atomic
rollback, strict and warn validation, stale revisions and WAL recovery.
Twenty-four concurrent requests reserved exactly nine units. Each commit
kept total stock constant and at least zero units available. The other
fifteen requests failed their predicates. All sixteen concurrent fractional
increments committed and summed exactly to two.

```sh
go test -count=1 -run TypedUpdate ./server/documents
go test -race -count=30 -run TypedUpdate ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p56-operators .
cmake -S . -B /tmp/p56-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p56-asan --parallel 6
cmake --install /tmp/p56-asan --prefix /tmp/p56-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p56-install/include CGO_LDFLAGS=-L/tmp/p56-install/lib \
  LD_LIBRARY_PATH=/tmp/p56-install/lib go test -asan -count=1 ./...
```

## P5.7 atomic document batches (V101)

Started from pushed `6e45936`. The three tests were added before
implementation. The test-first build failed on the missing batch API
and mutation type. The focused suite passed with mixed-batch WAL reopen
over both LSM SSTables and a persistent-memory checkpoint. It also
passed strict/warn policy cases, duplicate and invalid mutation cases,
input and native limits, and a race in which exactly one of eight
batches won and the losing inserts stayed absent.

The dual-codec Docker Go target reused the unchanged native Release
stage and passed all 75 Go tests, formatting, vet, five full race
repetitions and cgo pointer checks. Twenty additional batch race
repetitions passed. All six Go packages also passed with Go ASan, a
fresh ASan/UBSan native build and leak detection.

```sh
go test -count=1 -v -run DocumentWriteBatch ./server/documents
go test -race -count=20 -run DocumentWriteBatch ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p57-batches .
cmake -S . -B /tmp/p57-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p57-asan --parallel 6
cmake --install /tmp/p57-asan --prefix /tmp/p57-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p57-install/include CGO_LDFLAGS=-L/tmp/p57-install/lib \
  LD_LIBRARY_PATH=/tmp/p57-install/lib go test -asan -count=1 ./...
```

## P5.7 predicate-bearing batches and torn WAL (V102)

Reverified pushed `6f1ce01` on Docker Linux x86-64 with Go 1.27.4.
The baseline passed 75 Go tests and 35/35 native CTests. The three new
tests initially failed to compile because the batch lacked `MutationUpdate`.

The final Docker target passed all 78 Go tests, formatting, vet, five
full race repetitions and cgo pointer checks. Twenty focused repetitions
of the batch and typed update cases passed under the Go race detector.
All six Go packages passed with Go ASan, a fresh ASan/UBSan native
build and leak detection.

The conditional batch tests cover rollback after a false predicate, a
stale revision or strict schema rejection. Ten competing batches that
each paired a receipt with a reservation committed exactly one pair.
In each persistent mode, the recovery fixture first flushed or
checkpointed the base record, then appended two batches to the active
WAL. Truncating the final byte after close discarded all three
mutations in the last frame and preserved the complete preceding
batch. Recovery restored the prior WAL length and a new successful
batch survived another reopen.

```sh
go test -count=1 -run 'DocumentWriteBatch|TypedUpdate' ./server/documents
go test -race -count=20 -run 'DocumentWriteBatch|TypedUpdate' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p57-complete .
cmake -S . -B /tmp/p57-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p57-asan --parallel 6
cmake --install /tmp/p57-asan --prefix /tmp/p57-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p57-install/include CGO_LDFLAGS=-L/tmp/p57-install/lib \
  LD_LIBRARY_PATH=/tmp/p57-install/lib go test -asan -count=1 ./...
```

## P5.8 bounded snapshot queries (V103)

Started from pushed `6898355` on Docker Linux x86-64 with Go 1.27.4.
Added three query tests before implementation. The test-first build
failed on the missing query API. The first focused implementation run
found a fixture expected `Busy` when the single native snapshot slot
was occupied. The native API returns `LimitExceeded` in that case.
The corrected fixture and focused suite passed.

The query tests verified nested AND/OR, escaped pointer paths, exact
comparisons beyond float64 precision, distinction between null and
missing, match counts with one native row per page, collection isolation
and tombstone masking. A 4,097-document fixture verified the scan
ceiling, snapshot release after rejection and early stop on a match.
Invalid queries and pre-cancellation returned no partial data.

The final dual-codec Docker target passed all 81 Go tests, formatting,
vet, five full race repetitions and cgo pointer checks. Twenty extra
query and schema compatibility race repetitions passed. All six Go
packages passed with Go ASan, a fresh native ASan/UBSan build and leak
detection. The native Release layer reused the unchanged V102 build.

```sh
go test -count=1 -v -run 'DocumentQuery|SchemaCompatibility' ./server/documents
go test -race -count=20 -run 'DocumentQuery|SchemaCompatibility' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p58-scan .
cmake -S . -B /tmp/p58-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p58-asan --parallel 6
cmake --install /tmp/p58-asan --prefix /tmp/p58-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p58-install/include CGO_LDFLAGS=-L/tmp/p58-install/lib \
  LD_LIBRARY_PATH=/tmp/p58-install/lib go test -asan -count=1 ./...
```

## P5.8 projection, sort and stable cursors (V104)

Reverified pushed `d1ccd51` in Docker Linux x86-64 with pinned Go 1.27.4.
Baseline results were 81 Go and 35/35 native tests. Four new tests first
failed to compile against the previous query API. After implementation,
an additional assertion reproduced a continuation exceeding the query byte
limit. The focused regression passed after reserving bounded token space.

The final Go Docker target passed 85 tests, formatting, vet, five full
Go race repetitions and cgo pointer checks. Twenty additional query and
schema compatibility race repetitions passed. All six Go packages also
passed with Go ASan against a fresh native ASan/UBSan build and leak
detection.

Tests verified nested and sparse array projection, exact scalar ordering,
compound sort directions, ID ties, both continuation plans, expiry,
revision changes, store and collection binding, tampering, sort budget
refusal and explain with the snapshot slot occupied.

```sh
go test -count=1 -v -run 'DocumentQuery|SchemaCompatibility' ./server/documents
go test -race -count=20 -run 'DocumentQuery|SchemaCompatibility' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p58-complete .
cmake -S . -B /tmp/p58-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p58-asan --parallel 6
cmake --install /tmp/p58-asan --prefix /tmp/p58-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p58-install/include CGO_LDFLAGS=-L/tmp/p58-install/lib \
  LD_LIBRARY_PATH=/tmp/p58-install/lib go test -asan -count=1 ./...
```

## P5.9 ordered index components (V105)

Started from pushed `9fd899c` on Docker Linux x86-64 with Go 1.27.4.
Three tests preceded the implementation. The initial build failed on the
missing ordered scalar encoder. The focused suite passed after adding
the encoder and reusing it in query sorting.

Differential tests compared ascending and descending encoded decimal
order with exact rational comparisons, including equivalent decimals,
exponent limits and values beyond float64 precision. String and
compound tests cover embedded NULs, prefix boundaries and per-field
direction. A native index-namespace fixture matched query order across
an LSM flush and reopen, including ties on equivalent decimals and
distinct IDs.

The final Docker Go target passed 88 tests, formatting, vet, five full
race repetitions and cgo pointer checks. Twenty additional codec and
query race repetitions passed. All six Go packages passed with Go ASan,
a fresh native ASan/UBSan build and leak detection. The native Release
stage was unchanged from V104.

```sh
go test -count=1 -v -run 'IndexKey|DocumentQuery' ./server/documents
go test -race -count=20 -run 'IndexKey|DocumentQuery' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p59-keys .
cmake -S . -B /tmp/p59-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p59-asan --parallel 6
cmake --install /tmp/p59-asan --prefix /tmp/p59-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p59-install/include CGO_LDFLAGS=-L/tmp/p59-install/lib \
  LD_LIBRARY_PATH=/tmp/p59-install/lib go test -asan -count=1 ./...
```

## P5.9 managed secondary indexes (V106)

Reverified pushed `1077985` in Docker Linux x86-64 with Go 1.27.4.
The baseline passed 88 Go and 35/35 native tests. Four integration
tests were added before production code. The first test build failed
on the missing managed index API. Later regression cases verified the
publication revision guard and reproduced a hinted query exceeding the
native key cap for a long equality literal. The corrected indexed
plan evaluated the same residual filter as the scan plan.

The final Docker target passed 94 Go tests, formatting, vet, five full
race repetitions and cgo pointer checks. Twenty-five extra managed
index and document batch race runs passed. All six Go packages passed
with Go ASan, a fresh ASan/UBSan native library and leak detection.

Cases cover persistent compound index scan parity by ID, revision and
projected JSON, continuation and explain, mutations relocating entries,
rebuild and drop removal, fresh IDs, stale-writer conflict, duplicate
and size refusal, atomic swaps and rollback, expiry and unique-claim
reclamation. One of 12 concurrent equivalent-key inserts succeeded.

```sh
go test -count=1 -run 'Managed(Index|Unique)|DocumentWriteBatch' ./server/documents
go test -race -count=25 -run 'Managed(Index|Unique)|DocumentWriteBatch' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p59-complete .
cmake -S . -B /tmp/p59-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p59-asan --parallel 6
cmake --install /tmp/p59-asan --prefix /tmp/p59-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p59-install/include CGO_LDFLAGS=-L/tmp/p59-install/lib \
  LD_LIBRARY_PATH=/tmp/p59-install/lib go test -asan -count=1 ./...
```

## P5.10 indexed batch and schema integration (V107)

Started from pushed `066b60c` on Docker Linux x86-64 with Go 1.27.4.
Both integration tests passed against the existing implementation.
In each persistent mode the fixture flushed or checkpointed indexed
documents and a strict policy, appended a complete indexed batch and
then appended a successor. Truncating the final byte of the successor
preserved the earlier documents, native revisions, index tuples and
unique claims. It discarded the successor's delete, replacement,
insert and index changes together. A retry committed and survived
another reopen. Indexed results matched the document scan throughout.

The schema transition case separately verifies that a write staged
with a warn policy cannot commit its document or unique claim after
strict mode activates. Eight concurrent valid writers then competed
for that claim and exactly one succeeded.

The final Docker Go target passed all 96 Go tests, formatting, vet,
five full race repetitions and cgo pointer checks. Twenty-five extra
integration race repetitions passed. All six Go packages also
passed using Go ASan with a fresh ASan/UBSan native library and
leak detection. The unchanged native Release layer passed 35/35
at V106.

```sh
go test -count=1 -v -run DocumentIntegration ./server/documents
go test -race -count=25 -run DocumentIntegration ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p510-index-integration .
cmake -S . -B /tmp/p510-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p510-asan --parallel 6
cmake --install /tmp/p510-asan --prefix /tmp/p510-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p510-install/include CGO_LDFLAGS=-L/tmp/p510-install/lib \
  LD_LIBRARY_PATH=/tmp/p510-install/lib go test -asan -count=1 ./...
```

## P5.10 registry restart and collection retirement (V108)

Reverified pushed `779c61b` in Docker Linux x86-64 with Go 1.27.4.
The unchanged checkpoint passed 96 Go tests and 35/35 native CTests.
Two new integration tests passed without production changes.

Independent registry-held stores used the same collection and document
names with isolated data. Restart preserved both persistent stores,
their native revisions, strict schemas and unique claims. The memory
registration reopened with an empty store and its canary was absent
from the registry root files. A held lease blocked registry and
database close.

Retirement resumed after the registry restarted. Each cleanup step
deleted at most one record. The fixture removed nine stored records
across the document, schema and index namespaces. The recreated
collection kept its fresh identity and document, reused a previously
claimed value in its own namespace, and rejected the old query cursor.

The completed Docker Go stage passed all 98 Go tests, formatting, vet,
five full race repetitions and cgo pointer checks. Twenty additional
integration and uniqueness race repetitions passed. Go ASan passed all
six packages with a fresh ASan/UBSan native library and leak detection.

```sh
go test -count=1 -v -run 'DocumentIntegration(Registry|Retirement)' ./server/documents
go test -race -count=20 -run 'DocumentIntegration|ManagedUnique' ./server/documents
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p510-complete .
cmake -S . -B /tmp/p510-final-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p510-final-asan --parallel 6
cmake --install /tmp/p510-final-asan --prefix /tmp/p510-final-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p510-final-install/include CGO_LDFLAGS=-L/tmp/p510-final-install/lib \
  LD_LIBRARY_PATH=/tmp/p510-final-install/lib go test -asan -count=1 ./...
```

## P6.1 local HTTP lifecycle (V109)

Started from pushed `9e07b6d` on Docker Linux x86-64 with Go 1.27.4.
Five tests preceded the implementation. The initial focused build
failed on the missing server API. The first full image build then
failed because the command source was excluded by `.dockerignore`.
The corrected Go target included both source directories.

The final Docker target passed all 103 Go tests, formatting, vet, five
full race repetitions, cgo pointer checks and compilation of
`/usr/local/bin/fastdb-server`. Thirty additional HTTP race repetitions
passed. All seven Go test packages passed with Go ASan against a
fresh native ASan/UBSan library and leak detection. The unchanged
native Release layer passed 35/35 at V108.

The tests exercised live loopback probes, HTTP methods, body/query
validation, stable JSON errors, bounded admission, cleanup after a
listen failure and shutdown before serving. A blocked native request
held its lease across a timed-out drain, completed a write, and
released ownership on retry. Its write survived registry reopen.

The executable smoke ran in a network-isolated container using
`docker run --rm -i --network none fastdb-go-test:p61-http python3 -`.
The fixture used a temporary private root and checked exit code 1 for
both missing `-dev-local` and wildcard binding. It started the built
command twice against that root with
`fastdb-server -dev-local -data-root <fixture> -listen 127.0.0.1:0`,
read the assigned address from the JSON log, checked both probes for
HTTP 200 and `{"status":"ok"}`, then sent SIGTERM and checked exit
code zero.

```sh
go test -count=1 -v ./server/httpapi
go test -race -count=30 ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p61-http .
cmake -S . -B /tmp/p61-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p61-asan --parallel 6
cmake --install /tmp/p61-asan --prefix /tmp/p61-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p61-install/include CGO_LDFLAGS=-L/tmp/p61-install/lib \
  LD_LIBRARY_PATH=/tmp/p61-install/lib go test -asan -count=1 ./...
```

## P6.1 request leases, errors and configuration (V110)

Reverified pushed `d5b49f6` on Docker Linux x86-64 with Go 1.27.4.
The baseline passed 103 Go tests and 35/35 native CTests. Added five
tests first. Their initial build failed on the missing config,
request-scoped lease, JSON and error APIs.

The final Docker target passed 108 Go tests, formatting, vet, five
full race repetitions, cgo pointer checks and server compilation.
Twenty-five additional HTTP and CLI configuration race repetitions
passed. Go ASan passed all eight packages with a fresh native
ASan/UBSan library and leak detection.

Tests verified lease acquisition before native work, release after
the callback, cancellation and invalid database name rejection,
strict request limits and response redaction. Native uncertainty
remained a distinct outcome even when joined with an I/O error.
Configuration tests exercised defaults, YAML file selection, environment
and CLI precedence, explicit false, malformed types, aliases, duplicate
keys and multiple YAML documents.

The layered executable smoke ran with
`docker run --rm -i --network none fastdb-go-test:p61-complete python3 -`.
It selected a temporary YAML file through `FASTDB_CONFIG`, supplied
the private root and development opt-in via environment variables, and
overrode the bind address and admission limit via CLI flags. It verified
both probes, explicit false overriding the environment and a clean
SIGTERM exit.

```sh
go mod tidy
go mod verify
go test -count=1 ./server/httpapi ./cmd/fastdb-server
go test -race -count=25 ./server/httpapi ./cmd/fastdb-server
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p61-complete .
cmake -S . -B /tmp/p61-complete-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p61-complete-asan --parallel 6
cmake --install /tmp/p61-complete-asan --prefix /tmp/p61-complete-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p61-complete-install/include CGO_LDFLAGS=-L/tmp/p61-complete-install/lib \
  LD_LIBRARY_PATH=/tmp/p61-complete-install/lib go test -asan -count=1 ./...
```

## P6.2 versioned database routes (V111)

Started from pushed `55a3bba` on Docker Linux x86-64 with Go 1.27.4.
The two new integration tests initially received `404` for missing
routes. Lifecycle assertions reproduced the missing open/close
handlers before those handlers were added.

Tests covered creation and listing of all three database modes,
leased native statistics isolated by instance, decimal-string
counters, rejection of caller storage paths and cross-origin
requests, registry reopen, and explicit open and close. An active
lease blocked close. After restart the persistent database kept its
ID and exposed the same revision and record count after open.

The final Docker target passed 110 Go tests, formatting, vet, five
full race repetitions, cgo pointer checking and server compilation.
Twenty-five additional database and request-lease race repetitions
passed. All eight Go packages also passed with Go ASan against a
fresh native ASan/UBSan library and leak detection.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p62-databases python3 -`.
It used a disposable registry, created and listed an LSM database,
read stats, closed it, and stopped the command via SIGTERM. After a
second startup it verified the closed status, reopened the database,
and checked its previous registration and native statistics over HTTP.

```sh
go test -count=1 -v -run VersionedDatabase ./server/httpapi
go test -race -count=25 -run 'VersionedDatabase|RequestScopedNativeLease' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p62-databases .
cmake -S . -B /tmp/p62-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/p62-asan --parallel 6
cmake --install /tmp/p62-asan --prefix /tmp/p62-install
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p62-install/include CGO_LDFLAGS=-L/tmp/p62-install/lib \
  LD_LIBRARY_PATH=/tmp/p62-install/lib go test -asan -count=1 ./...
```

## P6.2 binary KV and maintenance (V112)

Started from pushed `772eb3c` on Docker Linux x86-64 with Go 1.27.4.
The prior `fastdb-go-test:p62-databases` image passed all eight Go
packages (110 top-level tests) and 35/35 CTests. Four new HTTP tests
ran against the prior native library before production changes.
KV CRUD and batch and database flush expected success but got 404.
Database configuration expected an open-handle conflict but got 405.

The completed Release image with LZ4 and Zstd passed 35/35 CTests and
115 top-level Go tests across eight packages. Formatting, vet, five
full race repetitions, cgo pointer checks and server compilation
passed. Twenty additional focused HTTP race repetitions passed in
24.230 seconds. A fresh native ASan/UBSan build with both codecs and
leak detection passed 35/35 CTests. Go ASan passed all eight packages
against that installed library.

The real HTTP tests verify exact binary bodies and ETags, empty values,
noncanonical keys, conditional failure atomicity, scoped pagination,
HTTP byte limits, registry leases, stale delete confirmations and
recreation. Storage tests check current WAL sequence progress, paged
manifest reads, generation conflicts on compaction, a persistent-memory
checkpoint and an empty volatile catalog. The executable smoke in
`docker run --rm -i --network none fastdb-go-test:p62-complete python3 -`
used a disposable registry. It created an LSM database, PUT a binary
value, flushed and read the published table, performed CAS, restarted
the process and reopened the database, verified the CAS bytes, and
removed the database with its stable ID. Both SIGTERM exits were zero.

```sh
docker run --rm --network none fastdb-go-test:p62-databases sh -ec \
  'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
go test -count=1 -run 'VersionedKV|VersionedDatabase(Config|Maintenance)' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p62-complete .
docker run --rm --network none fastdb-go-test:p62-complete go test -race \
  -count=20 -run 'Versioned(KV|Database)' ./server/httpapi
cmake -S . -B /tmp/p62-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p62-asan-install
cmake --build /tmp/p62-asan --parallel 6
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  ctest --test-dir /tmp/p62-asan --output-on-failure
cmake --install /tmp/p62-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p62-asan-install/include CGO_LDFLAGS=-L/tmp/p62-asan-install/lib \
  LD_LIBRARY_PATH=/tmp/p62-asan-install/lib go test -asan -count=1 ./...
```

## P6.3 collection catalog routes (V113)

Started from pushed `edb2780` and reused the V112 native Release stage
with both codecs. Both new HTTP tests failed before handler changes
because collection create had no route. After implementation they
passed against an actual server with disposable native databases.

The tests verify exclusive pagination, database isolation, malformed
names and confirmation IDs, catalog revision and ID, stale confirmation,
fresh ID after recreation, closed handles and WAL reopen after server
restart. Collection drop delegates to the native conditional metadata
batch. Scheduling the existing cleanup API from the HTTP server remains open.

The final Docker Go stage passed 117 top-level Go tests across eight
packages, formatting, vet, five full race repetitions, cgo pointer
checks and server compilation. Twenty-five additional collection
HTTP race repetitions passed in 4.738 seconds. Go ASan passed all
eight packages against a fresh ASan/UBSan native library.

The executable smoke ran through
`docker run --rm -i --network none fastdb-go-test:p63-collections python3 -`.
It checked name-sorted pagination, retirement, fresh IDs, stale-ID
rejection, persisted metadata after restart and two clean SIGTERM exits.

```sh
go test -count=1 -v -run VersionedCollection ./server/httpapi
go test -race -count=25 -run VersionedCollection ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p63-collections .
cmake -S . -B /tmp/p63-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p63-asan-install
cmake --build /tmp/p63-asan --parallel 6
cmake --install /tmp/p63-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p63-asan-install/include CGO_LDFLAGS=-L/tmp/p63-asan-install/lib \
  LD_LIBRARY_PATH=/tmp/p63-asan-install/lib go test -asan -count=1 ./...
```

## P6.3 document CRUD and If-Match (V114)

Reverified pushed `520ae69` in Linux x86-64 with Go 1.27.4. The
`fastdb-go-test:p63-collections` image passed 117 top-level Go tests
and 35/35 CTests. Added five HTTP tests before implementation. They
first failed at the absent document routes with 404. After insert and
GET passed, the conditional edit tests still received 405. An index
fixture initially used a plain field name and returned invalid argument.
Using the index API's JSON Pointer `/email` made the fixture test the
intended unique-key conflict.

The final `fastdb-go-test:p63-documents` image reused the unchanged
native Release build with LZ4 and Zstd. It passed all 122 top-level Go
tests in eight packages, gofmt, vet, five complete race repetitions,
cgocheck2 and server compilation. A separate run of all 35 native
CTests passed in 14.44 seconds. The 25 focused Go race repetitions
passed in 10.331 seconds. All eight Go packages passed Go ASan
against a freshly built native ASan/UBSan library with leak detection.

The HTTP tests cover exact large JSON integers, generated and
caller-supplied IDs, invalid encodings, bounds, strict and warn schema
responses, unique-key conflicts and concurrent replacements. They
reopen WAL-only LSM and persistent-memory databases, preserving the
replacement ETag and deletion. The volatile reopen test deliberately
reuses a native revision and confirms the earlier ETag returns 412.

The executable smoke ran with
`docker run --rm -i --network none fastdb-go-test:p63-documents python3 -`.
It replaced and deleted documents in both persistent modes with only
WAL files in each manifest, killed the server with SIGKILL and opened
the same disposable registry in a fresh process. The new server read
the exact integer and replacement ETag, returned 404 for the deleted
document, rejected the stale ETag and accepted the current one. The
second process shut down cleanly on SIGTERM.

```sh
docker run --rm --network none fastdb-go-test:p63-collections sh -ec \
  'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
go test -count=1 -v -run VersionedDocument ./server/httpapi
go test -race -count=25 \
  -run 'VersionedDocument(CompetingReplacements|IfMatchAndWALReopen|ETagIncarnation)' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p63-documents .
docker run --rm --network none fastdb-go-test:p63-documents \
  ctest --test-dir /build --output-on-failure
cmake -S . -B /tmp/p63-doc-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p63-doc-install
cmake --build /tmp/p63-doc-asan --parallel 6
cmake --install /tmp/p63-doc-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p63-doc-install/include CGO_LDFLAGS=-L/tmp/p63-doc-install/lib \
  LD_LIBRARY_PATH=/tmp/p63-doc-install/lib go test -asan -count=1 ./...
```

## P6.3 document routes and cleanup (V115)

Reverified pushed `8fddc91` in the Linux x86-64 Docker image with Go
1.27.4. The prior image passed 122 top-level Go tests and 35/35 native
CTests. Four new integration tests first returned 405 for PATCH and
404 for schema, query and index routes. The cleanup test timed out before
a worker was installed. During implementation the HTTP index-create test
uncovered a cgo pointer ownership failure in collection metadata staging.
Copying the collection ID to a standalone byte array resolved the failure.
The focused cgocheck2 run passed in 6.449 seconds.

The completed Docker target reused the unchanged native Release library
with LZ4 and Zstd. All 127 top-level Go tests across eight packages,
gofmt, vet, five full race repetitions, cgocheck2 and server compilation
passed. Fifteen focused race repetitions passed in 34.779 seconds.
All eight Go packages passed Go ASan against a fresh native ASan/UBSan
build with leak detection.

The tests verify PATCH rollback, stale ETags, typed predicate failure,
mixed batch rollback, schema dry runs and historical version reopen,
incompatible schema reporting, exact query numbers, index/scan parity,
cursor scope across databases and staleness after writes, index rebuild
and drop after reopen, and bounded cleanup of a retired collection
without modifying the new incarnation.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p63-complete python3 -`.
It created a strict schema, inserted and patched a document, applied
an atomic batch, built an index, paged across separate requests, dropped
the index and verified invalidation of the index selection.

```sh
docker run --rm --network none fastdb-go-test:p63-documents sh -ec \
  'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
go test -count=1 -v -run \
  'Versioned(DocumentPatch|Schema|Query|Index)|TestServerResumesRetiredCollectionCleanup' ./server/httpapi
GOEXPERIMENT=cgocheck2 go test -count=1 -run \
  'VersionedIndex|TestServerResumesRetiredCollectionCleanup' ./server/httpapi
go test -race -count=15 -run \
  'Versioned(DocumentPatch|Schema|Query|Index)|TestServerResumesRetiredCollectionCleanup' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p63-complete .
cmake -S . -B /tmp/p63-complete-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p63-complete-install
cmake --build /tmp/p63-complete-asan --parallel 6
cmake --install /tmp/p63-complete-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p63-complete-install/include CGO_LDFLAGS=-L/tmp/p63-complete-install/lib \
  LD_LIBRARY_PATH=/tmp/p63-complete-install/lib go test -asan -count=1 ./...
```

## P6.4 bootstrap admin authentication (V116)

Started from pushed `f725cce` and its verified V115 Docker checkpoint.
Two new HTTP tests and one command configuration test were added
first. Compilation failed on the missing bootstrap configuration field.

The final `fastdb-go-test:p64-bootstrap` image ran all 130 top-level Go
tests in eight packages, formatting, vet, five full Go race repetitions,
cgocheck2 and server compilation. The separate 25-repetition focused
race check passed for the HTTP and command packages. Native CTest passed
35/35 in 14.27 seconds. All eight Go packages passed Go ASan against a
fresh ASan/UBSan native library with leak detection.

HTTP tests check missing, malformed, duplicate and mismatching
credentials, accepted bearer authentication, anonymous mutation denial,
loopback configuration and origin checks. The configuration tests check
YAML, environment and CLI precedence, including rejection when both
bootstrap credentials and the development bypass are selected.

The compiled-server smoke ran with
`docker run --rm -i --network none fastdb-go-test:p64-bootstrap python3 -`.
It generated a disposable random key, passed only its digest to the
executable through its environment, verified the conflicting-mode startup
failure, observed an anonymous 401 challenge, created a database with the
valid key and checked that the raw key was absent from the captured logs.
The service exited cleanly on SIGTERM.

```sh
go test -count=1 -v -run 'BootstrapAdmin|ServerConfiguration' \
  ./server/httpapi ./cmd/fastdb-server
go test -race -count=25 -run 'BootstrapAdmin|ServerConfiguration' \
  ./server/httpapi ./cmd/fastdb-server
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p64-bootstrap .
docker run --rm --network none fastdb-go-test:p64-bootstrap \
  ctest --test-dir /build --output-on-failure
cmake -S . -B /tmp/p64-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p64-install
cmake --build /tmp/p64-asan --parallel 6
cmake --install /tmp/p64-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p64-install/include CGO_LDFLAGS=-L/tmp/p64-install/lib \
  LD_LIBRARY_PATH=/tmp/p64-install/lib go test -asan -count=1 ./...
```

## P6.4 named keys, scoped grants and TLS (V117)

Started from pushed `262bfc4` on Docker Linux x86-64 with Go 1.27.4.
The prior image passed all 130 Go tests and 35 native CTests. Test-first
compilation failed on the missing key and grant registry accessors and
TLS configuration. The new tests cover digest-only persistence,
read/write/admin authorization, denied cross-database access, filtered
database lists, atomic grant removal, pinned registration identity,
uncertain credential issuance and HTTPS origin policy.

The `fastdb-go-test:p64-complete` build passed all 136 top-level Go tests,
formatting, vet, five full race repetitions, cgocheck2 and executable
compilation. Twenty focused race repetitions passed in all three target
packages. A fresh Go ASan run against the ASan/UBSan native library
passed all eight packages. The unchanged native Release layer passed
35/35 CTests when rerun in the final image in 14.50 seconds.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p64-complete python3 -`.
It generated an offline test certificate with Go's standard-library
certificate generator and used certificate-verified HTTPS with the
compiled command. The bootstrap admin issued a read key and granted it
one database. The key read statistics, received 403 on a maintenance
request, survived restart, and returned 401 after revocation. The
corresponding grant was removed and bearer secrets were absent from
captured server logs.

```sh
docker run --rm --network none fastdb-go-test:p64-bootstrap sh -ec \
  'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
go test -count=1 -v -run 'APIKey|AuthenticatedTLS|BootstrapAdmin|TLSConfiguration' \
  ./server/registry ./server/httpapi ./cmd/fastdb-server
go test -race -count=20 -run 'APIKey|AuthenticatedTLS|BootstrapAdmin|TLSConfiguration' \
  ./server/registry ./server/httpapi ./cmd/fastdb-server
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p64-complete .
docker run --rm --network none fastdb-go-test:p64-complete ctest --test-dir /build --output-on-failure
cmake -S . -B /tmp/p64-complete-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p64-complete-install
cmake --build /tmp/p64-complete-asan --parallel 6
cmake --install /tmp/p64-complete-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p64-complete-install/include CGO_LDFLAGS=-L/tmp/p64-complete-install/lib \
  LD_LIBRARY_PATH=/tmp/p64-complete-install/lib go test -asan -count=1 ./...
```

## P6.5 versioned request rate limiting (V118)

Started from pushed `0ea0ddf`. Four tests were added first. The
pre-implementation build failed on the missing limiter and rate
configuration. The final tests use a deterministic clock for refill,
prove concurrent admission stays inside the burst, assert that a
throttled create never reaches the registry, and check probe exemption
and YAML, environment and CLI precedence.

The `fastdb-go-test:p65-rate` image passed 140 top-level Go tests across
eight packages, formatting, vet, five full race repetitions, cgocheck2
and executable compilation. Twenty-five focused race repetitions passed
in both HTTP and command packages. All eight Go packages passed Go ASan
against a freshly built ASan/UBSan library. The native Release image
layer is unchanged from V117, which passed 35/35 CTests.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p65-rate python3 -`.
It started the compiled command with a one-request burst, received
`429` and `Retry-After: 1` for an excess create, reached the health
probe and created the database successfully once the bucket refilled.

```sh
go test -count=1 -v -run RequestRate ./server/httpapi ./cmd/fastdb-server
go test -race -count=25 -run RequestRate ./server/httpapi ./cmd/fastdb-server
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p65-rate .
cmake -S . -B /tmp/p65-rate-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p65-rate-install
cmake --build /tmp/p65-rate-asan --parallel 6
cmake --install /tmp/p65-rate-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p65-rate-install/include CGO_LDFLAGS=-L/tmp/p65-rate-install/lib \
  LD_LIBRARY_PATH=/tmp/p65-rate-install/lib go test -asan -count=1 ./...
```

## P6.5 maintenance jobs and atomic retry receipts (V119)

Started from pushed `d3ebdd7` on Docker Linux x86-64. The baseline
passed 140 top-level Go tests across eight packages and 35/35 native
CTests. Four new tests first failed to compile because the job API and
scheduler were absent.

The final `fastdb-go-test:p65-complete` image passed all 144 top-level
Go tests, formatting, vet, five full race repetitions, cgocheck2 and
server compilation. Twenty focused race repetitions passed in 18.295
seconds. Go ASan passed all eight packages with a fresh ASan/UBSan
native build and leak checking. Native Release inputs were unchanged.

Job tests verify queue backpressure, queued cancellation, active native
leases and shutdown drain, role checks and grant changes before dispatch,
database recreation conflicts and actual SSTable publication. Receipt
tests verify concurrent replay, rejection on a mismatched payload,
unsupported routes, preservation of later updates and WAL-only reopen in
LSM and persistent memory.

The built-server smoke used
`docker run --rm -i --network none fastdb-go-test:p65-complete python3 -`.
It performed a keyed typed patch, polled a real asynchronous flush to
success, inspected the published SSTable and replayed the original
document and ETag after the flush.

```sh
docker run --rm --network none fastdb-go-test:p65-rate sh -ec \
  'go test -count=1 ./...; ctest --test-dir /build --output-on-failure'
go test -count=1 -v -run 'MaintenanceJob|Idempotency' ./server/httpapi
go test -race -count=20 -run 'MaintenanceJob|Idempotency|RequestRate' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p65-complete .
cmake -S . -B /tmp/p65-complete-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p65-complete-install
cmake --build /tmp/p65-complete-asan --parallel 6
cmake --install /tmp/p65-complete-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p65-complete-install/include CGO_LDFLAGS=-L/tmp/p65-complete-install/lib \
  LD_LIBRARY_PATH=/tmp/p65-complete-install/lib go test -asan -count=1 ./...
```

## P6.6 native Prometheus scrape (V120)

Started from pushed `2d1d95d` and its complete V119 test checkpoint.
Added two scrape tests before implementation. After correcting an
unused test import, both tests received 404 on the absent route.

The final `fastdb-go-test:p66-metrics` image passed all 146 top-level
Go tests, formatting, vet, five full race repetitions, cgocheck2 and
executable compilation. Twenty-five focused metrics race repetitions
passed in 5.121 seconds. Go ASan passed all eight packages against an
ASan/UBSan native build. The cached native Release inputs were
unchanged from V119's 35-test native baseline.

HTTP tests check 401 for anonymous requests, 403 for a database-scoped
administrator and successful server administrator HEAD. They compare
native revision, memory, actual SSTable bytes and completed job count
with independent API observations. Closed registrations expose the
open gauge only. Database names, document values and job IDs are absent
from the exposition.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p66-metrics python3 -`.
It wrote and flushed binary data, compared the sampled SSTable bytes to
the real catalog and confirmed the closed-handle gauge after close.

```sh
go test -count=1 -v -run '^TestMetrics' ./server/httpapi
go test -race -count=25 -run '^TestMetrics' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p66-metrics .
cmake -S . -B /tmp/p66-metrics-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p66-metrics-install
cmake --build /tmp/p66-metrics-asan --parallel 6
cmake --install /tmp/p66-metrics-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p66-metrics-install/include CGO_LDFLAGS=-L/tmp/p66-metrics-install/lib \
  LD_LIBRARY_PATH=/tmp/p66-metrics-install/lib go test -asan -count=1 ./...
```

## P6.6 request and engine telemetry (V121)

Started from pushed `841fd60` on `main`. The existing
`fastdb-go-test:p66-metrics` image passed 146 Go tests across eight
packages and all 35 native Release tests in 13.93 seconds. Added the
native telemetry and request redaction tests first. The new suite
failed to compile because the server configuration lacked a logger.

The final `fastdb-go-test:p66-complete` image passed 148 top-level Go
tests, formatting, vet, five full race repetitions, cgocheck2 and
server compilation. Twenty focused race repetitions passed in
7.062 seconds. Go ASan passed all eight packages against the native
sanitizer build. All 35 native ASan/UBSan tests passed in 27.35 seconds.

The tests compare WAL timing, cache measurements, Bloom outcomes and
per-level gauges with values independently read from native handles.
They check request counters and latency buckets and verify log and
scrape redaction for credentials, payloads, database names, keys, query
strings, raw methods, raw paths and transport details. The executable
smoke used `docker run --rm -i --network none fastdb-go-test:p66-complete python3 -`.
It wrote, flushed and read an LSM record, scraped the request histogram,
WAL and per-level metrics, parsed JSON logs and verified clean SIGTERM
shutdown. The test used a disposable data root.

```sh
go test -count=1 -run 'TestMetrics|TestRequestMetrics' ./server/httpapi
go test -race -count=20 -run 'TestMetrics|TestRequestMetrics' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p66-complete .
cmake -S . -B /tmp/p66-complete-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p66-complete-install
cmake --build /tmp/p66-complete-asan --parallel 6
cmake --install /tmp/p66-complete-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p66-complete-install/include CGO_LDFLAGS=-L/tmp/p66-complete-install/lib \
  LD_LIBRARY_PATH=/tmp/p66-complete-install/lib go test -asan -count=1 ./...
ctest --test-dir /tmp/p66-complete-asan --output-on-failure
```

## P6.7 bounded raw JSON Lines export (V122)

Started from pushed `09d9efe` on `main`. Added four tests first. The
initial direct requests used httptest's default host or peer and saw
403. After using loopback host and peer addresses, all four reached
the absent endpoint and failed with 404.

The final `fastdb-go-test:p67-export` image passed 152 top-level Go
tests across eight packages, formatting, vet, five full race
repetitions, cgocheck2 and server compilation. Twenty focused export
race repetitions passed in 27.191 seconds. Go ASan passed all eight
packages against the ASan/UBSan native build. All 35 native Release
tests passed in 13.86 seconds.

Export tests check server and database admin access, lower-privilege
and cross-database denial, request validation, binary encodings and
empty values. The LSM case reads 70 records over multiple pages while
updates, deletes and inserts run after capture. It verifies the
snapshot revision, record revisions, order, prefix filtering, exclusion
of internal metadata and the completion checksum. The byte-limit
test verifies a terminal error and no success marker, and the cancel
test verifies a later request can acquire a snapshot.

The executable smoke used
`docker run --rm -i --network none fastdb-go-test:p67-export python3 -`.
It wrote binary values in persistent memory, restarted the process,
reopened the database, streamed a binary prefix and verified the
SHA-256 from the received record bytes. It used a disposable root.

```sh
go test -count=1 -run '^TestRawExport' ./server/httpapi
go test -race -count=20 -run '^TestRawExport' ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p67-export .
docker run --rm --network none fastdb-go-test:p67-export \
  ctest --test-dir /build --output-on-failure
cmake -S . -B /tmp/p67-export-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p67-export-install
cmake --build /tmp/p67-export-asan --parallel 6
cmake --install /tmp/p67-export-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p67-export-install/include CGO_LDFLAGS=-L/tmp/p67-export-install/lib \
  LD_LIBRARY_PATH=/tmp/p67-export-install/lib go test -asan -count=1 ./...
```

## P6.7 durable backup, restore and streaming import (V123)

Started from pushed `1961228`. The checkpoint image passed 152 Go
tests and 35 native Release tests in 14.38 seconds. The test-first
capture test failed to compile on the missing API. The backup and
import tests reached missing routes and received 404. A later test
reproduced the missing persistent checkpoint route.

The final `fastdb-go-test:p67-complete` image passed 157 Go tests,
Release CTest, formatting, vet, five full race repetitions, cgocheck2
and executable compilation. Ten focused race repetitions passed across
the cgo binding, registry and HTTP packages. Go ASan passed all eight
packages against the ASan/UBSan native build. All 35 native sanitizer
tests passed in 21.95 seconds.

Native capture tests reopen the exact committed extents in both
persistent modes after later writes, publication, source close and
LSM compaction. HTTP cases cover durable restart discovery, checkpoint
inventory, scoped grants, async backup and restore, schema and index
metadata, restore into a new name, duplicate-name and corrupted-WAL
refusal, continued writes, and atomic binary import with reopen.
Registry recovery discards abandoned backup/restore staging and an
unpublished restore while preserving a committed backup for retry.

The compiled executable smoke used
`docker run --rm -i --network none fastdb-go-test:p67-complete python3 -`.
It checkpointed persistent memory, copied the active WAL extent,
restarted, restored earlier values, verified the exported checksum,
imported bytes into LSM and wrote again to the restore. Data lived in
a disposable root.

```sh
go test -race -count=10 -run '^Test(CaptureBackup|DurableBackup|BackupPermissions|RawImport|InterruptedRestore)' \
  ./bindings/go ./server/registry ./server/httpapi
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p67-complete .
cmake -S . -B /tmp/p67-asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON \
  -DCMAKE_INSTALL_LIBDIR=lib -DCMAKE_INSTALL_PREFIX=/tmp/p67-asan-install
cmake --build /tmp/p67-asan --parallel 6
cmake --install /tmp/p67-asan
ASAN_OPTIONS=detect_leaks=1 UBSAN_OPTIONS=halt_on_error=1 \
  CGO_CFLAGS=-I/tmp/p67-asan-install/include CGO_LDFLAGS=-L/tmp/p67-asan-install/lib \
  LD_LIBRARY_PATH=/tmp/p67-asan-install/lib go test -asan -count=1 ./...
ctest --test-dir /tmp/p67-asan --output-on-failure
```

## P6.8 OpenAPI contract starter (V124)

Started from pushed `c4caa06`. The test-first request got 401 without
credentials and 404 with server administrator access while the route
was absent. The embedded contract now verifies the version, bearer
scheme, registered storage and transfer paths, media types, HEAD
response length and rejection of unsupported methods and queries.

The `fastdb-go-test:p68-openapi` image passed 158 Go tests, gofmt, vet,
five full race repetitions, cgocheck2 and executable compilation.
Twenty focused OpenAPI race repetitions passed in 1.182 seconds.
A separate checkout-mounted run passed vet, the full Go suite and
JSON syntax validation. All 35 native Release tests passed in
24.27 seconds with unchanged engine sources.

The compiled executable smoke used
`docker run --rm -i --network none fastdb-go-test:p68-openapi python3 -`.
It resolved local references, checked declared path parameters and
operation ID uniqueness, then used the contract's methods and request
media to create a persistent database, write and read binary bytes,
publish a backup and restore it to a new database in a disposable root.

```sh
go test -count=1 -run '^TestOpenAPI' ./server/httpapi
go test -race -count=20 -run '^TestOpenAPI' ./server/httpapi
python3 -m json.tool server/httpapi/openapi.json >/dev/null
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p68-openapi .
ctest --test-dir /build --output-on-failure
```

## P6.8 full contract, interactive docs and examples (V125)

Started from pushed `6f4f12d`. The prior image passed 158 Go tests and
35 native Release tests in 14.30 seconds. The test-first route probe
found missing contracts and 404s for the documentation assets and
system info. It also exposed a missing POST in the checkpoint handler's
`Allow` header. The example runner passed both existing C link targets,
then failed because the Go REST example was absent.

The completed contract contains 42 paths and 82 operations. Live tests
compare its methods with the server's route registration and `Allow`
headers. The official [dated OAI OpenAPI 3.1 schema](https://github.com/OAI/spec.openapis.org/blob/main/oas/3.1/schema/2025-11-23)
caught a preexisting description on the JSON Lines media object.
Moving the description into the schema resolved the error. The
official structural check, local reference and parameter checks and
20 request-example validations then passed. The official fixture's SHA-256
was `1b8ccc6e34234b17536f2dd0eb3597142a32bd108438cd42471a5fca4c1a07ef`.

The `docs-browser` Docker build passed all 160 Go tests, vet, five full
race repetitions, cgocheck2, and 35 native Release tests in 14.49
seconds. Twenty focused contract and docs race repetitions passed.
The final checkout also passed vet, the full Go suite, five race
repetitions and the cgocheck2 suite through a read-only mount.

The isolated Docker runs executed static and shared C SDK examples
and the Go, Python, Java and JavaScript REST clients with a scoped
write key. The raw scan confirmed all four binary writes. Chromium
loaded the explorer, rejected unauthenticated access to the contract,
loaded it with a valid key, created a database, uploaded and read
binary bytes on the real API, and cleared the key on reload. The final
mounted verification rebuilt the server from the current checkout
before repeating Chromium and all client examples. The runtime
versions were Node.js 18.20.4, Java 17.0.21.1 and Chromium 156.0.8078.129.

```sh
go test -race -count=20 -run '^TestOpenAPI|^TestInteractiveDocs' ./server/httpapi
docker build --target docs-browser --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p68-complete .
go vet ./...
go test -count=1 ./...
go test -race -count=5 ./...
GOEXPERIMENT=cgocheck2 go test -count=1 ./...
python3 tests/openapi_contract.py server/httpapi/openapi.json .fastdb-openapi-official.json
go build -o /tmp/fastdb-verified/fastdb-server ./cmd/fastdb-server
PATH=/tmp/fastdb-verified:$PATH node tests/docs_browser.mjs
PATH=/tmp/fastdb-verified:$PATH python3 tests/api_examples.py /stage/usr/local
```

## P6.9 authenticated restart and restore isolation (V126)

On `49b4730`, `TestAuthenticatedRestartAndRestoreIsolation` passed in
LSM and persistent memory. Revocation stayed effective after reopen.
The source retained its grants, document and ETag. Restore retained its
captured revision, rejected inherited grants and the source ETag, and
allowed an independent conditional write.

With the checkout mounted in `fastdb-go-test:p68-complete`, all 161 Go
tests and 35 native tests passed. Vet, five full race repetitions and
cgocheck2 passed. Twenty focused race repetitions passed in 6.656 seconds.

```sh
go vet ./...
go test -count=1 -v ./...
go test -race -count=5 ./...
go test -race -count=20 -run '^TestAuthenticatedRestartAndRestoreIsolation' ./server/httpapi
GOEXPERIMENT=cgocheck2 go test -count=1 ./...
ctest --test-dir /build --output-on-failure
```

## P6.9 live OpenAPI and API acceptance (V127)

Started from `52772ef`. The Docker daemon had no cached image.
The archived checkpoint build passed native CTest and stopped at the
Go verification command before any Go results. A temporary image
using the pinned Go and installed native SDK stages reproduced six
missing live response declarations. The final standard Dockerfile
built successfully from the checkout.

The final `fastdb-go-test:p69-complete` build passed 163 Go tests, 35
native tests, formatting, vet, five full race repetitions, cgocheck2
and server compilation. Ten focused live-contract and restart
race repetitions passed in 12.409 seconds.

The live tests loaded the authenticated OpenAPI document and compiled
its response schemas. They checked document mutations and stale ETags,
cursor pagination, scoped access and grant removal, body and query
limits, rate and concurrency saturation, and unchanged raw values
after rejection. V125's pinned official schema again validated all
42 paths, 82 operations and 20 request examples.

A compiled-server smoke restarted a server process with the same
authenticated data root in both LSM and persistent-memory modes. It
reopened the source with newer bytes and restored the older captured
binary bytes into a fresh database.

```sh
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p69-complete .
go test -count=1 -run '^TestLiveOpenAPI|^TestAuthenticatedRestartAndRestoreIsolation' ./server/httpapi
go test -race -count=10 -run '^TestLiveOpenAPI|^TestAuthenticatedRestartAndRestoreIsolation' ./server/httpapi
python3 tests/openapi_contract.py server/httpapi/openapi.json .fastdb-openapi-official.json
docker run --rm -i --network none fastdb-go-test:p69-complete python3 -
```

## P7.1 Studio shell and live API (V128)

Started from pushed `2b44b31`. The API client tests were added first
and failed with a missing module. The final lockfile install on
Node.js 24.21.0 passed five client tests and the strict TypeScript
and Vite 8.4.1 build. The tests exercise relative requests, bearer
headers, cancellation signal forwarding, recognizable HTTP errors
and malformed response handling.

Built `fastdb-go-test:p71-browser` using the existing Dockerfile
`docs-browser` target. Its server tests, client examples and API
explorer smoke passed. A temporary adaptation of
`tests/docs_browser.mjs` served the locked Studio bundle through a
loopback fixture that forwarded readiness and discovery to the actual
compiled FastDB server. In Chromium the Studio initially requested a
key, displayed live readiness, showed exactly the authorized database
after login, and cleared the credential on reload. The dark theme
persisted across reload, was rendered at a 360-pixel viewport, and
the keyboard skip link received focus. No ongoing Studio browser
runner or production bundle serving was added in this checkpoint.

```sh
cd studio
npm ci --ignore-scripts --offline --no-audit --no-fund --cache .npm-cache
npm test
npm run build
cd ..
docker build --target docs-browser --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p71-browser .
docker run --rm -i --network none -v D:/codex/fastdb:/repo:ro \
  fastdb-go-test:p71-browser node --input-type=module -
```

### P7.1 same-origin Studio and Playwright (V129)

On `43558fe`, 163 Go tests, 35 native CTest cases, five Studio unit
tests and a locked TypeScript/Vite build passed before changes. The
test-first Go build failed because `StudioDir` was missing. The first
Playwright run against the previous server rejected `-studio-dir`.
After serving was wired, two browser flows passed and the 360-pixel
layout check measured 418 pixels of document width. A bounded grid
column and wrapping navigation fixed the overflow. The finished three
flows passed three repetitions (9/9).

The final Docker Go stage passed `go vet`, 166 top-level Go tests, five
race repetitions per package, and `GOEXPERIMENT=cgocheck2`. The new Go
serving and config tests passed another 15 focused race repetitions.
The contract checker passed 45 paths, 88 operations and 20 request
examples. The spec also passed the official OpenAPI 3.1 schema with
SHA-256 `1b8ccc6e34234b17536f2dd0eb3597142a32bd108438cd42471a5fca4c1a07ef`.
The C static/shared and Go, Python, Java and JavaScript samples ran
against a live server. The authenticated API explorer smoke passed.

```sh
docker build --target studio-browser --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p71-studio .
docker run --rm --network none fastdb-go-test:p71-studio \
  node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser -- --repeat-each=3
```

### P7.2 live database dashboard (V130)

Started from `7408521`. The three test-first client cases failed with
`api.getDatabaseStats is not a function` while the five existing cases
passed. The new browser test against `fastdb-go-test:p71-studio`
timed out waiting for the database selection button after scoped login.

After implementation, eight Studio unit tests and the strict production
build passed locally and inside Docker. Four Playwright flows passed
against FastDB serving the built bundle. The dashboard case used
binary writes to verify revision and memtable changes from 1 to 2,
checked the closed response and removal of stale counters, reopened
the persistent database and confirmed the count, and verified scoped
visibility, sign-out and the 360-pixel layout. All four browser flows
passed three repetitions (12/12 in 9.7 seconds). The unchanged Go and
native layers reused the verified V129 build inputs.

```sh
cd studio
npm test
npm run build
cd ..
docker build --target studio-browser --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p72-dashboard .
docker run --rm --network none fastdb-go-test:p72-dashboard \
  node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser -- --repeat-each=3
```

### P7.2 creation wizard, configuration and lifecycle (V131)

The starting image for `155aa76` passed eight Studio unit tests and four
Playwright flows. Before implementation, both new HTTP cases failed
with `400 invalid_json` for `profile`. Both new browser flows failed on
the absent wizard or configuration controls.

The `studio-browser` Docker target passed. Its Go stage passed `go vet`, 168 top-level tests, five race
repetitions per package and `GOEXPERIMENT=cgocheck2`. HTTP tests created
all 11 supported mode/profile pairs, checked override validation, and
verified closed-handle configuration, scoped management and registration
ID guards. All 35 native CTest cases passed in 24.17 seconds. The OpenAPI
checker passed 45 paths, 88 operations and 20 request examples. The C SDK
and the four REST examples passed against the current server, as did the
authenticated documentation explorer.

Eight Studio unit tests and the strict production build passed. Using
the build served by the freshly compiled FastDB server, the six Chromium
flows passed two repetitions (12/12 in 14.2 seconds). The wizard browser
test covered every profile, all three modes, an override, duplicate-name
feedback, and keyboard focus at a 360-pixel viewport. Lifecycle coverage
verified read-only settings, confirmation, metrics changes, persistent
data after reopen, and deletion.

```sh
cd studio
npm test
npm run build
cd ..
docker build --target studio-browser --build-arg FASTDB_ENABLE_LZ4=ON \
  --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p72-complete .
docker run --rm --network none -w /work -v "$PWD:/work:ro" \
  -v "$PWD/studio/dist:/studio/dist:ro" -v "$PWD/studio/tests/e2e:/studio/tests/e2e:ro" \
  fastdb-go-test:p72-dashboard sh -c 'go build -o /tmp/fastdb-server ./cmd/fastdb-server &&
    export PATH=/tmp:$PATH && ctest --test-dir /build --output-on-failure &&
    python3 tests/openapi_contract.py server/httpapi/openapi.json &&
    python3 tests/api_examples.py /stage/usr/local && node tests/docs_browser.mjs &&
    cd /studio && node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser -- --repeat-each=2'
```

### P7.3 read-only KV explorer (V132)

On `9b48417`, both test-first client cases failed because `scanKeys`
was absent. The new browser test timed out waiting for **Browse keys**.
After implementation, corrected a Playwright row locator to search
relative to each row while retaining the binary byte assertion.

Ten Studio unit tests and the strict production build passed. The
seven Playwright flows passed two repetitions in Docker (14/14 in
19.1 seconds). Rebuilding Studio with the current source mounted in the
completed P7.2 Docker image passed the ten unit tests, the strict build
and all seven browser cases. The browser used a scoped reader and real binary writes.
It verified hex and UTF-8 prefixes, malformed hex feedback, the
exclusive continuation, the last page, empty values, and the 360-pixel
layout. The native and Go source remained at the verified V131 versions.

```sh
cd studio
npm test
npm run build
cd ..
docker run --rm --network none -w /work -v "$PWD:/work:ro" \
  -v "$PWD/studio/dist:/studio/dist:ro" -v "$PWD/studio/tests/e2e:/studio/tests/e2e:ro" \
  fastdb-go-test:p72-dashboard sh -c 'go build -o /tmp/fastdb-server ./cmd/fastdb-server &&
    cd /studio && FASTDB_SERVER=/tmp/fastdb-server \
    node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser -- --repeat-each=2'
docker run --rm --network none -v "$PWD/studio/src:/studio/src:ro" \
  -v "$PWD/studio/tests:/studio/tests:ro" fastdb-go-test:p72-complete sh -c '
    node /usr/local/lib/node_modules/npm/bin/npm-cli.js test &&
    node /usr/local/lib/node_modules/npm/bin/npm-cli.js run build &&
    node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser'
```

### P7.3 full KV inspection and editing (V133)

Reverified `82a8d1d` in Docker with ten unit tests and seven browser
flows. Test-first client cases failed on missing codecs and API methods.
The new HTTP regression failed on the absent expiration headers.
The previous bundle also failed the new browser editor cases.

The native library was rebuilt in Docker with LZ4 and Zstd enabled.
All 35 CTest cases passed in 16.01 seconds. Go vet, all Go packages,
five race repetitions per package, and `GOEXPERIMENT=cgocheck2` passed.
The OpenAPI checker passed 45 paths, 88 operations and 20 examples.
The new HTTP case verified matching GET and HEAD expiry metadata and
rejected an old incarnation after memory reopen reused its revision.

The Studio unit suite passed 13 cases and the strict build passed.
Chromium exposed a textarea label issue and CRLF byte loss during a
format switch. Explicit labeling and keeping original draft bytes beside
the normalized display fixed those regressions. All nine browser
flows then passed twice (18/18 in 24.1 seconds). They exercised full
binary reads, exact large JSON integers and CRLF preservation,
scoped read-only access, absent-only creation, stale replacement and
deletion, reload, and observed TTL expiration.

Commands inside the `fastdb-go-test:p72-complete` Docker image with the
current repository mounted at `/work` and Studio sources and tests mounted
under `/studio`. The runs used `--network none` and disposable databases.

```sh
cd /work
cmake -S . -B /tmp/native -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/native --parallel 6
export CGO_CFLAGS=-I/work/include CGO_LDFLAGS=-L/tmp/native LD_LIBRARY_PATH=/tmp/native
ctest --test-dir /tmp/native --output-on-failure
go vet ./...
go test -count=1 ./...
go test -race -count=5 ./...
GOEXPERIMENT=cgocheck2 go test -count=1 ./...
python3 tests/openapi_contract.py server/httpapi/openapi.json
go build -o /tmp/fastdb-server ./cmd/fastdb-server
cd /studio
node /usr/local/lib/node_modules/npm/bin/npm-cli.js test
node /usr/local/lib/node_modules/npm/bin/npm-cli.js run build
FASTDB_SERVER=/tmp/fastdb-server node /usr/local/lib/node_modules/npm/bin/npm-cli.js run test:browser -- --repeat-each=2
```

### P7.4 collection and document browsing (V134)

On `958f26a`, the two test-first client cases failed on the missing
collection API. The new browser case timed out on the absent collection
control after successfully creating its real fixtures. The final
15 Studio unit tests and the strict production build passed locally
and in Docker.

The live browser case used a scoped reader with an empty collection and
a collection containing 26 documents. It verified that a 25-row page
carried a server cursor to the last document, the final page stopped
pagination, revisions were displayed, and sign-out cleared the view.
The UI stayed within a 360-pixel viewport. All ten Playwright flows
passed twice (20/20 in 27.4 seconds). The native and Go sources
remained at their V133 verified versions.

Use the V133 Docker CMake, server build and Studio commands with the
current `studio/src` and `studio/tests` mounted. Run
`npm test` and `npm run build` from `studio` for the local checks.

### P7.4 document inspection and editing (V135)

On `1a35d42`, a fresh Docker build passed 15 Studio unit tests and all
ten existing browser flows. Test-first unit cases failed on the missing
document client. The two new browser cases timed out waiting for the
absent inspection and creation controls.

The final production bundle passed 17 unit tests and the strict
TypeScript build. All twelve browser flows passed twice in Docker
against the compiled FastDB server. The new tests verified exact large
JSON integers, scoped read-only inspection, inline array editing,
escaped JSON Pointer paths, JSON Patch and typed operators. They also
covered strict-mode violations, retained warn-mode insert feedback,
successful replacement and deletion, and stale edits/deletes followed
by reload. The native and Go sources were unchanged from V133.

Run the V133 CMake, Go server build and Studio commands from the
`fastdb-go-test:p72-complete` image with the current checkout mounted.
The focused browser run used `npm run test:browser -- document-editor`.

### P7.5 active schema and sample dry-run (V136)

On `d13abfc`, the new client case failed on the missing schema API.
The browser test reached its collection and timed out on the missing
schema control. The final build passed 18 unit tests locally and in
Docker, along with the strict TypeScript and Vite production build.

The new Chromium test used a scoped reader and a strict collection
policy. It checked the schema source, mode and revision, dry-ran an
invalid sample with an instance path and a valid sample, and verified
an empty collection and active schema version 1 afterward. The full
suite passed 26/26 browser runs across two repetitions (35.8 seconds).
Use the V133 Docker CMake, Go server build and Studio commands with the
current Studio sources and tests mounted.

### P7.5 schema history and guarded publication (V137)

Rebuilt `70b0571` in Docker. The previous checkpoint passed 18 unit
tests and 13 browser flows. The new client test exposed missing
historical route selection, the HTTP guard test received 400 for the
unknown fields, and the new browser flow stopped at the absent editor.

After implementation the HTTP guard test rejected both a stale
compatibility preview and a replaced collection. The same test
then published to the reviewed current collection. Go vet, all Go
tests, five race repetitions and `GOEXPERIMENT=cgocheck2` passed.
OpenAPI verification passed for 45 paths, 88 operations and 20 examples.

The final production build passed 19 Studio unit tests and all 14
browser flows twice (28/28 in 41.5 seconds). The browser exercised
invalid JSON, strict-mode compatibility paths, required confirmation,
preserved drafts, stale dataset and active schema conflicts, successful
publication, and retrieval of an older boolean schema. A real query
verified the affected records kept their values during the policy change.

In the `fastdb-go-test:p72-complete` image, use the V133 CMake compile,
Go vet/test/race/cgocheck2 and Studio test commands with the current
sources mounted. The focused commands were
`go test -count=1 -run TestSchemaPublicationChecksReviewedSnapshotAndCollection -v ./server/httpapi`
and `npm run test:browser -- schema-viewer`.

### P7.6 query workspace and explain (V138)

On `c1fdbb0`, the test-first client case failed on the missing
explain method and the new browser test timed out on the absent
query workspace control. The final build passed 20 unit tests locally
and in Docker, with the strict TypeScript and Vite production build.

The new browser flow ran a scoped collection query at 360 pixels.
It verified malformed JSON feedback, a live sort strategy and
effective order, projected results with an exact large integer, real
scan counters, and notice of additional matches. All fifteen
Playwright flows passed twice (30/30 in 41.3 seconds). Use the
V133 Docker CMake, Go build and Studio commands with the current
Studio sources and tests mounted.

### P7.6 query pagination and index jobs (V139)

Rebuilt `92c190d` before editing. The baseline passed 20 Studio unit
tests, the strict production build and 15 browser flows. The test-first
regressions exposed the missing query continuation and index controls,
and the synchronous 201 response when an index job was requested.

The updated query flow traversed a real continuation, rejected a cursor
after a write, and restarted against current data. The index flow
verified scoped reads, a real failed unique build, successful creation
and rebuild with a fresh index ID, a query using that index, and drop
confirmation. HTTP regressions checked that queued work rejects a
recreated collection and that an old schema review fails after a volatile
database reopens with the same collection ID and revision.

The three focused HTTP tests, `go vet ./...`, `go test -count=1 ./...`,
`go test -race -count=5 ./...`, and
`GOEXPERIMENT=cgocheck2 go test -count=1 ./...` passed. The OpenAPI
contract check passed for 45 paths, 88 operations and 20 examples.

The production bundle passed 22 Studio unit tests and all 16 browser
flows twice (32/32 in 53.5 seconds). The V133 CMake build and Studio
commands ran in `fastdb-go-test:p72-complete`, with current server,
Studio sources and tests mounted. Browser repetitions used
`npm run test:browser -- --repeat-each=2`.

### P7.7 live storage catalog (V140)

On `3851ec6`, the test-first unit cases failed because the storage
method was absent. The browser regression created real manifest
entries and timed out waiting for the absent catalog control. The
fixture writes again after flush to create an active WAL.

The implemented client validated registration scoping, exact
64-bit decimal metadata, offset/generation continuity and malformed
responses. At 360 pixels the live browser compared an SSTable's
ID, bytes and level with the authenticated `/storage` response,
checked the active WAL and a persistent-memory checkpoint, and
verified the volatile-mode message.

`npm test` and `npm run build` passed locally and in the V139 Docker
workflow with current sources. The build passed 24 unit tests and
all 17 browser flows twice (34/34 in 48.2 seconds) using
`npm run test:browser -- --repeat-each=2`.

### P7.7 ranges, metrics and compaction publications (V141)

Rebuilt `2a5f72d` in the Docker image described in V139. All 35 native
tests and the 17 existing browser flows passed. The new HTTP test
failed on missing WAL and memtable measurements before implementation.

The native fault case verified no publication after rename failure,
the exact committed files after retry, continued reporting when
reclamation failed after a later publish, and empty telemetry after
reopen. The HTTP test checked binary min/max keys, delta in WAL and
memtable gauges after flush, physical record/tombstone counts, actual
inputs and outputs, 409 for a stale generation, and 404 for the old
file in the current generation. The browser compared live input/output
IDs, waited for bounded polling, and inspected the output's range.

Release `ctest --test-dir /tmp/native --output-on-failure` passed all
35 tests. The Debug ASan/UBSan build with non-PIE test executables
passed the four cases selected by `-R "storage_stats|compaction|background_flush"`.
`go vet ./...`, `go test -count=1 ./...`, `go test -race -count=5 ./...`,
and `GOEXPERIMENT=cgocheck2 go test -count=1 ./...` passed. OpenAPI
validation covered 46 paths, 90 operations and 20 examples.
`npm test` passed 24 cases, `npm run build` passed, and Chromium
passed the 18 flows twice (36/36 in 52.8 seconds).

### P7.8 confirmed storage maintenance (V142)

On `75001f5`, the test-first HTTP case showed an asynchronous flush
returning 202 for a stale registration ID. The browser case timed
out waiting for the Maintenance panel. The corrected server rejects
stale or malformed IDs at admission and accepts the selected ID.

The live browser checked scoped read access, cancellation of the
confirmation, and actual successful flush, compact and checkpoint
jobs. It matched each job ID with the server response and verified
disk artifacts. The first run could observe the previous job's
terminal status while submitting a new operation. The final
regression explicitly waits for the new operation and terminal state.

In the V139 Docker workflow, `go vet ./...`, `go test -count=1 ./...`,
`go test -race -count=3 ./...`, and the OpenAPI check passed. The
Studio unit suite passed 24 tests and the production build passed.
`npm run test:browser -- --repeat-each=2` passed all 19 browser
flows twice (38/38 in 1.0 minute).

### P7.8 backups, transfers and permissions (V143)

On `1846506`, the production build, 24 unit tests and 19 live browser
flows passed. New Playwright cases timed out on absent admin controls.
The new HTTP case received 400 for the unknown grant precondition.

The final runs verified a real durable backup, a rejected restore
to an existing name and a successful restore with the captured
binary bytes in a new database. A prefixed export round-tripped
binary data through the file upload, and an incomplete import made
no changes. The client unit case verified exact streamed bytes and
rejected a missing trailer, checksum mismatch, trailing data and
server terminal error. A named key gained write access, then lost it
after removal. Stale grants could not overwrite an intervening edit.

The V139 Docker workflow passed `go vet ./...`, `go test -count=1 ./...`,
`go test -race -count=3 ./...`, `GOEXPERIMENT=cgocheck2 go test -count=1 ./...`,
and the OpenAPI contract for 46 paths, 90 operations and 20 examples.
Studio passed 25 unit tests, the strict production build, and all 22
browser flows twice (44/44 in 1.4 minutes).

### P7.9 real server restart lifecycle (V144)

On `9a52b00`, the new browser case created a memory database and
seeded all three modes before failing on the absent fixture restart
method. The fixture now requires a clean process exit before
launching a new server against the same temporary root.

The scenario reopened the unchanged registrations through Studio,
checked persisted binary bytes in LSM and persistent memory, and
verified that the memory database was empty. The same scoped reader
still saw only its granted registration. A wrong delete confirmation
left the action disabled, and the correct confirmation deleted the
selected registration.

The V139 Docker workflow rebuilt the native engine, actual server
and production bundle. The focused
`npm run test:browser -- restart-lifecycle --repeat-each=3` passed
all three runs. The complete `npm test` and `npm run build` passed,
and `npm run test:browser -- --repeat-each=2` passed all 23 flows
twice (46/46 in 1.3 minutes).

### P7.9 real browser acceptance (V145)

Rebuilt `8fbf5da` in the V139 Docker workflow. The checkpoint passed
all 23 existing browser flows. The new mobile administration test
passed on the baseline UI. It exercises real backup creation, restore
confirmation, a bounded export error without a download and a stale
permission edit, with dialog geometry and keyboard focus assertions.
The schema history test now publishes version one through Studio.

| UI E2E requirement | Live Playwright evidence under `studio/tests/e2e` |
|---|---|
| Login, scoping, responsive and error states | `studio.spec.mjs`, `dashboard.spec.mjs`, `administration.spec.mjs` |
| Mode creation, configuration and confirmed deletion | `database-management.spec.mjs`, `restart-lifecycle.spec.mjs` |
| Binary KV CRUD, scans and revision conflicts | `kv-editor.spec.mjs`, `kv-explorer.spec.mjs` |
| Schema creation, validation, nested edits and stale policies | `schema-viewer.spec.mjs`, `document-editor.spec.mjs` |
| Query, pagination, explain and persistent indexes | `query-workspace.spec.mjs`, `index-management.spec.mjs` |
| Flush, compaction, checkpoints and real storage | `maintenance.spec.mjs`, `storage-catalog.spec.mjs` |
| Backup, restore, raw transfer and permissions | `administration.spec.mjs` |

`npm test` passed 25 client cases and `npm run build` passed the
strict TypeScript and Vite build. TypeScript also passed
`--noEmit --noUnusedLocals --noUnusedParameters --noFallthroughCasesInSwitch --noImplicitReturns --allowUnreachableCode false`.
`node --check` passed for all browser test modules. Against the rebuilt
server, `npm run test:browser -- --repeat-each=2` passed all 24 flows
twice (48/48 in 1.4 minutes).

### P7.10 standalone server container (V146)

On `9d1ad09`'s base Dockerfile, the test-first build failed because
`server-runtime` did not exist. After implementation both image
variants built with all 35 Release native tests passing per variant.
The smoke's first run exposed Docker's use of stderr for application
errors. Capturing both streams allowed the startup failure assertion
to check the actual log.

```sh
docker build --target server-runtime -t fastdb-server-smoke:p710-default .
node tests/server_container_smoke.mjs fastdb-server-smoke:p710-default
docker build --target server-runtime --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-server-smoke:p710 .
node tests/server_container_smoke.mjs fastdb-server-smoke:p710
docker build --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-native-smoke:p710 .
docker run --rm --network none fastdb-native-smoke:p710 --help
docker build --target go-test --build-arg FASTDB_ENABLE_LZ4=ON --build-arg FASTDB_ENABLE_ZSTD=ON -t fastdb-go-test:p710 .
```

Both server smoke runs passed on Docker Desktop's Linux engine.
The smoke checks UID 10001, the readiness health state, refusal to
start without configured authentication, anonymous API refusal,
same-origin production assets, read-only root operation and a clean
SIGTERM exit. Its replacement container reopens the same named volume
and verifies exact binary records in LSM and persistent memory. The
native CLI help ran successfully. The Docker Go stage passed gofmt,
vet, all packages, five race repetitions and `cgocheck2`.

### P7.10 Compose TLS and persistence (V147)

On `6de6c14`, both V146 standalone smoke runs passed. The test-first
Compose invocation failed because `compose.yaml` did not exist.
The final definition published HTTPS to host loopback and mounted a
private configuration directory and a named data volume. Readiness
used a CA-validated HTTPS request. The deployment guide's local
certificate also passed OpenSSL IP SAN verification.

```sh
node tests/compose_smoke.mjs fastdb-compose-verify:p710 --build
node tests/compose_smoke.mjs fastdb-server-smoke:p710
```

Both runs passed on Docker Desktop Linux with Compose v5.7.0. The first
built the default image through Compose. The second used the existing
dual-codec image. The smoke verifies health, a trusted same-origin
Studio bundle, actual authenticated HTTPS requests, untrusted-root and
hostname rejection, wrong-Origin refusal and anonymous API refusal.
It checks the non-root, read-only and capability settings on the
service. Exact binary values published to SSTables or checkpoints
and values written afterward to the WAL survived a Compose service
restart and replacement container using the same volume. The
intermediate `docker compose stop` left exit status zero.

### P8.1 installed SDK and Release compilers (V148)

On `243551e`, `ctest --test-dir /build -R '^fastdb_installed_package$' --no-tests=error`
returned exit 8 in the previous test image. After registration the new
case built the two external C examples with the staged package and
verified their binary-key round trips. The shared example ran with
`LD_LIBRARY_PATH` and `LD_PRELOAD` unset.

In Linux containers with GCC 12.2.0 and Clang 14.0.6, each using a fresh
temporary build directory and a read-only checkout, the following passed:

```sh
# GCC container
CC=gcc cmake -S . -B /tmp/native -DCMAKE_BUILD_TYPE=Release -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/native --parallel 6
ctest --test-dir /tmp/native --output-on-failure --no-tests=error

# Separate Clang container
CC=clang cmake -S . -B /tmp/native -DCMAKE_BUILD_TYPE=Release -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/native --parallel 6
ctest --test-dir /tmp/native --output-on-failure --no-tests=error
```

Both compilers passed all 36 cases with the project's warnings as errors.
Using `docker build --target server-runtime -t fastdb-compose-verify:p81 .`
verified the default codec-disabled build and 36/36 CTest cases.
`node tests/compose_smoke.mjs fastdb-compose-verify:p81` passed the
TLS, health, named-volume and restart checks on that rebuilt image.

### P8.1 native compiler matrix (V149)

Mounted `cfeae72` read-only in Linux containers using Debian GCC
12.2.0, Clang 14.0.6 and CMake 3.25.1. Each profile configured and
built from scratch with warnings as errors. The enabled Clang
Release run repeated the V148 checkpoint.

```sh
profile() {
    CC="$1" cmake -S . -B "/tmp/$4" -DCMAKE_BUILD_TYPE="$2" \
        -DFASTDB_ENABLE_LZ4="$3" -DFASTDB_ENABLE_ZSTD="$3" &&
    cmake --build "/tmp/$4" --parallel 4 &&
    ctest --test-dir "/tmp/$4" --output-on-failure --no-tests=error
}
profile clang Release OFF clang-release-off
profile clang Release ON clang-release-on
profile gcc Debug OFF gcc-debug-off
profile gcc Debug ON gcc-debug-on
profile clang Debug OFF clang-debug-off
profile clang Debug ON clang-debug-on
```

All six profiles passed 36/36 tests, for 216 total executions. The
installed-package test ran the separate static and shared clients in
every profile. V148 supplies the GCC Release evidence. Its GCC and Clang
versions match V149's local versions. The Ubuntu CI workflow selects
GCC 13 and Clang 18.

### P8.2 seeded differential model (V150)

On `327eea8`'s prior test image,
`ctest --test-dir /build -R '^fastdb_differential$' --no-tests=error` exited
with status 8 for the absent case. The new executable compares FastDB
against an independent sorted array of binary keys, values, deadlines and
revisions. It runs the same seeded workload in all three modes and
checks point results, bounded scan pages, snapshot time, CAS and
conditional batches. The persistent modes also execute maintenance and
reopen with the reference state intact.

The native suites were run in separate Linux containers with a read-only
checkout, each configured under `/tmp/model` and built with
`cmake --build /tmp/model --parallel 4`. GCC 12.2.0 used Release with
LZ4 and Zstd enabled. Clang 14.0.6 used Debug with both codecs disabled.
`ctest --test-dir /tmp/model --output-on-failure --no-tests=error`
passed 37/37 in each build.

| Seed | Steps per mode | Modes passed | Final revision per mode |
|---|---:|---:|---:|
| `0x92a64e73` | 1,024 | 3 | 442 |
| `0x4d595df4` | 1,536 | 3 | 699 |

The default run used
`ctest --test-dir /tmp/model -R '^fastdb_differential$' -V --no-tests=error`.
The second seed used `/tmp/model/tests/fastdb_differential 0x4d595df4 1536`
in the GCC Release build. The GCC Debug build with
`-DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie` passed the
same default-seed case in 18.52 seconds with `ASAN_OPTIONS=detect_leaks=1`.
The Clang sanitizer build could compile but could not link because
this image lacks the Clang ASan runtime archives.

These runs verify the bounded starter. The G08 acceptance run requires
at least one million model steps with the seed and actual results recorded.

### P8.2 million-operation differential run (V151)

Checked `ca59392` in a network-disabled Linux container with the checkout
mounted read-only and a disposable 512 MiB tmpfs at `/tmp`. The host
kernel was Linux 6.18.58.1 under WSL2 on x86-64. The compiler was Debian
GCC 12.2.0. Persistent modes used synchronous WAL settings and exercised
maintenance and reopen on the same filesystem.

```sh
CC=gcc cmake -S . -B /tmp/model -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/model --target fastdb_differential --parallel 4
ctest --test-dir /tmp/model -R '^fastdb_differential$' -V --no-tests=error
time -p stdbuf -oL /tmp/model/tests/fastdb_differential 0x4d595df4 4096
time -p stdbuf -oL /tmp/model/tests/fastdb_differential 0x4d595df4 400000
```

The default CTest passed with 1,024 steps per mode and seed `0x92a64e73`.
The pilot using `0x4d595df4` passed with final revision 1844 in each mode
in 0.34 seconds. The release run exited 0 after 33.09 seconds elapsed,
24.35 seconds user CPU and 8.66 seconds system CPU.

| Mode | Seed | Model steps passed | Final revision |
|---|---|---:|---:|
| Memory | `0x4d595df4` | 400,000 | 180210 |
| Persistent memory | `0x4d595df4` | 400,000 | 180210 |
| LSM | `0x4d595df4` | 400,000 | 180210 |

The model compared a native point result at every step and also checked
TTL, snapshot time, CAS, conditional batches, scan pages and reopen.
The release run passed all 1,200,000 steps. A separate full build with
the same compiler and options passed 37/37 in 1.29 seconds using
`ctest --test-dir /tmp/native --output-on-failure --no-tests=error`.

### P8.3 concurrent LSM stress starter (V152)

On the older `fastdb-go-test:p710` image, CTest exited 8 for the missing
`fastdb_lsm_stress` case before its registration. The new case was
built from `5c12593` plus the test and its CMake registration. Four
writers update disjoint binary key pairs in synchronous batches. A
reader checks sorted coverage, pair values, adjacent revisions, and
monotonic progress. Phase barriers let foreground flush and compaction
run during the second half of each write phase. After quiescing the
workers, the test checks the global revision and verifies every pair's
final value and exact member revisions after close and reopen.

The Linux x86-64 WSL2 container used overlayfs. Run the commands below
from the read-only checkout in `fastdb-native-toolchain:p81-clang`.

```sh
profile() {
    CC="$1" cmake -S . -B /tmp/stress -DCMAKE_BUILD_TYPE="$2" \
        -DFASTDB_ENABLE_LZ4="$3" -DFASTDB_ENABLE_ZSTD="$3" &&
    cmake --build /tmp/stress --parallel 4 &&
    ctest --test-dir /tmp/stress -R '^fastdb_lsm_stress$' -V \
        --repeat until-fail:5 --no-tests=error &&
    ctest --test-dir /tmp/stress --output-on-failure --no-tests=error
}
# Use a fresh container per profile.
profile gcc Release ON
profile clang Debug OFF
```

Each focused run passed 1,024 batches (2,048 writes) and 128 scans,
with nine flush publications, 54 compaction publications, and final
revision 2056. The FD count returned to its baseline after both closes.

| Profile | Focused runs passed | Full suite passed | Process peak RSS (KiB) | Highest sampled engine charge (bytes) | Highest sampled process FD count |
|---|---:|---:|---:|---:|---:|
| GCC 12.2 Release | 5/5 | 38/38 | 2,548–2,616 | 347,922 | 9 |
| Clang 14.0.6 Debug | 5/5 | 38/38 | 2,580–2,648 | 347,820 | 10 |

The five overlayfs repeats took 28.00 seconds with GCC and 27.58 seconds
with Clang. The full suites took 67.65 and 68.00 seconds respectively.
The samples use the `memory_bytes` field from `fastdb_stats` and
`/proc/self/fd` after scans and around reopen. The limits were 2,097,152 engine bytes and 20
engine FDs, with four baseline process FDs. The RSS measurement is the
Linux `getrusage` process high-water mark. Engine bytes and FD counts
are sampled observations. The four writers use eight live keys.

The GCC Debug TSan build in the same image used a disposable tmpfs and
the V062 container mapping workaround (`--security-opt seccomp=unconfined`).

```sh
CC=gcc cmake -S . -B /tmp/stress-tsan -DCMAKE_BUILD_TYPE=Debug \
    -DFASTDB_SANITIZER=thread -DCMAKE_EXE_LINKER_FLAGS=-no-pie
cmake --build /tmp/stress-tsan --target fastdb_lsm_stress --parallel 4
TSAN_OPTIONS=halt_on_error=1 setarch x86_64 -R ctest --test-dir /tmp/stress-tsan \
    -R '^fastdb_lsm_stress$' -V --repeat until-fail:5 --no-tests=error
```

TSan passed five executions in 0.84 seconds with no race reports.
G09 still requires the sustained concurrency and larger-than-budget
merge measurement.

### P8.3 sustained stress and bounded merge (V153)

Rebuilt `cd409bb` in Docker. Both existing cases passed. The original
read-view fixture merged 300,067 input bytes under a 262,144-byte cap.
The first scaled merge attempt hit the expected table-layout assertion
because flat metadata split the large run. The release fixture uses
partitioned SSTables, keeps the last eight flushes in L1, and requires
exactly two inputs (one L1 and one L2), each at least twice the engine
cap. It asserts the combined input and output sizes both exceed ten
times the cap. The small CTest workloads remain the defaults.

Run in a clean `fastdb-native-toolchain:p81-clang` Linux container with
the repository mounted read-only. The measured system used an Intel
Core i5-12450H and Linux 6.18.58.1 under WSL2 on x86-64. The primary
build used GCC 12.2.0, both codecs enabled, and `/tmp` on a 512 MiB
tmpfs. The fixtures use synchronous WAL and uncompressed SSTables.

```sh
CC=gcc cmake -S . -B /tmp/p83 -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p83 --parallel 4
ctest --test-dir /tmp/p83 --output-on-failure --no-tests=error
/tmp/p83/tests/fastdb_lsm_stress --release
/tmp/p83/tests/fastdb_read_view --large-merge
```

The full GCC Release suite passed 38/38 in 1.42 seconds. A fresh
codec-disabled Clang 14.0.6 Debug build ran the same full CTest suite
and passed 38/38 in 1.81 seconds. The release merge was also rebuilt and
repeated on Docker overlayfs with the GCC flags above.

| Release workload | Filesystem | Elapsed (s) | Peak process RSS (KiB) | Highest sampled engine bytes / limit | Highest sampled process FDs / baseline / engine limit |
|---|---|---:|---:|---:|---:|
| Concurrent LSM | tmpfs | 24.477 | 1,676 | 347,930 / 2,097,152 | 9 / 3 / 20 |
| Two-input L1/L2 merge | tmpfs | 1.741 | 11,512 | 1,037,232 / 1,048,576 | 9 / 3 / 10 |
| Two-input L1/L2 merge | overlayfs | 7.863 | 11,596 | 1,037,232 / 1,048,576 | 9 / 3 / 10 |

- Stress uses 1,024 phases, four writers, a reader and a maintenance
  thread. The deterministic phase schedule has 16 groups, 512 batches
  per writer per half and 16 scans per half. It has no RNG seed.
  All 4,194,304 batches (8,388,608 mutations) and 32,768 scans passed.
  The engine published 1,025 flushes and 6,150 compactions. Reopen
  matched all 128 live keys and revisions at global revision 8388736.
- The merge loaded 1,536 seeded binary records and checked that catalog
  bytes matched the statistics from the actual published job.
  Compaction consumed 12,667,372 bytes and published 12,650,737 bytes
  in both runs. The timed interval from launching the merge thread to
  join, including gated foreground operations, was 0.103 seconds on
  tmpfs and 0.259 seconds on overlayfs. Engine charge rose from 208,868
  to 686,024 bytes after opening the merge workspace. With a pinned
  snapshot and merge, 42 foreground batches of two 4 KiB values fit.
  The next batch returned `LIMIT_EXCEEDED`, with both keys absent and
  the revision and charged bytes unchanged. Concurrent maintenance
  returned `BUSY`. Reopen verified the accepted WAL batches, rejected
  keys, both deletions, surviving values and global revision 1657.

The RSS numbers are Linux `getrusage` high-water marks for the test
process. Engine charge and FDs are maximum observations from stress
scan samples or the controlled merge gate. Both tests checked FD return
to baseline after close. Engine charge, libc allocations and OS page
cache use different accounting.

### P8.4 WAL rotation crash starter (V154)

At `ce08888`, CTest returned a nonzero status after reporting the new
`fastdb_rotation_crash` case absent. The registered test crosses five
boundaries with a 410-byte WAL segment in LSM and persistent memory.
The retained batch fills the old WAL enough that the next conditional
batch requires rotation. That batch deletes a key from the old WAL
and inserts a binary value in the new WAL. A pipe tells the parent when
the child is paused at the selected boundary. The parent sends SIGKILL,
checks the child's exit status, and opens the database again.

| Boundary | Recovered conditional batch in both modes | Referenced WALs |
|---|---|---:|
| Before the new WAL header write | Absent, revision 2 | 1 |
| Before replacing the rotation manifest | Absent, revision 2 | 1 |
| After a short write of the new batch frame | Absent, revision 2 | 2 |
| After the full frame write, before WAL sync | Complete, revision 4 | 2 |
| After the synchronous API acknowledgment | Complete, revision 4 | 2 |

The pre-sync case permits either complete atomic outcome. Linux retained
the fully written frame in all observed runs. Every case verifies the
older acknowledged data, the corresponding presence or absence of both
batch effects, and the exact next revision after a successful write and
second reopen. This exercises process termination on Linux while the
kernel stays up. The pre-sync observation supplies no power-loss result.

```sh
CC=gcc cmake -S . -B /tmp/p84 -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p84 --parallel 4
ctest --test-dir /tmp/p84 -R '^fastdb_rotation_crash$' -V \
    --repeat until-fail:5 --no-tests=error
ctest --test-dir /tmp/p84 --output-on-failure --no-tests=error
```

GCC 12.2.0 Release passed the focused case five times on tmpfs (0.05 s).
A fresh codec-disabled GCC Release build passed five repetitions on
overlayfs (2.38 s), for 100 focused process kills across both filesystems.
GCC Release and codec-disabled Clang 14.0.6 Debug passed 39/39 in full
tmpfs suites, taking 1.38 and 1.61 seconds respectively. The broader
P8.4 crash and injected filesystem failure matrix remains open.

### P8.4 crash recovery and filesystem fault matrix (V155)

Rebuilt `18ddd49` in the `fastdb-native-toolchain:p81-clang` Linux
container. The checkpoint passed 21/21 recovery-labeled and 17/17
fault-labeled tests on tmpfs. Extended the existing rotation regression
first. Its synchronous pilot passed on the existing engine. The first
async loss pilot passed in LSM and stopped on an invalid test-only
manifest limit in persistent memory. Corrected the fixture to use a
valid manifest inspection limit and reran all profiles. No production
code change was required.

Each execution of `fastdb_rotation_crash` uses a fresh database per
scenario and runs 20 process-kill scenarios (including two modeled
async losses) and 16 returned filesystem fault scenarios. Both
persistent modes execute each row. The fixture verifies the old
acknowledged record, both conditional batch effects, the WAL count,
the global revision, and a new durable write across two reopens.

| Returned fault | API result | Recovered conditional batch |
|---|---|---|
| EIO syncing old WAL before sealing | `COMMIT_UNCERTAIN` | Absent |
| ENOSPC writing the new WAL header | `IO_ERROR` | Absent |
| EIO syncing the new WAL header | `IO_ERROR` | Absent |
| EIO replacing the rotation manifest | `IO_ERROR` | Absent |
| EIO syncing the directory after manifest replacement | `COMMIT_UNCERTAIN` | Absent |
| ENOSPC after a short write of the new frame | `COMMIT_UNCERTAIN` | Absent |
| EIO syncing the fully written frame | `COMMIT_UNCERTAIN` | Complete in observed runs |
| EINTR after a short write of the new frame | `OK` | Complete |

For `IO_ERROR` rows, the still-open handle retains the prior values.
For `COMMIT_UNCERTAIN` rows, the test asserts rejection of subsequent
reads, writes and mode-appropriate maintenance, and an uncertain close.
An async child acknowledges the batch with zero frame syncs. A normal
process-kill test recovers the whole batch. The loss variant truncates
only the final WAL frame in the disposable fixture to model a permitted
loss, then verifies that neither mutation survives and all earlier
acknowledged data remains. The test does not emulate a host power cut.

| Matrix area | Verified native coverage |
|---|---|
| WAL creation, sealing, manifest replacement, directory sync, append, sync and acknowledgment | `fastdb_rotation_crash`, `fastdb_wal_set`, `fastdb_crash`; both persistent modes in the public rotation case |
| Memtable freeze, WAL rotation and newer writes during output build | `fastdb_background_flush`; SIGKILL with arena off/on, plus injected worker failures |
| Output write, output sync/rename, manifest edit and obsolete cleanup | `fastdb_public_crash` (36 scenarios across flush, checkpoint, leveled and tiered compaction); `fastdb_lsm_fault` verifies authoritative state after injected failures |
| Short reads/writes, EINTR, ENOSPC, EIO and allocation failures | `fastdb_filesystem`, `fastdb_rotation_crash`, `fastdb_wal`, `fastdb_alloc_failure`, `fastdb_lsm_fault` |
| Missing files, invalid lengths, truncated tails and bad checksums | `fastdb_wal`, `fastdb_wal_set`, `fastdb_manifest`, `fastdb_sstable_reader`, `fastdb_sstable_codec`, `fastdb_flush`, `fastdb_lsm`, `fastdb_persistent_memory` |

The following commands used the GCC 12.2 Release configuration with
both codecs enabled on kernel Linux 6.18.58.1 under WSL2 x86-64. The
focused repeats and labeled suites used overlayfs. The full suite
used a separate container with tmpfs. A fresh codec-disabled Clang 14
Debug build also ran the full tmpfs suite.

```sh
CC=gcc cmake -S . -B /tmp/p84 -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
cmake --build /tmp/p84 --parallel 4
ctest --test-dir /tmp/p84 -R '^fastdb_rotation_crash$' -V \
    --repeat until-fail:5 --no-tests=error
ctest --test-dir /tmp/p84 -L recovery --output-on-failure --no-tests=error
ctest --test-dir /tmp/p84 -L fault --output-on-failure --no-tests=error
ctest --test-dir /tmp/p84 --output-on-failure --no-tests=error
```

Overlayfs passed five focused repeats in 7.54 seconds (100 process kills
and 80 returned-fault scenarios), then 21/21 recovery tests in 21.72
seconds and 17/17 fault tests in 5.24 seconds. The full tmpfs suites
passed 39/39 each. GCC took 1.67 seconds and Clang took 2.43 seconds.

### P8.5 native sanitizers and Go race starter (V156)

Built `156d998` from a read-only checkout in separate Linux Docker
containers. GCC 12.2.0 Debug used both codecs and tmpfs. For `address`,
the build enables address and undefined behavior instrumentation, and
the runtime enables leak detection. The installed SDK consumer test
is registered only for an uninstrumented build.

```sh
profile() {
    CC=gcc cmake -S . -B /tmp/p85 -DCMAKE_BUILD_TYPE=Debug \
        -DFASTDB_SANITIZER="$1" -DCMAKE_EXE_LINKER_FLAGS=-no-pie \
        -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON &&
    cmake --build /tmp/p85 --parallel 4
}
# Run each profile in its own container.
profile address
ASAN_OPTIONS=detect_leaks=1:halt_on_error=1 UBSAN_OPTIONS=halt_on_error=1:print_stacktrace=1 \
    ctest --test-dir /tmp/p85 --output-on-failure --no-tests=error
profile thread
TSAN_OPTIONS=halt_on_error=1 setarch x86_64 -R ctest --test-dir /tmp/p85 \
    -L concurrency --output-on-failure --no-tests=error
```

ASan/UBSan/LSan passed 38/38 in 17.78 seconds. TSan passed 9/9 in
1.15 seconds using V062's per-process address-layout workaround and
`--security-opt seccomp=unconfined` in the network-disabled container.

Go 1.27.4 reused only the toolchain and module cache in the local
`fastdb-go-test:p710` image. It linked a fresh SDK built from `156d998`.
The first `bash -lc` invocation reset the image's `PATH` and did not
find Go. The successful rerun used `bash -c` and the image's environment.

```sh
CC=gcc cmake -S . -B /tmp/go-native -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX=/tmp/sdk -DCMAKE_INSTALL_LIBDIR=lib -DBUILD_TESTING=OFF
cmake --build /tmp/go-native --parallel 4
cmake --install /tmp/go-native
export GOCACHE=/tmp/go-cache CGO_CFLAGS=-I/tmp/sdk/include \
    CGO_LDFLAGS=-L/tmp/sdk/lib LD_LIBRARY_PATH=/tmp/sdk/lib
go vet ./...
time -p go test -race -count=1 ./...
```

`go vet` exited 0. The race run passed eight packages in 34.68 seconds
elapsed, including build time. The Go examples package had no tests.

### P8.5 static analyzer baseline (V157)

Ran Clang 14.0.6 in the same local Linux toolchain image with both
codec paths defined. All 29 native production translation units were
analyzed. The driver exited 0 and reported three diagnostics, so the
clean static analysis check remains open.

```sh
for file in src/core/*.c src/storage/*.c cli/*.c benchmarks/*.c; do
    clang --analyze -Werror -Xanalyzer -analyzer-output=text -std=c17 \
        -D_POSIX_C_SOURCE=200809L -D_FILE_OFFSET_BITS=64 \
        -DFASTDB_VERSION_STRING=__FILE__ -DFASTDB_HAVE_LZ4=1 -DFASTDB_HAVE_ZSTD=1 \
        -Iinclude -Isrc -Isrc/core -Isrc/storage "$file"
done
```

| Location on `156d998` | Diagnostic | Path to verify |
|---|---|---|
| `src/core/engine.c:1152` | `core.NullDereference` on `victim.node` | Trace the staged PUT budget and sequence ordering through eviction after publication. |
| `src/storage/sstable_reader.c:306` | `core.NullDereference` on `index[i]` | Trace nonempty partition directories, `max_leaf_bytes` and successful leaf buffer allocation. |
| `src/storage/sstable_reader.c:552` | `core.UndefinedBinaryOperatorResult` on `filters.size` | Trace the empty-index success branch in `parse_blocks` and whether it can reach `load_leaf`. |

No corresponding runtime failure was reproduced in V156. Triage these
paths and add regressions for reachable defects before clearing the
baseline. Decoder and API fuzz corpora and runs remain open under P8.5.

### P8.5 analyzer triage and fuzz verification (V158)

On `5d1d518`, codec-disabled Clang Debug passed 39/39 CTests and
reproduced all three V157 diagnostics. The new tests cover a mixed
batch at the exact eviction write-set cap under FIFO, LRU and LFU,
including a superseded PUT and a batch that needs no old victim.
SSTable tests cover valid empty checkpoint indexes in both layouts and
reject a checksum-valid leaf declaring zero blocks under a nonempty
partition directory. The first test-only SSTable run used the ordinary
writer finalizer, which rejects empty tables. Switching the test to
the checkpoint finalizer matched the supported format. The eviction,
reader and format fuzz tests then passed against the unchanged engine.

| V157 diagnostic | Verified invariant and change |
|---|---|
| Null eviction victim | The staging pass deduplicates keys and charges each final PUT plus its eviction metadata against the live cap. Cache mode uses a non-arena tree. After the whole write set is installed, any excess therefore requires a remaining node at or below the pre-commit revision. A debug assertion checks the invariant where the victim is used. The release selection and eviction policy are preserved. |
| Null leaf index | A nonempty partition directory has at least one positive-length leaf. Iterator creation allocates both leaf buffers or fails. The leaf loader now rejects missing buffers or an out-of-range leaf number. A positive block count also requires a destination index. |
| Uninitialized filter region | A valid empty index cannot be a leaf referenced by a nonempty directory. The parser now initializes its count and filter region explicitly for empty success and also checks the index size and offset order before reading. |

Rerunning V157's Clang 14.0.6 analyzer command over all 29 translation
units with both codec paths defined produced zero diagnostics. GCC
12.2 Debug with both codecs enabled passed 39/39 under ASan/UBSan/LSan
in 18.05 seconds and 9/9 concurrency tests under TSan in 1.31 seconds
using the V156 configurations. Codec-disabled Clang Release passed
40/40 in 1.51 seconds. The sanitizer builds exclude the installed SDK case.

The native deterministic mutator constructs small valid binary
fixtures with the production writers. Each round runs six targets
with capped input sizes. It mixes unchanged, truncated and bit-mutated
inputs and recomputes checksums on selected mutations to exercise
semantic validation. It checks round-trip encoding for records,
whole-frame WAL replay, bounded catalog/configuration results, and SSTable
block verification in both layouts. The CTest default runs 256 rounds.

```sh
export ASAN_OPTIONS=detect_leaks=1:halt_on_error=1
export UBSAN_OPTIONS=halt_on_error=1:print_stacktrace=1
/tmp/p85/tests/fastdb_format_fuzz 0xc2476a19 20000
/tmp/p85/tests/fastdb_format_fuzz 0x74c1e8af 20000
```

| Native target | Accepted with `0xc2476a19` | Accepted with `0x74c1e8af` |
|---|---:|---:|
| Record | 8,666 | 8,795 |
| Manifest | 1,992 | 1,962 |
| WAL | 7,977 | 7,874 |
| Flat SSTable and blocks | 4,770 | 4,687 |
| Partitioned SSTable and blocks | 4,727 | 4,675 |
| Configuration | 9,163 | 9,317 |

The two sanitizer runs took 0.70 and 0.77 seconds in Linux Docker tmpfs.
All 240,000 cases completed with expected statuses. The rejected count
for each column and target is 20,000 minus its accepted count. Clang
Release replayed the same seeds with identical counts for all targets.
No sanitizer report or failing input required a new regression corpus.

Go 1.27.4 used the V156 fresh SDK setup, with the Go source copied into
a disposable writable tmpfs so the fuzz runner could save a failing
input. `gofmt`, `go vet ./...`, and `go test -race -count=1 ./...` passed
including eight tested packages. Both fuzz targets replay their built-in
corpora under normal `go test`. Corpus mutations use fixed PCG seeds
`(0x818f042a, 0x52e06cdd)` for document parsing and
`(0x5924c71f, 0xdf2230ae)` for HTTP request decoding. Coverage-guided
mutation order is managed by Go and may vary across invocations. The
runner limits payload length to 4,096 bytes and uses one worker.

```sh
go test ./server/documents -run '^$' -fuzz '^FuzzDocumentInputs$' -fuzztime=10000x -parallel=1
go test ./server/httpapi -run '^$' -fuzz '^FuzzKVScanRequestJSON$' -fuzztime=10000x -parallel=1
```

Document fuzzing passed 10,000 executions with 133 baseline entries
and 25 new coverage inputs. HTTP fuzzing passed 10,015 executions with
118 baseline entries and 33 new coverage inputs. The document target
exercises strict JSON, query limits and JSON Patch decode. The HTTP
target checks typed scan request decoding and distinct malformed and
oversized-body responses. No failing input was generated in either run.

### P8.6 authenticated origin and authority starter (V159)

Added a handler integration test to `46e512b` and ran it against the
existing authorization code. It uses authenticated configuration, a
private disposable registry, and the real database creation route.
The Go request recorder sets the HTTPS request state for the TLS cases.
The prior V117 and V147 runs verify the live TLS transport.

| Request condition | Expected result |
|---|---|
| Foreign origin with matching spoofed forwarded authority | `403 forbidden` |
| HTTPS origin on a cleartext request with forwarded HTTPS scheme | `403 forbidden` |
| Non-loopback cleartext authority | `403 forbidden` |
| Repeated or opaque origin | `403 forbidden` |
| Matching origin with no bearer or two bearer headers | `401 unauthorized` |
| Matching origin with exactly one valid bearer | `201 Created` |

Every denied response lacks `Access-Control-Allow-Origin` and omits
the fixture key. The accepted request reuses the same database name
to prove the earlier denials left no database behind. The security
guide describes the direct origin and authority rules explicitly.

Using Go 1.27.4 and a fresh native SDK as in V156, ran the following
commands against the read-only checkout in offline Linux Docker.

```sh
test -z "$(gofmt -l server/httpapi/access_test.go)"
go test ./server/httpapi -run '^TestOriginAndAuthorityBeforeAuthenticatedMutations$' -count=5 -v
go vet ./...
go test -race -count=1 ./...
```

All five focused executions passed in 0.032 seconds (35 verified
denials and five successful same-origin creations). Formatting, vet
and the full Go race suite passed across eight tested packages. No
production server change was needed for this boundary. The broader
route/grant, resource and deployment review remains in P8.6.

### P8.6 release security verification (V160)

Started from `31bbcbc`. The four recorded V159 origin, named-role,
redaction and live OpenAPI/resource checks passed against a freshly
built native SDK. Added the release tests before executing them against
the unchanged server and Compose configuration.

The Go test compares an independent minimum-grant policy against all 74
protected OpenAPI operations, including HEAD. It verifies 74 anonymous
denials and 165 insufficient-grant denials. The latter cover read-only
and read-write limits, a client with admin access only to another
database, and scoped admins attempting server-only operations. The test
uses valid backup and maintenance job IDs, exercises actual authorized
writes, queries and maintenance, and confirms a foreign database ID
cannot redirect a permitted request on another registration.

A wire-level chunked PUT of exactly 256 bytes succeeded. The 257-byte
PUT returned `413 body_too_large`, preserved the complete value and
ETag, and logged only the bounded route and method plus the response
status and timing. The fixture found none of the value marker, bearer
credential, raw key or database name in the request logs.

| Review area | Verified coverage at this checkpoint |
|---|---|
| Authorization, scopes, and registration identity | Release route matrix, named grants/revocation, job reuse, origin/authority, and restore/transfer isolation in the full Go race suite |
| Input and resource bounds | Live OpenAPI body, query and admission checks, wire-level chunked PUT boundary, bounded JSON, job queue and export limits, and fuzz regressions |
| Path and schema isolation | Full Go race suite includes registry path/symlink checks, scoped namespaces, collection/index isolation and schema reference validation |
| Telemetry | Existing structured/PROM redaction check, chunked rejection, and live Compose log checks |
| Deployment | Current Compose runtime rebuilt and tested with Node 24.21.0, Docker 29.9.3 and Compose 5.7.0 |

For the Go checks, install the fresh Release SDK as in V156, then run:

```sh
test -z "$(gofmt -l server/httpapi/security_matrix_test.go)"
go test ./server/httpapi -run 'Test(DocumentedRouteGrantIsolation|ChunkedBodyLimitPreservesValueAndRedactsRejection|LiveOpenAPIResponsesAndResourceLimits|LiveOpenAPIRateAdmission|MaintenanceJobsLimitCancelAndDrain|MaintenanceJobAuthorizationAndRegistrationReuse|RequestMetricsAndRedactedLogs|RawExportByteLimitAndSnapshotRelease|BoundedStrictJSONRequests|OriginAndAuthorityBeforeAuthenticatedMutations)$' -count=1
go vet ./...
go test -race -count=1 ./...
```

Ten focused tests passed in 1.293 seconds. Go vet and Go 1.27.4 race
tests passed across eight packages. The only source changes in V160 were
tests and security documentation.

```sh
node --check tests/compose_smoke.mjs
node tests/compose_smoke.mjs fastdb-compose-verify:p86 --build
```

The current image passed live loopback HTTPS, certificate trust and
hostname rejection, anonymous and cross-origin refusal, secure Studio
serving, and a CA-validating probe. Docker inspect and an in-container
identity check confirmed non-root execution, no effective capabilities,
no new privileges, a read-only root filesystem and secret mount, and
one writable data volume. The bootstrap key and digest were absent
from the container environment and logs, and the diagnostic query marker
was absent from logs. Both persistent modes recovered exact binary data
after a graceful restart and a replacement container with the same
volume. The project and its synthetic volume were removed by the test.

### P8.7 matched native durability starter (V161)

At `f41d788`, the test-first `fastdb_benchmark` invocation failed with
exit 8 because the new `benchmarks/durability.sh` driver did not exist.
After adding the driver, the CTest smoke checked four rows with equal
seeds, workloads and WAL byte counts across the two durability
variants. It verifies durable reopen and positive sync counts without
asserting latency or throughput. The GCC Release smoke passed in 0.20
seconds and the full native suite passed 40/40 in 1.40 seconds on tmpfs.
`docker build --target build -t fastdb-native:p87 .` copied the driver
into the build image and passed its 40/40 native cases in 24.08 seconds.

The release driver ran 12 independent databases on overlayfs under a
two-CPU Docker quota. Every row passed the benchmark's checks and every
pair had identical workload and WAL byte counts. Sync used 2,000
measured WAL syncs per run and group commit used 1,000. See the
[commands, measurements and limitations](../BENCHMARKS.md#matched-native-durability-runs)
and [raw JSON Lines](benchmarks/native-durability-v161.jsonl). Server
and document patch benchmarks remain for P8.7.

### P8.7 authenticated REST and document benchmarks (V162)

Verified the `54361be` native checkpoint using the `fastdb-native:p87`
image. Its benchmark smoke passed 1/1, and the 12 saved V161 rows
contained one workload checksum. The new Go contract test first failed
to compile because its benchmark fixture did not yet exist. It passed
after the driver was implemented in test code. The fixture opens the
real server and performs requests over loopback with a write-scoped
key. It verifies anonymous refusal, successful binary CAS and guarded
typed PATCH, stale-revision rejection without another mutation, and
exact records and revisions after clean reopen.

Built the GCC Release native SDK and Go 1.27.4 test driver with the
V156 offline toolchain setup. On Docker overlayfs with a two-CPU
quota and `GOMAXPROCS=2`, ran:

```sh
go test ./server/httpapi -run '^TestAuthenticatedRESTBenchmarkContract$' -count=1
go test ./server/httpapi -run '^$' -bench '^BenchmarkAuthenticatedREST$' \
    -benchtime=256x -count=3 -cpu=2
```

The final contract check passed in 0.533 seconds. The benchmark
completed in 25.110 seconds of Go-reported time and 27.20 seconds
elapsed including build and startup. The 24 raw rows contain 12,288
request latencies and 6,144 committed mutations. All runs verified the
same recovered logical checksum. Group commit measured 128 syncs per
256 writes in all 12 group-commit runs. The 12 sync runs each measured
256 syncs. The [benchmark report](../BENCHMARKS.md#authenticated-rest-and-guarded-document-patch)
records the settings, median rates, latency and limitations. The
[raw artifact](benchmarks/authenticated-rest-v162.jsonl) contains the
complete measured rows and their native configuration.

`gofmt` found no format issues. `go vet ./...` and
`go test -race -count=1 ./...` passed across eight tested Go packages
against the final source and a fresh SDK in a separate Docker tmpfs
run. The examples package contains no Go tests.

### P8.8 relocated SDK and installed migration starter (V163)

At `fe09390`, the baseline image passed the installed SDK, CLI and
legacy-export cases 3/3. Extended the test first to move the staged SDK
to a new prefix containing a space and execute the installed CLI and
exporter. The first Clang Debug run with
`-DCMAKE_INSTALL_BINDIR=/opt/fastdb-tools` failed during CMake import.
`FastDB::fastdb-cli` referenced its final absolute path while the
executables existed only under the isolated `DESTDIR` tree.

The package now exports libraries and tools separately. Finding the
library package loads the tool targets when the configured binaries
are available. The relative-layout test explicitly checks that all
three imported executable target names are retained. Both layouts run
the installed CLI and legacy migration fixtures using their staged
paths. The migration test checks source preservation, exact hexadecimal
export, reopen of the imported replacement value, and refusal of
unsupported, torn, and malformed legacy inputs.

```sh
# Fresh Linux Docker container for each profile.
CC=gcc cmake -S . -B /tmp/sdk -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON
# In the separate Clang container, configure instead with:
CC=clang cmake -S . -B /tmp/sdk -DCMAKE_BUILD_TYPE=Debug \
    -DCMAKE_INSTALL_BINDIR=/opt/fastdb-tools
cmake --build /tmp/sdk --parallel 4
ctest --test-dir /tmp/sdk -R '^fastdb_installed_package$' -V --no-tests=error
ctest --test-dir /tmp/sdk --output-on-failure --no-tests=error
```

GCC 12.2 Release passed the focused test in 0.55 seconds and the full
40-case suite in 1.53 seconds. Clang 14.0.6 Debug passed the focused
test in 0.63 seconds and the full 40-case suite in 1.92 seconds. The
workloads ran in network-disabled Linux Docker containers with the
checkout read-only and build, install and data fixtures on tmpfs.
Final server and Studio artifact verification, examples and the
backup/restore and import/export drill remain open in P8.8.

### P8.8 authenticated recovery drill (V164)

On `7c0df8f`, added a release drill to the real-server Go integration
suite. Each run creates disposable LSM and persistent-memory databases
and publishes a checkpoint or SSTable plus later WAL data. It saves a
physical backup and streams a raw logical export to a local test file.
After a source write and restart, it restores into a fresh registration
and compares the physical restore's raw-export bytes with the saved
artifact. The test rejects a truncated feed without writing any keys,
then imports the valid stream into a separate new target.

The physical restore retains the capture revision, exact binary and
empty values, absolute expiration, deletes, strict schema and index.
The logical import retains the visible raw values, with fresh revisions
and no original TTL or document records. The fixture rejects the source
ETag on the restored registration, applies a guarded update with the
restored ETag, and continues raw writes on the imported database. A
second server restart verifies both continued writes and isolation from
the source's later value.

Using Go 1.27.4 and a fresh Release SDK in the V156 offline Docker setup:

```sh
test -z "$(gofmt -l server/httpapi/recovery_drill_test.go)"
go test ./server/httpapi -run '^TestReleaseBackupAndTransferDrill$' -count=3
go vet ./...
go test -race -count=1 ./...
```

All six mode runs passed in 0.089 seconds of focused Go test time. Vet
and race passed across eight tested packages. The
[deployment runbook](../DEPLOYMENT.md#verify-recovery-in-an-isolated-deployment)
documents the drill and the different physical and logical guarantees.

### P8.8 server, Studio and documentation artifacts (V165)

On `907d392`, Docker Desktop built the default Linux amd64 server with
GCC 12.2.0 and Go 1.27.4, and built production Studio with Node 24.21.0
and Vite 8.4.1. Chromium was Debian 156.0.8078.129.

```sh
docker build --progress plain --target studio-browser -t fastdb-studio-verify:p88 .
node tests/compose_smoke.mjs fastdb-compose-verify:p88 --build
node --check studio/tests/capture-docs.mjs
docker run --rm --network none \
  --mount "type=bind,source=$PWD/studio/tests/capture-docs.mjs,target=/studio/tests/capture-docs.mjs,readonly" \
  --mount "type=bind,source=$PWD/docs/images,target=/screenshots" \
  fastdb-studio-verify:p88 node /studio/tests/capture-docs.mjs /screenshots
```

- Native CTest passed 40/40 in 29.81 seconds. Go format and vet
  passed. Regular Go tests, five repetitions under the race
  detector and `GOEXPERIMENT=cgocheck2` passed across eight packages.
- The OpenAPI contract checked 46 paths, 90 operations, and 20
  examples. The installed C SDK example passed with static and shared
  linking. The Go, Python, Java and JavaScript REST examples passed.
  The interactive docs browser loaded the live API, authenticated,
  round-tripped binary bytes and cleared credentials on reload.
- Studio passed 25 client tests, TypeScript checking, the Vite
  production build, and all 24 live Chromium tests in 37.7 seconds.
  Both Studio screenshots came from this bundle and a disposable
  authenticated server. Visual inspection verified that the overview
  showed native counters and the editor showed the seeded document
  and its revision.
- The Compose smoke test built the production runtime and passed
  trusted HTTPS, loopback Studio serving, authentication, readiness,
  graceful restart and data recovery from the reattached volume.
- A local link check resolved 36 links across nine release
  documents, including both screenshots. The dependency inventory
  uses installed Go and npm notices and the optional codec notices
  from the dual-codec test image. Release archives and their complete
  notice bundles are part of P8.9 verification.

The migration guide covers the verified synthetic single-WAL fixture
and the limits on interpreting real legacy logs and SSTables. No
owner-supplied legacy database was available for V163 or V165.

### P8.9 CI wiring and local release candidates (V166)

The pre-change hosted run `47636509713` at `f8be88e` passed two native
and two sanitizer jobs. The test-first workflow check failed because the
baseline had no schedule or manual dispatch. The archive test failed
because no `SHA256SUMS` existed. Both checks passed after implementing
the pipeline. Actionlint 1.7.7 accepted the workflow syntax.

```sh
python3 tests/ci_contract.py
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7 -shellcheck= .github/workflows/native.yml
docker build --target release-tools -t fastdb-release-verify:p89 .
docker build --target studio-browser -t fastdb-studio-verify:p89 .
node tests/compose_smoke.mjs fastdb-compose-verify:p89 --build
```

Use the [staging commands](../RELEASE_WORKFLOW.md#versioned-archives) to
repeat package verification. The initial verifier used a tar extraction
argument absent in the pinned Debian Python. It now validates the archive
tree and extracts ordinary files before internal symlinks. Both version
`0.1.0` Linux x86-64 archives passed the manifest check, and two staging
runs with identical inputs gave identical SHA-256 manifests. The shared C
client loaded its extracted library without the build's library search
path. The separate extracted server passed readiness, OpenAPI and
production Studio asset checks. Compose passed trusted HTTPS, readiness,
authentication, restart and volume recovery.

The local integration build passed 40 native tests. Go formatting, vet,
regular tests, five race repetitions and cgo pointer checks passed.
The 46-path OpenAPI check, six executable example variants, and interactive
docs browser passed. Studio passed ESLint, TypeScript, Vite, 25 client
tests and 24 real-browser tests.

Executed the following scheduled-job workloads locally in the existing
Debian toolchain container with GCC 12.2.0 and disposable tmpfs:

```sh
cmake -S . -B /tmp/stress -DCMAKE_BUILD_TYPE=Release
cmake --build /tmp/stress --parallel 4
/tmp/stress/tests/fastdb_differential 0x4d595df4 400000
/tmp/stress/tests/fastdb_lsm_stress --release
/tmp/stress/tests/fastdb_read_view --large-merge
ctest --test-dir /tmp/stress -L recovery --output-on-failure --no-tests=error
ctest --test-dir /tmp/stress -L fault --output-on-failure --no-tests=error
cmake -S . -B /tmp/fuzz -DCMAKE_BUILD_TYPE=Debug -DFASTDB_SANITIZER=address
cmake --build /tmp/fuzz --parallel 4
setarch x86_64 -R /tmp/fuzz/tests/fastdb_format_fuzz 0xc2476a19 20000
setarch x86_64 -R /tmp/fuzz/tests/fastdb_format_fuzz 0x4d595df4 20000
setarch x86_64 -R ctest --test-dir /tmp/fuzz --output-on-failure --no-tests=error
```

The model passed 400,000 steps per mode. LSM stress passed 4,194,304
batches, with 347,844 sampled engine bytes, 1,736 KiB peak RSS and nine
FDs. The merge consumed 12,667,372 input bytes with 1,036,752 sampled
engine bytes, 2,080 KiB peak RSS and nine pinned FDs. Recovery passed
21/21, fault passed 17/17, and ASan/UBSan/LSan passed 39/39. Both native
seeds passed 20,000 rounds across six targets each. In the verified Go
image, `-fuzztime=20000x -parallel=2` passed 20,021 executions on
`FuzzDocumentInputs` and 20,013 on `FuzzKVScanRequestJSON`.

### P8.9 hosted release matrix (V167)

The first expanded [push run](https://github.com/Sanu-2004/fastdb/actions/runs/47637716277)
at `f5272d3` completed successfully. Each of the eight GCC and Clang
profiles passed 40/40 CTest cases. ASan/UBSan/LSan passed 39/39 and
TSan passed 9/9. Recovery, fault and native benchmark smoke reruns
passed 21/21, 17/17 and 1/1. The integration job passed 25 Studio
client checks, 24 browser checks and the trusted HTTPS Compose smoke.
The separate package job built the SDK and server archives, verified
both checksums, ran C clients with the relocated SDK, and fetched the
packaged server's OpenAPI and Studio assets.

The [first manual run](https://github.com/Sanu-2004/fastdb/actions/runs/47637732072)
also completed. It exercised the same job conditions as the weekly
schedule. Both native seeds passed 20,000 rounds per target, and Go fuzz
completed 20,000 document and 20,024 HTTP executions. The differential
model passed in all three modes. The 4,194,304 synchronous LSM batches
took 410.911 seconds on the runner filesystem, and the large merge passed.
The package smoke passed and the artifact upload was skipped.

At `77c37a8`, the revised [push run](https://github.com/Sanu-2004/fastdb/actions/runs/47638306715)
passed all 12 applicable jobs and skipped the two scheduled jobs. The
[manual run](https://github.com/Sanu-2004/fastdb/actions/runs/47638321385)
passed all 14 jobs. The scheduled stress dataset used a 512 MiB tmpfs.
It passed 1.2 million model steps, 4,194,304 synchronous batches with
32,768 scans in 27.407 seconds at 1,864 KiB peak RSS, and the same
12,667,372-byte merge. The corresponding local LSM phase took 22.212
seconds. Both hosted artifact checks succeeded and the upload step
skipped under the owner gate. The fault and recovery labels ran on the
runner filesystem.

The locally retained copies for `f5272d3` are in
`build/release-f5272d3`. The SDK archive is 467,892 bytes with SHA-256
`c303ddf7b915389e47b510895092394a68247670e3c7437c7a76b3532429e57f`.
The server archive is 7,870,778 bytes with SHA-256
`1f32d6d77f7eb874a35b5e61d32603c8a470dcf26842273d200ef3add20d693a`.

### P8.10 final unit and integration verification (V169)

The tested checkout was `64f96b7a0bc79c1978fa4467fc4f3a87ee134707`
on `main`. `git diff --name-only 77c37a8..64f96b7` listed four
documentation files. The prior release-scale stress, fuzz and benchmark
results still apply to the same runtime sources. This run independently
executed the complete native, Go and Studio test entry points.

#### Native and sanitizers

The local toolchain was Debian x86-64 with GCC 12.2.0, Clang 14.0.6
and CMake 3.25.1. Both fresh codec-enabled profiles used a read-only
checkout and disposable tmpfs in a network-disabled Docker container.

```sh
CC=gcc cmake -S /checkout -B /tmp/gcc-release -DCMAKE_BUILD_TYPE=Release \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON -DPython3_EXECUTABLE=/usr/bin/python3
CC=clang cmake -S /checkout -B /tmp/clang-debug -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_ENABLE_LZ4=ON -DFASTDB_ENABLE_ZSTD=ON -DPython3_EXECUTABLE=/usr/bin/python3
for profile in gcc-release clang-debug; do
  cmake --build "/tmp/$profile" --parallel 3
  ctest --test-dir "/tmp/$profile" --output-on-failure --no-tests=error
done
ctest --test-dir /tmp/gcc-release -L unit --output-on-failure --no-tests=error
ctest --test-dir /tmp/gcc-release -L integration --output-on-failure --no-tests=error
```

| Test scope | Result | CTest elapsed |
| --- | --- | --- |
| GCC Release, both codecs | 40/40 | 1.55 s |
| Clang Debug, both codecs | 40/40 | 1.83 s |
| GCC Release unit label | 4/4 | 0.13 s |
| GCC Release integration label | 36/36 | 1.48 s |
| GCC Debug ASan, UBSan and LSan, codecs disabled | 39/39 | 18.25 s |
| GCC Debug TSan concurrency label, codecs disabled | 9/9 | 1.70 s |

The sanitizer container used the V062 local workaround, separate builds
and an isolated Docker invocation with `--security-opt seccomp=unconfined`
and a read-only checkout. The shell ran:

```sh
export CC=gcc ASAN_OPTIONS=detect_leaks=1:halt_on_error=1
export UBSAN_OPTIONS=halt_on_error=1:print_stacktrace=1 TSAN_OPTIONS=halt_on_error=1
cmake -S /checkout -B /tmp/asan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=address -DPython3_EXECUTABLE=/usr/bin/python3
cmake --build /tmp/asan --parallel 3
setarch x86_64 -R ctest --test-dir /tmp/asan --output-on-failure --no-tests=error
cmake -S /checkout -B /tmp/tsan -DCMAKE_BUILD_TYPE=Debug \
  -DFASTDB_SANITIZER=thread -DPython3_EXECUTABLE=/usr/bin/python3
cmake --build /tmp/tsan --parallel 3
setarch x86_64 -R ctest --test-dir /tmp/tsan -L concurrency --output-on-failure --no-tests=error
```

The historical probe runner initially lacked Git. After installing Git
2.39.5 in a disposable container, `bash /checkout/scripts/audit-baseline.sh`
passed and reproduced all ten historical observations from `ca5a528`.
[Original observations](../INITIAL_AUDIT.md#verified-baseline-defects)

#### Go, browser, Compose and packaged integration

```sh
docker build --no-cache --progress plain --target studio-browser -t fastdb-studio-verify:p810 .
node tests/compose_smoke.mjs fastdb-compose-verify:p810 --build
docker build --progress plain --target release-tools -t fastdb-release-verify:p810 .
```

The uncached browser target ran the default codec-disabled native CTest
suite (40/40), then the full Go 1.27.4 suite. The Go stage executed
`go vet ./...`, `go test -count=1 -v ./...`, `go test -race -count=5 ./...`,
and `GOEXPERIMENT=cgocheck2 go test -count=1 ./...` after its format
check. All eight test packages passed on all three test invocations.
The verbose run contained 181 passing top-level Go tests and two fuzz
seed suites. The authenticated backup and transfer drill passed with
both LSM and persistent memory.

OpenAPI verified 46 paths, 90 operations and 20 request examples. The
static and shared C SDK examples and the Go, Python, Java and JavaScript
REST examples passed. A separate Chromium check authenticated in the
interactive docs, created a database, wrote and read binary data and
verified credential clearing on reload. Studio passed ESLint, strict
TypeScript checking, the Vite production build on Node 24.21.0, all
25 client tests and all 24 live Chromium tests in 37.6 seconds.

The Compose smoke passed trusted HTTPS, authenticated same-origin
Studio, readiness, graceful shutdown and persistence from the
reattached named volume. All data and credentials in the integration
fixtures were disposable.

The release packaging commands in the
[archive guide](../RELEASE_WORKFLOW.md#versioned-archives) ran in
`fastdb-release-verify:p810` with temporary output. The archive verifier
ran both relocated C clients and the extracted server with Studio.
`sha256sum -c SHA256SUMS` passed for both archives. A byte comparison
between the report on disk and the member at
`share/doc/fastdb/ENGINEERING_REPORT.md` within each archive root passed.

The [hosted push run for 64f96b7](https://github.com/Sanu-2004/fastdb/actions/runs/47638959447)
independently passed all 12 applicable jobs. The push event skipped its
scheduled stress and fuzz jobs. The
[V167 manual run](https://github.com/Sanu-2004/fastdb/actions/runs/47638321385)
passed those jobs on the same runtime sources.

### P8.10 final engineering acceptance audit (V170)

Cross-checked all 81 milestone rows and every gate from G01 through G20
against the ledger, executed evidence and final report. A Node check on the
starter identified missing gate-by-gate entries. The completed map has
exactly one row per gate. The audit also checked for duplicate task, gate
and evidence IDs, validated the 24 report evidence IDs against
the ledger, and resolved 91 local paths and Markdown anchors across 11
release documents.

The hosted matrix, artifact exercise and final report satisfy G19 for
the Linux x86-64 engineering candidate. G20 verifies completion of the
risk and limitation audit and documentation of independent review and
deployment conditions. Production evaluation requires that external
review and the target-environment work in the report. B002 and B003
remain owner decisions. [Final report](../ENGINEERING_REPORT.md)

### Production-readiness TLS workload and copied backup (V171)

The `4425bb1` checkpoint passed
[all 12 applicable hosted CI jobs](https://github.com/Sanu-2004/fastdb/actions/runs/47639988080).
Its diff from the V169 runtime build was documentation only. The drill
ran the compiled Go server and native library from that build on WSL2
overlayfs. The Linux container had a four-CPU limit, runtime UID 10001,
no capabilities, no external network, and an ephemeral certificate and
data roots. HTTPS clients validated the certificate and used a named
write-scoped key for the timed workload.

```sh
# Build fastdb-readiness-vm:local using the V173 commands below.
docker run --rm --network none --cpus 4 --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/checkout,readonly" \
  fastdb-readiness-vm:local python3 /checkout/tests/readiness_http.py
```

The deterministic seed `74107` initializes 2,048 binary KV records with
256-byte, 4 KiB and 32 KiB values and 256 nested order documents with a
strict schema and a status index. Four workers own disjoint tenant keys
and favor a hot subset. Each mode completed 10,000 logical operations
under sync durability. The mix was 5,545 raw GETs, 1,473 raw PUTs, 482
two-key batches, 997 document GETs, 1,023 revision-guarded updates and
480 explicitly indexed queries. Latency includes the GET used to obtain
each PATCH revision and any query retries.

| Mode | HTTP requests | Query admission retries | Operations/s | P50 / P95 / P99 (ms) | End engine bytes | Peak server RSS (KiB) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| LSM | 11,096 | 73 | 411 | 3.38 / 38.89 / 63.22 | 25,692,892 | 47,020 |
| Persistent memory | 11,059 | 36 | 1,173 | 2.77 / 8.40 / 12.29 | 29,214,591 | 73,304 |

Each server had 12 FDs open after the workload. The first full run
surfaced `413 limit_exceeded` for an indexed query while the workers
were active. This is consistent with the documented one-snapshot
admission limit. The completed run retried only that exact response on
the fixed read-only query, up to six times with 2–64 ms delays. It
counted 73 of 553 LSM query attempts and 36 of 516 persistent-memory
query attempts as rejections. Every logical operation then completed.
This is evidence for a retry-aware client and limited query concurrency.

Both modes published a checkpoint or SSTable, appended a tombstone,
an empty value and a TTL record, and captured revision 6030 with
workers paused. The drill checked every copied file against its backup
manifest. It independently damaged a copy and verified the server
rejected it with `500 corruption` before publishing a registration.
The intact copy restored into a fresh root without the source database
or its API key. Each restored database preserved 2,050 raw values,
256 documents and their revisions, the TTL deadline, strict schema
and index. The tombstone masked its old value and the source-only
write after capture was absent. A continued write survived a further
server restart. Both modes matched the same logical digest.

| Mode | Backup bytes | Backup request (ms) | Copy, boot, restore and first verified read (ms) | Exhaustive verification (ms) |
| --- | ---: | ---: | ---: | ---: |
| LSM | 7,107,914 | 22.79 | 95.74 | 989.66 |
| Persistent memory | 5,283,422 | 18.89 | 86.43 | 573.04 |

These timings use a local copied backup after pausing writers. Remote
transport, backup cadence, target recovery objectives and target workload
acceptance require measurements in the intended deployment.
[Raw workload and drill results](benchmarks/readiness-tls-v171.jsonl)

### Production-readiness native workload profiles (V172)

On `4425bb1`, the installed Release benchmark ran in
`fastdb-release-verify:p810` on Linux 6.18.58.1 WSL2 overlayfs,
Intel Core i5-12450H, with four Docker CPUs. The runtime files at this
checkpoint match the build verified in V169. Each run used a disposable
database, 12,000 records, 24-byte keys and 4,096-byte values. The
49,440,000 logical bytes exceed the 33,554,432-byte engine cap.

```sh
docker run --rm --network none --cpus 4 fastdb-release-verify:p810 sh -ec '
  bench=/stage/usr/local/bin/fastdb-bench
  "$bench" --mode lsm --workload mixed --format json --operations 60000 \
    --records 12000 --threads 4 --warmup 4000 --seed 74107 --key-bytes 24 \
    --value-bytes 4096 --read-percent 75 --memory-bytes 33554432 \
    --cache-bytes 4194304 --flush-bytes 2097152 --durability sync
  "$bench" --mode lsm --workload mixed --format json --operations 60000 \
    --records 12000 --threads 4 --warmup 4000 --seed 74107 --key-bytes 24 \
    --value-bytes 4096 --read-percent 95 --memory-bytes 33554432 \
    --cache-bytes 4194304 --flush-bytes 2097152 --durability group_commit
'
```

| Profile | Reads / writes | Operations/s | P95 / P99 / max (ms) | Peak RSS (KiB) | End engine bytes | Reopen (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 75% read, sync | 44,922 / 15,078 | 1,102 | 2.35 / 2.96 / 2,963.68 | 31,588 | 13,791,032 | 192.12 |
| 95% read, group commit | 57,019 / 2,981 | 3,476 | 7.57 / 19.26 / 57.40 | 18,916 | 14,391,848 | 202.15 |

Both profiles completed 60,000 operations with zero misses, completed
maintenance and verified the final revision after reopen. The first run
had five busy retries and the second had zero. Each run ended with about
50.1 MB of referenced SSTables. Measured storage write
amplification was 25.87× and 58.73× including flush and compaction
output. The profiles differ in both request mix and durability policy.
The 2.96-second maximum and write amplification warrant measurement
against target latency and device write budgets. These are single runs
on a shared workstation with other test preparation, without a target
SLO. [Raw benchmark rows](benchmarks/readiness-native-v172.jsonl)

### Production-readiness guest power cuts (V173)

On a disposable ext4 guest under QEMU 7.2.22 and Debian kernel
`6.1.0-57-amd64`, the host harness sent SIGKILL to QEMU after an
acknowledged pair, booted a new guest with the same raw image, committed
and published another pair, then cut and reopened the guest again.
QEMU used TCG, no network, and a newly created 128 MiB image on the
container filesystem. The host observed the acknowledgments on the
virtual serial console. The guest had two vCPUs, 256 MiB RAM and
`cache=directsync` for the disk.
[QEMU drive cache modes](https://www.qemu.org/docs/master/system/invocation.html)

The fixture writes two binary keys in each atomic batch, flushes or
checkpoints a 24-pair base, then appends a WAL suffix. The first cut follows
the host's observation of acknowledgment 48. Recovery verifies both values
and revisions in every batch, rejects partial batches and holes, and
permits whole later batches if they committed before the cut. The second
cut follows publication of the continued batch. Final reopen requires
the exact acknowledged state through that batch.

| Storage mode | Durability | Cuts | First witnessed / recovered pairs | Continued / final recovered pairs |
| --- | --- | ---: | ---: | ---: |
| LSM | Sync | 2 | 48 / 48 | 49 / 49 |
| LSM | Group commit | 2 | 48 / 48 | 49 / 49 |
| Persistent memory | Sync | 2 | 48 / 48 | 49 / 49 |
| Persistent memory | Group commit | 2 | 48 / 48 | 49 / 49 |

The initial guest lacked the CPU feature required by the Debian ext4
CRC32C module. Using QEMU's emulated `max` CPU resolved boot. The final
matrix passed all eight guest cuts.

```sh
# Run from the repository root with the V169 release-tools image.
docker build -t fastdb-readiness-vm:local - <<'EOF'
FROM fastdb-release-verify:p810
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y \
    --no-install-recommends qemu-system-x86 linux-image-amd64 busybox-static \
    cpio kmod e2fsprogs openssl && rm -rf /var/lib/apt/lists/*
EOF
docker run --rm --network none --cpus 3 \
  --mount "type=bind,source=$PWD,target=/checkout,readonly" \
  fastdb-readiness-vm:local sh -ec '
    python3 /checkout/tests/readiness_power.py \
      --kernel "$(find /boot -maxdepth 1 -name "vmlinuz-*" | sort | tail -n 1)"
  '
docker run --rm --network none --cpus 3 fastdb-release-verify:p810 sh -ec '
  ctest --test-dir /build -L recovery --output-on-failure --no-tests=error
  ctest --test-dir /build -L fault --output-on-failure --no-tests=error
'
```

The native suites also passed 21/21 recovery cases and 17/17 fault cases
on WSL2 overlayfs. The guest cuts exercise loss of the running Linux
guest and ext4 recovery on a file-backed drive. Group commit in the guest
uses one producer and verifies its acknowledgment path. Physical power
interruption, controller-cache loss and the intended production
filesystem remain **NOT RUN** because the target storage and a
disposable power-cut lab were unavailable.

### Indexed-query contention and native latency reproduction (V175)

The baseline was `888caf9`. The [hosted push run](https://github.com/Sanu-2004/fastdb/actions/runs/47641654779)
had succeeded. The local baseline repeated the V171 TLS workload and
the V172 75% read, sync LSM workload with the original installed
`p810` binaries. The four-CPU runs used seed `74107` and the same
disposable Docker storage setup. [Raw baseline rows](benchmarks/tail-baseline-v175.jsonl)

| Reproduction | Result |
| --- | --- |
| TLS LSM, 10,000 operations | 86 indexed-query admission retries and a 121.93 ms P99 |
| TLS persistent memory, 10,000 operations | 43 indexed-query admission retries and a 29.17 ms P99 |
| Native sync LSM, 60,000 operations | 638.69 ops/s, 24.89 ms P99, and 5,949.33 ms maximum |

The indexed query regression pinned a snapshot through the same database
handle, then submitted a valid indexed request with a deadline. Both
persistent modes returned `413` immediately before the fix. The test also
checks that an oversized query continues to return `413`.

The native investigation traced the unchanged benchmark separately.
Timed operations used the monotonic clock. A temporary interposer timed
`fsync` and `unlinkat`. A second executable linked with
`--wrap=pthread_mutex_lock` and used `addr2line` on the return addresses.
In that 30,000-operation diagnostic run the largest measured read lasted
3,708.77 ms and one `fastdb_get_with_metadata` entry waited 3,419.90 ms
for the database mutex. The slowest recorded `fsync` in that run was
48.97 ms. The separate 60,000-operation trace also observed a 4,638.74 ms
write, a 3,620.29 ms read and a 344.82 ms directory sync. These traces
establish a multi-second foreground admission wait and also show that
filesystem calls can have a tail of their own.

The test-first benchmark check initially failed because the output lacked
separate read and write maxima. The FIFO concurrency fixture failed to
build before the new admission implementation.

### Bounded query waits and foreground FIFO verification (V176)

HTTP document queries use the existing five-second budget for waiting
and execution. The Go handle tracks one snapshot slot. Cancellation
releases a waiting request without retaining the native handle lock.
The direct Go store and native snapshot APIs retain immediate
admission, and genuine request, scan and memory limit errors remain
`413`. The held-snapshot HTTP regression now reaches its deadline
with `504` and succeeds after the holder releases the view.

The first full Go run exposed a compatibility regression for direct
`Store.Query` callers. The final implementation exposes waiting to
the HTTP handler through `QueryWithSnapshotWait` and retains the
existing direct-store test unchanged. The binding regression verifies
that an admitted waiter captures the current revision, writes can
finish while a query waits, and canceled or closed handles are
reported correctly.

LSM value reads and write commits now acquire the data mutex in
foreground ticket order. Pinned point reads also use that admission
path to reacquire the mutex after detached I/O. The queue releases its
own mutex before waiting on the data mutex and advances when the head
acquires it. The foreground-order test enqueues four threads behind
a controlled holder and exercises ticket wraparound. Durability
acknowledgments still follow the existing WAL sync path.

```sh
go test ./bindings/go ./server/documents ./server/httpapi \
  -run 'SnapshotContext|IndexedQuerySnapshotContention|QueryRejectsInvalidOrCanceledRequests|QueryCursorIsolation' -count=3
docker build --progress plain --target release-tools -t fastdb-release-verify:tail-final .
docker build --progress plain --target studio-browser -t fastdb-studio-verify:tail .
```

GCC Release and Clang 14.0.6 Debug passed 40/40 CTest cases each,
including the ordered-admission and directional benchmark tests.
ASan/UBSan/LSan passed 39/39. TSan passed the 9/9 concurrency cases
with the per-process address-layout workaround documented in V169.
The focused binding, document and HTTP tests passed three repeats.
All eight Go packages passed the normal suite, five race repetitions
and `GOEXPERIMENT=cgocheck2`.
The integration build validated 46 OpenAPI paths, 90 operations and
20 request examples. Both installed C SDK examples and all four REST
client examples passed. The interactive API explorer passed in
Chromium. Studio passed lint, the strict TypeScript build, 25/25
client tests and 24/24 live browser scenarios.
The final benchmark regression script also passed when run directly
against the `tail-final` installed binary.

The V173 guest command against `fastdb-readiness-vm:tail-final`
passed eight cuts with QEMU 7.2.22 and the same ext4 setup. Every mode
and durability combination recovered 48 witnessed atomic pairs and
retained pair 49 after the second cut. Physical target storage remains
unverified.

### Mixed workload reruns after query and LSM fixes (V177)

Repeated the V171 TLS command using `fastdb-readiness-vm:tail-final`
and both V172 native commands using `fastdb-release-verify:tail`.
The former contains the rebuilt `tail-final` server and native
installation. The two Release tags have the same native sources.
[Raw rerun rows](benchmarks/tail-fixed-v177.jsonl)

| TLS profile | Query retries before / after | Operations after | P99 before / after (ms) |
| --- | ---: | ---: | ---: |
| LSM | 86 / 0 | 10,000 | 121.93 / 189.25 |
| Persistent memory | 43 / 0 | 10,000 | 29.17 / 51.64 |

Each fixed TLS mode completed 11,023 HTTP requests, including 480
indexed queries with zero admission retries. Each restored revision
6030 and the same digest as V175, with 2,050 verified binary values,
256 documents, damaged-copy rejection and a continued write surviving
restart. Fixed TLS runs shared the workstation with other verification
jobs. The recorded P99 was higher in both modes.

| Native profile | Operations/s | P99 (ms) | Max read / write (ms) | Max overall (ms) |
| --- | ---: | ---: | ---: | ---: |
| V175 sync baseline, 75% reads | 638.69 | 24.89 | unavailable | 5,949.33 |
| Fixed sync, 75% reads | 358.82 | 73.28 | 754.12 / 754.74 | 754.74 |
| V172 group-commit baseline, 95% reads | 3,476.10 | 19.26 | unavailable | 57.40 |
| Fixed group commit, 95% reads | 2,512.98 | 6.52 | 31.82 / 33.57 | 33.57 |

Each fixed profile completed 60,000 operations with zero misses,
verified the final revision after maintenance and reopen, and matched
its baseline workload checksum. Sync and group commit had 27.02× and
58.74× storage write amplification and reopened in 261.74 ms and
213.55 ms, respectively. The mixed sync sample shows a smaller maximum
alongside lower throughput and a higher P99. Shared host load varied
between runs. The queue bounds overtaking by other foreground operations.
Maintenance, storage and scheduling can still delay readers and writers,
and the measured maxima set no production bound.

### Back-to-back sync LSM comparison (V178)

After the integration, guest recovery and mixed-workload jobs had
finished, ran the sync workload back to back on the same WSL2 Docker
host. Each container started a disposable database. The old build ran
first. Workstation activity outside these checks could still vary.

```sh
for image in fastdb-release-verify:p810 fastdb-release-verify:tail-final; do
  docker run --rm --network none --cpus 4 "$image" \
    /stage/usr/local/bin/fastdb-bench --mode lsm --workload mixed --format json \
    --operations 60000 --records 12000 --threads 4 --warmup 4000 --seed 74107 \
    --key-bytes 24 --value-bytes 4096 --read-percent 75 --memory-bytes 33554432 \
    --cache-bytes 4194304 --flush-bytes 2097152 --durability sync
done
```

| Build | Operations/s | P50 / P99 / max (ms) | Peak RSS (KiB) | End engine bytes | Storage write amplification |
| --- | ---: | ---: | ---: | ---: | ---: |
| Original | 542.11 | 0.59 / 14.02 / 5,702.86 | 32,620 | 12,598,232 | 25.77× |
| Fixed | 647.01 | 5.45 / 23.57 / 159.33 | 14,988 | 12,724,336 | 31.28× |

Both builds completed the same 60,000 operations with zero misses and
matched the workload checksum. Each checked the final revision after
reopen. The fixed maximum was a read, and its longest write was
155.58 ms. This pair shows a lower maximum and higher throughput,
with higher median, P99 and storage write amplification. Compaction
published 1.82 GB of output for the fixed build and 1.48 GB for the
original. The two samples are local Docker observations. Acceptance
on the intended device still requires measuring typical and worst-case
latency, throughput and compaction volume together.
[Paired raw results in original, fixed order](benchmarks/tail-paired-v178.jsonl)

### FastDB 0.1.0 local Compose release (V179)

Packaged source revision `fae6f7cd12dc22e0c83cfef56e4e82c61273821f`
on Docker Desktop 29.9.3 with Compose 5.7.0 and Linux amd64 containers.
The build uses the native, Go and Studio sources from `b211de1`, whose
[hosted Native workflow](https://github.com/Sanu-2004/fastdb/actions/runs/47669973670)
passed. The new Compose smoke initially failed because its launcher
file was absent.

```sh
docker compose -f compose.local.yaml config --quiet
docker compose -f compose.local.yaml build
node tests/compose_local_smoke.mjs fastdb-server:0.1.0
node tests/compose_smoke.mjs fastdb-server:0.1.0
docker build --target release-tools -t fastdb-release-tools:0.1.0 .
```

The fresh Release builds passed 40/40 CTest cases. The workstation
Compose smoke verified generated credentials, TLS trust, host-loopback
publishing, live Studio assets and API explorer, unauthorized request
rejection, and a document query before and after full recreation.
The operator-managed smoke passed trusted TLS, graceful restart and
volume reopen for LSM and persistent memory.

The Docker bundle contains the Compose launcher, quickstart, build
metadata and saved image. After extracting it and reloading the image,
the same automated test passed using the extracted launcher with
`--no-build`. The loaded image ID matched the original. The local ZIP is
43,919,434 bytes and has SHA-256
`1819217c61473344e76874371aea13e3a67b74c1a87d03e42305b2651f81d35d`.
It is stored with its checksum under `build/fastdb-0.1.0-local-release/`.
The native SDK and server tarballs passed the packaging verifier and
`sha256sum --check --strict SHA256SUMS`. The verifier ran relocated SDK
clients and served Studio from the extracted standalone server.
[Local startup and API access](../../deploy/LOCAL_COMPOSE.md)

### End-to-end user and operator documentation (V180)

Verified the guides against `fastdb-server:0.1.0` on the `4b7ea42`
checkout, using a separate Docker Compose project with fresh volumes
and an ephemeral loopback HTTPS port. The Node harness copied the five
`javascript` fences from the user guide, then appended the two operator
examples in order. It retrieved the disposable CA and bearer without
printing the bearer, and invoked the extracted script with `node`.

The final run created `guide-doc-final` and confirmed document insert,
GET, replacement, both PATCH forms, stale ETag rejection and deletion.
It read all IDs over multiple pages, traversed filtered descending
results with a one-row limit, and calculated `open` count `2` and sum
`113` and `shipped` count `1` and sum `30`. It verified index explain
and scan results, raw binary put/get/CAS/scan/delete, compatibility
review and a strict schema rejection. Physical backup and restore
produced a separate registration with the same indexed query results.

The CLI example ran in a disposable network-isolated container. Its
final scan returned `61 3 6e6577` after replacing `a` and deleting `b`.
The documentation audit resolved 98 local links and heading anchors
across the three guides, README and Compose quickstart. Both fenced
JSON request bodies parsed. Studio controls were checked against the
shipped UI and the API explorer's operation label and filter behavior.
[User guide](../USER_GUIDE.md) · [Operator guide](../OPERATIONS_GUIDE.md) · [Engineering guide](../ENGINEERING_GUIDE.md)
