# Native benchmarks

Build a Release binary with `make benchmark BUILD_TYPE=Release` or
run the installed `fastdb-bench`. The tool creates a private directory
under `TMPDIR` (default `/tmp`) for each persistent run and removes it
on normal exit. It uses the public C API and verifies read results and
the recovered revision. It does not open an existing database.

## Workload and measurement

- `--mode` selects `memory`, `memory_persistent` or `lsm`.
  Persistent modes accept `--durability sync|async|interval|group_commit`.
  LSM also accepts the block size, Bloom bits, cache size, optional
  background flush threshold, level-zero trigger and compaction strategy.
- Choose `--workload sequential|random|hot-key|negative|mixed`.
  `mixed` reads random keys and writes sequential keys. `hot-key` chooses
  from the first one percent of keys on approximately 90% of operations.
  `negative` reads absent keys interleaved with stored keys. The default
  read share is 80% or 100% for `negative`. Reads validate the expected
  payload or absence. Writes use a seeded payload of the requested size.
- `--records`, `--operations` and `--warmup` bound the preload, measurement
  and warmup counts. Each accepts at most 1,000,000. `--threads` caps
  workers at 64. `--duration-ms` stops threads from starting new operations
  after the deadline. In-flight operations can finish after it. Use the
  same seed, operation cap and thread count to reproduce each worker's
  workload sequence. The completion checksum describes the generated
  workload, independent of interleaving for operation-limited runs.
- Preload and persistence are timed separately from warmup and measurement.
  The measured phase times the workers from release through join. It
  records one latency sample per completed operation, including workload
  selection and result validation. Percentiles use nearest rank. Busy
  writes retry at most 100 times and report the measured retry count.
  A final maintenance phase flushes or checkpoints and, when enabled,
  runs a manual LSM compaction. Reopen time is measured after clean close
  and can benefit from the OS page cache.
- `--format text|json|csv` emits the selected configuration, phase times,
  measured operations, exact latency samples summarized as percentiles,
  peak Linux RSS, bytes, and maintenance and lookup counters. Engine bytes
  reflect charged memory at the end of the measured phase. Peak RSS is
  for the benchmark process, including its sampling buffers. Disk bytes
  count catalog-referenced WAL, checkpoint and table bytes after maintenance.
  `read_max_ns` and `write_max_ns` identify the longest completed read and
  write separately, with zero for a direction absent from the sample.

Read amplification is table probes per measured GET. Write amplification
is WAL frame bytes plus published flush, checkpoint and compaction output
bytes since warmup, divided by the logical key and value bytes in measured
writes. It includes final maintenance and excludes segment, manifest,
filesystem and device-level write overhead. Space amplification is
referenced bytes divided by the preload dataset's logical key/value bytes.
These are engine-level measures. Ratios with a zero denominator are
unavailable. The manual compaction rate divides its published bytes by the
duration of that call. The request latency histogram is disabled for these
runs because the driver directly measures individual operations.

## Release baseline

The following commands used a read-only checkout in
`fastdb-local-toolchain:codecs` on Docker Desktop with a CPU quota
equivalent to two CPUs. The build used GCC 12.2.0, CMake 3.25.1, Release defaults
(`-O3 -DNDEBUG`), both optional codecs disabled and no sanitizers. The
container ran Debian Bookworm userspace on Linux
`6.18.58.1-microsoft-standard-WSL2` (x86-64, Intel Core i5-12450H).
`/tmp` used OverlayFS and the container memory limit was unset.

```sh
make -C /repo benchmark BUILD_DIR=/tmp/p47-release BUILD_TYPE=Release BENCH_ARGS=--help
cd /tmp/p47-release
for rep in 1 2 3; do
  ./fastdb-bench --mode memory --workload mixed --records 10000 --operations 100000 \
    --threads 2 --warmup 5000 --seed 73021 --format json
  ./fastdb-bench --mode lsm --workload negative --records 1024 --operations 4000 \
    --threads 2 --warmup 200 --seed 73021 --durability sync --block-bytes 4096 \
    --bloom-bits 10 --cache-bytes 4194304 --format json
  ./fastdb-bench --mode lsm --workload mixed --records 1024 --operations 4000 \
    --threads 2 --warmup 200 --seed 73021 --durability sync --block-bytes 4096 \
    --bloom-bits 10 --cache-bytes 4194304 --compaction size_tiered --format json
  ./fastdb-bench --mode memory_persistent --workload sequential --records 256 --operations 1000 \
    --threads 2 --warmup 100 --seed 73021 --read-percent 0 --value-bytes 64 \
    --durability group_commit --format json
done
```

### Results on 2026-11-29

| Workload | Run | Ops/s | P50 ns | P95 ns | P99 ns | Max ns | Peak RSS KiB | Engine bytes | Disk bytes | Reopen ns |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Memory mixed | 1 | 907339.0 | 447 | 11404 | 35737 | 424766 | 6512 | 3520200 | 0 | 0 |
| LSM negative | 1 | 31864.5 | 33730 | 40699 | 71858 | 14121325 | 2108 | 11058732 | 317871 | 3392141 |
| LSM mixed | 1 | 2203.4 | 36110 | 2143529 | 2644632 | 223606798 | 2304 | 11280492 | 317871 | 3092225 |
| RAM persistent writes | 1 | 603.4 | 3220929 | 3584136 | 4385074 | 18142102 | 1796 | 6917892 | 29301 | 2302860 |
| Memory mixed | 2 | 853718.0 | 474 | 12100 | 39088 | 668069 | 6756 | 3520200 | 0 | 0 |
| LSM negative | 2 | 31604.0 | 33808 | 41715 | 85496 | 14469123 | 1956 | 11058732 | 317871 | 3432961 |
| LSM mixed | 2 | 2206.1 | 36358 | 2112519 | 3045227 | 239357924 | 2256 | 11280492 | 317871 | 3233666 |
| RAM persistent writes | 2 | 618.9 | 3182414 | 3480919 | 3949425 | 14006264 | 1876 | 6917892 | 29301 | 2405761 |
| Memory mixed | 3 | 855470.8 | 465 | 11696 | 39469 | 227566 | 6632 | 3520200 | 0 | 0 |
| LSM negative | 3 | 28883.4 | 33875 | 50093 | 182832 | 20705976 | 2228 | 11058732 | 317871 | 3615916 |
| LSM mixed | 3 | 2199.1 | 36046 | 2146660 | 2543931 | 171915928 | 2484 | 11280492 | 317871 | 3240178 |
| RAM persistent writes | 3 | 610.3 | 3221626 | 3511624 | 4097270 | 14577362 | 1700 | 6917892 | 29301 | 2327960 |

Each memory run completed 79,928 GETs and 20,072 PUTs. Each LSM
negative run found all 4,000 requests absent. Key-range pruning ruled
out four requests, and Bloom filters ruled out 3,948 of the 3,996
table probes. Manual leveled compaction emitted 1,907,226 bytes in six
promotions and averaged 16.80–16.95 MB/s per run. The space amplification
ratio was 1.1413.

Each mixed LSM run completed 3,179 GETs and 821 PUTs with 821 measured
WAL syncs. Measured read amplification was 0.7493–0.7575 table probes
per GET. The runs each published one tiered compaction and wrote
317,871 bytes of compaction output at 15.63–16.93 MB/s. Write and space
amplification were 3.5202 and 1.1413, respectively.

The persistent-memory runs each completed 1,000 PUTs with 500 measured
group syncs. Write and space amplification were 2.1163 and 1.4307.

These runs are local native baselines using clean reopen and a warm
filesystem cache. They are separate workloads with different guarantees,
so use each as a baseline for its own configuration. Server and document
patch benchmarks use the separate authenticated runs below. Release-scale
concurrent stress is recorded in V153. Physical device I/O measurements
remain open.

## Matched native durability runs

`benchmarks/durability.sh` runs synchronous and group-commit variants of
the same write workload in persistent memory and LSM. Each variant gets
a fresh database. The script alternates the durability order across
repetitions and emits one JSON object per run. The seed, preload size,
operation count, warmup count, key and value sizes, and worker count
are fixed across each pair. Both policies acknowledge after the required
WAL sync. The benchmark uses the engine's default group-commit settings.

```sh
CC=gcc cmake -S . -B /tmp/p87 -DCMAKE_BUILD_TYPE=Release \
    -DFASTDB_ENABLE_LZ4=OFF -DFASTDB_ENABLE_ZSTD=OFF
cmake --build /tmp/p87 --target fastdb-bench --parallel 2
sh benchmarks/durability.sh /tmp/p87/fastdb-bench 3 2000 256 100 > native-durability-v161.jsonl
```

Each command measures writes only, with two workers, seed `73021`,
eight-byte keys and 64-byte values. LSM uses 4 KiB blocks, ten Bloom
bits per key, a 4 MiB block cache and leveled compaction. Compare rows
within a storage mode. Preload, warmup, final maintenance and clean
reopen have separate timing fields. The workload checksum and bytes
confirm the pairs measure the same generated work.

V161 ran on Docker Desktop Linux with an Intel Core i5-12450H, a
two-CPU quota, an unset container memory limit, and overlayfs at
`/tmp`. The kernel was Linux 6.18.58.1 under WSL2 on x86-64. GCC
12.2.0 and CMake 3.25.1 built Release with `-O3 -DNDEBUG`, both codecs
disabled and no sanitizer. The 12 runs took 60.79 seconds elapsed.

| Mode | Durability | Ops/s, median (range) | Median of run P99s (ms) | Measured WAL syncs per run |
|---|---|---:|---:|---:|
| Persistent memory | Sync | 474.4 (462.3–480.3) | 3.720 | 2,000 |
| Persistent memory | Group commit | 593.9 (593.2–594.8) | 4.807 | 1,000 |
| LSM | Sync | 451.4 (445.1–459.6) | 4.151 | 2,000 |
| LSM | Group commit | 592.8 (585.4–595.0) | 4.657 | 1,000 |

All runs completed 2,000 measured writes with zero BUSY retries,
workload checksum `14354512257775247118`, 144,000 logical write bytes
and 264,000 WAL frame bytes. The raw rows include all latency
percentiles, charged memory, peak RSS, disk sizes, amplification and
reopen time. [V161 JSON Lines](verification/benchmarks/native-durability-v161.jsonl)

At this worker count and filesystem, group commit improved throughput
and increased median run P99 latency. These are local synchronous
acknowledgment measurements with clean reopen. Results depend on the
storage stack, commit settings and concurrency.

## Authenticated REST and guarded document PATCH

`BenchmarkAuthenticatedREST` uses the production Go server and native
SDK over a real TCP loopback listener. Each run opens a fresh database
and issues a write-scoped bearer key. The binary workload reads a key
and submits a compare-and-swap using the returned revision. The document
workload reads a document and sends a typed `$inc` PATCH with the returned
`If-Match` ETag. Both fetch the current revision before every mutation.
The binary value has an eight-byte counter and a 64-byte payload.
Documents retain the same logical payload in JSON and have a numeric
counter and a stable ID. Their wire sizes and validation costs differ.

The workload uses two workers with disjoint sets of 16 records, seed
`73021`, and 16 warmup GET/write pairs. Setup publishes the preload as
an SSTable or checkpoint. Each measured pair validates the GET and the
mutation response. After measurement, the driver confirms that an old
revision is rejected, that the rejection changes no revision, and that
every value and numeric revision survive a clean close and reopen.
The measured workload executes through normal authentication and grant
checks with request logging disabled for both workloads.

Build and install the native SDK from Release using GCC 12.2.0 and
CMake 3.25.1 with both codecs disabled. Run the test binary with Go
1.27.4 and the SDK paths configured as in V156.

```sh
GOMAXPROCS=2 go test ./server/httpapi -run '^$' \
    -bench '^BenchmarkAuthenticatedREST$' -benchtime=256x -count=3 -cpu=2
```

V162 used the same Docker WSL2 kernel, CPU quota and overlayfs as
V161. Each measured row has 256 GET/mutation pairs. Run throughput
uses wall time from worker launch to join. Individual latency samples
span sending the request through reading the reply body, and each
reported P99 is the median of three nearest-rank run P99s. The clean
reopen value measures the authenticated `POST /open` request.

| Mode | Workload | Durability | Median requests/s | GET P99 (ms) | Write P99 (ms) | WAL syncs per run |
|---|---|---|---:|---:|---:|---:|
| Persistent memory | Binary CAS | Sync | 849.3 | 3.216 | 6.144 | 256 |
| Persistent memory | Binary CAS | Group commit | 1,101.5 | 0.320 | 4.198 | 128 |
| Persistent memory | Document PATCH | Sync | 831.1 | 3.662 | 6.977 | 256 |
| Persistent memory | Document PATCH | Group commit | 1,008.6 | 0.452 | 5.525 | 128 |
| LSM | Binary CAS | Sync | 820.3 | 4.963 | 7.243 | 256 |
| LSM | Binary CAS | Group commit | 1,039.5 | 0.483 | 4.820 | 128 |
| LSM | Document PATCH | Sync | 730.5 | 3.768 | 6.885 | 256 |
| LSM | Document PATCH | Group commit | 879.6 | 0.718 | 5.465 | 128 |

All 24 runs completed 12,288 measured HTTP requests, including 6,144
mutations. Recovered values produced the same final checksum throughout.
Each binary run wrote 36,352 WAL frame bytes. Each PATCH run wrote
48,896 bytes. The collected rows include both raw latency arrays, the
effective native configuration, measurements of charged memory and
referenced disk bytes, and the process-wide RSS high-water mark of
33,236 KiB. This RSS includes the uninstrumented Go test driver and
server in the same process and is cumulative across its runs.
[V162 raw JSON Lines](verification/benchmarks/authenticated-rest-v162.jsonl)

Within each mode and workload, the tested group-commit configuration
used a 1 ms collection delay and halved the measured sync count. Both
policies wait for the required WAL sync. The reported requests/s are
for this small preloaded dataset and direct loopback connection. TLS,
concurrent conflicts on a shared record, and large schemas and indexes
can change the costs. The raw and document cases measure their own API
contracts, including validation and their distinct payload formats.
