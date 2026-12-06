# PROGRESS.md — FastDB implementation ledger

**Specification:** [AGENTS.md](./AGENTS.md)  
**Repository:** https://github.com/Sanu-2004/fastdb  
**Initial state:** Prepared from a source review of the original repository; no agent implementation or runtime verification has been performed by the author of this ledger. The current checkout may differ.  
**Release status:** LOCAL 0.1.0 VERIFIED — Linux x86-64 Docker, SDK and server bundles. Production validation and the owner's deployment and redistribution decisions remain open.\
**Last updated:** 2026-12-06\
**Last verified base commit / branch:** `fae6f7c` / `main`. V179 verifies the local Docker, SDK and server release bundles.
**Current milestone:** P8 — release hardening and integration evidence.\
**Next task:** Owner review of the engineering candidate and target-deployment validation.

## 1. How to use this file

This is the durable source of progress across coding-agent sessions. `AGENTS.md` defines the engineering contract. Actual code and executed tests determine what is complete. Before every session, read both files, inspect the current branch and working tree, and verify relevant prior claims. Continue with the earliest unfinished unblocked task whose prerequisites are satisfied. Do not rewrite already-working modules just because this is a new session.

Status vocabulary (use exactly these terms in task rows):

- `TODO`: not started or not verified against the current implementation.
- `IN_PROGRESS`: implementation, verification or documentation remains incomplete.
- `BLOCKED`: an external or technical dependency prevents safe continuation; add a blocker ID and next action.
- `DONE`: implementation, relevant tests, and documentation are verified; cite concrete evidence in the row.
- `DEFERRED`: optional or owner-approved scope change only, with rationale. Cannot satisfy required release gates.

Evidence vocabulary for verification records: `PASS`, `FAIL`, `NOT RUN`, `BLOCKED`, `STALE`, `N/A` (justify N/A). Record command, date, commit/working-tree context and output reference, not just a checkmark. Mark evidence STALE when a relevant code change invalidates it. Never count pre-existing code as DONE without testing. Preserve stable task IDs; split a large task into e.g. P2.3a/P2.3b as necessary. Do not delete an uncompleted requirement.

After every meaningful batch of changes and before ending a session: update task status/evidence, gate status, blockers, session log and handoff. Use repository-relative evidence paths or CI job URLs. Keep long logs under `docs/verification/` or in CI artifacts; do not commit secrets, user data, huge binaries or generated database files. If no commit exists, say so and record dirty paths.

## 2. Historical baseline at `ca5a528`

| Existing component | Observed state (not verified by execution) |
|---|---|
| Red-black memtable | Basic insertion/update/lookup and sorted traversal exist; invariants, failure handling and memory accounting unverified. |
| WAL | Text SET records; only newest log replayed in reviewed source. Durability and multi-generation recovery not established. |
| SSTables | Experimental sorted records with embedded recursive indexes/footers; parser and index correctness unverified. |
| Merge | `mergeSSTables()` incomplete; no working streaming compaction established. |
| Delete | No complete DELETE/tombstone path in the reviewed implementation. |
| Threading | Flush/compaction are synchronous in the reviewed code; thread safety not established. |
| Configuration | Compile-time macros; no runtime mode selection in the reviewed code. |
| API / Studio | No verified native ABI, HTTP server, optional schema layer or Studio implementation. |
| Tests / build | Makefile exists; no verified automated suite or production build. |

V002 reproduced ten of the baseline defects. The [initial audit](docs/INITIAL_AUDIT.md) separates executed findings from source inspection. The replacement native implementation is tracked below.

## 3. Milestone task ledger

Dependencies are expressed by milestone ordering plus explicit IDs when critical. Each row states a minimum exit criterion; the full specification in AGENTS.md remains authoritative. Evidence `—` means no verification is recorded.

### P0 — audit and foundation

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P0.1 | Inspect branch, commit, dirty tree, source, license, baseline build/run in temp directory; record environment and results. | DONE | V001, V002; branch, toolchain, disposable build and smoke recorded. |
| P0.2 | Initial audit: verify static defects; identify corruption/ownership/format risks; document initial decisions and legacy data handling. | DONE | V002 and [initial audit](docs/INITIAL_AUDIT.md); checked legacy source and layout. |
| P0.3 | CMake, Make wrapper, GCC/Clang build, library/CLI test harness, temp fixtures, warning and sanitizer profiles. | DONE | V003–V007; CMake/Make, GCC/Clang, CLI/native CTest, separate sanitizer profiles and install targets. |
| P0.4 | Baseline regression tests or reproducible defect fixtures; do not mask known failures; record exact expected failures before fixes. | DONE | V002; ten reproducible baseline defects in tests/legacy. |
| P0.5 | Architecture/invariant docs, module boundaries, dependency/toolchain choices, CI native baseline. | DONE | Architecture, concurrency, durability and configuration docs; ADR 0001; native CI configured. Hosted jobs not run. |

**P0 exit gate:** Reproducible baseline and build/test entry points; audit and regression evidence; no user data touched.

### P1 — native core and memory-only mode

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P1.1 | Opaque stable C API, statuses, options, ownership, version, build static/shared libs. | DONE | V003–V004, V007; opaque C ABI, version, statuses, options, ownership and static/shared consumers. |
| P1.2 | Binary-safe record encoding/comparator, sequence/TTL metadata, length and overflow checks. | DONE | V003–V005; exact byte layout, binary compare, length/record/frame checks and revision overflow tests. |
| P1.3 | Refactor red-black memtable; ordering/color/black-height tests, safe allocation and accurate memory tracking. | DONE | V003–V005; LLRB insertion/replacement/deletion, 65,536-operation model test plus invariants and byte accounting. |
| P1.4 | Memory-only open/close/PUT/GET/DELETE/exists/reinsert; no disk data writes; memory limits and physical reclamation. | DONE | V003–V005; binary CRUD, physical deletion, isolation, limits and no created files across CLI processes. |
| P1.5 | Serialized writer/read safety, revisions/CAS including expected absence, condition checks and atomic multi-key batches. | DONE | V003–V005; revision/absence CAS, pre-batch conditions, atomic multi-key commits and allocation-failure rollback. |
| P1.6 | Ordered iterator/range/prefix scans with documented bounds, ownership and errors. | DONE | V003–V005; captured pages, inclusive/exclusive bounds, binary prefixes, count/byte budgets and owned lifetime. |
| P1.7 | Runtime configuration validation, independent DB instances, CLI CRUD and error handling. | DONE | V003–V005; runtime memory-mode limits and independent handles, binary hex CLI and argument/EOF tests. |
| P1.8 | Native unit/integration/model tests; verify binary zero bytes, empty values, OOM, repeated updates, absence and conflicts. | DONE | V003–V005; native unit, model, concurrency, integration and allocation-fault tests. Release-scale stress remains P8. |

**P1 exit gate:** Working standalone memory DB and native ABI; safe CRUD/CAS/batches; no memory persistence side effects.

### P2 — persistence and recovery

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P2.1 | Filesystem abstraction with robust I/O, 64-bit offsets, sync/rename, exclusive directory lock, failpoints. | DONE | V003–V005; relative file opens after exclusive lock, 64-bit offsets, short I/O, EINTR, ENOSPC, sync/rename and fault injection. |
| P2.2 | Versioned binary WAL/batch frames, CRC, rotation, persistent IDs, all configured sync policies (group commit may finish P4.3). | DONE | V016–V018 verify frames, rotation and reopen. V076–V077 verify interval and group commit. |
| P2.3 | Durable manifest/CURRENT and atomic version edits, high-water IDs/sequences, manifest rotation. | DONE | V008–V011; checksummed bounded MANIFEST snapshot, atomic generation replacement, monotonic file reservation, high-waters and uncertainty tests. ADR 0002. |
| P2.4 | SSTable block format and writer: sorted records, offset array, checksums, metadata/footer and bounds. | DONE | V008–V010; bounded SSTable writer, sorted admission, large records, checksummed blocks, offset arrays, properties, footer and sync failure. |
| P2.5 | SSTable reader/iterator/seek/status, corruption-safe binary search and multi-version block handling. | DONE | V008–V010; positional reader, verify/seek/iteration, cross-block versions, checked offsets and corruption versus EOF. |
| P2.6 | Bloom filter v1 and sparse block index; no false negatives, tombstones included, checked metadata. | DONE | V008–V010; bounded index and per-block Bloom partitions, 2,048-key no-false-negative fixture, tombstone/TTL metadata inclusion, corruption fallback and counters. |
| P2.7 | Serial flush, durable file+manifest publication, WAL retention until commit; never discard data on failed flush. | DONE | V016–V018; public serial L0 flush, WAL retention until durable catalog publication, cleanup and reopen. |
| P2.8 | Reopen/recovery from all required WALs, atomic batch replay, incomplete tails vs corruption, orphan handling. | DONE | V016–V018; native LSM reopen validates catalog and table metadata, replays ordered WALs into a provisional tree, repairs active tails and reconciles reserved orphan files. |
| P2.9 | Persistent in-memory mode, atomic checkpoints and recovery; no silent eviction. | DONE | V016–V018; persistent memory checkpoints manually and before segment rotation, replays covered history and complete frames, preserves empty-checkpoint revisions and refuses implicit eviction. |
| P2.10 | Legacy detection; offline verified export/migration if feasible or explicit limitations; preserve originals. | DONE | V016–V018; legacy layout refusal without source writes and offline single-WAL exporter with no-clobber output. Unsupported layouts documented. |
| P2.11 | Persistence fault and subprocess crash tests; durable acknowledgments, manifest publication and recovery verified. | DONE | V016–V018; native storage I/O faults, partial frame kill, and 18 public L0/checkpoint process-kill cases. Release-scale crash matrix remains P8.4. |

**P2 exit gate:** All three modes work; checked persistence; replay, flush and failure tests establish documented guarantees before background workers.

### P3 — compaction, concurrency, snapshots and bounded resources

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P3.1 | Two-way streaming merge with checked iterators; newest sequence wins; preserve needed tombstones and input on errors. | DONE | V019–V021. Two immutable SSTable streams merge in unsigned key/revision order. Checked iterator failures preserve sources. Versions, tombstones and expiry metadata are retained. |
| P3.2 | K-way merge and bounded output splitting, file/metadata buffers and fan-in; tests for duplicate keys and errors. | DONE | V019–V021. Heap merge with reader/heap/writer workspace and fan-in limits, output count cap, key-group-preserving temporary output splitting and hard metadata limits. |
| P3.3 | Leveled scheduler, overlap closure, L0 and L1+ invariants, byte thresholds, cascading and bottommost behavior. | DONE | V026–V028. Serial threshold selection, cascading, closed range checks, two-input overlap staging and terminal level behavior. [ADR 0004](docs/adr/0004-serial-leveled-compaction.md). |
| P3.4 | Manual range/full compaction and disabled mode; atomic manifest publication and safe reclamation. | DONE | V026–V028 and V071 verify manual promotion, WAL continuity, bounded admission, failure recovery and reopen. Full maintenance promotes eligible tables to the last level. V071 reclaims shadowed PUTs while retaining masks. |
| P3.5 | Coherent read-view capture, pinned versions/files, active-to-immutable rotation and background flush worker(s). | DONE | V031, V036–V037. Optional single flush worker, bounded pinned GET/exists, coherent frozen and active reads, deferred reclamation, worker resumption, and shutdown. [ADR 0006](docs/adr/0006-pinned-sstable-reads.md). |
| P3.6 | Compaction worker(s), conflict reservations, commit revalidation, scheduling, safe failure/cancel/shutdown. | DONE | V050–V053: compiler/sanitizer matrix, 20x concurrency repeats, analyzer, Docker build/restart. Stable IDs and destination overlap closure are revalidated after detached merge; concurrent L0 flush is retained, temporary output IDs are protected, worker failure preserves inputs and retry/reopen succeeds; close drains active worker merge. Queued-before-start cancellation has code coverage by inspection but no separately gated regression. |
| P3.7 | Backpressure, queue/memory/FD/background budgets, disk headroom and safe error states. | DONE | V054–V060 cover low-space preflight, bounded worker queues, safe shutdown errors and atomic backpressure. V064 verifies active plus frozen memory saturation and compaction workspace admission. V065 measures the persistent memory rotation peak of five FDs. V066 verifies the LSM floor of ten across recovery and a pinned read, two-reader compaction, WAL rotation and foreground flush. GCC Debug, Clang Release, ASan/UBSan with leak detection and Docker Release each passed 23/23. TSan passed 15 executions across three concurrency tests. Bounds are engine-accounted and disk preflight is advisory. V073 measures the engine charge during a two-input merge. Release-scale RSS measurement is tracked in P8.3. |
| P3.8 | Native snapshots and history retention across memtable and disk; atomic batch visibility; coherent merged scans. | DONE | V067 verifies memory capture and allocation rollback. V068 verifies active/frozen and SSTable snapshot capture, file retention through compaction, coherent live and snapshot range/prefix pages, binary ordering, tombstone masking, and scan error propagation. All full configurations passed 24/24 and TSan passed 20 executions. See [ADR 0008](docs/adr/0008-lsm-snapshots-and-bounded-pages.md). |
| P3.9 | TTL with controlled clock, expiration masking, physical reclamation and explicitly enabled memory eviction policies. | DONE | V069 verifies TTL in all modes and bounded purge in both memory modes. V070 adds opt-in FIFO, LRU and LFU, charged live capacity and atomic victim removal in memory-only mode. Persistent modes reject eviction. Tests cover policy ordering, snapshot retention, staging headroom, allocation rollback and default admission. Full profiles 26/26 each. TSan passed 20 executions. |
| P3.10 | Safe obsolete-version/tombstone collection with proof, active snapshot checks and no data resurrection. Depends P3.8/P3.9. | DONE | V071 verifies shadowed PUT reclamation. V072 verifies bottom-level DELETE reclamation, retention over unselected older data, snapshot pins before and during a merge, recovery coverage, and reinsertion. See [ADR 0004](docs/adr/0004-serial-leveled-compaction.md). |
| P3.11 | Multilevel integration, crash during compaction, concurrent GET/PUT/DELETE, history checks, TSan and bounded-memory merge verification. | DONE | V072–V073 include compaction process-kill checks and a three-level integration fixture. The detached L1/L2 merge processes 300,067 input bytes within a 262,144-byte engine cap. At the write gate, charged memory with concurrent mutations was 253,497 bytes. Snapshot history and every live key/revision are checked after publication or reopen. Full profiles passed 26/26 each and TSan passed 20 executions. |

**P3 exit gate:** Concurrent LSM storage works across levels, durable reads remain correct, no resurrection, and large merge memory use is measured and bounded.

### P4 — performance and configuration hardening

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P4.1 | Optional arena allocator with real allocation accounting, bounded history and safe lifetime. | DONE | V074 verifies the opt-in LSM arena, charged chunk capacity, allocation and admission rollback, snapshot lifetime, arena retention across a failed frozen flush, and two-WAL recovery after SIGKILL. Full profiles passed 26/26 each and TSan passed 20 executions. |
| P4.2 | Thread-safe bounded LRU block cache, file ID/offset keys, pinned-block lifetime, metrics. | DONE | V075 verifies the opt-in per-database cache, byte cap, LRU eviction, iterator pins, fault bypass, corruption rejection, file-ID isolation through compaction, concurrent hits and stats. See [ADR 0010](docs/adr/0010-bounded-sstable-block-cache.md). |
| P4.3 | Group commit and interval sync worker; durable ACK ordering and sync-failure tests. | DONE | V076 verifies interval sync. V077 verifies one group sync for concurrent PUT/CAS/batch in both persistent modes, no early acknowledgement or live visibility, bounded count and bytes, rotation, failure outcomes, expiry purge and process-kill recovery. |
| P4.4 | Partitioned/hierarchical indexes and filters; bounded construction and lookup across large SSTables. | DONE | V078 verifies bounded v1 Bloom reads. V079 verifies v2 writer limits, root and leaf checks, a table above 2 MiB under 64 KiB reader workspace, revisions crossing leaves, and mixed v1/v2 compaction and reopen. [ADR 0011](docs/adr/0011-partitioned-sstable-indexes.md). |
| P4.5 | Optional LZ4/Zstd codecs, encoded per file; mixed-format/corruption tests. | DONE | V080 and V081 verify both optional codecs, raw fallback, mixed compaction, checked decoding, cache and recovery memory accounting, expansion headroom, installed clients and Docker builds. |
| P4.6 | Size-tiered compaction and validated storage profiles; consistent search semantics across overlapping runs. | DONE | V082 verifies all six native profiles. V083 verifies bounded size-tiered selection and split progress, revision-based reads, expiration and DELETE masks, snapshots, compatibility with leveled reopen, concurrent flush and crash recovery. [ADR 0012](docs/adr/0012-size-tiered-compaction.md). |
| P4.7 | Native stats/metrics and benchmark harness; repeatable baseline measurements before optimization. | DONE | V084 verifies storage inventory and activity. V085 verifies request latency, WAL sync and Bloom diagnostics and the installed benchmark. Twelve Release baselines across four configurations are recorded in [BENCHMARKS.md](docs/BENCHMARKS.md). Server and document benchmarks remain in G18. |
| P4.8 | Runtime config introspection, live/reopen/migrate classification, low-memory and resource-limit tests. | DONE | V086 verifies effective configuration. V087 verifies the installed Draft 2020-12 schema against native defaults, lower persistent reopen limits, and combined cache, metrics, flush and compaction workspace limits. |

**P4 exit gate:** Configurations are real, bounded and tested; performance improvements backed by measurements, not claims.

### P5 — multi-database and document functionality

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P5.1 | Reusable cgo bridge, memory ownership, errors, handle lifecycle, real native tests. | DONE | V088–V089 verify CRUD, CAS, batches, native status mapping, and WAL replay. V090 verifies TTL and reopen, full native configuration, stats, snapshot and scan ownership, and concurrent close against the installed shared library. |
| P5.2 | Multi-DB registry and crash-recoverable lifecycle; independent modes/limits; path confinement. | DONE | V091–V092 verify durable configuration and grants, independent native handles, descriptor-confined paths, leases, explicit deletion, and restart across creation and deletion boundaries. Memory registrations reopen empty. |
| P5.3 | Collision-free raw/document/system namespaces, collections and safe deletion/recreation with new IDs. | DONE | V093–V094 verify native namespace isolation, atomic collection lifecycle, durable fresh IDs, restart-safe bounded cleanup, and scoped raw CRUD, CAS, batches and scans. |
| P5.4 | JSON document CRUD, generated/supplied IDs, revisions, strict parsing and numeric precision. | DONE | V095–V096 verify strict JSON, exact numbers, generated and supplied IDs, native revisions, replacement and deletion conflicts, and WAL recovery over prior LSM and checkpoint data. |
| P5.5 | Optional schemaless/strict/warn JSON Schema, persistent versions, dry-run and coordinated schema migration. | DONE | V097–V098 verify Draft 2020-12 dry runs, durable policy history, strict rejection and warn results, stable compatibility reports, explicit override and native revision guards. |
| P5.6 | Atomic JSON Patch and typed operators; nested/array edits, schema validation and conditional native batches. Depends P1.5/P5.5. | DONE | V099–V100 verify all JSON Patch and typed operators, nested edits, exact decimals, conditions, rollback, revision and schema guards, bounded execution and WAL reopen. |
| P5.7 | Atomic conditional updates and document batches, concurrent increments and stock reservation tests. | DONE | V100–V102 verify stock reservations, increments, mixed batches with typed predicates, guard and schema rollback, one winning reservation batch under contention, and complete versus torn batch recovery in both persistent modes. |
| P5.8 | Query DSL, bounded scans, filter/projection/sort, stable cursors and explain. | DONE | V103–V104 verify bounded snapshot scans, nested filters and projection, exact scalar order with stable ID ties, signed revision-bound cursors, cancellation, execution statistics and explain. |
| P5.9 | Single-field/unique/compound indexes, atomic document/index updates, lifecycle/rebuild/TTL and scan parity tests. | DONE | V105–V106 verify ordered components, durable lifecycle, atomic maintenance and unique claims, explicit indexed query plans with scan parity, and expired-owner revalidation. Lifecycle operations are bounded by snapshot and native batch budgets. |
| P5.10 | Document-layer integration, concurrent index uniqueness and schema transition tests, restart verification. | DONE | V107–V108 verify indexed torn-batch recovery, stale-policy rejection, uniqueness under strict validation, registry restart in all modes and bounded retirement across restart without collection resurrection. |

**P5 exit gate:** Real document storage, optional schema and atomic partial updates work with no lost updates; indexed queries agree with scans.

### P6 — REST server, security and operations

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P6.1 | HTTP server lifecycle/config/shutdown, native handle pinning, validated requests and consistent errors. | DONE | V109–V110 verify local HTTP lifecycle, graceful native lease drain, request-scoped lease acquisition and cancellation, bounded strict JSON, redacted native error mapping and YAML/environment/CLI startup config. |
| P6.2 | Versioned database, KV CRUD/batch/scan/CAS and maintenance APIs; binary-safe encoding. | DONE | V111–V112 verify lifecycle, binary KV with WAL reopen, conditional batches and scans, confirmed deletion, reopen-required metrics configuration, flush/compaction and real paged storage inventory. |
| P6.3 | Collection/document/schema/query/index routes, ETags/If-Match, conflict and validation responses. | DONE | V113–V115 verify collection lifecycle, conditional CRUD and PATCH, atomic document batches, schema history, validation and compatibility, scoped query cursors and explain, index lifecycle and bounded retirement cleanup. |
| P6.4 | Authentication/bootstrap/API keys and database-scoped RBAC; explicit loopback-only dev bypass, TLS/CORS/CSRF as applicable. | DONE | V116–V117 verify bootstrap and persistent service keys, revocation, scoped read/write/admin grants, filtered discovery, TLS-required remote configuration and same-origin restrictions for bearer-only browser access. |
| P6.5 | Request/query limits, rate limits, cancellation, safe retries/idempotency semantics, job handling. | DONE | V118–V119 verify rate and burst admission, bounded async flush/compaction, cancellation and drain, job authorization and registration pinning, and atomic retry receipts for typed PATCH across both persistent modes. |
| P6.6 | Real metrics/health/readiness/storage catalog and compaction/job metadata, structured redacted logs. | DONE | V109 and V113 verify probes and storage catalog. V119–V121 verify job state, protected native metrics, HTTP latency, WAL/cache/Bloom and per-level measurements, and structured log redaction. |
| P6.7 | Consistent backup/checkpoint, restore to new DB, streaming import/export, verification and restore tests. | DONE | V122 verifies snapshot export. V123 verifies persistent-mode capture, durable publication, checkpoint and async jobs, verified new-database restore, interrupted-stage cleanup and atomic streaming import. |
| P6.8 | OpenAPI 3.1, interactive docs and executable C/Go/Python/Java/JS integration examples. | DONE | V124–V125 verify all 42 paths and 82 operations, the official OpenAPI schema, the authenticated interactive explorer in Chromium and the C SDK plus Go, Python, Java and JavaScript examples. |
| P6.9 | API integration, cgo checks, Go race/vet, authorization/security tests, restart and restore validation. | DONE | V126–V127 verify both persistent modes, live OpenAPI response validation, authorization, admission and resource limits, vet, race and cgocheck2. |

**P6 exit gate:** Authenticated versioned REST API with real storage, tested lifecycle, permissions, document patches and operational workflows.

### P7 — FastDB Studio and deployment

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P7.1 | React/TS/Vite shell, API client/auth, accessible responsive light/dark UI and error/loading states. | DONE | V128–V129 verify the independent build, authenticated same-origin serving, a responsive themed shell, loading/error transitions and repeatable Playwright coverage. |
| P7.2 | DB dashboard and creation wizard for each mode/profile, config and lifecycle actions. | DONE | V130–V131 verify the live dashboard, all 11 native mode/profile pairs, settings validation, configuration and confirmed lifecycle actions with scoped authorization. |
| P7.3 | KV explorer with prefix/pagination and reversible binary/text/JSON editing, TTL/revision. | DONE | V132–V133 verify live scans, full values and expiry, reversible formats, absent-only creation and guarded replacement/deletion across conflicts and volatile reopen. |
| P7.4 | Collection/document explorer with nested edits, JSON Patch/operator editing, schema errors and revision conflicts. | DONE | V134–V135 verify scoped browsing, lossless JSON and tree inspection, nested edits, create/replace/delete, Patch/operators, schema feedback and stale ETag handling. |
| P7.5 | Schema editor, version/dry-run/migration UI. | DONE | V136–V137 verify active and historical policies, dry-run, compatibility reports, conflict recovery and confirmed incompatible publication. |
| P7.6 | Query workspace, results, explain, index management and real job status. | DONE | V138 verifies queries and explain. V139 verifies cursor navigation and stale recovery, index creation/rebuild/drop and real queued job outcomes. |
| P7.7  | Real LSM visualizer, actual file ranges, memtable/WAL/compaction stats; memory mode display. | DONE | V140 verifies the catalog across modes. V141 verifies exact SSTable bounds and physical counts, live native metrics and the inputs and outputs of the latest published compaction. |
| P7.8 | Admin flush/compact/backup/restore/import/export, permissions and confirmations. | DONE | V142 verifies confirmed storage jobs. V143 verifies managed backup and restore, bounded binary transfers, and confirmed guarded grant editing. |
| P7.9 | Playwright against real backend, mode creation, CRUD, nested edit, schema errors, conflicts, maintenance/deletion. | DONE | V145 maps all UI acceptance cases to passing live Studio tests, including first schema publication and mobile administration errors. V144 verifies process restart and confirmed deletion. |
| P7.10 | Docker/Compose, persistent volume, non-root runtime, secure defaults, health checks; restart and smoke tests. | DONE | V146 verifies standalone runtimes. V147 verifies Compose build, trusted host-local HTTPS, authenticated Studio/API access, TLS readiness, graceful stop, restart and volume reattachment. |

**P7 exit gate:** Real browser client and documented deployment verified end-to-end, not a mockup.

### P8 — release hardening and integration evidence

| ID | Task and minimum exit criterion | Status | Evidence / next action |
|---|---|---|---|
| P8.1 | Complete regression/unit/integration suite on GCC and Clang. | DONE | V148 and V149 verify all 36 cases in the Release and Debug profiles of GCC and Clang with both codecs disabled and enabled. Includes installed static/shared consumers. |
| P8.2 | Million-operation differential run, reproducible seed and result; snapshot/TTL/batch coverage. | DONE | V150 verifies the independent model and V151 passes 1,200,000 steps with seed `0x4d595df4` across all three modes. |
| P8.3 | Concurrent stress and bounded-memory compaction larger than configured budget; record peak RSS, engine-accounted bytes and FD counts. | DONE | V153 verifies 4,194,304 concurrent batches and a two-input 12,667,372-byte merge under a 1 MiB engine cap. Resource measurements, atomic backpressure and exact reopen checks passed. |
| P8.4 | Crash/recovery matrix and filesystem fault matrix with actual durable-state checks. | DONE | V155 reruns the publication, recovery and fault suites and adds synchronous/async WAL rotation cases in both persistent modes. EIO, ENOSPC, EINTR, fencing and exact recovery verified. Host power-loss validation remains open. |
| P8.5 | ASan/UBSan/LSan where supported, TSan, static analysis, Go race/vet, fuzz corpus/runs and fixes. | DONE | V158 resolves all three V157 diagnostics, verifies sanitizer and Go race/vet suites, and records two seeded native runs plus two Go parser fuzz campaigns. |
| P8.6 | Security review, malicious inputs, auth isolation, limits, log redaction, secure deploy guidance. | DONE | V159–V160 verify origin, a 74-operation grant matrix, wire-level limits and redacted diagnostics, plus current secure Compose behavior and persistence. |
| P8.7 | Reproducible benchmarks and result artifacts, limitations and fair durability comparisons. | DONE | V085 and V161 cover native profiles and matched native sync/group commit. V162 records authenticated binary CAS and revision-guarded PATCH across both persistent modes, with raw samples and exact recovered values. |
| P8.8 | Native install/package, CLI/server/Studio builds, integration examples, complete docs and migration/backup drills. | DONE | V163 verifies the relocated SDK, installed CLI and supported synthetic migration. V164 verifies backup and logical transfer across restart. V165 verifies packaged server and Studio builds, integration examples, trusted Compose and release documentation. B002 and B003 track owner decisions on licensing and real legacy data. |
| P8.9 | CI workflows, scheduled stress/fuzz, versioned release artifacts and complete test matrix. | DONE | V166 verifies local integration, extended workloads and archives. V167 verifies the hosted matrix, two sanitizer jobs, server/Studio/Compose integration, artifact staging and manual runs of the scheduled stress and fuzz jobs. Candidate redistribution remains subject to B002. |
| P8.10 | Engineering report, unresolved risk review, independent-review recommendations and final acceptance audit. | DONE | V169 reran full unit and integration verification. V170 reconciles G01–G20 with evidence and completes the report, risk review and independent-review scope. |

**P8 exit gate:** Every required task verified or explicitly reported unmet; no false production-ready claim. Owner decides whether to deploy.

## 4. Release verification gates

Gate status is independent of individual task status. PASS requires actual recorded verification on a relevant code version. If evidence becomes stale, mark STALE and rerun. NOT RUN is not failure, but does not establish readiness.

| Gate | Required evidence | Status | Evidence ID |
|---|---|---|---|
| G01 | Reproducible GCC + Clang build, C API/CLI and warnings check | PASS | V148–V149 verify Release and Debug GCC/Clang with warnings as errors, CLI regression and installed static/shared C clients. |
| G02 | Native memory CRUD, binary values and mode isolation/no accidental persistence | PASS | V019–V021. V074 revalidates the 512-byte memory fixture after adding the LSM allocator. |
| G03 | Persistent-memory checkpoint and reopen; LSM WAL replay and sequence recovery | PASS | V019–V021. V076–V077 revalidate WAL reopen and revisions with interval and group commit. |
| G04 | SSTable block/index/filter correctness and corrupt input safety | PASS | V019–V021, V075, and V078–V081. V079 validates directory and leaves. V080 and V081 check both codecs, corrupt payloads and lengths, disabled/unknown codecs, and mixed compaction. |
| G05 | Multi-level streaming compaction, latest sequence, safe tombstones/TTL, reopen | PASS | V026–V028, V069 and V071 cover streaming compaction, snapshot visibility, TTL/tombstone masking and reopen. V072 adds safe DELETE reclamation, non-resurrection, and WAL coverage checks. V083 verifies the size-tiered strategy. |
| G06 | Atomic batches/CAS/snapshots/scans, concurrent read/write correctness | PASS | V067–V068 cover complete batches, CAS, snapshots, merged scans and concurrent maintenance. V151 and V153 provide differential and stress evidence. V176 verifies LSM foreground ordering, Go snapshot admission and concurrency under TSan. |
| G07 | Fault injection and process-kill recovery; acknowledged durable state retained | PASS | V155 verifies WAL rotation, EIO and ENOSPC, and acknowledged-state recovery. V173 passed 21 recovery and 17 fault cases. V176 repeats eight virtual guest power cuts on the updated engine. Physical power interruption remains V174. |
| G08 | 1M-operation differential run with seed and reference model | PASS | V151 passed 400,000 model steps per storage mode in 33.09 seconds. |
| G09 | Concurrent stress, backpressure, measured large-dataset bounded-memory merge | PASS | V153 passed sustained concurrent LSM load and the two-input merge on tmpfs and overlayfs. |
| G10 | ASan/UBSan/LSan (supported), TSan, static analysis and fuzz results | PASS | V158 passed sanitizer suites, Go race/vet, all 29 analyzer units with zero diagnostics, 240,000 sanitizer-instrumented native fuzz cases and 20,015 Go fuzz executions. |
| G11 | Schema modes, nested atomic patches, increment and conditional-stock correctness | PASS | V098–V100 verify persisted schema modes, nested JSON Patch and typed edits, exact concurrent increments and conditional stock reservations with WAL reopen. |
| G12 | Query/secondary-index consistency, unique races and persistence | PASS | V106–V107 verify managed scan parity, uniqueness races and persisted entries and claims across LSM and persistent-memory recovery. |
| G13 | REST/cgo integration, HTTP errors, API docs and actual client examples | PASS | V109–V127 verify HTTP integration and errors. V176 verifies query admission and timeout mapping and reruns the Go, OpenAPI, SDK/example and browser suites. |
| G14 | Authentication/authorization and security/resource-limit tests | PASS | V160 verifies 74 protected operations, 165 insufficient-grant denials, bounds, redacted diagnostics and secure runtime checks. V159 verifies origin and authority. This is automated test evidence. |
| G15 | Backup/restore and import/export drill; restart and continued writes | PASS | V164 verifies physical and logical recovery. V171 and V177 restore independently copied backups in both persistent modes, verify all seeded values and document revisions, reject damaged copies and reopen continued writes. |
| G16 | Studio Playwright real-backend tests, build/lint/typecheck | PASS | V169 reran ESLint, strict TypeScript, the production build, 25 client tests and 24/24 live Chromium tests. V145 also ran the browser suite twice. |
| G17 | Docker Compose end-to-end, volume persistence, health and shutdown | PASS | V169 verifies trusted HTTPS, same-origin Studio, readiness, graceful shutdown and recovery from the reattached named volume. V147 also verifies the dual-codec image. |
| G18 | Actual reproducible benchmarks and documented resource/latency results | PASS | V085, V161 and V162 record native and authenticated workloads. V175 and V177 reproduce and rerun mixed TLS and larger-than-memory LSM profiles. V178 compares sync LSM builds back to back and records the P99 and write amplification tradeoffs. |
| G19 | CI mandatory jobs, versioned build deliverables, docs and engineering report | PASS | V167 and V169 verify hosted CI, versioned candidates and release documentation. V169 verified the final report in both archives and V170 audited its evidence and links. |
| G20 | Final risk/limitation audit; independent review and deployment caveats documented | PASS | V170 reviews all gates and records residual risks, operator conditions and the scope for independent review. External validation in the target environment remains a deployment prerequisite. |

## 5. Executed command and evidence log

Record actual local and CI runs here. Add one row per meaningful verification; group related commands only when exact results are recorded. Use `V001`, `V002`, etc. Evidence may refer to a concise committed report in `docs/verification/` or CI artifact.

| ID | Date / commit or working-tree context | Exact command and config/seed | Result | Evidence / failures |
|---|---|---|---|---|
| V001 | 2026-11-25 / baseline `ca5a528` | Windows Git: `git status --short --branch`, `git rev-parse HEAD`, `git ls-files`; Docker toolchain versions listed in the audit | PASS | Initial untracked contracts preserved. Linux GCC, Clang, CMake and Make available through Docker. |
| V002 | 2026-11-25 / archived baseline `ca5a528` and fixture working tree | `docker run --rm --network none --mount 'type=bind,source=D:\codex\fastdb,target=/repo,readonly' fastdb-local-toolchain:bookworm bash /repo/scripts/audit-baseline.sh` | PASS | Original Makefile and smoke passed. Ten expected defects observed. [Initial audit](docs/INITIAL_AUDIT.md). |
| V003 | 2026-11-25 / native working tree | GCC Debug CMake/CTest in Docker; exact commands in [native verification](docs/verification/NATIVE_CHECKPOINT.md) | PASS | 7/7, warnings as errors. |
| V004 | 2026-11-25 / native working tree | Clang Release CMake/CTest in Docker; see native verification | PASS | 7/7, warnings as errors. |
| V005 | 2026-11-25 / native working tree | GCC ASan/UBSan/LSan, non-PIE test executables; see native verification | PASS | 7/7. Earlier PIE run had CLI timeout. |
| V006 | 2026-11-25 / native working tree | GCC TSan build and CTest `-L concurrency` in Docker, with a separate non-PIE retry; see native verification | FAIL | Initial TSan runtime reported unexpected memory mapping; non-PIE retry exited SIGSEGV. No race-check result. |
| V007 | 2026-11-25 / native working tree | CMake install to temporary prefix and two independent package consumers; see native verification | PASS | Both static/shared consumers printed `hello`. |
| V008 | 2026-11-25 / persistence working tree | GCC Debug `make test BUILD_DIR=/tmp/fastdb-gcc`; full commands in [native verification](docs/verification/NATIVE_CHECKPOINT.md) | PASS | 13/13. |
| V009 | 2026-11-25 / persistence working tree | Clang Release CMake/CTest; see native verification | PASS | 13/13. |
| V010 | 2026-11-25 / persistence working tree | GCC ASan/UBSan/LSan with non-PIE test executables; see native verification | PASS | 13/13. |
| V011 | 2026-11-25 / persistence working tree | `ctest --test-dir /tmp/fastdb-pkg -L recovery --output-on-failure`, CMake install and both installed example targets; see native verification | PASS | 5/5 recovery tests, including one deterministic SIGKILL fixture. Static and shared consumers ran. |
| V012 | 2026-11-25 / persistence working tree | Clang 14 static analyzer over native core, storage and CLI; see native verification | PASS | No diagnostics on corrected command. |
| V013 | 2026-11-25 / start of Session 002 | GCC Debug `make test BUILD_DIR=/tmp/fastdb-resume` in the read-only Debian Docker fixture | PASS | 13/13, prior checkpoint independently rerun. |
| V014 | 2026-11-25 / public LSM working tree | `CC=gcc cmake -S /repo -B /tmp/fastdb-lsm-gcc -DCMAKE_BUILD_TYPE=Debug`, `cmake --build /tmp/fastdb-lsm-gcc --parallel`, `ctest --test-dir /tmp/fastdb-lsm-gcc --output-on-failure` | PASS | 15/15, including public LSM and sync/flush failure cases. |
| V015 | 2026-11-25 / public LSM working tree | `CC=clang cmake -S /repo -B /tmp/fastdb-lsm-clang -DCMAKE_BUILD_TYPE=Release`, `cmake --build /tmp/fastdb-lsm-clang --parallel`, `ctest --test-dir /tmp/fastdb-lsm-clang --output-on-failure` | PASS | 15/15. |
| V016 | 2026-11-25 / native persistent modes, exporter and crash fixtures | GCC 12.2 Debug CMake/CTest in Debian Docker, build directory `/tmp/fastdb-storage-gcc` | PASS | 18/18. |
| V017 | 2026-11-25 / native persistent modes, exporter and crash fixtures | Clang 14 Release CMake/CTest in Debian Docker, build directory `/tmp/fastdb-storage-clang` | PASS | 18/18. |
| V018 | 2026-11-25 / native persistent modes, exporter and crash fixtures | GCC Debug CMake/CTest, `-DFASTDB_SANITIZER=address -DCMAKE_EXE_LINKER_FLAGS=-no-pie`, `ASAN_OPTIONS=detect_leaks=1`, build directory `/tmp/fastdb-storage-asan` | PASS | 18/18. |
| V019 | 2026-11-25 / final native P2 and streaming merge | GCC 12.2 Debug CMake/CTest in `/tmp/fastdb-storage-gcc`. Exact commands in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | 19/19. Nine recovery tests, including 18 public process-kill scenarios within one test. |
| V020 | 2026-11-25 / final native P2 and streaming merge | Clang 14 Release CMake/CTest in `/tmp/fastdb-storage-clang`. See native verification. | PASS | 19/19. |
| V021 | 2026-11-25 / final native P2 and streaming merge | GCC ASan/UBSan/LSan with non-PIE executables in `/tmp/fastdb-storage-asan`. See native verification. | PASS | 19/19. |
| V022 | 2026-11-25 / final native P2 and streaming merge | Clang static analyzer on all replacement C library and CLI sources. See native verification. | PASS | No diagnostics after fixing the empty-checkpoint backing allocation path flagged in the initial run. |
| V023 | 2026-11-25 / final native P2 and streaming merge | CMake build and install in `/tmp/fastdb-install`, then compile and run independent static and shared consumers. See native verification. | PASS | Both consumers printed `hello`. |
| V024 | 2026-11-25 / start of Session 003 | GCC default CMake configuration, build and CTest in `/tmp/resume` in the read-only Debian Docker fixture. | PASS | 19/19, verifying the unchanged P2/P3 checkpoint. |
| V025 | 2026-11-25 / leveled planner, serial publication and public API | GCC default CMake configuration, build and CTest in `/tmp/native` in the same fixture. | PASS | 21/21. Includes range selection, staged overlap, cascading, WAL continuity, tombstone masking and CLI compaction. Later fault and kill cases were added after this run. |
| V026 | 2026-11-25 / serial compaction and recovery | GCC 12.2 Debug CMake/CTest in `/tmp/fastdb-compact-gcc`; see [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | 21/21. Ten recovery suites include 27 process-kill scenarios and injected compaction manifest errors. |
| V027 | 2026-11-25 / serial compaction and recovery | Clang 14 Release CMake/CTest in `/tmp/fastdb-compact-clang`; see native verification. | PASS | 21/21. |
| V028 | 2026-11-25 / serial compaction and recovery | GCC ASan/UBSan/LSan CMake/CTest in `/tmp/fastdb-compact-asan` with non-PIE executables and leak detection; see native verification. | PASS | 21/21. |
| V029 | 2026-11-25 / native Docker image | `docker build --progress=plain -t fastdb-native:local .` in Docker Desktop, linux/amd64. | PASS | 21/21 in the Release builder. Installed CLI, exporter, SDK headers, libraries and CMake package in the non-root runtime image. |
| V030 | 2026-11-25 / native Docker runtime | Non-root and artifact checks plus two `docker run --rm` rounds on each of two fresh named volumes; see native verification. | PASS | UID and GID 10001. LSM recovered `VALUE 1 76616c7565`. Persistent memory recovered `VALUE 1 00ff` and `VALUE 2 -`. The first smoke invocation had a Windows-to-shell quoting error; the corrected run passed and both runs removed their named volumes. |
| V031 | 2026-11-25 / serial compaction and sealed WAL prefix | Native GCC Debug, Clang Release and GCC ASan/UBSan/LSan CMake/CTest in `/tmp/fastdb-final-$profile`. Exact commands in native verification. | PASS | 21/21 per configuration. The two prefix cases recover the frozen table and two newer WALs after successful or uncertain publication. |
| V032 | 2026-11-25 / final native image from V031 sources | `docker build --progress=plain -t fastdb-native:local .` plus non-root, install and separate-container volume smoke in native verification. | PASS | 21/21 Release tests. Both volume-based results matched V030. Image ID `sha256:88dbd09963626778bad1e7dc242d0ee588c4f92b302baaac467a93012ffd7d66`, Linux amd64. |
| V033 | 2026-11-25 / final native P3 checkpoint | Clang `--analyze` over `src/core/*.c`, `src/storage/*.c`, and `cli/*.c` with the V022 command in native verification. | PASS | Exit 0 with no diagnostics. |
| V034 | 2026-11-25 / Session 004 starting checkpoint | `cmake -S . -B /tmp/fastdb-resume -DCMAKE_BUILD_TYPE=Debug`, `cmake --build /tmp/fastdb-resume --parallel`, `ctest --test-dir /tmp/fastdb-resume --output-on-failure` in the read-only Debian toolchain container. | PASS | 21/21 before P3.5 engine changes. |
| V035 | 2026-11-25 / first worker implementation | GCC Debug CMake build and CTest in `/tmp/fastdb-bg` in the same container. | FAIL | 20/21. The worker state embedded in each handle exhausted a previously supported 512-byte memory-mode budget. The state now uses a separate, charged allocation only for background LSM handles. |
| V036 | 2026-11-25 / background-flush increment | GCC Debug, Clang Release and GCC ASan/UBSan/LSan, `/tmp/fastdb-bg-$profile`; see [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | 22/22 in each configuration. The worker test covers a later WAL rotation before publication, frozen lookup, CAS, tombstone masking, saturation, ENOSPC retry, failed-rotation rollback, close during work and recovery after SIGKILL. |
| V037 | 2026-11-26 / P3.5 pinned SSTable reads | GCC Debug, Clang Release and GCC ASan/UBSan/LSan in `/tmp/fastdb-pin-$profile`; see native verification. | PASS | 23/23 per profile. Tests pin a table before opening it across compaction for PUT and tombstone cases. A separate case verifies background flush publication, deferred work and resumption after pin release. |
| V038 | 2026-11-26 / pinned-read concurrency repeat | `ctest --test-dir /tmp/fastdb-pin-gcc -L concurrency --repeat until-fail:20 --output-on-failure` | PASS | Three concurrency suites completed 20 repetitions each. |
| V039 | 2026-11-26 / pinned-read and worker TSan retry | GCC Debug `-DFASTDB_SANITIZER=thread`; `ctest --test-dir /tmp/fastdb-pin-tsan -L concurrency --output-on-failure`. | FAIL | All three binaries stopped before test code with `ThreadSanitizer: unexpected memory mapping`. No race-check result. |
| V040 | 2026-11-26 / P3.5 native Docker image | `docker build --progress=plain -t fastdb-native:local .` and the two-volume restart smoke in native verification. | PASS | 23/23 Release tests. Both persistent modes recovered from another container. Image ID `sha256:246bb725ec848d19e00979251e6ac8d6a19799ee931e46c618d3bdd2980c79ee`, Linux amd64, UID/GID 10001. |
| V041 | 2026-11-26 / P3.6 compaction ID reservation | GCC Debug, Clang Release and GCC ASan/UBSan/LSan in `/tmp/fastdb-reserve-$profile`; see native verification. | PASS | 23/23 per profile. Checks error before reservation rename, uncertain directory sync, no reuse, ID overflow and three compaction outputs committed with only two manifest edits. |
| V042 | 2026-11-26 / P3.6 native Docker image | `docker build --progress=plain -t fastdb-native:local .` and a two-container LSM compaction/reopen check. | PASS | 23/23 Release tests, then `VALUE 2 6e6577` on a fresh container. Image ID `sha256:3a6740f8a31ac07f682e9d689cd92e0bf9b4786bc54b0b8a21c750623e60b614`, Linux amd64, UID/GID 10001. |
| V043 | 2026-11-26 / final native sources with P3.6 reservation | Clang `--analyze` with the V022 command over `src/core/*.c`, `src/storage/*.c` and `cli/*.c`. | PASS | Exit 0, no diagnostics. |
| V044 | 2026-11-26 / starting `d8e16dd` checkpoint | GCC default configuration, parallel CMake build, and CTest with `--output-on-failure` in `/tmp/resume` inside the read-only Debian toolchain Docker fixture. | PASS | 23/23. |
| V045 | 2026-11-26 / detached manual compaction merge | GCC Debug, Clang Release and GCC ASan/UBSan/LSan CMake/CTest matrix in `/tmp/p36-$p`; see native verification. | PASS | 23/23 per profile. The gated test rotates the WAL during a stalled merge, verifies reads and maintenance exclusion, then reopens to verify foreground data, a tombstone, and a write after publication. |
| V046 | 2026-11-26 / starting `b8b3a71` checkpoint | GCC 12.2 Debug CMake configure/build and `ctest --test-dir /tmp/resume --output-on-failure` in `fastdb-local-toolchain:bookworm`, read-only repository bind. | PASS | 23/23 before this session's worker scheduling changes. |
| V047 | 2026-11-26 / background compaction scheduling working tree | GCC 12.2 Debug, Clang 14 Release, GCC ASan/UBSan/LSan CMake builds and full CTest in one `fastdb-local-toolchain:bookworm` run; exact commands in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | 23/23 in each profile. New fixture waits for the worker's sealed sequence, verifies one L0 and one L1 table after the trigger, checks reads and reopens. |
| V048 | 2026-11-26 / background compaction scheduling working tree | `ctest --test-dir /tmp/p36-repeat -L concurrency --repeat until-fail:20 --output-on-failure` after GCC Debug build in the isolated Debian container. | PASS | Three concurrency-labeled suites passed 20 repetitions each, including the background flush/compaction case. |
| V049 | 2026-11-26 / final background compaction scheduling working tree | GCC 12.2 Debug CMake configure/build and full CTest in `/tmp/p36-final`, read-only source bind in the isolated Debian container. | PASS | 23/23 after the final test-barrier guard update. |
| V050 | 2026-11-26 / P3.6 concurrent L0 publication working tree | GCC 12.2 Debug, Clang 14 Release, and GCC ASan/UBSan/LSan CMake build plus full CTest; commands and build directories recorded in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | 23/23 in each profile. Covers stable compaction IDs, concurrent L0 publication, overlap revalidation, close during active worker merge, compaction EIO with retained inputs, explicit retry and reopen. |
| V051 | 2026-11-26 / P3.6 concurrency regression working tree | `ctest --test-dir /tmp/p36-repeat -L concurrency --repeat until-fail:20 --output-on-failure`. | PASS | All three concurrency-labeled suites passed 20 repetitions each (60 suite executions). |
| V052 | 2026-11-26 / P3.6 final native sources | Clang static analyzer over core, storage and CLI C sources using project include paths and C17/POSIX/64-bit-offset defines. | PASS | Exit 0; no diagnostics. Exact invocation recorded in [native verification](docs/verification/NATIVE_CHECKPOINT.md). |
| V053 | 2026-11-26 / P3.6 Docker image and persistent-volume smoke | `docker build --progress=plain -t fastdb-native:local .`; separate containers sharing a temporary named volume performed put, flush, compact, and get. | PASS | Image built; Release CTest 23/23. Reopened value matched (`VALUE 1 76616c7565`); container UID/GID 10001. Temporary volume removed. Image ID `sha256:5599f0b9eb81ca2d942324a3eebd525b17468954d78c1d2b889fc6b2184ab77c` (linux/amd64). |
| V054 | 2026-11-26 / initial P3.7 free-space admission working tree | `docker build -t fastdb-native:local .` using the legacy Docker builder; image build runs Release CMake build and full CTest. | PASS | Final GCC 12.2 Release build and 23/23 CTests passed. New cases cover mocked `statvfs` value/error, query-error write rejection, low-space WAL rejection without revision change, flush rejection with value retained, and successful retry after headroom restoration. An earlier compile caught test initializer errors; the first CTest then caught a fault fixture that did not trigger EIO. Both were corrected before the passing rerun. Final local image ID prefix `e9a8b4f19efa`. |
| V055 | 2026-11-26 / P3.7 headroom boundary and compaction tests working tree | Linux toolchain container: GCC Debug, Clang Release and GCC ASan/UBSan/LSan CMake build/full CTest; plus `docker build -t fastdb-native:local .` GCC Release image build/full CTest. Exact matrix commands are in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | All four profiles passed 23/23. Added low-space compaction refusal and confirms the SSTable file set remains unchanged, then raises headroom and compacts; `min_free_bytes=UINT64_MAX` rejects a write without revision change. Found/fixed an uninitialized local on frame-size error path. A first draft tested compaction before a table existed and correctly returned OK; moved the assertion after a durable flush. |
| V056 | 2026-11-26 / P3.7 descriptor budget working tree based on `2963f5c` | GCC Debug `/tmp/p37fd-gcc`, Clang Release `/tmp/p37fd-clang`, GCC ASan/UBSan/LSan `/tmp/p37fd-asan` in `fastdb-local-toolchain:bookworm`; plus final `docker build -t fastdb-native:local .`. | PASS | All three native profiles and Docker GCC 12.2 Release passed 23/23. Added per-database `max_open_files` option minimum checks and six-descriptor compaction fan-in arithmetic coverage. Docker only warned that git.exe was unavailable for image build metadata. Committed as `33fe653`. |
| V057 | 2026-11-26 / P3.7 background compaction close-error regression working tree at `a30609d` | Focused GCC Debug `fastdb_background_flush`; full GCC Debug `/tmp/p37c-gcc`, Clang Release `/tmp/p37c-clang`, ASan/UBSan/LSan `/tmp/p37c-asan` in `fastdb-local-toolchain:bookworm`; and `docker build -t fastdb-native:local .`. | PASS | Focused background flush case passed 1/1. Full GCC, Clang and ASan/UBSan/LSan suites passed 23/23 each; final Docker GCC 12.2 Release suite passed 23/23. Added injected compaction EIO: close returns `FASTDB_IO_ERROR`, consumes the handle, then reopen reads values from retained L0 files. No code failure found; this verifies the documented shutdown error contract. `git diff --check` run after documentation update. |
| V058 | 2026-11-26 / P3.7 concurrent compaction/flush descriptor-budget working tree based on `2de7e5c` | Focused GCC Debug `fastdb_background_flush` and `fastdb_lsm_fault`; full GCC Debug `/tmp/p37fd2-gcc`, Clang Release `/tmp/p37fd2-clang`, ASan/UBSan/LSan `/tmp/p37fd2-asan` in `fastdb-local-toolchain:bookworm`; Docker GCC 12.2 Release via `docker build -t fastdb-native:local .`. | PASS (after correction) | The first measured regression run found 10 database FDs with configured budget 8 while background compaction overlapped WAL rotation and a foreground flush. Increased reserved slots from 6 to 8 and LSM minimum from 8 to 10; the two-reader merge now passes. Focused suites passed 1/1 each; full GCC, Clang, ASan/UBSan/LSan and Docker suites passed 23/23 each. Linux `/proc/self/fd` accounting excludes the enumeration FD and subtracts the post-open baseline, then adds the three persistent DB-owned base FDs. |
| V059 | 2026-11-26 / P3.7 frozen-slot backpressure retry working tree based on `0950ae1` | Focused GCC Debug `fastdb_background_flush`; full GCC Debug `/tmp/p37q-gcc`, Clang Release `/tmp/p37q-clang`, and GCC ASan/UBSan/LSan `/tmp/p37q-asan` in `fastdb-local-toolchain:bookworm`; Docker GCC 12.2 Release via `docker build -t fastdb-native:local .`. Exact commands and behavioral scope in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Focused background-flush test passed 1/1. Full CTest passed 23/23 in GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release. `concurrent_build` now writes key `q` after the frozen slot has been released, checks revision 8, deletes it and verifies absence after reopen; the existing gated saturation path verifies the preceding BUSY and retry-after-flush boundary. No engine failure found. |
| V060 | 2026-11-26 / P3.7 atomic batch backpressure retry working tree based on `2f3025d` | Focused GCC Debug `fastdb_background_flush`; full GCC Debug `/tmp/p37b-gcc`, Clang Release `/tmp/p37b-clang`, and GCC ASan/UBSan/LSan `/tmp/p37b-asan` in `fastdb-local-toolchain:bookworm`; Docker GCC 12.2 Release via `docker build -t fastdb-native:local .`. Exact commands in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Focused case passed 1/1. Each full profile passed 23/23; Docker GCC 12.2 Release passed 23/23. A two-mutation batch returns BUSY while frozen-slot saturation is gated; neither key is visible. The same batch object commits after `fastdb_flush`, and reopen verifies the delete and retained value. Both normal worker and ENOSPC-retry paths run the assertion. `git diff --check` passed after docs update. |
| V061 | 2026-11-26 / P3.7 live active+frozen accounting working tree based on `2c68dd8` | GCC Debug CMake/CTest in `fastdb-local-toolchain:bookworm`, source mounted read-only, build `/tmp/p37mem-gcc`; focused `fastdb_background_flush` and full CTest. | PASS | Focused case passed 1/1; full suite passed 23/23. During gated flush with active and frozen data, `FastDBStats.memory_bytes` equals the visible active/frozen tree bytes, handle, iterator bytes, and reserved disk workspace, and remains within 128 KiB. This verifies accounting consistency, not RSS or an actual configured-budget saturation boundary. Clang, sanitizers, Docker, TSan NOT RUN on this source change; details in [native verification](docs/verification/NATIVE_CHECKPOINT.md). |
| V062 | 2026-11-26 / P3.7 TSan runtime workaround, source at `9402e0a` | GCC 12.2 Debug `FASTDB_SANITIZER=thread` full build in Docker with `--security-opt seccomp=unconfined`; `setarch x86_64 -R ctest --test-dir /tmp/tsan-p37 -L concurrency --output-on-failure`. Exact invocation in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | TSan concurrency suite passed 3/3 (`fastdb_concurrency`, `fastdb_background_flush`, `fastdb_read_view`). Default profile reproduced unexpected mapping; default seccomp denied `setarch`; disabling seccomp for disposable container allowed per-process ASLR disable. No race reports. This resolves B004 for this environment, not all-host/platform TSan coverage. |
| V063 | 2026-11-26 / P3.7 TSan concurrency repeat, source at `1fcf0f4` | GCC 12.2 Debug TSan build in Docker with `--security-opt seccomp=unconfined`; `setarch x86_64 -R ctest --test-dir /tmp/tsan-repeat -L concurrency --repeat until-fail:20 --output-on-failure`. Exact command in [native verification](docs/verification/NATIVE_CHECKPOINT.md). | PASS | All three concurrency suites passed 20 repetitions each (60 suite runs total) without TSan diagnostics. Same Linux x86-64 host/runtime; this does not establish cross-platform behavior. |
| V064 | 2026-11-26 / P3.7 working tree based on `19b29c1` | Docker GCC Debug repro and focused tests, full GCC Debug/Clang Release/ASan+UBSan+LSan, GCC TSan concurrency and `docker build -t fastdb-native:local .`. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS after fix | Original compaction returned LIMIT_EXCEEDED one byte below the workspace for three inputs. Including selection arrays in fan-in lets two-input stages succeed and preserves values and tombstones after reopen. Active plus frozen saturation rejects a write and batch without advancing the revision, then admits the same batch after publication. Both focused tests passed 1/1. Full suites and Docker passed 23/23 each. TSan passed 3/3. |
| V065 | 2026-11-26 / P3.7 working tree based on `0ab2d29` | Docker GCC Debug repro and focused `fastdb_lsm_fault`, full GCC Debug/Clang Release/ASan+UBSan+LSan, GCC TSan concurrency and Docker Release build. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS after fix | Persistent memory rotation reached five owned descriptors. Original validator accepted four. Updated validation rejects three and four. With five, rotation, checkpoint, WAL replay and reopen pass and close returns to baseline. Focused test 1/1, full profiles and Docker 23/23 each, TSan 3/3. |
| V066 | 2026-11-26 / P3.7 completion based on `4d3f6e8` | GCC Debug, Clang Release, ASan/UBSan/LSan and TSan Docker container builds plus Docker Release image build. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | LSM recovery samples four descriptors with table validation, two WALs and orphan cleanup. Gated read, two-reader compaction, WAL rotation and foreground flush sample 9–10 under budget 10, preserve revisions across close and reopen, and test BUSY while reclamation waits on the pinned read. Full GCC, Clang, ASan/UBSan/LSan and Docker passed 23/23 each. TSan concurrency 3 suites × 5 repeats. |
| V067 | 2026-11-26 / first P3.8 checkpoint based on `2829264` | GCC Debug, Clang Release, ASan/UBSan/LSan and TSan Docker container builds, focused snapshot and allocation tests, and Docker Release. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Point-read snapshots preserve the pre-batch view across overwrite, deletion and checkpoint. Tests cover 512 snapshot captures alongside a batch writer, one-slot and exact byte admission, release, close BUSY, and allocation rollback. Both focused tests passed 1/1. GCC, Clang, ASan/UBSan/LSan and Docker passed 24/24 each. TSan passed 20 executions across four tests. |
| V068 | 2026-11-26 / P3.8 completion based on `8e49bbd` | Test-first build, GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | New scan tests initially failed to link. Final tests cover range/prefix pagination, snapshot/page charging and ownership, frozen tree capture, pinned table cleanup, masked keys, and scan I/O error. All full profiles 24/24; TSan four suites × five repeats. |
| V069 | 2026-11-26 / P3.9 TTL checkpoint based on `f9fbd3e` | Test-first build, focused controlled-clock TTL test, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Exact deadline, commit-time batch TTL, overflow rollback, clock error, snapshots, WAL replay/checkpoint/compaction and partial purge uncertainty tested. First full GCC run had one tight-memory regression. Test-only clock wrapping restored the existing budget. Final focused TTL 1/1, full profiles 25/25 and TSan 20 executions. |
| V070 | 2026-11-27 / P3.9 completion based on `b97c846` | Test-first GCC build, focused GCC tests, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | New tests initially failed to link the missing eviction API. The final FIFO/LRU/LFU tests and failed-batch rollback passed. Existing 512-byte default memory budget test passed unchanged. Focused tests 3/3, full profiles 26/26 each and TSan four suites × five repeats. |
| V071 | 2026-11-27 / P3.10 shadowed PUT collection based on `a8a9b4a` | Test-first compaction regression, focused GCC Debug test, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Original compaction failed the expected output-count assertion. Final output retains three records and one tombstone from five input revisions. The pinned snapshot keeps old values, live reads mask the deleted key, and reopen retains sequence coverage and accepts the next revision. Focused 1/1, full profiles 26/26 each, TSan 20 executions. |
| V072 | 2026-11-27 / P3.10 DELETE reclamation based on `8eeaee2` | Test-first GCC Debug compaction regression, focused compaction/read-view/crash tests, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Original compaction retained an eligible DELETE. Revised engine reclaims closed DELETE-led groups and keeps overlap masks, pre-existing snapshot masks, and the highest revision for WAL recovery. A snapshot captured during a detached merge holds the old files through publication. Focused targets passed 1/1 each including 27 crash cases. All full profiles passed 26/26 each. TSan passed 20 executions. |
| V073 | 2026-11-27 / P3.11 bounded multilevel merge based on `281405e` | GCC Debug focused read-view, compaction and crash tests, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and measurement](docs/verification/NATIVE_CHECKPOINT.md). | PASS | L1/L2 input 300,067 bytes; L2 output 295,577 bytes. Charged memory was 81,963 bytes before merge, 253,327 bytes with merge workspace reserved, and 253,497 bytes with pending foreground mutations, under a 262,144-byte cap. Stable snapshot values and latest revisions verified after publication and reopen. Focused 1/1 per target, full 26/26 per profile, TSan 20 executions. |
| V074 | 2026-11-27 / P4.1 LSM arena based on `6d16f88` | Test-first GCC Debug build, focused memory/LSM/allocation/worker tests, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS after fix | Test-first build found the missing API. Initial integrated profiles found a memory-only handle-size regression. Moved persistent accounting into disk state and preserved the memory handle charge. Final tests cover chunk reuse and rollback, flush retry, snapshot copies, two-WAL crash/replay, and reopen with arena disabled. Focused 1/1 per target, full 26/26 per profile, TSan 20 executions. |
| V075 | 2026-11-27 / P4.2 block cache based on `85b18ce` | GCC Debug baseline and test-first build, focused cache/SSTable/read-view targets, GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Baseline 26/26. New tests failed to compile before the API existed. Final tests verified cold disk errors, no data-block read on warm GET or scan, iterator pins under eviction pressure, shared-cache concurrency, byte limits, database isolation, history through compaction, and cold reopen. All full profiles passed 27/27 each and TSan passed 20 executions. |
| V076 | 2026-11-27 / P4.3 interval sync based on `7d84d05` | GCC Debug test-first build, focused interval repeats, WAL/set and LSM fault tests, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Test-first build found the missing policy. Verified default and custom deadlines, acknowledgement before the worker sync, `COMMIT_UNCERTAIN` propagation, pending sync during close, and rotation before the worker ticks. Final interval test passed 10 executions, each full profile passed 28/28 and TSan passed 25 executions. |
| V077 | 2026-11-27 / P4.3 group commit based on `2836a4c` | GCC Debug baseline/test-first build, focused group/interval/TTL targets, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Baseline 28/28. Corrected fixture include path and moved its sync gate past startup directory sync. Group success, uncertain outcomes, caps, WAL rotation, acknowledged SIGKILL recovery and purge sync passed. Group target passed 10 executions, all full profiles passed 29/29 each, and TSan passed 30 executions. |
| V078 | 2026-11-28 / P4.4 streamed Bloom reads based on `3572974` | Archived GCC Debug baseline and failing reader regression, focused reader/compaction, full GCC Debug, Clang Release, ASan/UBSan/LSan, Docker Release and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Baseline 29/29. Original reader rejected 80 bytes of filters under a 20-byte cap. The updated reader streams 20-byte partitions, bypasses reported corruption, and preserves I/O errors. Public reopen, scan, compaction into four outputs and reinsertion passed. Full profiles passed 29/29 each, focused reader passed 10 runs, and TSan passed 35 executions. |
| V079 | 2026-11-28 / P4.4 partitioned SSTables based on `f1e3b7e` | GCC Debug baseline, test-first build, focused writer/reader/compaction, repeated reader, full GCC/Clang/ASan/UBSan/LSan/Docker and TSan. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | Baseline 29/29. New test failed to compile before partitioned writing. The final cases pass directory saturation, corrupt directory/leaf/filter handling, a 2,048-row table over 2 MiB under 64 KiB reader workspace, and mixed v1/v2 reopen/compaction. Full profiles 29/29 and TSan 35 executions. |
| V080 | 2026-11-28 / P4.5 LZ4 based on `f970678` | Test-first build, GCC Debug with codec on/off, enabled Clang and sanitizers, CMake install consumers, and both Docker Release variants. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md). | PASS | The test build found the missing codec. The enabled build verifies compressed/raw blocks, invalid checksums, malformed payload, length caps, cache charges and mixed compaction. The disabled build refuses the codec explicitly. Full profiles and both Docker builds passed 30/30. Installed static and shared clients ran. TSan passed 35 executions. |
| V081 | 2026-11-28 / P4.5 Zstd based on `b6d81c6` | LZ4 baseline, test-first builds, all four GCC codec combinations, dual-codec Clang and sanitizer profiles, installed clients and Docker default/dual builds. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p45-zstd-and-mixed-codec-verification-v081). | PASS | Baseline 30/30. Red cases identified missing Zstd support and underestimated compaction expansion. Final full profiles and both Docker builds passed 30/30. TSan passed 35 executions. Both codecs verify raw fallback, integrity, configured memory bounds and mixed compaction. |
| V082 | 2026-11-28 / P4.6 profiles based on `ef96580` | Test-first build, GCC Debug default/dual, Clang Release dual, ASan/UBSan with leak detection dual, repeated TSan and Docker dual Release. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p46-validated-native-storage-profiles-v082). | PASS | The test-first build found the missing preset API. All four full native profiles and Docker passed 31/31. TSan passed five profile executions and 35 concurrency executions. The Docker CLI reported `0.1.0`. |
| V083 | 2026-11-28 / P4.6 tiered compaction based on `1028522` | Baseline, test-first planner build, focused native and fault suites, GCC Debug default/dual, Clang Release, ASan/UBSan with leak detection, repeated TSan and Docker Release. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p46-size-tiered-compaction-v083). | PASS | Baseline and all final full suites passed 31/31. TSan passed 38 executions. Verified fan-in, split progress, held reader during concurrent L0 publication, snapshot visibility, latest revisions and masks, leveled compatibility and nine new process-kill cases. |
| V084 | 2026-11-28 / P4.7 storage metrics based on `e553cb3` | Test-first API build, storage statistics and worker suites, GCC Debug default/dual, Clang Release, ASan/UBSan with leak detection, repeated TSan, shared export and Docker Release. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p47-native-storage-metrics-v084). | PASS | Full suites passed 32/32. TSan passed 38 executions. Exact WAL and SSTable bytes, checkpoints, publication versus cleanup errors, poisoned handles and fresh counters at reopen passed. |
| V085 | 2026-11-29 / P4.7 metrics and harness based on `6a6d143` | Native baseline, test-first metrics and benchmark, GCC Debug plain/dual, Clang Release, ASan/UBSan with leak detection, repeated TSan, Docker Release, and 12 uninstrumented Release benchmarks. [Verification](docs/verification/NATIVE_CHECKPOINT.md#p47-request-metrics-and-native-benchmarks-v085) and [measurements](docs/BENCHMARKS.md). | PASS | Baseline 32/32. All full final suites passed 33/33. TSan passed 43 executions. The installed benchmark ran. Each baseline configuration completed three repetitions with the expected operation counts. |
| V086 | 2026-11-29 / P4.8 config introspection based on `aa50a6b` | Test-first shared target, focused config test, GCC Debug plain/dual, Clang Release, ASan/UBSan with leak detection, repeated TSan and Docker Release. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p48-effective-native-configuration-v086). | PASS | Full profiles 34/34 each. TSan passed 43 executions. The shared API reports actual settings across all modes and rejects incompatible cache and memory budgets without losing the prior options. |
| V087 | 2026-11-29 / P4.8 schema and resource reopen based on `78ba241` | Native baseline, test-first limit and schema regressions, GCC Debug plain/dual, Clang Release dual, ASan/UBSan with leak detection, repeated TSan, Docker Release and installed schema smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p48-schema-and-resource-limit-reopen-v087). | PASS | Baseline 34/34. Four full final suites passed 35/35 each. TSan passed 46 executions. The Release image builds and installs the schema. Wider reopen verifies the records and revisions after each refused tight reopen. |
| V088 | 2026-11-29 / P5.1 initial bridge based on `4c7f2f2` | Go 1.27.4, Docker Linux x86-64, installed GCC Debug and Release dual-codec libraries. Test-first build, `ldd`, `gofmt`, `go vet`, regular tests, five race runs, cgo pointer checking, native CTest and Docker runtime smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p51-initial-go-bridge-v088). | PASS | Five Go tests including both persistence subtests passed against Debug and Release in each test profile. Native Debug passed 35/35. The native Docker runtime smoke reported `0.1.0` as UID 10001. |
| V089 | 2026-12-01 / P5.1 conditional writes based on `ed52b2d` | Docker Linux x86-64, Go 1.27.4. Baseline and test-first build, GCC Debug and Docker Release with both codecs, native CTest, Go vet, race and cgo pointer checks, and Go ASan with an ASan/UBSan native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p51-go-cas-and-conditional-batches-v089). | PASS | Baseline 5 Go tests and 35/35 native tests. Final 13 Go tests passed across Debug and Release profiles, including five race suite runs each. Three focused tests passed 25 race repetitions each. Go ASan with leak detection passed. Fresh native Debug CTest passed 35/35. |
| V090 | 2026-12-01 / P5.1 bridge completion on `97d3073` | Docker Linux x86-64, Go 1.27.4, test-first Go build, GCC Debug/Release, Clang Release, ASan/UBSan with leak detection, Go vet, race and cgo pointer checks. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p51-go-ttl-configuration-stats-and-read-views-v090). | PASS | Baseline 13 Go and 35/35 native. All four native profiles passed 35/35. Final 21 Go tests passed in the Docker Release and sanitizer builds. Release also passed five race repetitions and cgo pointer checks. |
| V091 | 2026-12-01 / P5.2 registration catalog on `96bb420` | Docker Linux x86-64 and Go 1.27.4, test-first Go build, pinned Docker Go target, five full race runs, cgo pointer checks, 25 focused registry race runs and native Release CTest. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p52-durable-registration-catalog-v091). | PASS | 21 bridge, eight registry and 35 native tests passed. All 25 registry race repetitions passed. Tests verify durable metadata, interrupted-stage recovery, strict bounds, root lock and descriptor-relative publication. |
| V092 | 2026-12-03 / P5.2 lifecycle on `4a33eaf` | Pinned Docker test target, test-first compile and focused regression, Go vet, five full Go race repetitions, cgo pointer checks, ten registry race repetitions as UID 10001, and native Release CTest. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p52-native-registry-lifecycle-v092). | PASS | Baseline 29 Go and 35 native tests. Final 21 bridge, 17 registry and 35 native tests passed. Boundary fixtures and an injected catalog directory-sync failure recovered across reopen. |
| V093 | 2026-12-03 / P5.3 namespace codec on `bdd7a70` | Test-first build and pinned Docker Go target with the dual-codec native library, Go vet, five full race repetitions and cgo pointer checks. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p53-managed-namespace-codec-v093). | PASS | All 41 Go tests passed, including three namespace tests. The native build layer was unchanged from V092, which passed 35/35. |
| V094 | 2026-12-03 / P5.3 completion on `8235ca0` | Docker Go target and test-first build, Clang Release, GCC ASan/UBSan with leak detection, Go ASan, vet, five full race repetitions and cgo pointer checks. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p53-collection-lifecycle-and-raw-operations-v094). | PASS | Baseline 41 Go and 35 native. Final 47 Go tests passed with Release and ASan. Each of the three native profiles passed 35/35. |
| V095 | 2026-12-03 / P5.4 document insert/read on `c79ca74` | Test-first compile and pinned Docker Go target, formatting, vet, five full race repetitions and cgo pointer checks. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p54-initial-json-document-storage-v095). | PASS | All 51 Go tests passed. Four document tests verify parsing and size limits, stable IDs and revisions after LSM reopen, exact numbers and competing insertion. The unchanged native layer passed 35/35 in V094. |
| V096 | 2026-12-03 / P5.4 completion on `0263ffb` | Test-first compile, Docker Go target, Clang Release, ASan/UBSan with leak detection, Go ASan, vet, five Go race repetitions, cgo checks and five native group-commit TSan runs. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p54-revision-guarded-document-mutations-v096). | PASS | Baseline 51 Go and 35 native tests. Final 55 Go tests passed. Three native profiles passed 35/35. Both persistent modes retained replacements and deletion across reopen. |
| V097 | 2026-12-03 / P5.5 schema dry runs on `d5ed5b9` | Test-first compile, module verification, offline Docker Go target, vet, five full race repetitions, cgo checks and twenty focused schema race repetitions. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p55-draft-2020-12-schema-dry-runs-v097). | PASS | All 59 Go tests passed, including four schema tests. The unchanged native layer passed 35/35 in V096. |
| V098 | 2026-12-03 / P5.5 persistent schemas on `339485a` | Test-first compile, dual-codec Docker Release, Clang Release, native ASan/UBSan/LSan and Go ASan, vet, five Go race repetitions and cgo pointer checks. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p55-persistent-schema-policies-v098). | PASS | 64 Go tests and 35/35 native tests passed. Coverage includes reopen, strict/warn enforcement, incompatible change/override and stale review/write conflicts. |
| V099 | 2026-12-03 / P5.6 JSON Patch on `94969b8` | Test-first compile, Docker Go target, vet, five full Go race repetitions, twenty focused patch race repetitions, cgo pointer checks and Go ASan with a native sanitized library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p56-atomic-json-patch-v099). | PASS | 68 Go tests passed. The unchanged native layer passed 35/35 in V098. |
| V100 | 2026-12-03 / P5.6 typed updates on `6cb66d7` | Test-first compile, Docker Go target, formatting, vet, five full Go race repetitions, thirty typed-update race repetitions, cgo checks and Go ASan against a fresh native sanitized library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p56-typed-and-conditional-updates-v100). | PASS | Baseline 68 Go and 35/35 native passed. Final 72 Go tests passed. Twenty-four competing reservations yielded nine commits and fifteen predicate rejections. All sixteen exact increments committed. |
| V101 | 2026-12-03 / P5.7 mixed document batches on `6e45936` | Test-first compile, Docker Go target, formatting, vet, five full Go race repetitions, twenty focused batch race repetitions, cgo checks and Go ASan against a fresh native sanitized library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p57-atomic-document-batches-v101). | PASS | All 75 Go tests passed. The unchanged native layer passed 35/35 in V100. Conflicting batches committed nothing. A successful mixed batch replayed in both persistent modes. |
| V102 | 2026-12-04 / P5.7 predicates and torn WAL on `6f1ce01` | Test-first compile, Docker Go target, vet, five full Go race repetitions, twenty focused race repetitions, cgo pointer checks and Go ASan against a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p57-predicate-bearing-batches-and-torn-wal-v102). | PASS | Baseline 75 Go tests and 35/35 native CTests passed. Final 78 Go tests passed. Both persistent modes kept the complete batch, discarded all three mutations in the torn tail, and recovered a retry. |
| V103 | 2026-12-04 / P5.8 initial query scan on `6898355` | Test-first compile, Docker Go target, vet, five full Go race repetitions, twenty focused race repetitions, cgo pointer checks and Go ASan against a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p58-bounded-snapshot-queries-v103). | PASS | All 81 Go tests passed. The unchanged native layer passed 35/35 in V102. Nested filters matched the expected IDs and exact numbers across native pages. Exceeding the scan ceiling returned an error and released the snapshot. |
| V104 | 2026-12-04 / P5.8 projection, sort, cursor and explain on `d1ccd51` | Test-first compile, Docker Go target, vet, five full Go race repetitions, twenty focused repetitions, cgo checks and Go ASan against a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p58-projection-sort-and-stable-cursors-v104). | PASS | Baseline 81 Go and 35/35 native tests passed. Final 85 Go tests passed. Coverage includes nested projection, exact sort, stale and tampered cursors, full-page traversal and the sort budget. |
| V105 | 2026-12-04 / P5.9 ordered index components on `9fd899c` | Test-first compile, Docker Go target, vet, five full Go race repetitions, twenty focused repetitions, cgo checks and Go ASan against a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p59-ordered-index-components-v105). | PASS | All 88 Go tests passed. The unchanged native layer passed 35/35 in V104. Exact rational comparisons agreed with ordered keys, and a native fixture scan matched query order after LSM reopen. |
| V106 | 2026-12-04 / P5.9 managed indexes on `1077985` | Test-first compile, Docker Go target, vet, five full race repetitions, 25 focused repetitions, cgo checks and Go ASan with a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p59-managed-secondary-indexes-v106). | PASS | Baseline 88 Go and 35/35 native passed. Final 94 Go tests passed. Compound query rows and revisions matched scans across reopen, and one of 12 equivalent-key contenders committed. |
| V107 | 2026-12-04 / P5.10 indexed recovery on `066b60c` | Docker Go target, vet, five full race repetitions, 25 focused repetitions, cgo checks and Go ASan with a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p510-indexed-batch-and-schema-integration-v107). | PASS | All 96 Go tests passed. Both persistent modes recovered the prior indexed batch with consistent document revisions and unique claims. One of eight strict-schema writers won after the stale-policy abort. |
| V108 | 2026-12-04 / P5.10 registry restart and retirement on `779c61b` | Docker Go target, vet, five full Go race repetitions, 20 focused repetitions, cgo checks and Go ASan with a sanitized native library. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p510-registry-restart-and-collection-retirement-v108). | PASS | Baseline 96 Go and 35/35 native tests passed. Final 98 Go tests passed. Registry restart preserved both persistent document stores. Bounded retirement deleted the nine old records and preserved the recreated collection. |
| V109 | 2026-12-04 / P6.1 local HTTP lifecycle on `9e07b6d` | Test-first compile, Docker Go target, vet, five full race repetitions, 30 HTTP race repetitions, cgo checks, Go ASan and executable smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p61-local-http-lifecycle-v109). | PASS | All 103 Go tests passed. The command refused implicit and wildcard access, served both probes and stopped on SIGTERM. A timed-out HTTP drain retained its native lease and the write survived reopen. |
| V110 | 2026-12-04 / P6.1 layered config and native requests on `d5b49f6` | Test-first compile, Docker Go target, vet, five full race repetitions, 25 focused repetitions, cgo checks, Go ASan and layered executable smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p61-request-leases-errors-and-configuration-v110). | PASS | Baseline 103 Go and 35/35 native passed. Final 108 Go tests passed. The executable applied YAML, environment and CLI overrides and stopped on SIGTERM. |
| V111 | 2026-12-04 / P6.2 initial database API on `55a3bba` | Test-first HTTP failures, Docker Go target, vet, five full race repetitions, 25 focused repetitions, cgo checks, Go ASan and executable REST smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p62-versioned-database-routes-v111). | PASS | All 110 Go tests passed. Live stats reflected native writes, an active lease blocked close, and opening after server restart exposed the preserved registration and revision. |
| V112 | 2026-12-04 / P6.2 complete on `772eb3c` | Test-first HTTP failures, Linux Docker Release with LZ4/Zstd, vet, five full and 20 focused race repetitions, cgocheck2, native ASan/UBSan, Go ASan and executable REST smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p62-binary-kv-and-maintenance-v112). | PASS | 35/35 native tests and all 115 Go tests passed. Real storage pages reflect active WAL progress, SSTable compaction and persistent-memory checkpoints. |
| V113 | 2026-12-04 / P6.3 collection catalog on `edb2780` | Test-first HTTP failures, Docker Go target reusing V112's native stage, vet, five full and 25 focused race repetitions, cgocheck2, Go ASan and executable REST smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p63-collection-catalog-routes-v113). | PASS | All 117 Go tests passed. Collection IDs retire atomically and new registrations survive restart. |
| V114 | 2026-12-04 / P6.3 document CRUD on `520ae69` | Test-first failures, Go test Docker target, five full and 25 focused race repetitions, vet, cgocheck2, Go ASan, native CTest and executable WAL recovery after SIGKILL. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p63-document-crud-and-if-match-v114). | PASS | All 122 Go tests and 35 native CTests passed. LSM and persistent memory recovered the replacement revision and deletion from WAL, and rejected stale ETags. |
| V115 | 2026-12-04 / P6.3 completion on `8fddc91` | Test-first failures, pinned Docker Go build, five full and 15 focused race repetitions, vet, cgocheck2, Go ASan and executable HTTP smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p63-document-routes-and-cleanup-v115). | PASS | All 127 Go tests passed. Baseline native suite passed 35/35 and the C build inputs were unchanged. |
| V116 | 2026-12-04 / P6.4 bootstrap on `f725cce` | Test-first build failure, pinned Docker Go build, five full and 25 focused race repetitions, vet, cgocheck2, Go ASan, native CTest and compiled-server smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p64-bootstrap-admin-authentication-v116). | PASS | All 130 Go tests and 35/35 native CTests passed. The executable rejected anonymous writes and accepted an authenticated database create. |
| V117 | 2026-12-04 / P6.4 completion on `262bfc4` | Test-first build failures, pinned Docker Go build, vet, five full and 20 focused race repetitions, cgocheck2, Go ASan, native CTest and certificate-verified executable HTTPS smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p64-named-keys-scoped-grants-and-tls-v117). | PASS | All 136 Go tests and 35/35 native CTests passed. Active credentials and grants survived restart, revocation removed both and ungranted routes denied access. |
| V118 | 2026-12-04 / P6.5 rate admission on `0ea0ddf` | Test-first build failure, pinned Docker Go build, vet, five full and 25 focused race repetitions, cgocheck2, Go ASan and executable HTTP throttling smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p65-versioned-request-rate-limiting-v118). | PASS | All 140 Go tests passed. Rate-limit refusal has no mutation side effects and eligible requests succeed after refill. The verified native stage from V117 was reused. |
| V119 | 2026-12-05 / P6.5 completion on `d3ebdd7` | Test-first build failure, pinned Docker Go build, vet, five full and 20 focused race repetitions, cgocheck2, Go ASan and compiled asynchronous-maintenance smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p65-maintenance-jobs-and-atomic-retry-receipts-v119). | PASS | All 144 Go tests and the unchanged 35-test native baseline passed. Simultaneous retries committed one typed edit, recovered its receipt and preserved subsequent edits. |
| V120 | 2026-12-05 / P6.6 scrape on `2d1d95d` | Test-first missing route, pinned Go Docker build, vet, five full and 25 focused race repetitions, cgocheck2, Go ASan and executable Prometheus smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p66-native-prometheus-scrape-v120). | PASS | All 146 Go tests passed. Scrape values matched published SSTable bytes and job state. Closed registrations exported only the open gauge. |
| V121 | 2026-12-05 / P6.6 completion on `841fd60` | Checkpoint rerun, test-first compile failure, pinned Docker build, vet, five full and 20 focused race repetitions, cgocheck2, Go ASan, native ASan/UBSan and compiled-server telemetry smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p66-request-and-engine-telemetry-v121). | PASS | 148 Go tests and 35 native tests passed. Scrape measurements matched independent native statistics. Request and transport logs omitted sensitive fixture values. |
| V122 | 2026-12-05 / P6.7 export on `09d9efe` | Four test-first 404 failures, pinned Docker build, Release CTest, vet, five full and 20 focused race repetitions, cgocheck2, Go ASan and compiled-server export smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p67-bounded-raw-json-lines-export-v122). | PASS | 152 Go tests and 35 native tests passed. The snapshot held across page boundaries, updates, deletes and inserts. The binary prefix export passed byte, checksum, authorization and cancellation assertions. |
| V123 | 2026-12-05 / P6.7 completion on `1961228` | Baseline and test-first failures, pinned Docker build, Release CTest, vet, five full and 10 focused race repetitions, cgocheck2, Go ASan, native ASan/UBSan and executable backup/restore/import smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p67-durable-backup-restore-and-streaming-import-v123). | PASS | 157 Go tests and 35 native tests passed. Captures survived later publications, verified restore rejected corruption, interrupted staging recovered and invalid imports wrote nothing. |
| V124 | 2026-12-05 / P6.8 OpenAPI starter on `c4caa06` | Test-first 404, pinned Docker build, Release CTest, vet, cgocheck2, five full and 20 focused race repetitions, JSON syntax validation and contract-driven executable smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p68-openapi-contract-starter-v124). | PASS | 158 Go tests and 35 native tests passed. The served spec had resolvable local references, matching path parameters and verified binary and backup/restore operations. |
| V125 | 2026-12-05 / P6.8 completion on `6f4f12d` | Checkpoint rerun, test-first route and example failures, live method parity, official OpenAPI validation, pinned Docker build with vet/cgocheck2/race, all five language examples and Chromium explorer smoke. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p68-full-contract-interactive-docs-and-examples-v125). | PASS | 160 Go tests and 35 native tests passed. All 42 paths, 82 operations and 20 request examples validated. Static/shared C and all four REST clients passed. Chromium exercised authenticated binary writes and reads. |
| V126 | 2026-12-05 / P6.9 start on `49b4730` | Full Go suite, vet, race, cgocheck2, native CTest and authenticated restart/restore in both modes. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p69-authenticated-restart-and-restore-isolation-v126). | PASS | 161 Go and 35 native tests passed. Revoked credentials stayed unauthorized and restores rejected source grants and ETags. |
| V127 | 2026-12-05 / P6.9 completion on `52772ef` | Test-first live response gaps, official OpenAPI schema, Docker Go/native build, vet, full and focused race repetitions, cgocheck2. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p69-live-openapi-and-api-acceptance-v127). | PASS | 163 Go and 35 native tests passed. Verified representative responses, permission changes, request bytes, query limits, rate and concurrency admission, and restart/restore. |
| V128 | 2026-12-05 / P7.1 Studio starter on `2b44b31` | Test-first missing API client, locked npm install, five unit tests, strict TypeScript/Vite build, Chromium smoke against authenticated FastDB. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p71-studio-shell-and-live-api-v128). | PASS | Scoped discovery and readiness used real server data. Chromium verified reload clears the credential, retains dark theme and fits a 360-pixel viewport with keyboard focus. |
| V129 | 2026-12-05 / P7.1 completion on `43558fe` | Test-first serving regressions, pinned Docker build, vet, Go race and cgocheck2, OpenAPI validation, locked Studio build and Playwright. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p71-same-origin-studio-and-playwright-v129). | PASS | 166 Go tests, 35 native tests, five Studio unit tests and three Playwright flows passed. FastDB served the production bundle on the API origin with scoped sign-in, sign-out, loading/error recovery and mobile keyboard/theme checks. |
| V130 | 2026-12-05 / P7.2 dashboard on `7408521` | Test-first API validation and scoped Chromium flow, strict TypeScript/Vite build, Docker `studio-browser`. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p72-live-database-dashboard-v130). | PASS | Eight Studio unit tests and four Playwright flows passed, with 12/12 browser repetitions. A real write, close and reopen verified refreshing native stats and clearing stale counters. |
| V131 | 2026-12-05 / P7.2 completion on `155aa76` | Test-first HTTP and browser cases, pinned Docker Go vet/test/race/cgocheck2, CTest, live API examples, strict Studio build, and repeated Chromium. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p72-creation-wizard-configuration-and-lifecycle-v131). | PASS | 168 Go tests, 35 native tests, eight Studio unit tests and six Playwright flows passed. Chromium passed 12/12 repeated runs. |
| V132 | 2026-12-05 / P7.3 read-only browser on `9b48417` | Test-first KV scan validation, strict Studio build, Chromium against the current compiled FastDB server. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p73-read-only-kv-explorer-v132). | PASS | Ten Studio unit tests and seven Playwright flows passed. All 14 browser repetitions passed. |
| V133 | 2026-12-05 / P7.3 completion on `82a8d1d` | Native and Go test/race/cgocheck2, OpenAPI, Studio unit and production build, Chromium against the compiled engine. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p73-full-kv-inspection-and-editing-v133). | PASS | 35 native cases, all Go packages, 13 Studio unit tests and 18/18 browser repetitions passed. |
| V134 | 2026-12-05 / P7.4 read-only catalog on `958f26a` | Test-first client and browser cases, strict Studio build, repeat Chromium against the compiled FastDB server. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p74-collection-and-document-browsing-v134). | PASS | 15 Studio unit tests and ten browser flows passed, including 20/20 repetitions. |
| V135 | 2026-12-05 / P7.4 completion on `1a35d42` | Test-first document client and browser cases, strict production bundle and live Docker Chromium. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p74-document-inspection-and-editing-v135). | PASS | 17 Studio unit tests and 24/24 repeated browser runs passed. |
| V136 | 2026-12-05 / P7.5 initial schema viewer on `d13abfc` | Test-first schema client and scoped dry-run browser case, strict build, repeat Chromium in Docker. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p75-active-schema-and-sample-dry-run-v136). | PASS | 18 Studio unit tests and 26/26 repeated browser runs passed. |
| V137 | 2026-12-05 / P7.5 completion on `70b0571` | Test-first HTTP, client and live Studio regressions, Go vet/test/race/cgocheck2 and OpenAPI validation. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p75-schema-history-and-guarded-publication-v137). | PASS | All Go packages, 19 Studio unit tests and 28/28 browser repetitions passed. |
| V138 | 2026-12-05 / P7.6 query workspace on `c1fdbb0` | Test-first query client and scoped live browser case, strict Vite/TS build and repeated Docker Chromium. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p76-query-workspace-and-explain-v138). | PASS | 20 Studio unit tests and 30/30 repeated browser runs passed. |
| V139 | 2026-12-05 / P7.6 completion on `92c190d` | Test-first client, HTTP and browser regressions, Go vet/test/race/cgocheck2, OpenAPI and production build in Docker. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p76-query-pagination-and-index-jobs-v139). | PASS | All Go packages, 22 Studio unit tests and 32/32 browser runs passed. |
| V140 | 2026-12-05 / P7.7 storage catalog on `3851ec6` | Test-first client and live browser cases, strict Studio build and repeated Chromium against a rebuilt server in Docker. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p77-live-storage-catalog-v140). | PASS | 24 Studio unit tests and 34/34 browser runs passed. |
| V141 | 2026-12-06 / P7.7 completion on `2a5f72d` | Test-first native, HTTP and Chromium regressions. Release CTest, targeted ASan/UBSan, Go vet/test/race/cgocheck2, OpenAPI and strict production Studio build. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p77-ranges-metrics-and-compaction-publications-v141). | PASS | 35 native tests, 4 sanitizer cases, all Go packages, 24 Studio unit tests and 36/36 browser runs passed. |
| V142 | 2026-12-06 / P7.8 maintenance start on `75001f5` | Test-first registration guard and live Studio maintenance. Go vet/test/race, OpenAPI and strict Studio build with Docker Chromium. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p78-confirmed-storage-maintenance-v142). | PASS | All Go packages, 24 Studio unit tests and 38/38 browser runs passed. |
| V143 | 2026-12-06 / P7.8 completion on `1846506` | Test-first HTTP and live browser administration, streaming integrity tests, Go vet/test/race/cgocheck2 and OpenAPI. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p78-backups-transfers-and-permissions-v143). | PASS | All Go packages, 25 Studio unit tests and 44/44 browser runs passed. |
| V144 | 2026-12-06 / P7.9 process lifecycle on `9a52b00` | Test-first restart fixture, three focused Chromium runs and the full production-build browser suite in Docker. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p79-real-server-restart-lifecycle-v144). | PASS | 25 Studio unit tests, 3/3 focused browser runs and 46/46 full-suite browser runs passed. |
| V145 | 2026-12-06 / P7.9 completion on `8fbf5da` | Acceptance audit, new mobile administration coverage, first schema publication, TypeScript checks, and repeated Chromium against the rebuilt Docker server. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p79-real-browser-acceptance-v145). | PASS | 25 Studio unit tests and 48/48 live browser runs passed. |
| V146 | 2026-12-06 / P7.10 server runtime on `9d1ad09` | Test-first runtime build, Release CTest in both codec configurations, standalone server/Studio volume smoke, native CLI and Go Docker stages. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p710-standalone-server-container-v146). | PASS | 35 native cases passed in each build. Both runtime smokes and Go vet/test/race/cgocheck2 passed. |
| V147 | 2026-12-06 / P7.10 completion on `6de6c14` | Standalone checkpoint repeat, test-first Compose build/config smoke with real trusted TLS, named-volume restart and recreation, and certificate provisioning check. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p710-compose-tls-and-persistence-v147). | PASS | Both standalone and both Compose image configurations passed. |
| V148 | 2026-12-06 / P8.1 installed SDK and Release matrix on `243551e` | Test-first CTest registration, installed static/shared clients, fresh Release GCC/Clang with both codecs, rebuilt default server image and Compose rerun. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p81-installed-sdk-and-release-compilers-v148). | PASS | 36/36 in both compiler runs and in the default Docker build. The rebuilt image passed the Compose smoke. |
| V149 | 2026-12-06 / P8.1 completion on `cfeae72` | Fresh Clang Release and GCC/Clang Debug with both codec settings, full native CTest and installed consumers. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p81-native-compiler-matrix-v149). | PASS | 36/36 in each of six profiles, 216/216 total. |
| V150 | 2026-12-06 / P8.2 differential model on `327eea8` | Test-first reference model, GCC Release/Clang Debug native suites, second seed and GCC ASan/UBSan/LSan. [Commands and evidence](docs/verification/NATIVE_CHECKPOINT.md#p82-seeded-differential-model-v150). | PASS | 37/37 in both full suites. Two seeds passed on memory, persistent memory and LSM. The default seed passed sanitizer coverage. |
| V151 | 2026-12-06 / P8.2 release differential run on `ca59392` | GCC 12.2 Release, both codecs enabled, isolated Linux Docker tmpfs. [Seed, commands and results](docs/verification/NATIVE_CHECKPOINT.md#p82-million-operation-differential-run-v151). | PASS | Default CTest and 4,096-step pilot passed. Seed `0x4d595df4` passed 1,200,000 steps in 33.09 seconds, ending at revision 180210 in each mode. Full native suite passed 37/37. |
| V152 | 2026-12-06 / P8.3 LSM stress starter on `5c12593` with new test | Four batch writers, reader and maintenance on Linux Docker overlayfs. GCC Release and Clang Debug suites plus GCC TSan repeats on tmpfs. [Commands and measurements](docs/verification/NATIVE_CHECKPOINT.md#p83-concurrent-lsm-stress-starter-v152). | PASS | Both full suites passed 38/38. Five focused executions passed under each compiler and five more under TSan. Per run, 1,024 batches and 128 scans passed, with nine flushes, 54 compactions and exact reopen at revision 2056. The highest uninstrumented RSS was 2,648 KiB. The highest sampled engine charge and process FD count were 347,922 bytes and 10 FDs. |
| V153 | 2026-12-06 / P8.3 release workloads on `cd409bb` with scaled fixtures | GCC Release and Clang Debug full suites. Timed synchronous native stress and two-input merge on Docker Linux. [Commands and measurements](docs/verification/NATIVE_CHECKPOINT.md#p83-sustained-stress-and-bounded-merge-v153). | PASS | 38/38 in each suite. Stress passed 4,194,304 batches and 32,768 scans in 24.477 s. The merge consumed 12,667,372 bytes with a 1,048,576-byte engine cap. On overlayfs, peak RSS was 11,596 KiB, sampled engine charge reached 1,037,232 bytes and nine process FDs were open at the gate. Backpressure preserved atomicity and both workloads verified exact reopen. |
| V154 | 2026-12-06 / P8.4 WAL rotation crash starter on `ce08888` with new test | Test-first registration, five focused GCC Release repetitions each on Linux Docker tmpfs and overlayfs, and full GCC Release and Clang Debug suites. [Commands and outcomes](docs/verification/NATIVE_CHECKPOINT.md#p84-wal-rotation-crash-starter-v154). | PASS | 100 focused SIGKILL boundary executions passed and both full suites passed 39/39. Acknowledged data and revision progression survived. Torn batches stayed absent and both acknowledged and observed fully written pre-sync batches recovered atomically. |
| V155 | 2026-12-06 / P8.4 release matrix on `18ddd49` with extended fixture | GCC Release and Clang Debug full suites on tmpfs. Five WAL rotation repeats and recovery/fault labels on Linux overlayfs. [Commands and coverage map](docs/verification/NATIVE_CHECKPOINT.md#p84-crash-recovery-and-filesystem-fault-matrix-v155). | PASS | 39/39 per full suite, 21/21 recovery and 17/17 fault on overlayfs. Focused repeats passed 100 process kills and 80 returned-fault scenarios across both persistent modes, including modeled loss of an acknowledged async tail. |
| V156 | 2026-12-06 / P8.5 sanitizer starter at `156d998` | Linux Docker GCC Debug ASan/UBSan/LSan and TSan. Go 1.27.4 vet and race using a fresh native SDK. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p85-native-sanitizers-and-go-race-starter-v156). | PASS | ASan/UBSan/LSan passed 38/38. TSan passed 9/9. Go vet and the race run across eight packages passed. |
| V157 | 2026-12-06 / P8.5 static analyzer baseline at `156d998` | Clang 14.0.6 analyzed 29 production translation units with both codec paths enabled. [Command and diagnostics](docs/verification/NATIVE_CHECKPOINT.md#p85-static-analyzer-baseline-v157). | FAIL | Analyzer exited 0 with three unresolved warnings in eviction and SSTable reading. No corresponding runtime failure reproduced in V156. |
| V158 | 2026-12-06 / P8.5 completion on `5d1d518` with tests and reader checks | Test-first eviction/SSTable regressions, GCC ASan/UBSan/LSan and TSan, Clang Release and static analysis, Go vet/race, native seed replays and Go fuzz. [Commands, triage and seed results](docs/verification/NATIVE_CHECKPOINT.md#p85-analyzer-triage-and-fuzz-verification-v158). | PASS | 40/40 Clang Release, 39/39 ASan/UBSan/LSan, 9/9 TSan. Zero warnings in 29 analyzer units. Both native seeds passed 120,000 cases each and gave identical results on replay. Go campaigns passed 10,000 document and 10,015 HTTP executions. |
| V159 | 2026-12-06 / P8.6 origin and authority starter on `46e512b` with test | Five authenticated origin/authority fixture repetitions, Go vet and full race using a fresh native SDK in Docker. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p86-authenticated-origin-and-authority-starter-v159). | PASS | 35 denials proved no credential reflection, CORS grant or database side effect. Five legitimate same-origin creations passed. Vet and race passed across eight packages. |
| V160 | 2026-12-06 / P8.6 completion on `31bbcbc` with test extensions | Release grants, resource and redaction regressions, full Go vet/race, refreshed secure Compose TLS and persistence checks. [Commands and review coverage](docs/verification/NATIVE_CHECKPOINT.md#p86-release-security-verification-v160). | PASS | 74 anonymous and 165 insufficient-grant denials passed. Chunked 257-byte PUT was rejected with intact data and ETag. Ten focused tests and all eight Go race packages passed. Rebuilt Compose image passed isolation, credential redaction, TLS readiness and persistent volume reattachment. |
| V161 | 2026-12-06 / P8.7 native benchmark starter on `f41d788` with paired runner | Test-first smoke, GCC Release and Docker full CTest, and three paired runs for each persistent mode on two-CPU Docker overlayfs. [Results](docs/BENCHMARKS.md#matched-native-durability-runs) and [raw rows](docs/verification/benchmarks/native-durability-v161.jsonl). | PASS | Both full suites passed 40/40. Twelve runs in 60.79 s measured 2,000 writes each with matching checksum, key/value sizes and WAL frame bytes. Sync measured 2,000 WAL syncs per run and group commit measured 1,000. |
| V162 | 2026-12-06 / P8.7 HTTP benchmarks on `54361be` with the new Go fixture | Test-first contract, actual authenticated listener and fresh native SDK, three runs per workload/mode/policy, Go vet and full race. [Results](docs/BENCHMARKS.md#authenticated-rest-and-guarded-document-patch) and [raw samples](docs/verification/benchmarks/authenticated-rest-v162.jsonl). | PASS | 24 rows, 12,288 measured requests and 6,144 mutations. Both workloads verified stale refusal and exact reopen. All rows matched the final logical checksum. Go vet and race passed across eight tested packages. |
| V163 | 2026-12-06 / P8.8 package starter on `fe09390` | Test-first relocation and installed tools, GCC Release with codecs and Clang Debug with an absolute tools directory. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p88-relocated-sdk-and-installed-migration-starter-v163). | PASS | Both full suites passed 40/40 after separating library and tool CMake imports. Relocated static/shared clients passed. Installed CLI and legacy export/import verified exact reopened data and refusal paths. |
| V164 | 2026-12-06 / P8.8 recovery drill on `7c0df8f` with new Go test | Authenticated physical backup/restore and raw streaming export/import with restart, continued writes, vet and race. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p88-authenticated-recovery-drill-v164). | PASS | Six LSM/persistent-memory drills passed. Physical restore matched the exact raw snapshot and preserved metadata. Incomplete streams applied nothing. Continued writes on both recovery targets survived the second restart. Vet and eight Go race packages passed. |
| V165 | 2026-12-06 / P8.8 artifact checks on `907d392` | Default Docker release build, Go checks, installed integration examples, interactive API docs, production Studio, trusted Compose smoke, screenshots and documentation links. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p88-server-studio-and-documentation-artifacts-v165). | PASS | Native 40/40. Eight Go packages passed regular, five race repetitions and cgocheck2 tests. OpenAPI and all six example variants passed. Studio passed 25 client and 24 live Chromium tests. Compose restart retained both persistent modes. Two synthetic Studio screenshots inspected and 36 local links resolved. |
| V166 | 2026-12-06 / P8.9 workflow and candidate staging on `f8be88e` with new CI and packaging tests | Test-first checks, actionlint, local candidate relocation and runtime, Compose, scheduled workloads in Docker. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p89-ci-wiring-and-local-release-candidates-v166). | PASS | Corrected the verifier for Debian Python, then both archives passed checksum, relocation, dependency notice and live-server checks. The million-step model, 4,194,304 LSM batches, bounded merge, 21 recovery and 17 fault cases passed. Native fuzz ran 240,000 target checks, Go fuzz ran 40,034 executions, and ASan/UBSan/LSan passed 39/39. |
| V167 | 2026-12-06 / P8.9 hosted verification on `f5272d3` and `77c37a8` | Hosted push and manual dispatch, native profiles, sanitizers, Docker integration, archive staging and extended workloads. [Run links and results](docs/verification/NATIVE_CHECKPOINT.md#p89-hosted-release-matrix-v167). | PASS | Eight 40-case profiles, 39 address-sanitized cases, nine TSan cases, production integration and archive checks passed. The manual dispatch exercised the stress and fuzz jobs and the tmpfs stress profile passed on the revised workflow. |
| V168 | 2026-12-06 / P8.10 report starter on `77c37a8` | Check report sections, risk entries, relative links and installed artifact documentation. [Starter report](docs/ENGINEERING_REPORT.md). | PASS | The report check failed before the report existed. Required sections and risk entries passed afterward, and 53 relative links resolved across four documents. Both archives included an exact copy of the report and passed the relocated-client, live-server and SHA-256 checks. Final acceptance remains pending. |
| V169 | 2026-12-06 / P8.10 fresh verification on `64f96b7` | Full codec-enabled native suites, native labels and sanitizers, historical probes, uncached Docker integration, trusted Compose and final archive smoke. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#p810-final-unit-and-integration-verification-v169). | PASS | Three full native profiles 40/40 each, unit 4/4, integration 36/36, ASan/UBSan/LSan 39/39 and TSan 9/9. Eight Go packages passed regular, race and cgo checks. OpenAPI, six examples, 25 Studio client tests, 24 Chromium tests, Compose and both archives passed. Historical fixtures reproduced all ten original defects. Hosted CI passed 12/12 applicable jobs. |
| V170 | 2026-12-06 / P8.10 final report on `64f96b7` | Cross-check milestone and gate statuses, evidence IDs, report links, independent-review scope and operator decisions. [Audit](docs/verification/NATIVE_CHECKPOINT.md#p810-final-engineering-acceptance-audit-v170). | PASS | 81 unique milestone IDs, 20 unique gates, and the report's evidence references reconciled. Checked 91 local links across 11 documents. B002, B003 and target deployment validation remain explicit. |
| V171 | 2026-12-06 / readiness TLS workload and copied-backup drill on `4425bb1` | Four authenticated workers per mode, mixed binary and document operations, separate restore root, damaged copy rejection and second restart. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#production-readiness-tls-workload-and-copied-backup-v171). | PASS | Each mode completed 10,000 operations and restored revision 6030 with 2,050 raw values and 256 documents. Indexed queries encountered 73 LSM and 36 persistent-memory admission rejections and completed with bounded read-only retries. Both damaged copies were rejected and continued writes survived. |
| V172 | 2026-12-06 / readiness native workload on `4425bb1` | Two four-worker LSM mixes on 49.44 MB logical data under a 32 MiB cap, with maintenance and revision check after reopen. [Results](docs/verification/NATIVE_CHECKPOINT.md#production-readiness-native-workload-profiles-v172). | PASS | 60,000 operations per profile, zero misses, 192.12 and 202.15 ms measured reopen. The sync profile observed a 2.96-second maximum and measured write amplification across the profiles was 25.87× and 58.73×. |
| V173 | 2026-12-06 / readiness virtual power cuts on `4425bb1` | Two abrupt QEMU stops per ext4 guest fixture, four mode and durability combinations, plus native labeled suites. [Commands and results](docs/verification/NATIVE_CHECKPOINT.md#production-readiness-guest-power-cuts-v173). | PASS | Eight guest cuts recovered every witnessed atomic pair and the continued write through batch 49 in all cases. Native recovery passed 21/21 and fault passed 17/17. |
| V174 | 2026-12-06 / physical target power interruption | Intended production storage device, filesystem and controller cache. [Boundary](docs/verification/NATIVE_CHECKPOINT.md#production-readiness-guest-power-cuts-v173). | NOT RUN | B005. A representative target and disposable physical power-cut lab were unavailable. V173 exercised loss of the guest, including its filesystem memory state, on a file-backed virtual drive. |
| V175 | 2026-12-06 / readiness regression reproduction on `888caf9` | Original mixed TLS and sync LSM runs, held-snapshot regression and native operation, mutex and filesystem timing. [Reproduction](docs/verification/NATIVE_CHECKPOINT.md#indexed-query-contention-and-native-latency-reproduction-v175). | PASS | 129 query admission retries and a 5,949.33 ms native maximum. The held snapshot caused immediate HTTP 413 in both modes. A separate diagnostic traced a 3,419.90 ms foreground mutex wait. |
| V176 | 2026-12-06 / query admission and LSM foreground order on `888caf9` plus changes | Test-first regressions, GCC Release and Clang Debug, sanitizers, Go/cgo, OpenAPI clients, Studio browser and QEMU. [Verification](docs/verification/NATIVE_CHECKPOINT.md#bounded-query-waits-and-foreground-fifo-verification-v176). | PASS | GCC and Clang 40/40 each, ASan/UBSan/LSan 39/39 and TSan 9/9. All eight Go packages passed regular, five race and cgo pointer checks. Six client variants, live docs, 25 Studio client tests, 24 browser scenarios and eight guest cuts passed. |
| V177 | 2026-12-06 / realistic workload and recovery reruns on `888caf9` plus changes | Same TLS and native profiles, raw timings and verified reopen. [Measurements](docs/verification/NATIVE_CHECKPOINT.md#mixed-workload-reruns-after-query-and-lsm-fixes-v177). | PASS | Zero admission retries over 20,000 TLS workload operations and both restored digests matched V175. Both native profiles completed 60,000 operations and verified reopen. The shared-host sync maximum fell from 5,949.33 ms to 754.74 ms while throughput fell and P99 rose. |
| V178 | 2026-12-06 / back-to-back sync LSM on `888caf9` and fixed build | Two sequential 60,000-operation runs, same seed and resource limits, revision verified after reopen. [Paired measurements](docs/verification/NATIVE_CHECKPOINT.md#back-to-back-sync-lsm-comparison-v178). | PASS | Maximum fell from 5,702.86 to 159.33 ms and throughput rose from 542.11 to 647.01 ops/s. P99 increased from 14.02 to 23.57 ms and storage write amplification from 25.77× to 31.28×. Both had zero misses and matched the workload checksum. |
| V179 | 2026-12-06 / FastDB 0.1.0 local release from `fae6f7c` | Native Release, standalone archives, original and automated TLS Compose, and extracted Docker ZIP. [Verification](docs/verification/NATIVE_CHECKPOINT.md#fastdb-010-local-compose-release-v179). | PASS | 40/40 native tests, both Compose smokes, and SDK/server archive checksums and startup passed. Reloaded the saved Linux x86-64 image and repeated the authenticated document query and persistence drill using the bundled Compose file. B002 remains open for public distribution. |
| V180 | 2026-12-06 / user and operator docs on `4b7ea42` | Extract and execute all seven JavaScript examples against an isolated 0.1.0 Compose server, run the CLI snippet, and check local links. [Verification](docs/verification/NATIVE_CHECKPOINT.md#end-to-end-user-and-operator-documentation-v180). | PASS | Verified CRUD and stale-write handling, sorted query pagination, grouped counts and sums, index explain, raw CAS, schema publication, backup restore and an identical indexed query after restore. The CLI final scan and 98 links and anchors passed. |

Suggested commands to establish or adapt in P0 (not executed here):

```bash
git status --short --branch
git rev-parse HEAD
# Run the original baseline build using its existing documented commands.
# Once CMake/test infrastructure exists:
cmake -S . -B build -DCMAKE_BUILD_TYPE=Debug
cmake --build build --parallel
ctest --test-dir build --output-on-failure
# As modules appear, record actual native, server, Studio and Docker commands.
```

For stress/fuzz/benchmarks, log seed, operation counts, workload, duration, dataset size, memory/FD limits, hardware/OS/compiler, build flags, and output location. For failures, log error or failing test and reproduction steps. No invented results.

## 6. Architecture decisions and blockers

### Decision ledger

| ID | Decision | State / evidence |
|---|---|---|
| D001 | C17 engine; Go/cgo REST/document layer; React/TypeScript Studio | Accepted architecture. C17 memory mode verified; remaining layers follow the milestone dependencies. |
| D002 | New versioned binary SSTable/WAL/manifest formats; legacy files untouched | Accepted. Segment, manifest, table and Bloom formats verified through public persistence and component tests. Legacy inputs use the separate guarded exporter. |
| D003 | Three independent storage modes; safe persistent defaults and explicit memory eviction | Three modes verified through public native and CLI entry points. Sync is the persistent default. V076–V077 add opt-in interval durability and group commit through the native API. |
| D004 | Leveled compaction first with sequence-based visibility | V026–V028 verify promotion, overlap closure, publication and recovery. V071 reclaims shadowed PUTs. V072 reclaims eligible bottom-level DELETE-led groups. The reclamation proof is in [ADR 0004](docs/adr/0004-serial-leveled-compaction.md). |
| D005 | Left-leaning red-black tree, one allocation per node, immutable bounded page copies | Accepted in [ADR 0001](docs/adr/0001-native-memory-tree.md). V003–V005. |
| D006 | Complete atomic MANIFEST snapshots plus durable reservations before file creation | Accepted in [ADR 0002](docs/adr/0002-atomic-manifest.md). V008–V011. |
| D007 | Native serial storage and persistent-memory checkpoint coverage separate from the newest live revision | Accepted in [ADR 0003](docs/adr/0003-serial-native-persistence.md). V019–V021. |
| D008 | Oversized overlap closure promotes a bounded prefix while the suffix stays at its source level | Accepted in [ADR 0004](docs/adr/0004-serial-leveled-compaction.md). Each job commits one catalog edit under the existing mutex. V026–V028. |
| D009 | One optional background flush worker and one immutable slot per LSM database | Accepted in [ADR 0005](docs/adr/0005-single-immutable-flush-worker.md). Foreground writes can continue while the SSTable is built. A combined active/frozen metadata bound keeps WAL replay admissible. |
| D010 | One bounded pinned SSTable read per LSM database with one deferred reclamation interval | Accepted in [ADR 0006](docs/adr/0006-pinned-sstable-reads.md). Conditional writes retain mutex serialization. V037–V038. |
| D011 | Reserve a compaction job's bounded output ID range in one durable manifest edit | Accepted in [ADR 0004](docs/adr/0004-serial-leveled-compaction.md). A job consumes IDs from its range without touching the manifest during streaming. V041. |
| D012 | Immutable tree copies for the initial memory snapshot API | Accepted in [ADR 0007](docs/adr/0007-memory-snapshot-copies.md). One slot uses the existing memory budget. Capture shares the commit mutex and can survive overwrite, delete and checkpoint. V067. |
| D013 | Capture and pin only the snapshot's SSTables and use one table reader per scan step | Accepted in [ADR 0008](docs/adr/0008-lsm-snapshots-and-bounded-pages.md). Supports bounded live and snapshot range/prefix pages. V068. |
| D014 | Memory cache live capacity is separate from transient commit headroom | Accepted in [ADR 0009](docs/adr/0009-memory-eviction-admission.md). Optional metadata is charged only for enabled caches. Victims are removed after staging succeeds under the commit mutex. V070. |
| D015 | Versioned registration catalog under an exclusively held private root | Accepted in [ADR 0013](docs/adr/0013-registry-catalog.md). Stable IDs and native settings publish through a file sync, rename and directory sync. V091. |
| D016 | Versioned binary namespaces with fixed collection identities | Accepted in [ADR 0014](docs/adr/0014-managed-key-namespaces.md). Distinct tags isolate scopes. A durable monotonic allocator and atomic retirement protect collection incarnations. V093–V094. |
| D017 | Authenticated revision-bound query cursors | Accepted in [ADR 0015](docs/adr/0015-document-query-cursors.md). One snapshot per request, five-minute wall-clock lifetime, an in-memory key per store and explicit invalidation after database mutations. V104. |
| D018 | Shared unsigned-byte ordering for query sorts and index components | Accepted in [ADR 0016](docs/adr/0016-ordered-index-components.md). Prefix-free scalar components allow compound order, per-field direction and ascending document ID ties. V105. |
| D019 | Bounded atomic index lifecycle and shared collection revision guard | Accepted in [ADR 0017](docs/adr/0017-managed-index-publication.md). The catalog and entries publish in one batch. Document writes check the same collection revision and atomically maintain claims. V106. |

Add new ADR links (`docs/adr/NNNN-title.md`) for consequential changes. An agent may refine implementation details but may not silently reduce required guarantees.

### Blockers and owner decisions

| ID | Issue | State | Resolution / owner action |
|---|---|---|---|
| B001 | Initial checkout, historical build, sample data and Linux toolchain inspection. | RESOLVED | V001–V002. Use Docker for Linux verification in this environment. |
| B002 | No license file exists in the inspected checkout. | OPEN | Owner decision before selecting a license or redistributing. Local implementation can continue. |
| B003 | Whether real legacy database files require migration is unknown. | OPEN | Canonical single-WAL export verified. Any owner data in multiple WALs or legacy tables needs separate analysis before migration. |
| B004 | GCC TSan runtime mapping failure under default Docker/WSL2 layout. | RESOLVED (local workaround) | V062. Default seccomp blocked `setarch`; run the disposable container with `--security-opt seccomp=unconfined` and execute the concurrency suite through `setarch x86_64 -R`. TSan passed 3/3 with no race reports. This is environment-specific and does not prove platform-independent TSan coverage. |
| B005 | Physical power interruption on the intended production storage and controller. | OPEN | V173 verifies guest cuts only. Run V174 on an identified, disposable target with its intended filesystem, mount options and device-cache policy. Record witnessed acknowledgments and verify them after power is restored. |

Add blocker details, affected task IDs, reproduction, attempted solutions, and next action. Close only when resolved. External constraints (missing Docker, TSan support, etc.) must be recorded as NOT RUN/BLOCKED rather than PASS.

## 7. Deferred scope and known limitations

These are deliberate boundaries, not completed features:

- Distributed consensus, replication, automatic failover, sharding, full SQL and full MongoDB/Redis protocol compatibility are outside required v1 scope.
- Native C library and HTTP clients are required; additional direct language bindings or RESP may be proposed after the gates.
- Linux is the primary supported OS. Do not claim Windows/macOS/ARM compatibility without relevant builds/tests.
- No claim of production safety for unreviewed, untested or irreplaceable workloads. Process-kill tests are not equivalent to physical power-loss testing.
- Update this section with real bugs/limitations as they become known. Keep optional deferrals separate from unmet required tasks.

## 8. Session log

### Session 000 — specification preparation (2026-11-25)

- Created the initial engineering contract and progress ledger from a prior static source review and the owner's requested feature scope.
- No repository code changed, no build or runtime tests executed, no benchmark results collected.
- All implementation tasks remain TODO and release gates NOT RUN. Initial source observations are hypotheses to reproduce against the current checkout.
- Next: P0.1, then P0.2/P0.3/P0.4, using disposable data directories.

### Session 001 — 2026-11-25 — Baseline, native memory mode, persistence components

- Started on `main` at `ca5a528bb4fe577a789667c48ed8670962f5e82a` with the untracked contracts. The checked-in legacy sources and any existing data were preserved. No commit or remote change was made.
- P0 and P1 verified locally. Added CMake/Make, native ABI and engine, CLI and C package example, native CI config, audit fixtures and documentation. V001–V002 establish the historical build and ten reproduced defects.
- P2.1 and P2.3–P2.6 verified. Implemented and exercised the locked filesystem, checksummed WAL and manifest, rotated WAL catalog, SSTable writer and reader, sparse index, and Bloom partitions. D005–D006 record the tree and manifest decisions.
- P2.2, P2.7, P2.8 and P2.11 are in progress. Integrated internal serial L0 flush and recovery, including conservative file retention and one subprocess crash boundary. The public database engine still opens memory mode only.
- V008–V010 passed 13/13 CTests each. V011 passed 5/5 recovery tests and both installed C consumers ran. TSan failed to provide race-check evidence (V006). Clang static analysis completed with no diagnostics (V012). Hosted CI was not run. Exact commands are in [native verification](docs/verification/NATIVE_CHECKPOINT.md).
- Next integrate `src/storage` with the staged commit and public lifecycle in `src/core/engine.c`; see the current handoff.

### Session 002 — 2026-11-25 — Public persistence and streaming merge

- Started on `main` at `ca5a528bb4fe577a789667c48ed8670962f5e82a` with the previous uncommitted native checkpoint. Reverified it with GCC Debug in V013. The archived sources and owner data were preserved.
- Completed P2 native wiring, including sync/async WAL batches, serial L0 reads and flush, persistent-memory checkpoints and replay, mode refusal, and a separate offline exporter for canonical single-WAL logs. Corrected a build collision with the legacy SSTable header and fixed the analyzer-flagged backing allocation path for empty checkpoints.
- Completed P3.1 and P3.2 with an internal two-way/K-way SSTable merge and bounded temporary output splitting. The merge retains tombstones and history. Leveled selection and publication remain pending.
- V019–V021 passed 19/19 CTests each. The public recovery test exercised 18 SIGKILL cases across the two persistent modes. V022 completed with no analyzer diagnostics. V023 passed both installed C consumers. TSan remains open under B004. Exact commands and scope are in [native verification](docs/verification/NATIVE_CHECKPOINT.md).
- ADR 0003 records serial persistence and the checkpoint coverage decision. No commit or remote change was made.

### Template for every implementation session (append a new dated entry)

```markdown
### Session NNN — YYYY-MM-DD — short milestone title
- Starting branch / commit / dirty paths:
- Tasks worked on and resulting statuses:
- Changes (repository-relative files):
- Decisions / ADRs:
- Exact commands executed and evidence IDs:
- Tests PASS / FAIL / NOT RUN (with counts only when measured):
- Reproduced defects, blockers, remaining risks:
- Ending branch / commit / dirty paths:
- Next task ID and exact next action:
```

### Session 003 — 2026-11-25 — Serial leveled compaction, WAL prefix flush and Docker

- Reverified the prior 19-test native checkpoint in V024 and resumed P3.3 on `main` at `ca5a528`. The leveled planner and serial executor now run through flush and the public manual APIs. Both keep the installed catalog sequence and the active WAL intact. See V025–V028 and D008.
- V026–V028 each passed 21/21. The injected failures before manifest rename and at final directory sync preserved both original tables until reopen. The crash fixture checks nine boundaries in each maintenance path, for 27 process kills. These checks exercise process failure under Docker Desktop and leave power-loss behavior unverified.
- Began P3.5. `fdb_flush_l0` now accepts an explicit coverage revision. The sealed-cut path retires the oldest complete WAL prefix while preserving later segments and the live WAL descriptor. V031 covers rotation failure and retry, an interior-cut rejection, publication and uncertain directory sync with sealed and active suffixes. Engine flush remains synchronous.
- Built the multi-stage native image in V029 and rebuilt it from the final sources in V032. V030 and V032 verified UID/GID 10001, the SDK files, an LSM reopen after flush and compact, and a persistent-memory reopen with both a checkpointed record and WAL records. All smoke data lived in temporary named volumes. Server and Studio have no runnable components yet. Their container stages, Compose and health checks remain within P7.10.
- No commit was made. New work is in the root Docker files and README, native CLI/API/core/storage code, CMake tests and native documentation. The archived source and owner data were preserved.

### Session 004 — 2026-11-25 to 2026-11-26 — Background flush and read views

- The uncommitted native checkpoint passed 21/21 on resume (V034). Committed and pushed `0415f7d` to `origin/main` before modifying the engine for P3.5.
- The first worker build exposed a memory-mode budget regression (V035). Moved worker state out of handles that use synchronous maintenance and reran the existing budget test with its original assertions.
- V036 verified the optional worker with the full GCC, Clang and sanitizer suites. The gate-controlled worker test demonstrates writes during table construction, active WAL rotation, backpressure, retry, and clean or interrupted shutdown. See D009.
- Committed and pushed the worker as `fd45626`. Completed P3.5 by charging a bounded pinned point read and deferring reclamation through publication. V037–V038 verify old-value and tombstone reads crossing compaction, retained name lifetimes, and a flush worker that resumes when the pin releases. V039 records the local TSan startup failure. V040 rebuilt the Docker image and verified both persistent-volume restart paths.
- Pushed P3.5 as `61736b0` and started P3.6. The serial executor now takes output IDs from one durable reservation. V041–V043 verify the final native tests, Docker rebuild and compaction/reopen smoke, and static analysis.

### Session 005 — 2026-11-26 — Detached manual compaction merge

- Reverified `d8e16dd` (V044). Opened compaction inputs under the database mutex and charged independent workspace before unlocking the manual streaming merge. Other maintenance remains excluded during that merge. After reacquiring the mutex, publication checks input IDs and level bounds and incorporates the live WAL entries and allocator high-water mark. V045 verifies the new interleaving and the existing recovery paths.

### Session 006 — 2026-11-26 — Background compaction scheduling

- Started on `main` at `b8b3a71` with a clean working tree and read the complete root contract and ledger. Reproduced the recorded starting build in V046 (23/23).
- Extended the existing bounded per-database flush worker with an explicit one-job compaction queue. A successful frozen-table publication queues automatic compaction; the detached merge path performs work outside the engine mutex while existing maintenance exclusion remains in force. Flush and compaction outcomes are now independent. `fastdb_flush` waits for queued/running worker compaction. Close cancels queued compaction and joins the worker, allowing an active merge to drain before storage teardown.
- Added a worker-driven L0 trigger regression that verifies one L0 plus one L1 table, reads before close, and the same values after reopen. Updated [concurrency docs](docs/CONCURRENCY.md) and ADR 0005. The first test draft exposed a bad test barrier and an incorrect assumption that one automatic pass drains all eligible L0 files; corrected the barrier and assertion based on actual catalog state. Close cancellation/drain was implemented, but still needs a gated test while the worker is queued or inside the detached merge.
- V047 passed GCC Debug, Clang Release, and GCC ASan/UBSan/LSan: 23/23 each. V048 repeated all three concurrency-labeled suites 20 times each. The local TSan runtime limitation remains B004; no TSan claim was made. No Docker image rebuild, static analysis, or release-scale tests were run.
- Committed the verified implementation as `8bfba02` (`Schedule background LSM compaction safely`).

### Session 007 — 2026-11-26 — Concurrent L0 publication during background compaction

- Started on `main` at `45c8e0c` with the previously reported P3.6 implementation changes in the working tree; no pre-existing user edits were present.
- Completed P3.6 detached worker concurrency: foreground L0 flush can publish during a background merge; compaction plans use stable file IDs, protect reserved temporary output IDs from orphan cleanup, and revalidate input membership plus destination overlap closure against the latest catalog before publication. Catalog carry-forward preserves concurrently flushed tables and WAL state.
- Added deterministic gated coverage for close during an active merge, a concurrent fresh L0 table surviving close/reopen, injected worker output EIO with inputs/data retained, and maintenance retry followed by reopen. Updated concurrency/configuration docs and ADRs 0004/0005.
- V050 passed 23/23 tests in GCC Debug, Clang Release, and GCC ASan/UBSan/LSan profiles. V051 passed all three concurrency suites 20 repetitions each. V052 Clang analyzer exited 0 without diagnostics. V053 Docker build passed 23/23 Release tests and separate-container persistent-volume readback.
- TSan remains NOT RUN due to B004 (`unexpected memory mapping` runtime abort). No power-loss guarantee or queued-before-start cancellation regression is claimed. Active worker shutdown drain, failure/retry, and concurrent L0 publication paths are tested.
- Committed and pushed the verified P3.6 progression as `a2b870c` (`Allow L0 flushes during background compaction`); branch is clean and tracks `origin/main`.
- Next task P3.7: inspect native persistent options and filesystem abstraction; add configurable minimum free-space headroom with safe preflight for WAL append and maintenance output; inject space-query errors/low-space cases and verify no partial mutation/publication, then restore headroom and retry. Document `statvfs` limitations (quotas and concurrent external consumption).

### Session 008 — 2026-11-26 — Initial configurable disk headroom admission

- Started from pushed `a2b870c` on `main`. Added `FastDBPersistentOptions.min_free_bytes`, the fault-injectable `FDB_FS_SPACE` hook, and a `statvfs` query against the locked database directory.
- Persistent WAL appends preflight encoded frame bytes plus configured headroom; rotation adds a segment header and maximum catalog image. Flush/checkpoint estimate table bytes from records plus maximum catalog image; compaction budgets twice selected input bytes plus maximum catalog image. Low-space admission returns `FASTDB_LIMIT_EXCEEDED`; space query failures propagate. Added docs describing estimates and TOCTOU/quota limits.
- Docker first compile caught test-only issues: fault fixture omitted the newly added override fields and warning-as-error rejected old partial initializers. First CTest then exposed a fixture that failed to trigger EIO. Both were fixed. Final V054 Docker Linux Release build passed all 23/23 tests.
- Committed and pushed this tested slice as `a1a7b53` (`Add configurable persistent disk headroom checks`).
- V054 is the latest run: `docker build -t fastdb-native:local .` completed and its Linux GCC 12.2 Release CTest passed 23/23. The low-space fixture verifies query-error and limit failures leave revision/data unchanged; successful retry and flush preserve data. An earlier compile and a first fixture run failed during development and were corrected; only the final full run is PASS. Exact command/result scope is in [native verification](docs/verification/NATIVE_CHECKPOINT.md).
- Next: add arithmetic-boundary and compaction-admission coverage, run Clang and ASan/UBSan/LSan matrices. Continue bounded queue/memory/FD budgets; do not mark P3.7 DONE yet.

### Session 009 — 2026-11-26 — Headroom bounds and P3.7 verification

- Started from pushed `9365535` (clean `main`). Continued P3.7 in dependency order; did not work ahead to later Docker/Compose, server, or Studio tasks.
- Added tests for compaction refusal before any output/catalog change when headroom is insufficient, successful retry after restoring headroom, and the `UINT64_MAX` configured boundary without revision change. Code review caught and fixed use of `frame_bytes` when frame-size calculation returned an error.
- The first compaction assertion ran before a table existed and the engine correctly had nothing to compact; moved it after a verified flush. V055 passed GCC Debug, Clang Release, GCC ASan/UBSan/LSan (23/23 each), and Docker GCC Release (23/23).
- V055 commands/results are recorded in [native verification](docs/verification/NATIVE_CHECKPOINT.md). Committed and pushed as `e812fc5` (`Verify disk headroom compaction admission`).
- Next within P3.7: define and enforce a per-database open-file cap against compaction reader fan-in and fixed directory/lock/WAL/output descriptors; add deterministic admission coverage; continue bounded worker/memory checks. Keep P3.7 IN_PROGRESS until queue, memory, FD, disk headroom and safe error states are all verified.

### Session 010 — 2026-11-26 — Per-database descriptor budget slice

- Started at pushed `2963f5c` on `main`; inspected the prior P3.7 implementation and ran the final native matrix against this working tree.
- Added `FastDBPersistentOptions.max_open_files` (default 256) with minimum validation of 4 for persistent memory and 8 for LSM. Compaction fan-in is clamped to `min(configured max_merge_inputs, max_open_files - 6)`, reserving six descriptors for the database directory, lock, WAL, compaction output, concurrent foreground flush output and one pinned point read. This is a per-database compaction budget, not a process-wide FD limit.
- Added deterministic option-validation and fan-in unit coverage, including LSM minimum 7 rejected/8 accepted and persistent-memory minimum 3 rejected/4 accepted. Updated configuration documentation.
- V056 passed GCC Debug, Clang Release and GCC ASan/UBSan/LSan complete CTest suites, 23/23 each, in `fastdb-local-toolchain:bookworm` with source mounted read-only. `docker build -t fastdb-native:local .` then built the final source and its embedded GCC 12.2 Release CTest passed 23/23. `git diff --check` passed. Docker emitted only the non-fatal warning that git.exe was unavailable for build metadata.
- Initial fixture iteration failed because test disk settings were too small for the default workspace requirements; corrected the fixture to use valid minimal disk settings. Final focused test and all three full matrices passed.
- TSan remains blocked by B004. P3.7 remains IN_PROGRESS: the descriptor cap limits compaction readers but does not impose a process-wide or strict handle-wide cap. Next inspect queue, memory and background-work budgeting/error paths; do not start P3.8 until all P3.7 requirements have evidence.
- Committed and pushed as `33fe653` (`Bound compaction fan-in by descriptor budget`) to `origin/main`.

### Session 011 — 2026-11-26 — Background compaction shutdown error verification

- Started at pushed `a30609d` on `main` with a clean working tree; reread the engineering contract and progress ledger and checked the P3.7 handoff.
- Added `close_reports_unretried_compaction_error` to `tests/native/background_flush.c`. A fault-injected background compaction EIO is left unretried; close must return `FASTDB_IO_ERROR`, consume the handle, and allow reopen to read the retained L0 data.
- The focused GCC Debug command passed the `fastdb_background_flush` case 1/1. Full GCC Debug, Clang Release, and ASan/UBSan/LSan CTest each passed 23/23. Rebuilt the Docker image; its GCC 12.2 Release CTest passed 23/23. Commands and outcome are recorded in V057 and [native verification](docs/verification/NATIVE_CHECKPOINT.md). TSan remains blocked by B004.
- No engine behavior change was needed; this verifies error propagation and recovery already implemented. P3.7 remains IN_PROGRESS.
- Next action: audit `src/core/engine.c` admission/accounting (`fdb_memory_bytes`, `write_headroom`, `prepare_nodes`, `flush_worker`) against `docs/CONFIGURATION.md`; identify an untested queue or memory bound and add a deterministic limit/retry regression. Continue P3.7; do not start P3.8.
- Committed and pushed as `f69cd49` (`Verify background compaction close errors`) to `origin/main`.

### Session 012 — 2026-11-26 — Correct concurrent descriptor reservation

- Started at pushed `2de7e5c` on clean `main`; reread `AGENTS.md` and `PROGRESS.md`, checked status and verified the V057 handoff. Existing workspace and queue tests were inspected to avoid duplicating completed work.
- Added an FD-count probe to the deterministic gated background-compaction/foreground-flush interleaving. Initial execution failed: with `max_open_files=8`, 10 per-database descriptors were observed. This showed the six-slot reserve omitted the replacement WAL and temporary manifest file used during foreground rotation/publication.
- Increased the compaction reserve to eight descriptors and LSM minimum from 8 to 10. The eight slots now account for directory, lock, active WAL, compaction output, foreground flush output, one pinned read, replacement WAL, and manifest publication. Fan-in remains at least two at the new minimum. Updated API/config documentation and regression limits.
- Focused `fastdb_background_flush` and `fastdb_lsm_fault` each passed 1/1. GCC Debug, Clang Release and GCC ASan/UBSan/LSan full CTest each passed 23/23. Docker GCC 12.2 Release build/CTest passed 23/23. Commands/results are V058 and [native verification](docs/verification/NATIVE_CHECKPOINT.md). The initial FD test failure is recorded above; no failures remain.
- `max_open_files` remains a compaction-reader descriptor budget, not a strict cap across all open/recovery paths or a process-wide cap. P3.7 remains IN_PROGRESS; next review the queue/memory accounting paths and add deterministic evidence for an unverified boundary. TSan remains blocked by B004.

### Session 013 — 2026-11-26 — Verify frozen-slot backpressure retry

- Started from pushed `0950ae1` on `main`; reviewed the P3.7 handoff and existing gated immutable-slot saturation test. No preexisting dirty paths were present.
- Added a post-release write/delete/reopen assertion to `tests/native/background_flush.c`, exercising the recovered admission path in both successful worker publication and injected ENOSPC retry flows. The prior gate in the same fixture returns BUSY while the frozen slot is occupied.
- Focused `fastdb_background_flush` passed 1/1. GCC Debug, Clang Release and GCC ASan/UBSan/LSan each passed 23/23; `docker build -t fastdb-native:local .` built and passed its GCC 12.2 Release suite 23/23. Exact commands are in [native verification](docs/verification/NATIVE_CHECKPOINT.md). `git diff --check` is recorded after ledger edits. TSan not run because B004 remains open.
- This is regression coverage; no engine code change was necessary. P3.7 remains IN_PROGRESS. `max_open_files` remains a compaction-reader budget and `min_free_bytes` is advisory against external concurrent space use.
- Next: audit memory admission/accounting in `src/core/engine.c` (`fdb_memory_bytes`, `write_headroom`, `prepare_nodes`, `flush_worker`) against `docs/CONFIGURATION.md`; identify and test the next concrete unverified saturation or recovery boundary. Do not start P3.8.
- Committed and pushed as `3e88947` (`Verify frozen-slot backpressure retry`) to `origin/main`; post-push `git status --short --branch` reported `## main...origin/main` with no dirty paths.
- Committed and pushed as `c008a31` (`Correct overlapping compaction FD budget`) to `origin/main`.

### Session 014 — 2026-11-26 — Atomic batch backpressure and retry

- Started from pushed `2f3025d` on clean `main`; reread `AGENTS.md` and `PROGRESS.md`, checked the current handoff, and audited worker-state/workspace charging plus live frozen-tree headroom in `src/core/engine.c` and `src/core/disk.c`.
- Added a deterministic two-mutation batch while the immutable slot is occupied. The batch returns `FASTDB_BUSY`, both keys stay absent, and the exact same batch object succeeds after `fastdb_flush` releases the slot. The test then deletes one key and verifies after reopen that its tombstone masks it while the second value persists. Runs through successful worker publication and injected ENOSPC recovery.
- Focused GCC Debug `fastdb_background_flush`: PASS 1/1. GCC Debug, Clang Release, GCC ASan/UBSan/LSan full CTest: PASS 23/23 each. Docker GCC 12.2 Release build/CTest: PASS 23/23. Exact commands and results in V060 and [native verification](docs/verification/NATIVE_CHECKPOINT.md). Docker emitted the known non-fatal `git.exe` metadata warning. TSan not run due B004.
- No engine failure was observed; this progression adds the missing atomic backpressure regression. P3.7 remains IN_PROGRESS.
- Next: test aggregate active+frozen memory saturation under a gated worker; assert accounting never exceeds the configured database budget, a rejected commit has no visibility, and retry works after immutable publication/release. Starting files: `src/core/engine.c`, `src/core/disk.c`, `tests/native/background_flush.c`, `tests/native/read_view.c`; do not start P3.8.
- Committed and pushed as `f12e0ab` (`Verify atomic batch backpressure retry`) to `origin/main`; after push, `git status --short --branch` reported a clean `main...origin/main` tree.

### Session 015 — 2026-11-26 — Verify aggregate live memory accounting

- Started from pushed `2c68dd8` on clean `main`; reread the P3.7 handoff and checked the working tree. Reviewed `fdb_memory_bytes`, `write_headroom`, worker workspace reservation, and the active/frozen accounting while the flush worker was gated.
- Added an exact `FastDBStats.memory_bytes` consistency assertion in the active+frozen gated test: handle + active tree + frozen tree + iterator bytes + reserved disk workspace. Existing upper-bound assertion still enforces the configured 128 KiB budget in this fixture.
- In `fastdb-local-toolchain:bookworm`, GCC Debug `/tmp/p37mem-gcc` built successfully; focused `fastdb_background_flush` passed 1/1 and full CTest passed 23/23. Two initial compile attempts exposed test include/declaration issues and were corrected before final PASS. `git diff --check` passed.
- This does not yet force actual `max_memory_bytes` saturation or establish RSS bounds. Clang, ASan/UBSan/LSan, and Docker were NOT RUN on this final source change. P3.7 remains IN_PROGRESS.
- Next: derive a deterministic small-memory LSM configuration that reaches aggregate active+frozen admission limits under a gated worker; verify the rejected batch is invisible, `memory_bytes` never exceeds the configured maximum, and retry works once the frozen slot is released. Starting points: `tests/native/background_flush.c`, `src/core/engine.c`, `src/core/disk.c`, `docs/CONFIGURATION.md`.
- Committed and pushed as `9402e0a` (`Verify active and frozen memory accounting`) to `origin/main`; post-push status was clean `main...origin/main`.

### Session 016 — 2026-11-26 — Resolve local TSan runtime blocker

- Started at pushed `d0182d6` on clean `main`; reread the runtime blocker and current handoff. No project source changes were made.
- Reproduced the default Docker TSan `unexpected memory mapping` failure. Default seccomp also denied `setarch x86_64 -R`. With `--security-opt seccomp=unconfined`, rebuilt TSan binaries and ran the concurrency CTest group under `setarch x86_64 -R`.
- V062 passed all three concurrency tests (3/3) with no TSan race reports. This resolves B004 for this Docker/Linux environment only. G10 remains NOT RUN because fuzz evidence and full-gate coverage remain outstanding.
- Next task remains P3.7 actual active+frozen memory saturation. Exact command and scope in [native verification](docs/verification/NATIVE_CHECKPOINT.md). `git diff --check` to be run before commit.
- Committed and pushed as `7f982df` (`Resolve Docker TSan runtime mapping issue`) to `origin/main`; post-push status was clean `main...origin/main`.

### Session 017 — 2026-11-26 — Repeat TSan concurrency verification

- Started at pushed `1fcf0f4` on clean `main`; verified B004's workaround and P3.7 memory-saturation handoff. No project source changes.
- Rebuilt GCC TSan binaries in Docker with seccomp unconfined and ran all three concurrency-labeled suites under `setarch x86_64 -R` with `--repeat until-fail:20`.
- V063 passed 3 suites × 20 repetitions = 60 suite runs with no TSan diagnostics. Build succeeded. Exact command and scope are in [native verification](docs/verification/NATIVE_CHECKPOINT.md).
- B004 remains resolved for this local setup. P3.7 memory saturation is still the next implementation task; no task status was advanced. `git diff --check` passed before publication.
- Committed and pushed as `7210a36` (`Record repeated TSan concurrency verification`) to `origin/main`; post-push working tree was clean. No code changed. Tests used disposable directories.

### Session 018 — 2026-11-26 — Memory saturation and compaction workspace

- Started at `19b29c1` on clean `main`. Added tight-budget coverage to `tests/native/background_flush.c` and verified write and batch rejection, unchanged accounted bytes and revisions, retry after frozen publication, and WAL recovery.
- Reproduced a compaction admission failure in `tests/native/compaction.c`. Fixed `src/core/disk.c` to include selection arrays when estimating fan-in. Updated `docs/CONFIGURATION.md` with the allocation and retry behavior.
- V064 records the expected failing regression before the fix, focused tests 1/1 each, full GCC Debug, Clang Release and ASan/UBSan/LSan 23/23 each, TSan concurrency 3/3, and a Docker image rebuild with 23/23. Tests used disposable data directories. Release-scale memory/RSS and fault verification remain open.
- P3.7 remains IN_PROGRESS. The next descriptor audit starts with the existing Linux FD counter and the open/recovery paths listed in the handoff.

### Session 019 — 2026-11-26 — Persistent memory descriptor floor

- Started at pushed `0ab2d29` on clean `main`. Traced WAL rotation in `src/storage/wal_set.c` and measured five descriptors using a filesystem callback probe in `tests/native/lsm_fault.c`. The old validator accepted a setting of four.
- Updated `src/core/disk.c` to reject persistent memory budgets below five. Updated the C header and configuration reference. Moved the Linux process FD counter into `tests/native/disk_fixture.h` for reuse.
- V065 passed focused CTest 1/1, GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release 23/23 each, and TSan concurrency 3/3. Fixture verifies checkpoint values, a WAL replay value and descriptor cleanup. The first fixture iteration rotated one write early and was corrected before the reproduction.
- P3.7 remains IN_PROGRESS. Continue with LSM descriptor measurement at the paths listed below.

### Session 020 — 2026-11-26 — Finish P3.7 resource admission

- Started at pushed `4d3f6e8` on clean `main`. Added an LSM recovery probe at the configured minimum and extended the gated worker test to hold an actual read FD open during a two-input compaction and foreground WAL rotation and flush.
- The first focused run used a one-input compaction and fell below the intended overlap lower bound. The final fixture seeds an overlapping L1 input and a second L0 to force the two-reader plan. Both focused suites passed and the final P3.7 matrix passed in V066.
- Marked P3.7 DONE with V054–V066. Engine-accounted limits and release stress measurements have separate scope. Continue with P3.8.

### Session 021 — 2026-11-26 — Start P3.8 memory snapshots

- Started at pushed `2829264` after closing P3.7. Added an opaque snapshot API and immutable tree clone, captured revision and UTC read time, memory reservation and release, and close protection.
- Added `tests/native/snapshot.c` and allocation fault cases. Captured a pre-batch persistent memory view through checkpoint and reopened to verify current revisions. Exercised allocation rollback, a memory limit one byte below the required capture size, the exact accepted size, and 512 batch writer iterations with 512 snapshot captures.
- V067 passed all existing tests and the added suite in GCC, Clang, ASan/UBSan/LSan and Docker Release (24/24 each). TSan concurrency passed four suites with five repeats each. Recorded the bounded-copy decision in ADR 0007.
- P3.8 remains IN_PROGRESS. Add captured snapshot pages and then extend capture to LSM.

### Session 022 — 2026-11-26 — Complete P3.8 snapshot and scan support

- Started at pushed `8e49bbd` on clean `main`. Added acceptance cases before implementation. The new API initially failed to link. Corrected a duplicate internal snapshot type declaration on the first implementation build.
- LSM snapshots copy active/frozen trees and SSTable bounds under the commit mutex. The copied catalog pins original tables through compaction. Range and prefix pages merge candidates by key and revision and own independent allocations. Out-of-range tables are skipped and relevant I/O errors abort a scan.
- V068 passed GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release 24/24 each. TSan passed 20 executions. P3.8 DONE. Added ADR 0008 and updated configuration and concurrency information.

### Session 023 — 2026-11-26 — TTL and explicit expiry purge

- Started at pushed `f9fbd3e` with P3.8 complete. Added controlled-clock cases before TTL implementation and reproduced the missing public API at link time.
- Timed single writes and atomic batches store absolute UTC deadlines in the existing record format. Reads and scans mask older versions using the latest revision before applying expiration. Both memory modes can explicitly purge expired keys, with persistent purge using separate WAL deletes and reporting confirmed progress.
- The first full run found that embedding the test clock in every handle broke the existing 512-byte memory fixture. Link wrapping confines the controlled clock to the test binary. Also corrected a clock symbol name collision and aligned the injected WAL write failure test with the existing uncertain outcome contract. Final V069 passed full GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release 25/25 each, and TSan concurrency 20 executions.
- P3.9 remains IN_PROGRESS for opt-in memory eviction. Default memory pressure still refuses writes when they exceed admission. No TTL compaction garbage collection was enabled.

### Session 024 — 2026-11-27 — Complete P3.9 memory eviction

- Started at pushed `b97c846`. Added shared-library eviction acceptance tests and enhanced allocator rollback testing before implementing the API. The first build stopped at the expected missing symbol.
- Implemented explicit byte caps and FIFO, LRU and LFU for memory-only caches. Optional metadata leaves default allocation sizes unchanged. The final PUT set is protected from its own batch's eviction. Failed staging or admission leaves existing entries and the revision intact.
- V070 passed focused eviction, TTL and allocator tests, full GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release at 26/26 each, and 20 TSan concurrency executions. P3.9 DONE.

### Session 025 — 2026-11-27 — Start P3.10 safe obsolete-version collection

- Started at pushed `a8a9b4a`. Added an output-count and pinned-snapshot regression first. The original merge failed because it kept both shadowed PUTs.
- Compaction now removes an older PUT after emitting a newer record for the same key in that merge. It preserves every tombstone and the highest input sequence, and existing catalog pins preserve historical files for captured views. The merge still validates all input records.
- An initial full build encountered a missing-field warning in the internal merge fixture. Converted that initializer to designated fields with its original behavior. V071 focused test passed 1/1, full GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release 26/26 each, and TSan 20 executions.
- P3.10 remains IN_PROGRESS. Reclamation of masks is the next step.

### Session 026 — 2026-11-27 — Complete P3.10 DELETE reclamation

- Started at pushed `8eeaee2` on clean `main`. Added tests for exact output counts, unselected overlap, the WAL coverage revision, and pinned readers. The original merge failed the expected output count after a full compaction that included the older value.
- Added an all-level closure check for unsplit bottom-level merges and repeated the check after detached work. The output streams past eligible DELETE-led groups using a budgeted key buffer and retains the highest input revision. The current TTL read rule continues to apply to retained expired PUTs.
- V072 passed focused compaction, read-view and process-crash tests. GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release passed 26/26 each. The Docker TSan workaround ran four concurrency targets five times each. P3.10 is DONE.
- Committed and pushed P3.10 as `281405e`. For P3.11, extended `tests/native/read_view.c` with 140 binary keys, ten L0-to-L2 rounds, an overlapping L1 run, and a gate during the last merge. A stable snapshot and live reads see their expected revisions during and after concurrent mutations. Reopen verifies all retained values, both deletes, and the WAL sequence. The initial focused build passed. The full GCC invocation was retried after a PowerShell-to-shell quoting error in its test regex. The corrected focused and full runs, Clang, sanitizer and Docker Release suites, and TSan repeats passed. P3.11 is DONE. Release-scale RSS and stress remain in P8.3.

### Session 027 — 2026-11-27 — Complete P4.1 LSM memtable arena

- Started at pushed `6d16f88`. Added public LSM tests and allocator rollback tests before implementing the API. The initial build failed on the missing declaration. Focused tests passed after implementation. A full run then failed the existing 512-byte memory-only test because the new fields enlarged the default handle.
- Kept the LSM allocation policy and persistent table key-byte bookkeeping in the disk state. The common handle retained its original size. `memtable.c` stages aligned chunks before a WAL append, advances the cursor only at publication, and reclaims active and frozen arenas with their trees. Snapshots copy live nodes.
- V074 passed the memory compatibility fixture, LSM arena and allocator tests, the retryable frozen flush case, and process-kill recovery with both active and frozen arena trees. Final GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release suites passed 26/26 each. TSan passed 20 concurrency executions. P4.1 is DONE.

### Session 028 — 2026-11-27 — Complete P4.2 SSTable block cache

- Started at pushed `85b18ce`. Verified the GCC Debug baseline at 26/26. The test-first build failed on the missing cache setter and stats API.
- Added `src/storage/block_cache.c`, integrated it with native lookup and scan readers, and added a cache cap to the persistent workspace calculation. Cache hits pin immutable verified data blocks and LRU eviction skips pins. Recovery and compaction validate their own inputs directly from disk. See ADR 0010.
- V075 passed focused cache, SSTable and read-view tests, all four 27-test full profiles and 20 TSan concurrency executions. The large compaction fixture again stayed below its engine memory cap. P4.2 is DONE. Throughput and release-scale measurement remain in P4.7 and P8.3.

### Session 029 — 2026-11-27 — Verify interval durability in P4.3

- Started at pushed `7d84d05`. Added `tests/native/interval_sync.c` first. The new target failed to compile until the interval policy and setter existed.
- Added one event-driven worker that uses a monotonic deadline and the existing engine mutex and active WAL descriptor. Appends acknowledge after writing the complete frame. Rotation still syncs before sealing. Close wakes and joins the worker before syncing pending frames. Worker sync failure poisons the handle. Documented the best-effort interval and existing mutex contention during sync.
- V076 passed the final focused target ten times. The WAL and WAL-set targets passed 2/2 and the LSM fault target passed 1/1 in the focused build. Final GCC Debug, Clang Release, ASan/UBSan/LSan and Docker Release passed 28/28 each. TSan passed five targets five times each. P4.3 remains IN_PROGRESS for group commit.

### Session 030 — 2026-11-27 — Complete P4.3 group commit

- Started at pushed `2836a4c`. GCC Debug passed 28/28 before changes. Added the group fixture first. Its first build exposed a missing test include path, and the corrected build stopped on the absent group implementation. The first focused execution reached the CTest timeout because the gate intercepted startup directory sync. Arming it after open isolated the intended WAL barrier.
- Added a worker with FIFO request and byte admission. It applies existing per-request WAL frames under the engine mutex through sync. It returns uncertain outcomes for requests that depended on an unsynced provisional write. Existing rotation and checkpoint rules still apply, and TTL purge uses direct synchronous deletion to preserve its confirmed count.
- V077 passed group, interval and TTL tests, the 29-test GCC Debug, Clang Release, sanitizer and Docker Release suites, and 30 TSan concurrency executions. P4.3 is DONE. Throughput measurements and power-loss tests remain open.

### Session 031 — 2026-11-28 — Bound v1 Bloom filter reads for P4.4

- Started at pushed `3572974`. An initial Docker launch failed because automatic approval review had reached its usage limit. Default sandbox Docker lacked pipe access, and WSL could not start. A later approved Docker launch restored verification. Archived GCC Debug baseline passed 29/29. The new test on the archived reader reproduced `FASTDB_LIMIT_EXCEEDED` with a 20-byte cap and 80 bytes of filters.
- Reused the v1 sparse-index partition lengths to locate Bloom filters in `src/storage/sstable_reader.c`. Readers keep one iterator-local buffer when the complete region exceeds the read budget. Failed I/O propagates and malformed filters are marked once per reader. Checked recovery, point/range reads, concurrent fallback, and compaction with the lower cap without changing the byte layout.
- V078 passed the focused reader and compaction tests, all four 29-test full profiles, and 35 TSan concurrency executions. P4.4 remains IN_PROGRESS for partitioned construction and hierarchical sparse indexes.

### Session 032 — 2026-11-28 — Complete P4.4 partitioned SSTables

- Started from pushed `f1e3b7e` and confirmed the 29-test baseline. Added the cross-leaf and mixed-format fixtures first. The test build stopped on the missing partitioned writer option.
- Added an opt-in v2 writer and version-selected reader. The current leaf and directory share the index budget. Each iterator loads one leaf and preserves version ordering across leaf boundaries. Capped admission, corruption diagnostics and v1 compatibility passed. See ADR 0011.
- V079 passed 29/29 in the full GCC Debug, Clang Release, ASan/UBSan with leak detection, and Docker Release profiles. TSan passed 35 executions. P4.4 is DONE. Prepared a disposable Docker toolchain with Debian `liblz4-dev` 1.9.4-1 for P4.5.

### Session 033 — 2026-11-28 — Add optional LZ4 SSTable compression

- Pushed P4.4 as `f970678`. Added codec and mixed compaction cases first. The test build failed on the missing codec enum. Added optional LZ4 through `liblz4` 1.9.4, with a checked v2 envelope and raw fallback. Reader scratch, writer state, and cache entries are budgeted. Disabled builds reject files declaring the codec.
- V080 passed GCC Debug with both codec configurations, Clang Release and ASan/UBSan with leak detection with LZ4, and both Docker Release builds at 30/30 each. TSan passed 35 concurrency executions. Installed static and shared examples each printed `hello`. P4.5 remains IN_PROGRESS for Zstd.

### Session 034 — 2026-11-28 — Complete P4.5 with Zstd

- Started from pushed `b6d81c6`. Baseline passed 30/30. Added the new codec and mixed compaction cases first. The red build failed on the missing Zstd identifiers. Added optional v2 Zstd with static fixed-size codec contexts and per-file selection. Recovery budgets the decoder even when new output is plain. The codec validates one frame with exact content size, bounded window and no dictionary or trailing frames.
- The new disk-space test reproduced an unsafe admission when expanding an 8 KiB record with only 4 KiB reported free. Compaction now budgets possible raw expansion for files declaring a codec before reserving output IDs. The test verifies rejection, intact input, retry and reopen.
- V081 passed the GCC on/off matrix, dual-codec Clang and ASan/UBSan with leak detection, and both Docker Release builds at 30/30. TSan passed 35 concurrency executions. CMake-installed static and shared clients ran and both Docker CLI version smokes printed `0.1.0`. P4.5 is DONE.

### Session 035 — 2026-11-28 — Validate native storage profiles in P4.6

- Started from pushed `ef96580`. Added the profile tests before production changes and verified the build failed on the missing profile API and enum.
- Added six presets through one validated, atomic options setter. Preset selection owns a path copy and leaves the previous options intact on failure. Persistent presets accept either persistent mode, with LSM-specific cache and flush settings. The presets use the existing formats and support documented overrides.
- V082 passed 31/31 in GCC Debug with both codecs disabled and enabled, Clang Release, ASan/UBSan with leak detection, and Docker Release. TSan passed 40 executions. P4.6 remains IN_PROGRESS for size-tiered compaction.

### Session 036 — 2026-11-28 — Complete size-tiered compaction in P4.6

- Started from pushed `1028522` and passed the 31-test baseline. Added planner, overlapping-run, TTL and crash fixtures first. The red build failed on the missing strategy and tiered plan fields. Restarted Docker Desktop when its Linux daemon stopped.
- The tiered planner groups by stored file size and caps per-job fan-in and per-call attempts. Outputs use L0 to preserve existing catalog compatibility. A successful job reduces the table count. An unproductive split returns a limit error with input references intact. The existing atomic publisher and snapshot pins cover both strategies.
- V083 passed 31/31 across the full matrix. TSan passed 38 executions. Nine tiered crash boundaries and a detached merge with a pinned reader and concurrent flush passed. P4.6 is DONE.

### Session 037 — 2026-11-28 — Add native storage metrics in P4.7

- Started from pushed `e553cb3`. Added storage inventory and concurrency cases first. The red build failed on the missing stats type and entry point. Added an allocation-free stats snapshot under the database mutex without changing the existing stats structures.
- Added WAL append and maintenance counters that advance on the actual successful append or durable publication. Verified they count a post-publication cleanup error separately from publication. Verified WAL, checkpoint and SSTable bytes against file lengths in disposable databases.
- V084 passed 32/32 in GCC Debug with both codecs disabled and enabled, Clang Release, ASan/UBSan with leak detection and Docker Release. TSan passed 38 executions. P4.7 remains IN_PROGRESS.

### Session 038 — 2026-11-29 — Complete P4.7 metrics and benchmark

- Started from pushed `6a6d143` and passed 32/32. Added metric and benchmark checks first. The red build identified the missing stats API and the smoke script identified the missing binary.
- Added per-handle GET/PUT/DELETE timing and result metrics, WAL sync diagnostics, and bounded point-probe and Bloom observation counters. The operation metric lock is separate so a rejected group write can return during sync. The benchmark uses temporary data, verifies results and reports per-phase timing, latency, memory, disk, and amplification in text, JSON and CSV.
- V085 passed all native compiler, sanitizer and Docker suites at 33/33 and 43 TSan executions. The Release tool ran three iterations each for memory mixed, LSM negative, LSM mixed and persistent-memory group writes. The measured results and definitions are in `docs/BENCHMARKS.md`. P4.7 is DONE.

### Session 039 — 2026-11-29 — Verify effective native configuration in P4.8

- Started from pushed `aa50a6b`. Added tests for defaults, configured versus live settings, resolved checkpoint and interval defaults and resource admission. The first shared build failed on the missing config type and accessors.
- Added by-value configuration snapshots for native options and open handles. The runtime query reads actual engine, worker and cache settings. It omits the data path and uses zero fields for inactive settings. Documented reopen and migration classification. The native handle keeps its settings fixed.
- V086 passed all final 34-test compiler, sanitizer and Docker suites and 43 TSan executions. P4.8 remains IN_PROGRESS for the machine-readable schema and broader resource verification.

### Session 040 — 2026-11-29 — Complete P4.8 configuration schema and resource reopen

- Started from `78ba241`. The 34-test baseline passed. Test-first fixtures reproduced valid data reported as corrupt under lower configured key and level caps, and the schema test initially failed on the missing file.
- Recovery distinguishes well-formed data exceeding configured caps from structural corruption. Tests lower record, WAL, manifest, level, index and checkpoint-memory limits. They check file generation and sizes after refused opens and verify original contents and revisions on wider reopen. A low-memory profile exercises metrics, cache and background flush, and verifies safe refusal and retry under a compaction workspace cap.
- Installed the machine-readable schema in native CMake and Docker builds and matched its defaults to shared-library introspection. The schema describes overrides and configuration mutability. Native validation handles cross-field arithmetic, codec availability and admission.
- V087 passed the compiler and sanitizer matrix, repeated TSan and the installed Docker schema smoke. P4.8 is DONE.

### Session 041 — 2026-11-29 — Start P5.1 with native Go CRUD

- Started from pushed `4c7f2f2`. The test-first package build failed on the absent bridge types and entry points.
- Added a reusable Go package that uses the public C API and installed shared library. The wrapper returns Go-owned result slices and typed native errors. Copies share one handle and its close state. An operation holds a read lock until it releases the native result. Close takes the write lock and preserves the handle on native BUSY.
- Verified default options across three modes. Reopen tests cover checkpoints, SSTables, WAL replay, delete masking, revision continuity and directory locking. Added a pinned Go Docker test target that runs the bridge checks offline after the native build.
- V088 passed the initial bridge and native regression suites. P5.1 remains IN_PROGRESS for the remaining native operations and their lifecycle tests.

### Session 042 — 2026-12-01 — Bind compare-and-swap and atomic conditional batches

- Started from clean `ed52b2d`. Reverified Go and native Release in Docker. Added tests in `bindings/go/batch_test.go` first. The initial build failed on the missing CAS, absence constant and batch API.
- Bound native CAS and conditional batches in `bindings/go/batch.go`. The batch owns C copies of its inputs and carries the creating database's handle and limits. Commit pins the database for the native call and serializes with staging and close. Atomic checks and writes still execute inside the native engine. `Options` now accepts operation and charged-byte limits.
- V089 verifies expected absence, stale revisions across delete/reinsert, pre-batch conditions, no writes on conflict, one winning batch under contention, independent batch close and limit rejection. In both persistent modes, reopening replays a complete batch. Truncating its successor by one byte in a disposable active WAL verifies that recovery discards both mutations from the incomplete frame.
- Recorded the batch contract in `bindings/go/README.md`. The installed Debug and Release libraries passed the Go suites, race repetitions and cgo pointer checks. Native Debug passed 35/35. The Go suite also passed with native ASan/UBSan and leak detection. Native C sources and formats stayed unchanged.

### Session 043 — 2026-12-01 — Complete the Go bridge

- Reverified clean `97d3073`. Added TTL, native configuration and stats, scan and snapshot tests first. The test-first Go build failed on the missing API.
- Bound timed writes and purge, native existence/version and maintenance calls, all configuration and stats, and native range, prefix and snapshot reads. Native pages and snapshots block database close until released. Go-owned copies survive native release. Added a native complete-config setter to validate coupled changes on one candidate and preserve prior options on failure.
- V090 passed the installed-library, Docker Release, sanitizer, race, cgo pointer and native compiler checks. P5.1 is DONE. No on-disk format changed.

### Session 044 — 2026-12-01 — Start the database registry

- Started from pushed `96bb420`. Added registration tests before the implementation. The first Go build failed on missing registry APIs. The first implementation run caught fixtures whose roots were accessible to other users. The corrected fixtures create mode-0700 roots and verify public-root rejection separately.
- Added a bounded, versioned catalog under `server/registry`. Registrations persist stable random IDs and independent, native-validated configurations. Catalog I/O uses a held private directory descriptor and an exclusive lock. Catalog publication syncs the staging file and directory. Restart removes interrupted staging after reading the authoritative catalog. See ADR 0013.
- V091 passed eight registry tests and 25 repetitions under the Go race detector. The Docker test target verifies both Go packages with vet, race and cgo pointer checks. P5.2 is IN_PROGRESS.

### Session 045 — 2026-12-03 — Complete the native database lifecycle

- Reverified `4a33eaf` after Docker Desktop started. Added lifecycle tests before implementation. The unchanged registry build failed on the missing methods. A focused regression also reproduced the incorrect corruption error when deleting a creation that had yet to allocate its directory.
- Added durable creation and deletion states with retry on restart, descriptor-confined native opens, exclusive deletion, stored per-database grants and bounded handle leases. Retained compatibility with earlier state-less registration records. Persistent reopen rejects a missing manifest. Memory data stays in the native process.
- V092 passed the Docker Go and native suites, including injected sync uncertainty and a retired path that contained a symlink. P5.2 is DONE. HTTP request authorization remains a P6 task.

### Session 046 — 2026-12-03 — Start managed key namespaces

- Started from pushed `bdd7a70`. Added wire-format, limit, scope and native reopen tests first. The initial build failed on the missing namespace API.
- Added versioned binary headers with fixed collection ID fields and scope-checked decode. Prefixes preserve native scan ordering. The encoded key length includes the header and is checked before allocation. See ADR 0014.
- V093 passed all Go packages with the namespace tests in the Docker target. Native LSM scans stayed in their intended scopes after flush and reopen, including a raw user key whose bytes matched a complete document key. P5.3 is IN_PROGRESS.

### Session 047 — 2026-12-03 — Complete collection lifecycle and scoped raw access

- Reverified clean `8235ca0` in Docker. Added collection and raw integration tests first. The unchanged build failed on the missing APIs. A subsequent test reproduced cleanup failing with a small WAL-frame limit before adaptive batching was added.
- Added the native-backed catalog, monotonic incarnation IDs, conditional retirement, a bounded cleanup worker and scoped raw operations. Cleanup uses a native key-only maintenance scan so value size and expired PUTs do not hide records from retirement. The caller retains the handle lease while the worker runs.
- V094 passed native GCC Release, Clang Release and sanitizer suites, and 47 Go tests with race, vet, cgo pointer and sanitizer checks. P5.3 is DONE. Request authorization remains in P6.

### Session 048 — 2026-12-03 — Start JSON document storage

- Started from pushed `c79ca74`. Added integration tests before the document package. The test-first build failed on the missing store type and open function.
- Added JSON object validation and native insert/read in the collection document scope. The parser detects duplicate decoded names, rejects malformed UTF-8 and unpaired surrogates, and bounds serialized bytes, nesting and numeric tokens. `json.Number` preserves exact numeric lexemes. Inserts check both collection incarnation and document absence in one native batch.
- V095 passed 51 Go tests in Docker with vet, race and cgo checks. P5.4 is IN_PROGRESS. The store currently exposes insert and read. [Document contract](server/documents/README.md).

### Session 049 — 2026-12-03 — Complete revision-guarded document mutations

- Reverified clean `0263ffb`. Tests added first reproduced the missing replacement, deletion and native revision APIs.
- Added strict full replacement and deletion with collection and document revision checks in one native batch. Insert and replacement now return the revision of their own commit without a follow-up read. The batch result is captured under the native writer mutex and returned after group durability when enabled.
- V096 passed Release, sanitizer and race verification. Tests cover immutable IDs, one winning mutation under contention, stale edits, and reopen with the latest replacement or deletion. P5.4 is DONE.

### Session 050 — 2026-12-03 — Start Draft 2020-12 schema validation

- Started from pushed `d5ed5b9` and added schema tests first. The unchanged build failed on the missing schema API. A focused test then found boolean schemas accepting non-JSON whitespace. The parser now accepts only JSON whitespace around booleans.
- Added a standalone compiler and dry-run validator using the pinned Go JSON Schema module. Reused strict parsing and exact decimal tokens. The compiler enables known format assertions and blocks filesystem and network resource loading. Reports expose up to 32 instance and keyword pointers.
- Docker resolves dependencies in the pinned Go stage using its trusted CA bundle and checks module hashes before the offline test stage. Go module tidy added checksums for the validator's test-only dependency. V097 passed the full Go suite and focused repeats. P5.5 is IN_PROGRESS.

### Session 051 — 2026-12-03 — Complete persistent collection schema policies

- Reverified `339485a` in Docker. Added tests for policy history, enforcement and compatibility before implementing them. The initial test build failed on the missing policy and native batch expectation APIs.
- Stored active and immutable historical policy records in the collection schema namespace. Guarded inserts and replacements with the active policy record's revision or absence. Compatibility reviews use a bounded native snapshot. Publication checks its database revision in the same atomic batch as both schema writes, so concurrent changes invalidate a stale review.
- V098 passed the full native and Go verification. P5.5 is DONE. The compatibility scan cap is 10,000 documents and 64 MiB per review. A database-wide mutation can require a fresh review. Explicit override keeps existing document bytes intact.

### Session 052 — 2026-12-03 — Start atomic partial updates

- Started from pushed `94969b8`. Added patch integration tests first. After correcting the test's option construction, the test-first build failed on the missing Patch method.
- Added all six JSON Patch operations with strict JSON and JSON Pointer parsing, exact numeric equality and byte, operation and depth limits. Root edits preserve the selected ID. Changing patches commit through the schema- and revision-guarded replacement path. Test-only patches return the read revision without rewriting the document.
- V099 passed the full Go suite with race, sanitizer and cgo checks. Tests verify nested and array edits, rollback on invalid or failed operations, strict/warn behavior, conflicts under contention and reopen after a patch. P5.6 is IN_PROGRESS.

### Session 053 — 2026-12-03 — Complete typed and conditional updates

- Reverified pushed `6cb66d7` in Docker. Added four typed-update tests before implementation. The test-first build failed on the missing Update API and condition error. The first implementation build found a misplaced key lookup in the shared write path. The corrected build passed.
- Added all six operators with decoded JSON Pointer paths, nonoverlapping targets, exact decimal addition and bounded predicates. A request with an explicit revision performs one guarded attempt. Revision zero opts into at most 32 attempts against the current document ID in the same collection incarnation. Each retry reads and evaluates the latest document. Predicate failure and uncertain commit outcomes stop immediately.
- V100 verifies strict rejection, warn-mode diagnostics, rollback, stale revisions across document recreation, exact increments and contention on stock. The stock test recovered the reservation totals over a prior checkpoint. P5.6 and G11 passed.

### Session 054 — 2026-12-03 — Start mixed document batches

- Started from pushed `6e45936`. Added three integration tests first. The test build failed on the missing WriteBatch API and mutation type.
- Added bounded one-collection batches with insert, replacement and deletion. Each mutation checks absence or revision. The collection guard protects the incarnation, and the reused compiled policy and native schema revision guard cover all document writes. Results return per-mutation native revisions and warn diagnostics.
- V101 verifies atomic rollback, competing batches, strict/warn enforcement, resource limits and WAL replay over a checkpoint or SSTable. P5.7 is IN_PROGRESS.

### Session 055 — 2026-12-04 — Complete conditional document batches

- Reverified pushed `6f1ce01` with the Docker Go and native suites. Added three tests first. The test build failed on the missing `MutationUpdate` kind.
- Added typed batch edits using the same parser and evaluator as single-document updates. A batch stages each mutation with its explicit expected revision and checks the same collection and schema guards in one native commit. A predicate failure or stale revision aborts the batch.
- V102 passed with one reservation and one receipt under contention. In both persistent modes, recovery kept the preceding complete batch, discarded the incomplete insert, update and delete together, and persisted a successful retry across another reopen. P5.7 is DONE.

### Session 056 — 2026-12-04 — Start bounded snapshot queries

- Started from pushed `6898355`. Added three query tests first. The test build failed on the missing query method and result type. The first focused implementation run found that the snapshot-limit fixture expected `Busy`. The corrected fixture asserts the documented native `LimitExceeded` status.
- Added a bounded query API with nested JSON Pointer filters, exact predicate semantics, AND/OR, deterministic ID order and scan statistics. Shared scoped native snapshot pagination with schema review. Query execution limits live documents, examined and returned bytes, result count and duration. It releases its snapshot on error.
- V103 passed the full Go verification and focused repetitions. P5.8 remains IN_PROGRESS for projection, custom sorting, continuation cursors and a separate explain entry point.

### Session 057 — 2026-12-04 — Complete document queries

- Reverified pushed `d1ccd51`. Added four query integration tests before implementation. The first test build also found an incorrect collection-drop signature. The corrected test build failed on the missing cursor and explain APIs.
- Added nested inclusion projection, bounded exact scalar sorting, stable ID ties, authenticated cursors and a plan-only explain API. Continuations are stateless between calls and reject a new database revision. A focused regression exposed a continuation exceeding the request-size limit at the maximum first-page size. Continuations now reserve room for the cursor while bounding the normalized request.
- V104 passed the Docker profiles, including snapshot-free explain, sort budget refusal, expired and tampered cursor rejection and stable traversal in both sort plans. P5.8 is DONE.

### Session 058 — 2026-12-04 — Start secondary-index key encoding

- Started from pushed `9fd899c`. Added three tests first. The unchanged test build failed on the missing ordered scalar encoder.
- Implemented prefix-free scalar components with exact decimal normalization, NUL-safe ordered strings, per-component descending order and document ID ties. Query sorting uses the same bytes that the native engine compares.
- V105 verified the encoder against exact rational comparisons and stored fixture tuples in the native index namespace across LSM flush and reopen. P5.9 remains IN_PROGRESS for managed index lifecycle and atomic maintenance.

### Session 059 — 2026-12-04 — Complete managed secondary indexes

- Reverified pushed `1077985`. Added lifecycle, maintenance, unique-race, refusal and expired-owner fixtures before implementation. The test build failed on missing managed index APIs.
- Added a versioned catalog, bounded atomic create/rebuild/drop, shared collection revision guards and atomic document/index/claim writes. Added explicit hinted query plans with exact ordered keys, residual filters and source-document revalidation. A focused regression reproduced an oversized equality prefix incorrectly failing the hinted scan. It now uses the ordinary index interval and applies the full predicate.
- V106 verified persistence, fresh IDs, physical entry removal, parity and atomic unique claims. A stale staged writer conflicted after index publication. Collection-scale lifecycle operations can refuse work beyond the supported batch budget. P5.9 is DONE.

### Session 060 — 2026-12-04 — Start combined document integration

- Started from pushed `066b60c`. Added two combined integration tests. Both passed against the existing implementation.
- Added a torn-tail fixture with live index entries, unique claims, conditional edits and strict schema in LSM and persistent memory. Reopen preserved the prior complete batch and its revisions and claims. The retry committed and survived a second reopen.
- Verified that an indexed write staged under warn mode cannot publish a document or claim after strict policy activates. Eight valid writers then competed for the same claim and exactly one committed. V107 updates G12 to PASS. P5.10 remains IN_PROGRESS.

### Session 061 — 2026-12-04 — Complete registry and collection integration

- Reverified pushed `779c61b`. Added two integration fixtures covering registry-owned leases across all storage modes and interrupted collection retirement. Both passed against the existing production implementation.
- Managed LSM and checkpointed stores reopened with matching document revisions, strict schema and unique claims. The memory registration reopened empty and its document/schema canary was absent from the registry root files.
- Restart resumed collection cleanup in one-record steps and removed both documents, both schema records, the index catalog and both entries and claims. Same-name recreation used a fresh collection ID, accepted the previously claimed value, rejected the old cursor and survived cleanup intact. V108 passed. P5.10 and P5 are DONE.

### Session 062 — 2026-12-04 — Start the HTTP service

- Started from pushed `9e07b6d`. Added five lifecycle tests before code. The test build failed on the missing HTTP server package API.
- Added the Linux `fastdb-server` command, explicit loopback development mode, private registry ownership, real liveness and readiness, bounded request admission and JSON error responses. Shutdown drains HTTP before native close and can be retried after a timeout in the embedded Go API.
- The first Docker build found the new command was excluded by the context allowlist. Added both HTTP and command source trees to the allowlist. V109 verifies the built command, probes, and leased write during shutdown. P6.1 remains IN_PROGRESS.

### Session 063 — 2026-12-04 — Complete HTTP request infrastructure

- Reverified pushed `d5b49f6`. Added five tests before the configuration and request implementation. The test-first build failed on the missing config, lease and HTTP helpers.
- Added a request lease that validates names and observes cancellation before native work. Centralized stable, redacted HTTP errors, preserving uncertain commit outcomes. Bounded JSON decoding rejects unknown and duplicate fields, invalid Unicode, wrong content types and trailing input.
- Added validated startup settings with defaults, bounded YAML, environment and explicit CLI overrides. Docker verifies the pinned YAML parser and runs subsequent tests offline. V110 passed, including the real layered command smoke. P6.1 is DONE.

### Session 064 — 2026-12-04 — Start versioned database routes

- Started from pushed `55a3bba`. Added versioned API tests first. The missing routes returned `404`. Added the open and close assertions before implementing their handlers and reproduced the same missing-route result.
- Added create, list, metadata, leased native stats and explicit open and close over local HTTP. The API exposes stable IDs and decimal-string counters. Loopback Host and matching Origin checks protect the explicit development routes. The engine registry controls storage paths.
- V111 verified mixed database modes, persistent state after restart, active-lease refusal, JSON error handling and the built command over HTTP. P6.2 remains IN_PROGRESS for binary KV and the remaining database operations.

### Session 065 — 2026-12-04 — Complete binary KV and database maintenance

- Reverified pushed `772eb3c` in the prior image. Added four HTTP tests first and reproduced 404 for the missing KV and maintenance handlers and 405 for PATCH.
- Routed binary point operations through the raw namespace. PUT, batch and CAS report exact writer-assigned revisions. Range and prefix scans are bounded and confined to raw data. Tests verify WAL reopen, missing versus empty values, batch rollback, revision conflicts and request limits.
- Added guarded deletion, a closed-handle operation metrics change, flush/checkpoint and full LSM compaction. Extended C and Go with additive catalog paging under the engine lock. The manifest remains authoritative and the disk format is unchanged.
- V112 passed all native and Go tests with both codecs, plus sanitizer, race and cgo checks. Maintenance is synchronous pending P6.5.

### Session 066 — 2026-12-04 — Start the collection catalog API

- Pushed the verified P6.2 checkpoint as `edb2780`. Added collection lifecycle and pagination tests first. The existing server returned 404 for collection create.
- Added leased collection create, bounded list, detail and confirmed drop. The native catalog handles retirement atomically. Persisted collection IDs remain stable after database reopen and stale IDs cannot drop a recreated name.
- V113 verified the collection slice. Scheduling the existing bounded cleanup worker against leased databases remains open. The remaining P6.3 endpoint families also remain open.

### Session 067 — 2026-12-04 — Verify document insert, read and conditional edits

- Reverified pushed `520ae69` using `fastdb-go-test:p63-collections`. Its 117 Go tests and 35 native CTests passed. Added five HTTP tests before implementation. They first exposed missing routes (404), then the remaining missing edit methods (405) after insert and GET passed.
- Added leased document POST, GET/HEAD, PUT and DELETE with binary-safe path IDs and lossless JSON numbers. Strict schema failures return bounded violations and warn-mode writes surface warnings. PUT and DELETE use the existing native conditional batch, distinguish stale ETags from unique-index conflicts and preserve the original document on failure.
- Document ETags scope native revisions to a persistent registration or one volatile handle. Two competing replacements with the same ETag returned 200 and 412. V114 verified graceful WAL reopen and executable recovery after SIGKILL in both persistent modes.

### Session 068 — 2026-12-04 — Complete document routes and server cleanup

- Reverified pushed `8fddc91` with all 122 Go and 35 native tests passing. Test-first runs returned 405 for PATCH, 404 for the other missing route families, and no progress for a persisted retirement.
- Wired JSON Patch and typed updates to the same ETag guard as document replacement. Added atomic mixed batches, schema version history, dry-run and compatibility responses, bounded query and explain, and index create/list/rebuild/drop. HTTP cursors use a server-scoped secret with per-database keys across leases.
- Creating an index over HTTP exposed a cgo ownership error when passing an array embedded beside a Go string. The catalog now passes a standalone byte array. Strict cgo checks passed. New index IDs advance past the guarded database revision, preventing reuse on collection recreation.
- Added one leased retirement worker and verified it removes an old incarnation after reopen while preserving data in the new incarnation. V115 passed and P6.3 is DONE.

### Session 069 — 2026-12-04 — Start bootstrap administrator authentication

- Pushed P6.3 as `f725cce`. Added three authentication and startup configuration tests first. The test build failed on the missing bootstrap setting.
- Added a configured SHA-256 digest of a random 32-byte bootstrap administrator key. The HTTP listener checks bearer credentials before versioned route dispatch and keeps loopback Host and same-origin requirements. The development bypass remains explicit and mutually exclusive with authentication.
- V116 passed the complete Go and native suites, sanitizer and race checks and built-server smoke. P6.4 remains IN_PROGRESS for named keys, revocation, database-scoped roles and secure remote and browser access.

### Session 070 — 2026-12-04 — Complete named keys, scoped authorization and TLS

- Reverified pushed `262bfc4`. Added credential persistence, uncertainty, HTTPS and role tests before implementing their APIs. The baseline build failed on the missing registry methods and TLS configuration.
- Added random named bearer keys whose digests and per-database grants use the existing registry publication. Revocation removes the key and every grant in one edit. Scoped admissions pin their authorized registration and check the active key. An admitted request may finish after a policy change.
- Added certificate-backed HTTPS, with TLS required for non-loopback binds. The API checks the actual Origin scheme, uses explicit bearer credentials and permits development bypass on cleartext loopback only. V117 verified all suites and the built HTTPS server. P6.4 is DONE.

### Session 071 — 2026-12-04 — Start rate admission

- Pushed the P6.4 completion as `0ea0ddf`. Four tests added first failed on the missing rate limiter and configuration.
- Added an opt-in server-wide token bucket for versioned requests. The bucket has a bounded configurable burst, monotonic refill and serialized admission. A refusal returns `429` and `Retry-After: 1` before authentication or execution. Probes stay outside the rate budget.
- V118 passed deterministic refill and concurrent admission tests, the complete Docker Go suite and an executable smoke. P6.5 remains IN_PROGRESS for jobs, cancellation and safe retry semantics.

### Session 072 — 2026-12-05 — Complete maintenance jobs and typed-update retries

- Reverified pushed `d3ebdd7` and ran job and retry tests before production changes. The test build exposed the missing scheduler and handler wiring.
- Added opt-in asynchronous flush and compaction with one worker, bounded admission and retained state. Admission, polling and cancellation use scoped permissions. Dispatch checks the original registration and obtains a lease. Shutdown cancels pending work and drains dispatched native operations.
- Added atomic typed PATCH retry receipts with fixed slots, byte and TTL bounds. Concurrent same-key updates commit once and replay the original response after WAL reopen. V119 passed and P6.5 is DONE.

### Session 073 — 2026-12-05 — Start native Prometheus observability

- Pushed the completed P6.5 checkpoint as `2d1d95d`. Added two scrape tests first and reproduced the missing 404 route.
- Added administrator-only `/metrics` with real native revision, memory, storage and publication samples, plus counts of retained maintenance job states. Database IDs and fixed job states bound current cardinality. The scraper leases each open registration and omits native measurements for closed registrations.
- V120 passed the whole Go suite, race, cgo and sanitizer checks and the compiled-server smoke. P6.6 remains IN_PROGRESS.

### Session 074 — 2026-12-05 — Complete request and native engine telemetry

- Reverified the pushed `841fd60` checkpoint with 146 Go tests and 35 native tests. Two tests added before implementation failed to compile on missing logger injection.
- Added fixed-route request metrics and redacted request, transport and collection-cleanup logs. Prometheus samples real native WAL, cache, Bloom and level statistics while holding database leases. HTTP latency and optional native operation instrumentation have independent lifetimes.
- V121 passed the full pinned Docker verification, native and Go sanitizer checks and a compiled-server smoke. P6.6 is DONE. The metrics documentation lists open release-level observability coverage for pending compaction bytes, amplification, FDs, stalls and recovery timing.

### Session 075 — 2026-12-05 — Start bounded snapshot exports

- Pushed P6.6 as `09d9efe` before adding four raw export tests. After correcting the loopback test fixture, each new case reached the missing route and received 404.
- Added database-administrator raw export with a single native snapshot and request lease. The stream uses bounded native pages, a 4 MiB response limit, a 4,096-record cap and a verified completion frame. The raw transfer captures visible values only and excludes TTL deadlines, schema, index and other internal data.
- V122 exercised prefix filtering, binary and empty values, internal namespace isolation, concurrent changes after capture, cancellation, bounded incomplete output and export after persistent-memory reopen. P6.7 remains IN_PROGRESS for backups, restore and import.

### Session 076 — 2026-12-05 — Complete durable backups, restore and raw import

- Reverified `1961228` with 152 Go tests and 35 native tests. The initial native capture test failed on the missing API. Backup, import and checkpoint integration tests reproduced missing HTTP routes.
- Added native file-descriptor capture at one revision and streamed only the captured extents. The registry syncs and publishes bounded private backups. Restore verifies hashes and native recovery, rolls back unpublished registrations and installs a new ID without grants. Checkpoint, backup and restore support the existing bounded async job queue.
- Added validated JSON Lines import with one bounded atomic raw batch. V123 verified both persistent modes, WAL and published-file capture across maintenance, absolute TTL behavior, schema and index metadata, new writes after restore, auth boundaries, corrupt-artifact refusal, interrupted-stage cleanup and reopen after import. P6.7 is DONE.

### Session 077 — 2026-12-05 — Start OpenAPI documentation

- Pushed P6.7 as `c4caa06`. Added an OpenAPI integration test first and reproduced the missing route with an authenticated request.
- Embedded the initial OpenAPI 3.1 document and served it under the versioned API's auth and request admission rules. The Docker test build includes the contract with its binary and JSON Lines media definitions.
- V124 verified route presence, authentication, HEAD, content type, response validation, local references and executable binary backup/restore calls driven by the contract. P6.8 remains IN_PROGRESS.

### Session 078 — 2026-12-05 — Complete OpenAPI, interactive docs and examples

- Reverified `6f4f12d` with 158 Go tests and 35 native tests. Added route and asset checks and the executable example runner before implementation. The regressions exposed absent documentation and system info routes, missing contract methods, a checkpoint `Allow` discrepancy and absent REST examples.
- Completed the contract from actual route registration and live method handling. Added server-administrator system info and a first-party same-origin browser explorer. The official schema caught a JSON Lines media annotation at the wrong level, which moved into its schema.
- V125 verifies the API contract, authenticated browser flow, static and shared C SDK, Go/Python/Java/JavaScript REST round trips, and Docker test stages for reproducing the runs. P6.8 is DONE.

### Session 079 — 2026-12-05 — Verify authenticated restart and restore

- V126 passed 161 Go tests, 35 native tests, vet, cgocheck2, five full race repetitions and 20 focused race repetitions. The source kept its grants and newest revision after restart. The restored copy rejected inherited access and the source ETag in both persistent modes.

### Session 080 — 2026-12-05 — Complete REST integration acceptance

- Pushed `52772ef` after recording the prior restart and restore test. New live response tests caught undocumented 401, 403, 413, 429 and 503 replies. Added reusable OpenAPI error and admission headers, with header-only variants for HEAD.
- V127 verified the live schema matrix, permission removal, oversized imports and KV writes, bounded queries, throttling, saturation and the prior restart/restore workflow. Marked P6.9 and the applicable REST and security test gates complete.

### Session 081 — 2026-12-05 — Start FastDB Studio

- Pushed P6.9 as `2b44b31`. Added client tests first, then created the React/TypeScript/Vite package with a lockfile and a same-origin API client.
- The workspace shows scoped database registrations and server readiness. It has loading, sign-in, empty and error states, responsive navigation and a system/light/dark theme. Bearer keys stay in memory. The browser saves the theme preference.
- V128 passed the locked build and real Chromium smoke. P7.1 stays IN_PROGRESS for server integration and repeatable browser coverage.

### Session 082 — 2026-12-05 — Complete same-origin Studio serving

- Reverified `43558fe` in Docker and rebuilt Studio from its lockfile. New Go and browser tests reproduced the missing directory configuration and server mount.
- Added optional `studio_dir` configuration and published the production bundle under `/studio/`. The server validates bounded assets before listening, serves only its loaded bundle, and keeps API authorization in effect on the shared origin. Added the Studio paths to OpenAPI.
- Playwright detected 418 pixels of document width at a 360-pixel viewport. The grid fix brought the page within the viewport. V129 passed the pinned Docker suites, all three Playwright cases and nine repeated browser runs. P7.1 is DONE.

### Session 083 — 2026-12-05 — Start the live database dashboard

- Pushed P7.1 as `7408521` and repeated the three Chromium flows in its Docker image (9/9). Added client and browser regressions before implementing dashboard selection and stats.
- Selecting a visible registration fetches its native stats with the current credential. The dashboard preserves unsigned 64-bit precision, labels memtable entries and charged memory, and cancels outstanding reads when selection or connection changes. A closed response clears the displayed counters and offers another refresh.
- V130 verified the dashboard against the same-origin server using a scoped reader and native writes. P7.2 remains IN_PROGRESS for creation, configuration and lifecycle UI.

### Session 084 — 2026-12-05 — Complete database creation and lifecycle in Studio

- Reverified the clean `155aa76` checkpoint. New HTTP tests first reproduced rejection of `profile`. New browser tests reproduced the missing wizard and configuration view.
- Added native-profile resolution followed by validated creation-time overrides. Exposed effective settings, handle state and management permission through database metadata. The wizard supports all three storage modes and six native profiles. All 11 valid combinations passed through the REST API.
- The configuration panel uses the existing closed-handle operation metrics change. Open and close require confirmation, and delete requires typing the registration name. The API uses a stable registration ID under the registry lock to bind these mutations. Read-only keys see settings without management controls.
- V131 verified native and Go suites, the API contract and examples, and 12 repeated Chromium runs against the current server. P7.2 is DONE.

### Session 085 — 2026-12-05 — Start the key-value explorer

- Pushed completed P7.2 as `9b48417`. Added client and browser tests first for binary-safe scan responses and real prefix pagination.
- Added on-demand raw KV scanning. The explorer uses the returned cursor, renders bounded hex previews and exact revisions, and cancels pending reads when selection changes. Each page is a fresh server read. The explorer has no mutation controls in this checkpoint.
- V132 verified a scoped reader browsing binary keys and values from a disposable persistent-memory database. P7.3 remains IN_PROGRESS for full inspection, reversible editing and TTL.

### Session 086 — 2026-12-05 — Complete the KV editor

- Started from clean `82a8d1d`. Started Docker Desktop and reverified the ten Studio unit tests and seven live browser flows. Added failing raw metadata/guard, codec, client and browser regressions before implementation.
- Native GET now returns the expiry alongside the exact bytes and revision. Kept the existing raw ETag format and added incarnation metadata and batch guards. Verified that reopening a memory database cannot make an old expected revision match a new instance.
- Added read-only inspection and scoped editing with hex, base64url, decimal bytes, UTF-8 and JSON source. The editor asks for a replacement expiry policy when the original value expires. Fixed a Chromium regression where newline normalization could strip CR from unchanged JSON after switching formats.
- V133 passed the native, Go, OpenAPI and Studio suites. P7.3 is DONE.

### Session 087 — 2026-12-05 — Start collection and document browsing

- Pushed P7.3 as `958f26a`. Added failing client and browser tests for the catalog and bounded document pages.
- Studio lists collections under the selected database and queries document IDs and exact revisions in 25-row pages. The queries keep the current database guard, use the opaque continuation and request only the ID projection.
- V134 exercised a scoped reader, an empty collection and a 26-document collection at a 360-pixel viewport. P7.4 stays IN_PROGRESS for inspecting full documents and guarded mutations.

### Session 088 — 2026-12-05 — Complete document inspection and editing

- Rebuilt the V134 checkpoint and confirmed 15 unit and ten browser tests. Added regressions first for exact document source, scoped ETags, schema errors and the missing Studio editor.
- Implemented the tree and source views, inline field/array replacements, JSON Patch and typed operators. Document bodies remain source text through the client, so large numbers are preserved. Confirmed deletes and all edits use the returned scoped ETag. A 412 keeps the draft and blocks writing until reload.
- Verified read-only inspection, scoped writes, strict-mode errors and warn-mode insert feedback in live Chromium. V135 passed all 17 unit tests and 24 browser repetitions. P7.4 is DONE.

### Session 089 — 2026-12-05 — Start schema inspection and validation

- Pushed P7.4 as `d13abfc`. Added client and browser cases before wiring the schema viewer and sample validation.
- Studio reads the active policy and displays its exact source, mode and version. It submits sample JSON directly to the dry-run route and displays the server's validation paths.
- V136 used a scoped reader, a strict active policy, matching and nonmatching samples, and a 360-pixel viewport. The browser checked that the sample requests left the collection empty and the policy at version 1.

### Session 090 — 2026-12-05 — Complete schema history and migration review

- Rebuilt `70b0571` and confirmed 18 unit and 13 browser cases before changes. Added failing HTTP and Studio regressions for publication guards and historical lookup.
- Extended schema publication with optional collection and reviewed-revision guards while continuing to require the expected schema version. Studio requires a fresh compatibility report, shows the document paths, and asks for explicit confirmation of incompatible publication. Stale attempts retain the draft for reload and review.
- Verified that stale data, competing schema edits and a recreated collection cannot receive the older proposal. Confirmed migration publishes a policy for future writes, with document repair as a separate operation. P7.5 is DONE.

### Session 091 — 2026-12-05 — Start the query workspace

- Pushed P7.5 as `c1fdbb0`. Added failing API client and browser tests before building the query workspace.
- Studio forwards structured query source and shows the first result page, exact revisions, scan statistics and native plan details. Filter and projection numbers remain in JSON source. The query client retains the server continuation for a subsequent pagination control.
- V138 exercised a scoped reader, invalid JSON, filter/projection/sort, a real explain plan with effective order, bounded results and large integer literals.

### Session 092 — 2026-12-05 — Complete query pagination and index jobs

- Reverified V138 on `92c190d` and reproduced gaps with failing cursor, index and HTTP job regressions before implementing them.
- Studio sends the opaque query cursor without converting numeric literals and can restart after the server rejects a continuation. It shows published indexes and supports scoped creation, rebuild, and confirmed drop.
- Asynchronous index creation and rebuild use the existing bounded maintenance queue through `Prefer: respond-async`. Existing synchronous clients retain their responses. The worker rechecks authorization and the target incarnation. Studio shows actual terminal errors and index IDs and can cancel queued work.
- Guarded schema publication now also carries the native database incarnation, which prevents publishing an old review after a volatile reopen reuses collection and revision numbers. V139 verified the HTTP regressions, Go and Studio suites.

### Session 093 — 2026-12-05 — Start the live storage catalog

- Pushed P7.6 as `3851ec6`. Added the failing storage client and Chromium regressions before implementing the catalog.
- Studio reads bounded manifest pages on demand with the selected registration ID and the caller's bearer key. It preserves decimal counters, uses a generation-bound continuation, labels active WALs and shows disk storage as disabled in memory mode.
- V140 compared live file IDs, bytes and levels with the native catalog after a flush, then checked a real persistent-memory checkpoint and the volatile view. Client tests verified exact pagination metadata and rejected malformed responses. Native and HTTP server sources match V139.

### Session 094 — 2026-12-06 — Complete the storage visualizer

- Rebuilt `2a5f72d` and reverified 35 native tests, 24 Studio unit tests, and all 17 original browser flows against the rebuilt server. The test-first HTTP regression reproduced the missing native measurements.
- The native ABI adds separate, generation-guarded SSTable inspection. One request reads one table's exact binary bounds and physical properties through the checked SSTable reader. The existing catalog ABI stays compatible.
- The latest committed compaction is recorded under the same mutex as publication. Its bounded input storage is charged at open and its reserved contiguous output IDs are verified at publication. Rename failure leaves no publication, whereas cleanup failure can follow a durable edit. The report resets after reopen.
- V141 verifies actual memtable/WAL gauges and level totals, lossless ranges/counts and bounded Studio refresh against a real server. A live flow observed a compaction, compared its input and output IDs, and opened the output file's details.

### Session 095 — 2026-12-06 — Start confirmed database maintenance

- Pushed P7.7 in `75001f5`. Added maintenance HTTP and browser tests first. The HTTP test received 202 for a stale target, and the browser test could not find a maintenance panel.
- Studio now confirms the selected operation before submitting a registration-bound job. It uses the existing administrator permission on the database and displays real state and errors with bounded polling. The HTTP handler rejects invalid and mismatched registration IDs before queue admission.
- The first browser run exposed a race with the previously completed job's status. The panel now shows the pending submission, and the test waits for the requested operation before checking its terminal state and storage effects.
- V142 verified the stale registration guard and real flush, compact and checkpoint jobs. The live test checked that a reader cannot see the controls, canceling confirmation leaves the fixture unchanged, and the completed operations publish the expected storage artifacts.

### Session 096 — 2026-12-06 — Complete Studio administration

- Rebuilt `1846506` and reran the strict Studio build, 24 unit tests, and 19 live browser flows before feature changes. Test-first browser cases reproduced absent controls and the HTTP test received 400 for the unrecognized grant precondition.
- Backup and restore reuse the maintenance queue. Studio checks the new registration ID when adding a completed restore to the registry. Backup creation and listing accept the selected registration ID, including listing from a closed source.
- Raw import sends the selected file as a request body and relies on server-side verification before one atomic batch. Raw export reads up to 4 MiB incrementally and offers a file only after verifying the terminal record count and SHA-256. This format transfers visible raw keys and values. It carries neither TTL deadlines nor document metadata.
- Permission editing uses only named key metadata. The server compares the intended registration and reviewed grant map under the same lock as publishing changes. The browser tested read-to-write, removal, and a stale proposal. V143 recorded all verification results.

### Session 097 — 2026-12-06 — Start the UI E2E acceptance milestone

- Pushed P7.8 in `9a52b00`. The test-first restart lifecycle case reached the missing process restart method after creating the memory database and seeding all three modes.
- The fixture now waits for a clean server exit and starts a new process with the same temporary storage root and bootstrap credential. Fixture registration runs only on first launch. Final teardown removes the temporary root.
- The focused case passed three times. It reopened all registrations through Studio, inspected binary values in both persistent modes, verified retained scoped grants and empty memory-only data, and confirmed deletion while the other registrations remained visible.
- V144 rebuilt the server and Studio and passed every browser case twice with the revised process fixture.

### Session 098 — 2026-12-06 — Complete UI E2E acceptance

- Rebuilt `8fbf5da` and reverified all 23 existing live browser workflows before adding coverage. The 360-pixel administration test passed on the existing UI, including keyboard focus restoration, backup confirmation, a real export limit failure without a download, and a stale grants conflict.
- The schema history workflow now publishes its first policy through Studio from a schemaless starting state and checks the persisted policy before exercising migration. V145 maps the full UI E2E contract to browser tests and records the repeated suite and static checks.

### Session 099 — 2026-12-06 — Start the server container runtime

- Pushed P7.9 in `9d1ad09`. Added the isolated Docker smoke harness first and reproduced the absence of a `server-runtime` build target.
- The new image runs the packaged Go server and Vite bundle as UID/GID 10001, uses a private `/data` volume, and probes readiness over its default loopback listener. The default Docker target runs the native CLI. The common runtime installs the shared libraries selected by the build's codec settings.
- The smoke exercised failed startup without credentials, an anonymous 401, readiness and same-origin Studio, zero exit after SIGTERM, and exact binary records from both persistent modes after replacing the container. Containers ran read-only with no external network and all Linux capabilities dropped. Fixed the smoke harness to capture application errors from Docker's stderr.
- V146 verified both codec configurations, the default CLI target, and the Go verification stage including five race repetitions. Compose and TLS host publishing remain the next P7.10 work.

### Session 100 — 2026-12-06 — Complete Compose deployment

- Reverified both standalone runtime configurations at `6de6c14`. The test-first Compose smoke failed on the missing service definition.
- Compose uses the existing non-root runtime, a named data volume, and read-only configuration and TLS files. The published address is host loopback and the health check requires a trusted certificate for the probe address. Local certificate provisioning was exercised with OpenSSL.
- V147 verified trusted Studio/API access and rejection of an untrusted issuer, wrong hostname, anonymous API request and foreign Origin. Both persistent modes recovered the exact published and later WAL-backed records after a Compose restart and replacement container. The smoke confirmed clean SIGTERM exit and named volume identity.

### Session 101 — 2026-12-06 — Start the native release matrix

- Pushed P7.10 in `243551e`. Added the installed-package test first. CTest on the previous checkpoint returned exit 8 for the absent test.
- The new CTest installs the SDK under a disposable staging prefix, configures the separate C example against the exported package, and runs its static and shared consumers. It exercises the relocatable, uninstrumented Linux SDK. Docker copies the example into the native build stage so the same test runs there.
- GCC 12.2 and Clang 14.0.6 each passed 36/36 Release tests with both codecs and warnings as errors. The default Docker Release build passed 36/36 and its server image passed the trusted Compose smoke again.

### Session 102 — 2026-12-06 — Complete the native compiler matrix

- Reverified V148's codec-enabled Clang Release and ran codec-disabled Clang Release, GCC Debug and Clang Debug. Both Debug compilers ran with LZ4 and Zstd disabled, and again with both enabled. All six fresh profiles passed their 36 registered tests, including the isolated installed SDK clients.
- V149 used Debian GCC 12.2.0 and Clang 14.0.6 in Docker. The CI workflow separately selects GCC 13 and Clang 18 on Ubuntu. P8.1 is DONE.

### Session 103 — 2026-12-06 — Start the differential reference model

- Pushed P8.1 in `327eea8`. The prior CTest registry returned exit 8 for the new model test before registration.
- The independent reference map keeps binary keys in predefined byte order and model-assigned revisions. An injected clock makes expiry and captured snapshot time reproducible. The workload checks point metadata, sorted range/prefix pages, CAS and atomic batch outcomes, and persistent data after maintenance and reopen. RNG draws are consistent across modes, including when their maintenance schedules release snapshots.
- V150 exercised 1,024 and 1,536 steps per mode with two distinct seeds. GCC Release and codec-disabled Clang Debug passed 37/37. GCC ASan, UBSan and leak detection passed the default case. The local Clang sanitizer link lacked its compiler-rt archive.

### Session 104 — 2026-12-06 — Complete the release differential run

- Verified the V150 starter on `ca59392`. The default case and a 4,096-step-per-mode pilot passed before the release run.
- V151 passed 400,000 steps each for memory, persistent memory and LSM, with seed `0x4d595df4`. The workload retained point checks, TTL and snapshot visibility, conditional batches, scans, maintenance and durable reopen. The full GCC Release native suite passed 37/37. P8.2 and G08 meet their acceptance criteria.

### Session 105 — 2026-12-06 — Start concurrent LSM stress

- Pushed the P8.2 evidence as `5c12593`. Added the stress test first. The prior Docker test registry returned exit 8 for the absent test before CMake registration.
- The test uses binary key pairs, phase barriers and synchronous commits. It verifies batch coherence and scan progress during maintenance and compares final values and revisions after reopen. It samples engine-accounted bytes and process FDs, checks for descriptor leaks across both closes and records process peak RSS.
- V152 passed both 38-case suites and all 15 focused executions, including five with TSan. The workload uses eight live keys. P8.3 remains IN_PROGRESS pending sustained load and the larger-than-budget merge measurement.

### Session 106 — 2026-12-06 — Complete sustained LSM stress and bounded compaction

- Rebuilt the two V152 fixtures. The release stress pass ran over four million batches with 128 live keys and verified every final value and revision. The 38-case suites passed on GCC Release and codec-disabled Clang Debug.
- The first scaled merge exposed a flat-metadata split in the fixture. The release workload now uses partitioned SSTables and builds two overlapping multi-MiB runs in L1/L2. A controlled gate checks compaction memory and FDs at the same time as foreground writes. The accepted batches survived reopen and the rejected batch left both keys absent. V153 records the tmpfs and overlayfs runs. P8.3 is DONE and G09 passed.

### Session 107 — 2026-12-06 — Start the release crash matrix

- Pushed P8.3 as `ce08888`. Added the WAL rotation process-kill test before CTest registration and verified the missing-case result.
- V154 kills the writer before the new WAL header, before the rotation manifest rename, during a short frame write, before frame sync and after acknowledgment. Both persistent modes verify complete batch state, retained data and a durable next revision after a second reopen. Ten focused repetitions and both 39-case suites passed. P8.4 remains IN_PROGRESS.

### Session 108 — 2026-12-06 — Complete the recovery and filesystem fault matrix

- Reverified 21 recovery and 17 fault-labeled cases at `18ddd49`. Extended the WAL rotation fixture before running the engine. It now checks prepublication failures, ambiguous outcomes, ENOSPC after partial writes, EINTR retry, fencing, and exact resumed revisions. Added async acknowledgment checks with both observed retention and explicitly modeled loss of the final unsynced frame.
- The first async loss run found an invalid persistent-memory manifest limit in the test fixture. Corrected the fixture and reran the full matrix. V155 passed 39/39 in GCC and Clang and all focused and labeled overlayfs runs. P8.4 is DONE. Host power-loss validation remains open.

### Session 109 — 2026-12-06 — Start release sanitizer verification

- Pushed P8.4 as `156d998`. V156 passed the full instrumented address/undefined/leak suite, all TSan concurrency tests with the recorded WSL2 workaround, and current Go vet and race checks against a fresh native SDK.
- V157 completed the static analyzer run. It reported one eviction null-dereference path and two SSTable reader paths. No diagnostics were suppressed. P8.5 remains IN_PROGRESS for triage and reproducible fuzz coverage.

### Session 110 — 2026-12-06 — Complete analyzer triage and fuzz verification

- Reproduced all V157 diagnostics and verified the unmodified checkpoint. Added exact-budget eviction, empty-checkpoint and inconsistent leaf tests first. The empty fixture initially used the normal SSTable finalizer and was corrected to use the checkpoint finalizer.
- Documented why an eviction victim must exist when the installed tree exceeds a fitted PUT set, and asserted the invariant in Debug. SSTable parsing now checks reader bounds and initializes outputs explicitly. All three diagnostics cleared on the full analyzer rerun.
- V158 passed native sanitizer, Clang and Go race/vet profiles. Added a deterministic native format/config mutation harness and two Go input fuzz targets with reproducible seed corpora. Both native seeds repeated with identical target counts under Clang. No failing corpus input was found. P8.5 is DONE and G10 passed.

### Session 111 — 2026-12-06 — Start authenticated HTTP security review

- Pushed P8.5 as `46e512b`. Added authenticated database-creation coverage for forwarded authority and scheme, non-loopback cleartext authority, repeated or opaque origins and missing or repeated bearer headers. Denials had no CORS grant or credential reflection. A valid request with the same name proved the rejected requests did not create a database.
- V159 passed five focused repetitions and the full Go vet/race checks. Updated the security guide to state the direct origin and authority checks. P8.6 remains IN_PROGRESS.

### Session 112 — 2026-12-06 — Complete the release security verification

- Reverified four V159 baseline checks, added the release route and grant matrix, and tested chunked upload limits at the wire boundary. The scoped and anonymous results matched the documented policy. Rejected input did not change the value or ETag and stayed out of the structured log.
- V160 passed ten focused tests and the full Go vet/race suite. The rebuilt Compose service passed trusted TLS and hostname checks, non-root and mount isolation, credential/log redaction and persistence in both modes across restart and replacement. Updated the grants and deployment guidance in `docs/SECURITY.md`. P8.6 is DONE.

### Session 113 — 2026-12-06 — Start matched durability benchmarking

- Pushed P8.6 as `f41d788`. Added the matched benchmark smoke first and reproduced the missing-driver failure. The driver interleaves sync and group-commit order across repetitions and fixes load, workers and data sizes within each pair.
- V161 passed the smoke and both 40-test suites. Twelve overlayfs runs produced matching workload checksums and 264,000 WAL frame bytes per run. Group commit halved measured syncs and raised median throughput and P99 latency at two workers. Saved raw JSON Lines and the measured environment. P8.7 remains IN_PROGRESS for REST and document patch benchmarks and additional profiles.

### Session 114 — 2026-12-06 — Complete authenticated REST and document benchmarks

- Reverified the V161 native benchmark smoke and the raw row count and checksum. Added a driver contract test before implementation. The Go fixture uses a real loopback listener, a database-scoped bearer key, binary CAS or `If-Match` PATCH, and a published preload. It checks refusal of anonymous and stale requests and verifies all values and revisions after reopen.
- V162 measured 24 matched runs and saved 12,288 samples. Go vet and the race suite passed against the final driver. P8.7 is DONE and G18 passed. The benchmarks report scoped local measurements and document the shared process RSS and workload differences.

### Session 115 — 2026-12-06 — Start release package verification

- Pushed P8.7 as `fe09390`. Extended the staged SDK test before changing the package. An absolute executable directory exposed an imported-target dependency on a CLI outside the relocated library SDK.
- Split the CMake exports so that library consumers can resolve a staged SDK. The installed executable targets are available when their files exist. Both compiler profiles passed the relocated static/shared clients, installed CLI and offline migration fixtures, and the full 40-case suites. P8.8 remains IN_PROGRESS.

### Session 116 — 2026-12-06 — Verify restart and continued-write recovery

- Pushed the SDK starter as `7c0df8f`. Added a full authenticated drill with a physical backup and raw JSONL stream taken at the same capture. It verifies exact restored bytes, schema/index and TTL differences between the recovery methods, rejected incomplete import, stale ETag isolation and independent writes after a second restart.
- V164 passed all six mode runs and the full Go race suite. G15 passed. The deployment guide records the drill for disposable environments. Final artifact checks remain in P8.8.

### Session 117 — 2026-12-06 — Complete release artifact checks

- Pushed the recovery drill as `907d392`. V165 verified the native, Go, API example and Studio suites in Docker and exercised the production Compose runtime with TLS and persistent restart.
- Captured the Studio overview and document editor from the real production bundle using synthetic data. Added the capture command and dependency license locations to the documentation and checked local links. The supported legacy migration was verified against a synthetic single-WAL directory in V163. B003 remains open for owner-supplied databases.
- P8.8 is DONE. P8.9 still needs CI matrix, scheduled jobs and versioned release artifact verification, including packaged dependency notices. FastDB's own license remains B002.

### Session 118 — 2026-12-06 — Implement and verify the CI and packaging contracts

- Added the workflow and archive checks first. The old workflow failed the schedule assertion, and no candidate checksums existed. The previous hosted run at `f8be88e` passed all four of its jobs.
- Added eight compiler/build/codec profiles, separate sanitizers, an integration and TLS Compose job, weekly and manually dispatched stress and fuzz jobs, and versioned codec-disabled Linux archives. The tested artifacts include the C SDK and the native-backed server with Studio and its runtime notices.
- V166 verified the stress, fuzz, Compose, and archive contracts locally. Artifact upload is guarded by B002 and owner opt-in. Hosted workflow execution remains the next check.
- The first hosted stress run used the runner filesystem for 4,194,304 synchronous batches and was still running well after the measured tmpfs workload. Added a test-first check for an isolated 512 MiB tmpfs. The revised workload passed locally, including the 1.2-million-step model and large merge. The LSM batch phase took 22.212 seconds. The mandatory hosted fault and recovery tests exercise the runner filesystem.

### Session 119 — 2026-12-06 — Complete hosted CI and start acceptance review

- Pushed the CI and packaging implementation as `f5272d3` and the stress isolation change as `77c37a8`. V167 verifies the hosted push and manual gates and the revised scheduled workloads. Distribution remains gated by B002. P8.9 is DONE.
- Started the report in `docs/ENGINEERING_REPORT.md` with original defects, implemented invariants, measured evidence, operations and an initial risk inventory. V168 checked the contents and document links. P8.10 is IN_PROGRESS.

### Session 120 — 2026-12-06 — Complete engineering acceptance

- Verified that the changes between `77c37a8` and `64f96b7` were limited to documentation. V169 reran native unit and integration, sanitizers, historical regression probes, full Go and browser integration, TLS Compose and release packaging. The first historical probe invocation lacked Git. An isolated retry with Git reproduced all ten original observations.
- V170 completed the gate-by-gate evidence map, deployment guidance, owner decision inventory and independent-review scope. The full report passed the link and evidence checks and was verified in both candidate archives. P8.10 is DONE. The engineering gates pass for the Linux x86-64 candidate.

### Session 121 — 2026-12-06 — Rehearse deployment on available infrastructure

- Confirmed the hosted `4425bb1` checkpoint passed 12 applicable jobs. Added repeatable TLS workload, copied-backup and isolated guest recovery scripts. The runtime source is identical to V169.
- V171 completed 20,000 mixed TLS operations and verified each restored dataset against the client model. The workload exposed indexed-query backpressure, which was measured with bounded retries for the read-only query. V172 ran two larger-than-memory LSM profiles and recorded latency tails, write amplification and reopen time.
- V173 passed eight virtual power cuts and the native crash/fault suites. The QEMU fixture uses a disposable file-backed ext4 disk. V174 remains NOT RUN for the target physical system. Updated the engineering report with the measured results and test boundaries.

### Session 122 — 2026-12-06 — Resolve indexed-query admission and reduce LSM overtaking

- Started from clean `main` at `888caf9` with successful hosted CI. V175 reproduced both reported behaviors and isolated a multi-second point-read mutex wait. Added HTTP, binding, queue-order and benchmark tests before implementation.
- V176 verifies deadline-aware HTTP snapshot admission, unchanged direct Go admission, foreground FIFO for LSM reads and commits, and unchanged WAL acknowledgment. Native and Go suites, API clients, Studio and guest recovery passed.
- V177 verifies zero query admission retries, matching restored datasets, both native profiles and revision checks after reopen. Recorded throughput and latency together in the engineering report and raw evidence.
- V178 reproduced the spike again and measured the fix back to back after the other verification jobs completed. Recorded the lower maximum and higher throughput alongside higher P99 and compaction writes. Target performance acceptance remains open.

### Session 123 — 2026-12-06 — Prepare the local FastDB 0.1.0 release

- The hosted Native workflow passed for `b211de1`. Built the versioned server image from that runtime with a local Compose launcher. The original operator-managed Compose path continues to use mounted TLS and configuration.
- The new Compose smoke first failed on the missing local file. After implementation, it passed with automatically generated TLS and authentication, live Studio and API assets, a filtered document query, and queryability after container recreation. The release build passed 40/40 native tests.
- V179 verified the local Docker, SDK and server bundles under `build/fastdb-0.1.0-local-release/` and recorded their source revision and checksums. The local `v0.1.0` tag identifies that source. B002 still governs public redistribution.

### Session 124 — 2026-12-06 — Document the full FastDB workflow

- Added a guided path from the first Studio collection and native tree through CRUD, pagination, client-side aggregation, indexes and the REST API. Linked the operator and engineering guides from the README, and clarified collection creation in the local Compose quickstart.
- V180 ran the published examples on a disposable Compose project and verified the CLI commands. The operator examples published a strict schema and restored a new database whose indexed query matched the source. No runtime source changed.

## 9. Current handoff

- **Current milestone:** P8 complete for the engineering candidate.
- **Next task ID:** No remaining implementation milestone in the ledger.
- **Next action:** Identify the target filesystem, storage and recovery objectives. Repeat the latency profiles and backup transport drill there. Record query timeouts, operation maxima, throughput and compaction write volume. Obtain independent review and run the V174 physical power-cut test on a disposable target.
- **Next commands:** Run `docker compose -f compose.local.yaml up --build --wait` and follow the [local quickstart](deploy/LOCAL_COMPOSE.md). For target-environment validation, follow the [V177 TLS workload](docs/verification/NATIVE_CHECKPOINT.md#mixed-workload-reruns-after-query-and-lsm-fixes-v177), [V178 paired native workload](docs/verification/NATIVE_CHECKPOINT.md#back-to-back-sync-lsm-comparison-v178) and [independent review scope](docs/ENGINEERING_REPORT.md#independent-review-scope).
- **Last verified good checkpoint:** V179 verified packages from `fae6f7c`. V174 remains unrun on physical target storage.
- **Documentation checkpoint:** Start with the [user guide](docs/USER_GUIDE.md), then the [operator guide](docs/OPERATIONS_GUIDE.md) and [engineering guide](docs/ENGINEERING_GUIDE.md). V180 verifies the guide examples. Temporary verification files are local under ignored `build/`.
- **Open owner decisions:** B002 license before redistribution, B003 classification of real legacy input, and B005 provision of an isolated intended storage target. B004 has a locally verified sanitizer workaround.
- **Critical limits:** One snapshot per handle. HTTP queries spend their five-second budget across admission and execution. LSM scans and maintenance retain their existing mutex rules. Compaction retains masks outside the verified bottom-level rule and the latest expired PUT per key. Memory eviction is opt-in and walks the live tree once per victim. Physical power loss and deployment validation remain open.

**Completion rule:** If every required task is DONE and every applicable release gate has current PASS evidence, produce the engineering report and give the owner an evidence-based readiness assessment. Otherwise report exactly what remains and continue from the next task in a future requested coding session.
