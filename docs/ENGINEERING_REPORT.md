# FastDB engineering report

The engineering acceptance review covers the `64f96b7` checkout on Linux
x86-64. The implementation and verification gates are satisfied for
that candidate. Production deployment and redistribution require the
environment validation and owner decisions below.
[Implementation ledger](../PROGRESS.md#4-release-verification-gates)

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

### Design decisions

- Sequence numbers define record freshness. An atomic WAL frame carries
  each batch, while manifest publication controls which durable files
  recovery may use. The engine reports uncertain commits for the caller
  to reconcile after reopening. [Manifest decision](adr/0002-atomic-manifest.md) · [Persistence decision](adr/0003-serial-native-persistence.md)
- Serialized compaction bounds fan-in and coordinates publication with
  reader pins. Snapshot copies and pinned table views use charged
  resources and one snapshot slot per handle. [Compaction decision](adr/0004-serial-leveled-compaction.md) · [Scan and snapshot decision](adr/0008-lsm-snapshots-and-bounded-pages.md)
- Stable registration and collection identities isolate incarnations.
  Document replacements publish index entries and unique claims with the
  document in one conditional batch. Physical backup restores into a
  separate registration after validation. [Registry decision](adr/0013-registry-catalog.md) · [Index decision](adr/0017-managed-index-publication.md) · [Backup decision](adr/0019-physical-backup-publication.md)

## Verification evidence

The [fresh verification record](verification/NATIVE_CHECKPOINT.md#p810-final-unit-and-integration-verification-v169)
contains the exact commands and run results. The gate review retains the
prior release-scale measurements alongside the fresh full-suite results.
The changes between the hosted `77c37a8` release checkpoint and the
tested `64f96b7` checkout were documentation only.

| Gate | What the evidence verifies |
| --- | --- |
| G01 | V167 ran eight GCC 13 and Clang 18 profiles across Debug, Release and both codec settings. V169 reran full GCC Release and Clang Debug builds and installed C SDK tests. [Hosted matrix](verification/NATIVE_CHECKPOINT.md#p89-hosted-release-matrix-v167) |
| G02 | V169 reran volatile memory CRUD, binary and empty values, mode isolation and memory limit tests across the full native suite. [Native mode semantics](ARCHITECTURE.md) |
| G03 | V169 reran checkpoint, WAL replay, revision and reopen tests for both persistent modes. V076 and V077 cover interval sync and group-commit boundaries. [Durability](DURABILITY.md) |
| G04 | V079 and V081 cover flat and partitioned indexes, damaged filter handling, mixed-codec reopen and bounded decoder inputs. V169 reran the full dual-codec suite. [Codec verification](verification/NATIVE_CHECKPOINT.md#p45-zstd-and-mixed-codec-verification-v081) |
| G05 | V072 and V083 show safe deletion reclamation for the covered cases, retained masks, pinned reads and multi-level compaction. V169 reran their native regressions. [Compaction decision](adr/0004-serial-leveled-compaction.md) |
| G06 | V067 and V068 cover snapshot history, page bounds and allocation rollback. V153 exercises concurrent batch visibility and backpressure, and V169 reran the native concurrency suite under TSan. [Concurrency](CONCURRENCY.md) |
| G07 | V155 verifies acknowledgment and atomic recovery after process kills, torn WAL tails, EIO and ENOSPC. V169 reran the native fault and recovery tests. [Recovery matrix](verification/NATIVE_CHECKPOINT.md#p84-crash-recovery-and-filesystem-fault-matrix-v155) |
| G08 | Seed `0x4d595df4` passed 400,000 reference-model steps per mode in V151. The V167 hosted run repeated that 1.2-million-step workload. [Model run](verification/NATIVE_CHECKPOINT.md#p82-million-operation-differential-run-v151) |
| G09 | V153 measured a 12,667,372-byte two-input merge under the 1,048,576-byte engine cap, with 1,037,232 sampled engine bytes and nine process FDs on overlayfs. V167 repeated the merge and passed 4,194,304 LSM batches with 32,768 scans. [Stress and merge results](verification/NATIVE_CHECKPOINT.md#p83-sustained-stress-and-bounded-merge-v153) |
| G10 | V169 reran ASan, UBSan, LSan, TSan, Go race and cgo checks. V158 records zero Clang analyzer diagnostics across 29 translation units, and V167 repeated the native and Go fuzz campaigns. [Analyzer and fuzz results](verification/NATIVE_CHECKPOINT.md#p85-analyzer-triage-and-fuzz-verification-v158) |
| G11 | V098–V100 cover persisted strict and warn schema rules, guarded nested updates and concurrent stock reservations with WAL reopen. V169 reran the complete Go document suite. [Document operations](../server/httpapi/README.md) |
| G12 | V106 and V107 cover indexed and scan query parity, atomic unique claims and consistent indexes after reopen in both persistent modes. V169 reran the Go query and index suites. [Index regression evidence](verification/NATIVE_CHECKPOINT.md#p510-indexed-batch-and-schema-integration-v107) |
| G13 | V127 verifies live API responses and native error propagation. V169 checked OpenAPI, interactive docs, installed C clients and runnable Go, Python, Java and JavaScript examples. [API reference](../server/httpapi/README.md) |
| G14 | V160 tested 74 protected operations and 165 insufficient-grant denials, resource limits and redaction. V169 reran authorization, origin and limit regressions and the secure Compose smoke. [Security verification](verification/NATIVE_CHECKPOINT.md#p86-release-security-verification-v160) |
| G15 | V164 verified physical restore and bounded logical import in both persistent modes, including metadata, rejected incomplete streams and continued writes through a second restart. V169 included the drill in the fresh Go run. [Recovery drill](verification/NATIVE_CHECKPOINT.md#p88-authenticated-recovery-drill-v164) |
| G16 | V169 verified production Studio lint, strict TypeScript, the Vite build, 25 client tests and 24 Chromium tests against the real server. [Studio guide](../studio/README.md) |
| G17 | V169 exercised trusted HTTPS, readiness, authentication, graceful shutdown and volume reattachment for LSM and persistent memory using Compose. [Deployment](DEPLOYMENT.md) |
| G18 | V161 recorded matched native durability workloads. V162 saved 12,288 HTTP timings over 24 matched runs and verified every reopen. V169 reran the native benchmark smoke. Relative performance remains specific to the recorded environment and workload. [Benchmarks and raw results](BENCHMARKS.md) |
| G19 | V167 verified the hosted push and manual matrix, versioned SDK and server packages, relocation and checksums. V169 confirms candidate CI, fresh integration, and the current report and documentation inside the archives. [Release workflow](RELEASE_WORKFLOW.md) |
| G20 | V170 reconciles the gate evidence, known constraints, owner decisions and independent-review scope. The engineering checklist and deployment conditions are recorded below. [Final handoff](../PROGRESS.md#9-current-handoff) |

## Production-readiness rehearsal

The `4425bb1` candidate passed local recovery and workload rehearsals
with disposable data. The results establish what the tested deployment
could recover and where it applied backpressure. Target hardware and
application recovery objectives remain part of the deployment decision.

| Check | Observed result |
| --- | --- |
| Copied backup and restore | Both persistent modes restored revision 6030 into a fresh registry without the source data directory or grants. Each restore verified 2,050 raw values, 256 documents and their revisions, schema, index, tombstone and TTL semantics. Both rejected a deliberately damaged backup copy and retained a continued write across restart. Local copy through first verified read took 95.74 ms for LSM and 86.43 ms for persistent memory. [V171 drill](verification/NATIVE_CHECKPOINT.md#production-readiness-tls-workload-and-copied-backup-v171) |
| Authenticated application workload | Each persistent mode completed 10,000 mixed operations under TLS. P99 was 63.22 ms for LSM and 12.29 ms for persistent memory. The one-snapshot admission limit surfaced as HTTP 413 during concurrent indexed queries. The completed runs counted 73 and 36 read-only retries, respectively, and charged the retry time to operation latency. [V171 measurements](verification/NATIVE_CHECKPOINT.md#production-readiness-tls-workload-and-copied-backup-v171) |
| Larger-than-memory LSM workload | Each native profile completed 60,000 operations on 49.44 MB of logical data with a 32 MiB engine cap. The sync profile measured a 2.96-second maximum operation latency. Write amplification was 25.87× and 58.73× over the two workload mixes. Include compaction tail latency and storage writes in target acceptance. [V172 profiles](verification/NATIVE_CHECKPOINT.md#production-readiness-native-workload-profiles-v172) |
| Virtual power interruption | Eight abrupt QEMU guest cuts passed across LSM and persistent memory with sync and group commit. Each guest recovered all 48 witnessed atomic batches and retained batch 49 after another cut. The native recovery and fault suites also passed. [V173 guest and fault checks](verification/NATIVE_CHECKPOINT.md#production-readiness-guest-power-cuts-v173) |
| Physical power interruption | **NOT RUN.** Validation requires a disposable test instance using the intended filesystem and storage device, including its controller and write-cache configuration. [V173 test boundary](verification/NATIVE_CHECKPOINT.md#production-readiness-guest-power-cuts-v173) |

### Indexed-query contention and LSM latency follow-up

The follow-up reproduced 129 snapshot admission rejections across
20,000 TLS workload operations. It also observed a 5.95-second native
LSM operation and traced a separate point read waiting 3.42 seconds for
the database mutex. [V175 reproduction](verification/NATIVE_CHECKPOINT.md#indexed-query-contention-and-native-latency-reproduction-v175)

HTTP queries now wait for the snapshot slot within their five-second
deadline. True resource limits still return HTTP 413. Both persistent
modes completed the same workload with zero admission retries and
restored the same data and revisions from the copied backups. The reruns
shared the workstation with other verification jobs and recorded higher
end-to-end P99 in both modes. [V176 and V177 evidence](verification/NATIVE_CHECKPOINT.md#mixed-workload-reruns-after-query-and-lsm-fixes-v177)

LSM point reads and commits now queue in arrival order at the foreground
mutex. In the back-to-back 60,000-operation sync comparison, the maximum
fell from 5.70 seconds to 159.33 ms and throughput rose from 542 to
647 operations per second. P99 rose from 14.02 to 23.57 ms, and
storage write amplification rose from 25.77× to 31.28×. Both builds
verified the final revision after reopen. The mixed-workload reruns also
recorded lower native maxima with other checks sharing the host.
[V178 paired results](verification/NATIVE_CHECKPOINT.md#back-to-back-sync-lsm-comparison-v178) · [V177 mixed workload](verification/NATIVE_CHECKPOINT.md#mixed-workload-reruns-after-query-and-lsm-fixes-v177)

Native concurrency and sanitizer tests passed. Eight repeated virtual
guest cuts recovered all witnessed batches. [V176 checks](verification/NATIVE_CHECKPOINT.md#bounded-query-waits-and-foreground-fifo-verification-v176)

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
and scoped credentials and keep the data root private. Use physical
backup to preserve schemas, indexes and TTL deadlines. Use logical raw
export for bounded raw-key transfer. Rehearse restore into a new
registration, verify representative data and revisions, then verify
continued writes after another restart. [Deployment and recovery](DEPLOYMENT.md)

Treat an uncertain write or registry change as requiring reconciliation.
Recover the catalog before deciding whether to retry, then check the
persisted revision, value or retry receipt where the operation supports
one. Match the configured durability policy to the application's
acknowledgment guarantee. [Durability and uncertain outcomes](DURABILITY.md)

Use a trusted local filesystem and private parent paths. Volatile memory
discards records at close or exit. Async and interval durability can lose
acknowledged writes after a crash. Persistent TTL uses absolute UTC
deadlines, so clock corrections can change a live expiration decision.
[Durability](DURABILITY.md) · [Configuration](CONFIGURATION.md)

## Remaining risks

| Risk or owner decision | Evidence still needed |
| --- | --- |
| Filesystem and power-loss behavior | Run power interruption and crash testing on the intended filesystem, mount options and storage hardware. Current process-kill and injected-fault tests exercise the documented recovery protocol. [Durability assumptions](DURABILITY.md) |
| Independent review | Have a reviewer outside the implementation team sign off on the scope below. Automated tests can miss defects in storage, concurrency and authorization. [Concurrency](CONCURRENCY.md) · [Security](SECURITY.md) |
| Workload and capacity | Repeat the V177 and V178 profiles with representative data and traffic on the intended deployment. Measure query timeouts, tail latency, throughput and device write volume under the same conditions. Current limits include one snapshot per native handle and serialized compaction. [Configuration](CONFIGURATION.md) · [Benchmarks](BENCHMARKS.md) |
| Operators and platform scope | Rehearse backup transport, retention, recovery and key rotation under the deployment's access rules. Measure restore time from the intended backup location against the operator's recovery objectives. Verify additional target architectures before shipping their artifacts. [Deployment](DEPLOYMENT.md) |
| B002 FastDB licensing | The owner needs to choose the project license before redistribution. Candidate bundles carry the notices of their included runtime dependencies. [Third-party notices](THIRD_PARTY.md) |
| B003 Owner-supplied legacy files | The supported single-WAL layout was exercised using synthetic fixtures. Inspect any real legacy files independently and preserve their originals before conversion. [Migration limits](MIGRATION.md) |

### Independent review scope

1. Trace a synchronous acknowledgment through WAL append, sync, manifest
   publication and recovery. Check uncertain outcomes and file retirement
   at each I/O boundary. Include a power-interruption trial on the intended
   filesystem and storage hardware.
2. Review lock order, snapshot and file pins, memory accounting, FD
   bounds, and close while work is in flight. Exercise disk pressure and
   validate latency and backpressure on representative workloads.
3. Review server trust boundaries for registration paths, scoped grants,
   backup and restore, redacted logs and resource limits. Verify scoped
   credentials, certificate and key rotation, and recovery procedures in
   the target deployment.

Use the engineering candidate for controlled evaluation. Before storing
irreplaceable data, complete independent review, target-filesystem
power-loss validation, a real backup and restore drill, and representative
workload testing. Record those results and the owner's deployment decision
in the ledger.
