# FastDB engineering report

This report starts the final acceptance review for the `77c37a8` code
checkpoint. The test evidence supports an engineering candidate for Linux
x86-64. Release approval and the final audit are pending in the
[implementation ledger](../PROGRESS.md#4-release-verification-gates).

## Original defects

The prototype could delete the WAL on a failed flush, recover only the
newest WAL, reuse time-based file names, and return stale values from
unordered file enumeration. The SSTable merger produced empty output, and
the sparse index could reference a nonexistent record. The audit also
reproduced inconsistent GET ownership, inflated memory accounting on
overwrite, absent deletion and a CLI that hung on EOF. The reproducible
audit runs ten probes on the original source in disposable directories.
[Baseline audit](INITIAL_AUDIT.md)

## Implemented system

- The C17 library and CLI support volatile memory, WAL-backed persistent
  memory, and LSM. Writes use binary records, ordered revisions and
  conditional batches. Reads use a coherent view, and expired values and
  tombstones mask older records. Successful GET calls transfer an owned
  copy to the caller. [Architecture](ARCHITECTURE.md) · [Concurrency](CONCURRENCY.md)
- Persistent formats use explicit byte encodings and checksums. The WAL
  and manifest govern recovery and publication. Persistent memory uses
  checkpoints. LSM uses sorted, indexed table blocks, optional codecs,
  Bloom filters and bounded cache. Compaction streams bounded inputs and
  retires files after publication and the release of reader pins.
  [File formats](FILE_FORMAT.md) · [Durability](DURABILITY.md)
- The cgo server manages independent database registrations and scopes
  each native handle to a request or job. The document layer uses atomic
  revision, schema and index guards. The REST API exposes binary KV,
  document operations, queries, jobs and transfers. Studio serves from
  the same origin and shows real native state. [API reference](../server/httpapi/README.md) · [Studio](../studio/README.md)

## Verification evidence

| Area | Executed evidence |
| --- | --- |
| Native and hosted CI | Eight GCC 13 and Clang 18 profiles each passed 40 cases. Address, undefined-behavior and leak checks passed 39 cases. TSan passed nine concurrency cases. [Hosted matrix](verification/NATIVE_CHECKPOINT.md#p89-hosted-release-matrix-v167) |
| Model and resource limits | Seed `0x4d595df4` passed 400,000 steps per mode. Concurrent LSM stress passed 4,194,304 batches and 32,768 scans. The two-input merge consumed 12,667,372 bytes under a 1,048,576-byte engine cap. [Model](verification/NATIVE_CHECKPOINT.md#p82-million-operation-differential-run-v151) · [Resource evidence](verification/NATIVE_CHECKPOINT.md#p83-sustained-stress-and-bounded-merge-v153) |
| Durability and fault handling | Process-kill boundaries, torn WAL tails, returned EIO and ENOSPC, and retries were exercised in disposable databases. Release recovery and fault labels passed 21 and 17 cases. [Recovery matrix](verification/NATIVE_CHECKPOINT.md#p84-crash-recovery-and-filesystem-fault-matrix-v155) |
| Authenticated operations | The security suite exercised route and grant isolation, size limits, redaction and TLS deployment behavior. The backup drill verified physical restore and logical import in both persistent modes, including continued writes after a second restart. [Security evidence](verification/NATIVE_CHECKPOINT.md#p86-release-security-verification-v160) · [Recovery drill](verification/NATIVE_CHECKPOINT.md#p88-authenticated-recovery-drill-v164) |
| Integration and artifacts | The Go suites, API examples, interactive docs, 25 Studio client checks and 24 browser tests passed. Compose verified TLS, graceful restart and persistence. Versioned Linux SDK and server archives passed extraction, checksum, C-client relocation and live-server checks. [Artifact verification](verification/NATIVE_CHECKPOINT.md#p89-hosted-release-matrix-v167) |
| Performance | The native durability experiment recorded matching logical checksums across paired runs. The authenticated REST and guarded PATCH experiment saved 12,288 timings across 24 matched runs and verified every reopen. Results apply to the documented hardware and workloads. [Benchmarks](BENCHMARKS.md) |

## Operations

From a Linux checkout with Docker and Node available, the following
commands reproduce the historical audit, native verification, integrated
build, and trusted Compose smoke. Use a disposable checkout or existing
test fixtures for the fault and migration drills.

```sh
make test-baseline
make test BUILD_TYPE=Release
make test-recovery BUILD_TYPE=Release
docker build --target studio-browser -t fastdb-studio-browser .
node tests/compose_smoke.mjs fastdb-report-verify:local --build
```

The [CI and archive guide](RELEASE_WORKFLOW.md) gives the scheduled jobs
and package verification command. For a real deployment, provision TLS
and scoped credentials, keep the data root private, and rehearse restore
to a new database before relying on backups. Use the physical backup
procedure when schemas, indexes and TTL deadlines must survive. Use
logical raw export for bounded raw-key transfer. [Deployment and recovery](DEPLOYMENT.md)

## Remaining risks

| Risk or owner decision | Evidence still needed |
| --- | --- |
| Filesystem and power-loss behavior | Run power interruption and crash testing on the intended filesystem, mount options and storage hardware. Current process-kill and injected-fault tests exercise the documented recovery protocol. [Durability assumptions](DURABILITY.md) |
| Independent review | Have a storage engineer review acknowledgment, publication and recovery ordering, then review lock lifetimes, cleanup, bounds and HTTP grant paths. Automated tests alone cannot establish production safety. [Concurrency](CONCURRENCY.md) · [Security](SECURITY.md) |
| Workload and capacity | Benchmark representative keys, values, reads, writes and durability settings. Track engine charges, RSS, descriptors, disk headroom and tail latency independently. Current limits include one snapshot per native handle and serialized compaction. [Configuration](CONFIGURATION.md) · [Benchmarks](BENCHMARKS.md) |
| Operators and platform scope | Rehearse backup, recovery and key rotation under the deployment's real access and retention rules. Verify additional target architectures before shipping their artifacts. [Deployment](DEPLOYMENT.md) |
| FastDB licensing | The owner needs to choose the project license before redistribution. Candidate bundles carry the notices of their included runtime dependencies. [Third-party notices](THIRD_PARTY.md) |
| Owner-supplied legacy files | The supported single-WAL layout was exercised using synthetic fixtures. Inspect any real legacy files independently and preserve their originals before conversion. [Migration limits](MIGRATION.md) |

Independent review, target-filesystem power-loss validation, backup
drills and representative workload testing are required before storing
irreplaceable data. The next acceptance step is to trace every release
gate to its current evidence and record any gaps explicitly.
