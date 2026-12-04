# FastDB HTTP development server

The Linux `fastdb-server` command opens a private FastDB registry and
serves local HTTP probes. Enable it explicitly with `-dev-local`. The
default listener is `127.0.0.1:8080`. `-listen` accepts a numeric loopback
address and port, including port zero for an ephemeral port. The startup
log reports the actual address. `-data-root` takes an existing directory
owned by the process user with mode `0700`.

The Docker Go test stage builds the command against the installed C
engine. Run the server entirely inside a development container with
the following commands.

```sh
docker build --target go-test -t fastdb-local-http .
docker run --rm -it --network none fastdb-local-http sh -ec '
  data=$(mktemp -d)
  exec fastdb-server -dev-local -data-root "$data"
'
```

From the same network namespace, `GET /health` reports liveness and
`GET /ready` reports readiness. Both accept `HEAD`. The probes accept
empty bodies and no query parameters. Application-level errors carry
an `error` object with a stable `code` and a short `message`. Example
codes include `invalid_request`, `method_not_allowed`, `server_busy`
and `not_ready`. Responses use `application/json`, `Cache-Control:
no-store` and `X-Content-Type-Options: nosniff`.

`-max-requests` limits concurrent handlers. The default is 32 and the
supported range is 1 through 256. At capacity a request receives
`503` with `Retry-After: 1`. The server configures HTTP header, read,
write and idle timeouts. The command handles SIGINT and SIGTERM by
stopping admission and waiting up to 15 seconds for HTTP requests to
drain. Registry ownership is released after draining. Native close and
its final durability work run synchronously. The embedded Go server
can retry `Shutdown` after a timed-out drain.

## Configuration

Settings resolve in this order, with later sources taking precedence.
Defaults are applied first, then YAML, environment variables, and
explicit command-line flags. Use `-config` or `FASTDB_CONFIG` to select
the YAML file. A flag can explicitly override an earlier true boolean
with false. Relative paths are relative to the process working directory.
Server settings take effect on restart.

| YAML key | Environment variable | CLI flag | Default |
|---|---|---|---|
| `data_root` | `FASTDB_DATA_ROOT` | `-data-root` | Required |
| `listen` | `FASTDB_LISTEN` | `-listen` | `127.0.0.1:8080` |
| `dev_local` | `FASTDB_DEV_LOCAL` | `-dev-local` | `false` |
| `max_requests` | `FASTDB_MAX_REQUESTS` | `-max-requests` | 32 |
| `max_request_bytes` | `FASTDB_MAX_REQUEST_BYTES` | `-max-request-bytes` | 2 MiB |
| `shutdown_timeout` | `FASTDB_SHUTDOWN_TIMEOUT` | `-shutdown-timeout` | `15s` |

The YAML file is one flat mapping up to 32 KiB. Unknown and duplicate keys,
aliases, invalid scalar types and additional documents are rejected.
The request limit ranges from 1 byte to 32 MiB, with zero selecting the
default. The shutdown timeout uses Go duration syntax and must be greater
than zero and at most five minutes. [Pinned YAML parser](https://pkg.go.dev/go.yaml.in/yaml/v4@v4.0.0)

```yaml
data_root: ./fastdb-data
listen: "127.0.0.1:8080"
dev_local: true
max_requests: 32
max_request_bytes: 2097152
shutdown_timeout: 15s
```

The JSON request decoder accepts one UTF-8 object with known,
case-sensitive fields and rejects duplicate keys, invalid Unicode,
trailing data and oversized bodies. The native request helper validates
the database name and holds a registry lease for the synchronous native
callback. It checks cancellation before calling native code. Once a
native operation begins, its outcome can outlive the HTTP request.

Native errors use a common JSON envelope. Unknown resources return
`404`, conflicts `409`, request limits `413`, and unavailable handles `503`.
Storage errors omit native details from responses. An uncertain commit
returns `503 commit_uncertain` with no retry hint so clients can check the
outcome before issuing another mutation.

## Versioned database routes

Development API requests require a loopback `Host`. If an `Origin`
header is present, it must match the HTTP origin of the request.

| Method and path | Result |
|---|---|
| `GET /api/v1/databases` | Name-sorted registrations in a `databases` array |
| `POST /api/v1/databases` | Create and open a database, with status `201` and a `Location` header |
| `GET /api/v1/databases/{db}` | Registration ID, name, mode and durable lifecycle state |
| `GET /api/v1/databases/{db}/stats` | Leased native revision, record count, and memory and iterator counters |
| `POST /api/v1/databases/{db}/open` | Open a registered database and return `204` |
| `POST /api/v1/databases/{db}/close` | Close its native handle and return `204` |

Create accepts a JSON object containing `name` and `mode`. Supported
modes are `memory`, `memory_persistent` and `lsm`. The server chooses the
storage path under the private registry root. Statistics encode counters
as decimal strings to preserve integer precision. The registration remains
available after close and server restart. Statistics on a closed handle
return `503 closed`. An active lease makes close return `503 busy`.

```sh
curl -X POST -H 'Content-Type: application/json' \
  --data '{"name":"example","mode":"lsm"}' \
  http://127.0.0.1:8080/api/v1/databases
curl http://127.0.0.1:8080/api/v1/databases/example/stats
curl -X POST http://127.0.0.1:8080/api/v1/databases/example/close
curl -X POST http://127.0.0.1:8080/api/v1/databases/example/open
```
