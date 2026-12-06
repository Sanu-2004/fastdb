# FastDB for Go

`DB.StorageCatalog(0, 0, limit)` copies up to 256 referenced WAL,
SSTable or checkpoint entries from the native manifest. Pass the
returned generation and next offset to continue. A changed manifest
returns Conflict. The active WAL can grow within the same generation.
Memory mode returns an empty catalog. The page contains values owned by
Go and can be used after closing the database.

`DB.StorageFileDetails(generation, id)` returns copied binary key
bounds and physical record and tombstone counts for one SSTable.
`DB.LastCompaction()` reports the exact inputs and outputs of the
latest compaction that published on the current handle. The report
starts empty after reopen. A failure during obsolete-file cleanup
can follow a successful publication.

`Batch.CommitWithRevision` returns the last mutation revision from the
committed batch. The engine captures it during that batch, including for
group durability. A check-only batch or any error returns revision zero.

`ScanStoredKeysPrefix` exposes the maintenance view used by collection
cleanup. Its bounded pages include expired PUT keys and omit values.
User-facing reads and scans continue to apply expiry.

Import `github.com/Sanu-2004/fastdb/bindings/go` as package `fastdb`. The
package uses cgo and the installed FastDB shared library. The tested
environment is Linux x86-64 with Go 1.27.4.

Build the native library and test from the repository root.

```sh
cmake -S . -B build -DCMAKE_BUILD_TYPE=Debug -DCMAKE_INSTALL_LIBDIR=lib
cmake --build build --parallel
cmake --install build --prefix "$PWD/build/install"
export CGO_ENABLED=1
export CGO_CFLAGS="-I$PWD/build/install/include"
export CGO_LDFLAGS="-L$PWD/build/install/lib"
export LD_LIBRARY_PATH="$PWD/build/install/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
go vet ./bindings/go
go test -count=1 -v ./bindings/go
go test -race -count=5 ./bindings/go
GOEXPERIMENT=cgocheck2 go test -count=1 ./bindings/go
```

The Docker test target uses a pinned Go image and runs the Go checks with
network access disabled after building and testing the native library.

```sh
docker build --target go-test -t fastdb-go-test .
```

`Open(Options{})` creates a fresh memory database. For `MemoryPersistent`
or `LSM`, supply an existing directory as `Options.Path`. Persistent modes
use the native default sync durability and hold the exclusive directory
lock until close. Use `Checkpoint` for persistent memory or `Flush` for LSM
to request the corresponding maintenance operation.

`Put` and `Delete` accept binary keys. `Put` copies the key and value
before returning. Avoid modifying input slices during a call. `Get`
copies the value into Go memory and returns its native revision. A
present empty value returns a non-nil empty slice. A missing key returns
`NotFound`, a nil slice and zero revision. Check errors with
`errors.Is(err, fastdb.NotFound)` or the corresponding native status.
`CommitUncertain` preserves the engine's uncertain commit status.

Methods can run concurrently. Call `Close` explicitly to release the
handle. It waits for active calls and prevents later calls from using the
freed handle. Copies of a `DB` share that close state. `Busy` leaves the
handle open for a later close attempt. Other native close results consume
the handle, including an error. Closing an already consumed handle
succeeds.

## Conditional writes

`CompareAndSwap(key, revision, value)` writes only if the current revision
matches. Pass `ExpectAbsent` for an insert that requires an absent key. A
live empty value has a revision and causes an absence check to return
`Conflict`. A stale revision remains stale after a key is deleted and
recreated.

`db.NewBatch()` creates a batch for that database. Stage writes with
`Put`, deletions with `Delete`, and revision or absence checks with
`Expect`. `Commit` evaluates every check against the pre-batch state.
When all checks pass, the native engine commits the mutations as one unit
and records them in one WAL frame in persistent modes. A conflict leaves
all keys and revisions unchanged. If `Commit` returns `CommitUncertain`,
resolve the outcome from recovered state before deciding whether to retry.

```go
func insertIndexed(db *fastdb.DB, key, indexKey, value []byte) error {
	batch, err := db.NewBatch()
	if err != nil {
		return err
	}
	defer batch.Close()
	if err := batch.Expect(key, fastdb.ExpectAbsent); err != nil {
		return err
	}
	if err := batch.Expect(indexKey, fastdb.ExpectAbsent); err != nil {
		return err
	}
	if err := batch.Put(key, value); err != nil {
		return err
	}
	if err := batch.Put(indexKey, key); err != nil {
		return err
	}
	return batch.Commit()
}
```

`Batch.ExpectDatabaseRevision` guards a review of the entire database with
its snapshot revision. Every mutation committed since that revision makes
the batch return `Conflict`. Revision zero is valid for a fresh database.
The expectation consumes a batch operation and records no mutation.

`Options.MaxBatchOperations` counts checks and mutations. `MaxBatchBytes`
includes native metadata and copied input bytes. Each zero setting selects
its native default, currently 10,000 operations and 32 MiB. A rejected
staging call keeps preceding operations intact. Check each staging error
before committing. Commit also keeps the staged operations intact, so
calling it again attempts them again.

Staging copies the inputs into native memory before returning. Batch
methods serialize on the shared batch, and copies share its close state.
`Batch.Close` releases native allocations and can be repeated. Closing
the database leaves staged allocations owned by the batch until the caller
closes it. After database close, batch commits return `Closed`.

## Expiration and read views

`DB.PutWithTTL` and `Batch.PutWithTTL` accept a `uint64` lifetime in
milliseconds. Zero stores a permanent value. The engine measures expiry
from commit staging and persists the deadline. `PurgeExpired` is bounded
by the supplied limit and supports the two memory modes. Its returned
count includes confirmed deletions if a later deletion fails.

`DB.Snapshot()` captures the revision and the expiry read time. At most
one snapshot may be open per database. `DB.SnapshotContext(ctx)` waits
for that slot, bounded by the caller's context. The native memory budget
applies at capture. `Get` returns a Go-owned copy
and the original record revision. Both a live database and a snapshot
provide `ScanRange` and `ScanPrefix`. Ranges use bytewise ordering, an
inclusive lower bound by default and an exclusive upper bound. Empty
bounds are open. An empty prefix matches all keys.

Each scan returns a bounded page. `Next` returns Go-owned keys and values
or `io.EOF` at the end of that page. `HasMore` describes the captured view.
Resume a range by using the last returned key as an exclusive lower
bound and keeping the original upper bound. To page past the first
prefix page, use that same lower bound and the first key after the prefix
as the exclusive upper bound. Find it by incrementing the rightmost
prefix byte below `0xff` and dropping all subsequent bytes. If no such
byte exists, leave the upper bound open. Use a snapshot across pages for
consistent results despite concurrent writes.

Close snapshots and scan pages explicitly. Closing a snapshot leaves its
captured pages usable. `DB.Close` returns `Busy` while a snapshot or page
is open. Copies of each wrapper share its close state. Go copies returned
to the caller are independent of the native memory charged for the page.
Calls run synchronously. A caller can stop issuing work on cancellation,
and a native call already in progress runs to its result.

## Configuration and statistics

Choose the native defaults, a `Profile`, or a complete `Config` per
database. `ResolveOptions` validates and returns normalized settings without
creating or opening a database. For a custom configuration, resolve a
mode or profile first, edit the returned value, then pass it as
`Options.Config` with the same mode and no profile. The engine validates
the entire configuration together. `DB.Config` returns the effective
settings without the data path. Changes apply on reopen.

`Stats`, `StorageStats`, `RequestStats`, and `BlockCacheStats` return
Go-owned snapshots of the corresponding native counters. Enable
`Config.OperationMetrics` for direct GET, PUT and DELETE timing. The
[native configuration guide](../../docs/CONFIGURATION.md) defines the
counter units and workspace charges.
