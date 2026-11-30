# FastDB for Go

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

TTL, snapshots, scans, full options and statistics remain pending in the
bridge.
