# FastDB examples

The C example uses the installed native SDK. The other examples use the
versioned REST API and their language's standard library. Each REST
example writes a fresh raw key, reads the value back as bytes and verifies
the round trip. The example keys remain in the selected database.

## Run against a server

Choose an open disposable database or a dedicated example database.
Set `FASTDB_URL` to the server's HTTPS origin or loopback HTTP origin
and `FASTDB_DATABASE` to its registration name. In authenticated mode,
set `FASTDB_TOKEN` to a bearer key with write access to that database.
Enter the key through your environment's usual secret handling.

Run from the repository root.

```sh
go run ./examples/go
python3 examples/python/raw_kv.py
java examples/java/RawKV.java
node examples/js/raw-kv.mjs
```

The integrated build uses the pinned repository Go toolchain, Python
3.11, Java 17 and Node.js 18 from the Debian Bookworm image. The
examples also run with compatible newer toolchains.

## Run with the native C SDK

With FastDB installed in your CMake search path, configure and build
the standalone project.

```sh
cmake -S examples/c -B build/examples-c
cmake --build build/examples-c
build/examples-c/fastdb-example-static
build/examples-c/fastdb-example-shared
```

Set `CMAKE_PREFIX_PATH` to the SDK location when using a custom
installation prefix. The examples open an in-memory database, use a
binary key and call `fastdb_free` on the value returned by `fastdb_get`.

## Reproduce the integrated runs

```sh
docker build --target api-examples -t fastdb-api-examples .
docker build --target docs-browser -t fastdb-docs-browser .
```

The examples stage starts a disposable authenticated server, provisions
a database-scoped write key and verifies all four REST writes by scanning
the real database. It also links and runs both C SDK targets. The
browser stage launches Chromium in the isolated test container and
exercises the documentation against a second disposable FastDB instance.
