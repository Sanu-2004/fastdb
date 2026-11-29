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

This checkpoint exposes default native options, binary CRUD, revisions,
flush and checkpoint. CAS, batches, TTL, snapshots, scans, full options and
statistics are pending in the bridge.
