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

The initial routes expose process status only. Versioned data routes,
production authentication and the YAML/environment configuration
layer are part of the remaining P6 work.
