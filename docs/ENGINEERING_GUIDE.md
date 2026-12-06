# How FastDB works

Read the [user guide](USER_GUIDE.md) to get data into FastDB and the
[operator guide](OPERATIONS_GUIDE.md) to deploy it. This chapter follows a
request from Studio to storage, then shows where to inspect the
implementation and verify its guarantees.

## The layers and their contracts

```mermaid
flowchart TD
    Studio[Studio and API clients] --> HTTP[Go HTTP server]
    HTTP --> Registry[Database registry and request leases]
    Registry --> Raw[Raw key-value namespace]
    Registry --> Docs[Document, schema and index layer]
    Raw --> Bridge[Go C binding]
    Docs --> Bridge
    Bridge --> Native[C17 engine]
    CLI[Local CLI and native applications] --> Native
    Native --> Trees[Active tree and optional frozen tree]
    Native --> WAL[Write-ahead log]
    Native --> Catalog[Manifest and pinned catalogs]
    Catalog --> Disk[SSTables or memory checkpoints]
```

Studio and the REST API share an origin in the packaged server. HTTP
authenticates the caller, checks the database grant, validates input and
holds a registry lease while native work runs. The registry maps names to
stable registration IDs and confines storage under a private data root.
Database lifecycle changes coordinate with outstanding leases.

Raw keys, document IDs, collection metadata, schemas, secondary indexes
and retry receipts are stored in disjoint binary namespaces. Collection
names resolve to stable IDs. Retiring a collection publishes a retirement
marker and schedules bounded cleanup. Recreating a name assigns a new ID,
so the previous collection's keys remain outside the new namespace.
[Registry catalog](adr/0013-registry-catalog.md) · [Namespace encoding](adr/0014-managed-key-namespaces.md)

The document layer handles JSON parsing, schema checks, JSON Pointer,
projection and query planning in Go. The native engine stores bytes.
Document mutation, relevant schema and collection expectations, index
entries and unique claims commit in one native conditional batch.
A conflict rejects the batch as a whole.
[Index publication and atomic maintenance](adr/0017-managed-index-publication.md)

## Open the tree from native code

The C SDK exposes opaque handles in [fastdb.h](../include/fastdb/fastdb.h).
`fastdb_open(NULL, &db)` creates a fresh memory-mode handle. Its ordered
memtable is a left-leaning red-black tree with unsigned bytewise key order.
Use `fastdb_options_create` and the [configuration API](CONFIGURATION.md)
to open persistent storage in a private directory. Each persistent open
takes a cooperating process's exclusive directory lock.

The shipped [C program](../examples/c/hello.c) opens the tree, writes a
three-byte key containing a NUL, reads its value and frees the buffer.
Build the example with the installed static or shared SDK. The
[Go binding guide](../bindings/go/README.md) covers the equivalent
ownership and cgo configuration. [Run the native and REST examples](../examples/README.md)

| Handle or result | Ownership rule |
| --- | --- |
| Options | The caller owns the options. Open copies their settings. |
| Key and value inputs | Supply a byte pointer and explicit length. Keys are nonempty. A value can have zero bytes. |
| Successful GET | The caller owns the returned copy and releases it with `fastdb_free`. |
| Iterator values | Borrow the immutable page's slices until the iterator closes. |
| Snapshots | Release after all reads of that snapshot have finished. They retain memory and can pin disk files. |
| Database handle | Stop new calls, finish active calls and release retained views before closing it. |

Revisions are positive and nonreused within one incarnation. A conditional
revision of zero means absence. A new volatile open receives a new
incarnation, which scopes revision-based editing. For native conditions,
pair the revision with the handle that produced it. For REST operations,
retain the scoped document ETag or the raw incarnation and registration
guards as appropriate.
[Concurrency, ownership and linearization](CONCURRENCY.md)

## Follow a write through the engine

1. Validate limits and acquire the serialized mutation path. Evaluate each
   batch precondition against the pre-batch read view.
2. Reserve revisions in input order, allocate staged nodes and build one
   complete persistent WAL frame when the mode uses a WAL. The staging
   step prepares the installation work before acknowledgment.
3. Append the frame and meet the configured durability requirement.
   Commit the staged tree updates and publish the revision under the
   database mutex. The batch becomes visible together.
4. In LSM, thresholds or a manual flush can move memory entries into
   an SSTable. With background flush configured, one frozen tree remains
   readable while the active tree accepts new writes. In persistent
   memory, the live tree stays in RAM and a checkpoint can cover old WAL
   frames.

| WAL mode | Acknowledgment rule |
| --- | --- |
| `sync` | Required sync completes before acknowledgment. |
| `group_commit` | Requests can share the required final sync and then receive their acknowledgments. Each batch retains its own atomic frame. |
| `async` | The full frame is appended before acknowledgment. A recent acknowledged write can be lost after a crash. |
| `interval` | Append precedes acknowledgment. A worker attempts periodic sync, with timing subject to scheduling and I/O stalls. |
| Memory mode | The live tree is the data store. Closing its handle discards the records. |

Persistent storage uses documented Linux local-filesystem assumptions.
An uncertain append, sync or manifest result can poison the handle.
Reopen and reconcile the actual state before repeating the write.
[Durability, WAL rotation and uncertain outcomes](DURABILITY.md)

## Follow a read and a query

A point read captures a coherent observation of the active and frozen
trees and one catalog generation. The newest visible revision wins.
If it is a tombstone or an expired PUT, earlier values stay masked.
Expiry uses a persisted absolute UTC deadline. A snapshot captures the
read time at which to interpret it. Point LSM reads can pin candidate
tables temporarily and read them outside the database mutex.

An SSTable point lookup narrows candidates by key range. The Bloom filter
can rule out a key, and a possible match goes through the block index
to the actual records. The optional LRU caches verified blocks by file ID
and offset. Data, indexes and filters are budgeted separately at the native
layer. An unusable filter can be bypassed under the documented validation
rules. Corrupt records surface through native error codes.
[Block cache](adr/0010-bounded-sstable-block-cache.md) · [On-disk formats and checksums](FILE_FORMAT.md)

HTTP queries spend one budget on admission and execution. Once admitted,
a query takes a native snapshot with a coherent revision and read time.
Default ID-order queries read bounded native pages. Custom-sort scans
charge candidate rows against a separate working-set limit. Index scans
traverse ordered index keys and confirm the current document and filter
in the same snapshot. A continuation binds its query, collection and
revision. It releases the native snapshot between HTTP requests and
must validate the binding again on each page.
[Snapshots and bounded pages](adr/0008-lsm-snapshots-and-bounded-pages.md) · [Query cursors](adr/0015-document-query-cursors.md) · [Index ordering](adr/0016-ordered-index-components.md)

## Follow flush, compaction and crash recovery

The manifest is the authoritative catalog. It records referenced WAL
generations, SSTables or checkpoint, revision coverage, and the durable
file ID allocator. Publish a completed output by syncing the file,
renaming it into place, syncing the containing directory and then
publishing the complete manifest edit. Release obsolete files only
after durable publication and after the corresponding readers release
their pins. A failed job keeps its authoritative inputs.

Compaction streams sorted input tables through bounded iterators and a
heap of current records. It preserves the latest visible state and keeps
deletion or expiration masks when an older value could otherwise become
visible. Leveled compaction allows overlap in L0 and maintains disjoint
ranges in deeper levels. Size-tiered compaction merges similarly sized
tables and can retain overlapping outputs. Both use the same publication
rules. Benchmark memory, descriptor use, disk headroom and write volume
when choosing a policy.

Recovery takes the exclusive directory lock, validates the manifest and
its referenced files, and replays required WAL frames in catalog order.
Only a recognized torn tail of the final active segment can be repaired
by truncation. Full invalid frames and missing referenced files are
reported as corruption. Failed publication can leave orphan outputs;
reclamation waits until recovery knows the authoritative catalog.
[Native architecture and compaction](ARCHITECTURE.md) · [Manifest protocol](adr/0002-atomic-manifest.md) · [Leveled compaction](adr/0004-serial-leveled-compaction.md) · [Size-tiered compaction](adr/0012-size-tiered-compaction.md)

## Read the source and verify behavior

| Area | Start here | Evidence or contract |
| --- | --- | --- |
| Native API, memtable, batch and snapshots | [`src/core`](../src/core) | [Architecture](ARCHITECTURE.md) and [concurrency](CONCURRENCY.md) |
| WAL, SSTables, checksums and manifest | [`src/storage`](../src/storage) | [File format](FILE_FORMAT.md) and [durability](DURABILITY.md) |
| Registry, collections and namespaces | [Registry](../server/registry), [collections](../server/collections), [namespace](../server/namespace) | [Registry catalog](adr/0013-registry-catalog.md) |
| Document logic and HTTP | [Documents](../server/documents), [HTTP API](../server/httpapi) | [Document reference](../server/documents/README.md), [OpenAPI](../server/httpapi/openapi.json) |
| Browser and deployment | [Studio](../studio), [Dockerfile](../Dockerfile) | [Deployment](DEPLOYMENT.md), [release workflow](RELEASE_WORKFLOW.md) |
| Evidence and residual risks | [Progress ledger](../PROGRESS.md) | [Engineering report](ENGINEERING_REPORT.md), [test and benchmark evidence](verification/NATIVE_CHECKPOINT.md) |

Run `make test` on Linux for native unit and integration tests, or
`docker build --target studio-browser -t fastdb-studio-test .` for the
Go, API and browser integration stack. Use
`node tests/compose_local_smoke.mjs fastdb-server:0.1.0` for local TLS,
authentication, query and reopen verification. The
[release workflow](RELEASE_WORKFLOW.md) describes sanitizers, long stress
and fuzzing, test environments, and artifact checks.

The engineering report records the checks that ran, including injected
filesystem faults, process crashes and virtual guest power cuts. The
target device and filesystem still need independent validation. Use the
[operator guide](OPERATIONS_GUIDE.md#back-up-and-prove-a-restore) to
rehearse recovery and the [benchmark guide](BENCHMARKS.md) to measure
the workload that will actually run there.
