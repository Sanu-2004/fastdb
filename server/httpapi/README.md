# FastDB HTTP server

The Linux `fastdb-server` command opens a private FastDB registry and
serves local HTTP probes and versioned storage routes. Choose bootstrap
authentication or enable unauthenticated development with `-dev-local`.
The default listener is `127.0.0.1:8080`. `-listen` accepts a numeric
address and port, including port zero for an ephemeral port. Remote
listeners require TLS and authenticated access. The startup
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

### OpenAPI contract

`GET /api/v1/openapi.json` serves the bundled OpenAPI 3.1 JSON
document. `HEAD` returns its headers. Use a valid bearer key in
authenticated mode. The contract covers all registered operations,
including probes, metrics, authorization, storage, documents, schemas,
indexes and data transfers. The specification endpoint uses the same
host, authentication and request admission checks as the versioned API.

Open `/docs` in a browser to filter operations, inspect each contract,
edit path, query, and header parameters, upload binary values, and send
requests to the live API. Enter a valid bearer key to load the contract
on an authenticated server. The page keeps the key in memory and
sends it to the same origin. It previews up to 64 KiB of each response,
with a hexadecimal preview for binary values.

`GET /api/v1/system/info` reports the API version, the version returned
by the linked native engine, and supported storage modes. It requires
server administrator access and accepts `HEAD`.

[Executable C, Go, Python, Java and JavaScript examples](../../examples/README.md)

### Prometheus scrape

`GET /metrics` returns Prometheus text exposition version 0.0.4.
`HEAD` returns the same media type and status without a body. Use a
bootstrap administrator bearer key in authenticated deployments.
The explicit loopback development mode admits a local scrape.

Native series are labeled with a stable opaque `database_id`. The
registration cap bounds the number of IDs in a scrape. Open databases
expose revision, active and frozen memtable record count, charged
engine memory, referenced WAL, SSTable and checkpoint bytes, and
flush, checkpoint and compaction counters. `fastdb_storage_level_files`
and `fastdb_storage_level_bytes` report the catalog by LSM level. Cache
series report hits, misses, evictions, entries and charged bytes. Bloom
series report positive, negative, false-positive and corrupt observations.
The WAL reports appended frame bytes and sync calls, errors, timed calls
and cumulative measured seconds. Native WAL timing and per-lookup Bloom
observations depend on native operation instrumentation. A closed
registration exposes the open gauge at zero. Native counters start fresh
when the handle opens.
The memtable count reflects native records in memory. It can include
tombstones and excludes on-disk records.

Retained maintenance jobs are counted by their five possible states.
The scrape omits database names, job IDs, values and credentials.
It samples each native database under a lease and completes collection
before sending samples. Measurements can reflect different instants
during a concurrent workload.

The scrape exports measured byte counters and current storage gauges.
Amplification ratios, pending compaction bytes, open file descriptor counts,
stall duration and recovery timing remain outside this scrape.

`fastdb_http_requests_total` and `fastdb_http_request_duration_seconds`
measure completed handler attempts and server handler time, including
admission and authorization. The latency histogram uses seconds and
includes a `+Inf` bucket. These process-local series use only static route
templates, a fixed set of methods and status classes. Requests without a
dispatched route use `unmatched`.

The command emits structured JSON request logs with route template,
method, status, elapsed nanoseconds and an aborted flag. Request logs omit
peer addresses, raw paths and query strings, headers, keys and bodies.
HTTP transport errors log a fixed message with the details removed.

### Request rate

Set `-requests-per-second` to enable a server-wide token bucket for
`/api/v1/`. `-request-burst` controls its initial and maximum token count.
A zero burst uses the sustained rate. Each versioned request consumes
one token before authentication and route dispatch. An empty bucket
returns `429 rate_limited` with `Retry-After: 1`. That response means
the request never reached a handler or the storage engine. Health and
readiness stay outside the rate budget. The concurrent handler limit
applies independently.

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
| `studio_dir` | `FASTDB_STUDIO_DIR` | `-studio-dir` | Disabled |
| `listen` | `FASTDB_LISTEN` | `-listen` | `127.0.0.1:8080` |
| `dev_local` | `FASTDB_DEV_LOCAL` | `-dev-local` | `false` |
| `bootstrap_admin_key_sha256` | `FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256` | `-bootstrap-admin-key-sha256` | Unset |
| `tls_cert_file` | `FASTDB_TLS_CERT_FILE` | `-tls-cert-file` | Unset |
| `tls_key_file` | `FASTDB_TLS_KEY_FILE` | `-tls-key-file` | Unset |
| `max_requests` | `FASTDB_MAX_REQUESTS` | `-max-requests` | 32 |
| `max_request_bytes` | `FASTDB_MAX_REQUEST_BYTES` | `-max-request-bytes` | 2 MiB |
| `requests_per_second` | `FASTDB_REQUESTS_PER_SECOND` | `-requests-per-second` | 0 (disabled) |
| `request_burst` | `FASTDB_REQUEST_BURST` | `-request-burst` | Configured rate |
| `shutdown_timeout` | `FASTDB_SHUTDOWN_TIMEOUT` | `-shutdown-timeout` | `15s` |

The YAML file is one flat mapping up to 32 KiB. Unknown and duplicate keys,
aliases, invalid scalar types and additional documents are rejected.
The request limit ranges from 1 byte to 32 MiB, with zero selecting the
default. The shutdown timeout uses Go duration syntax and must be greater
than zero and at most five minutes. [Pinned YAML parser](https://pkg.go.dev/go.yaml.in/yaml/v4@v4.0.0)

When enabled, the sustained rate and burst each range from 1 to 10,000.
A nonzero burst requires a nonzero sustained rate.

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

## Bootstrap administrator access

Provision one 32-byte random key and keep its unpadded base64url form
for client requests. Configure only the lowercase hexadecimal SHA-256
digest of the original random bytes. For example, generate both values
locally with Python.

```sh
python3 - <<'PY'
import base64
import hashlib
import secrets
key = secrets.token_bytes(32)
print("Bearer key", base64.urlsafe_b64encode(key).decode().rstrip("="))
print("SHA-256 hex digest", hashlib.sha256(key).hexdigest())
PY
```

Set `FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256` to the digest, leave `dev_local`
false, and start the server with its private data root. Send the encoded
key in `Authorization: Bearer <key>` for every `/api/v1/` request.
Missing or invalid credentials receive `401 unauthorized` with a bearer
challenge. Startup requires exactly one access mode. Supplying both
a bootstrap digest and development bypass causes startup to fail.

Cleartext mode binds to numeric loopback and requires a loopback `Host`.
Configure both a PEM certificate chain and private key to use HTTPS.
TLS requires authenticated access and permits a non-loopback listener.
An `Origin` header must match the actual HTTP or HTTPS origin. The
health and readiness probes remain available without bearer credentials.
The bootstrap key grants server administrator access to all versioned
routes. Change the configured digest and restart to rotate it.
[Deployment and credential handling](../../docs/SECURITY.md)

## Named keys and database grants

The server administrator provisions service credentials and grants.
API keys without grants can authenticate but have an empty database
list. The database list and scoped operations follow current grants.

| Method and path | Contract |
|---|---|
| `POST /api/v1/auth/keys` | Issue a key from `{"name":"reader"}`. Returns `201` with `id`, `name`, `key` and a revocation Location. This is the only response containing the bearer secret. |
| `GET /api/v1/auth/keys` | List the active IDs and names. |
| `DELETE /api/v1/auth/keys/{keyID}` | Revoke that ID and atomically remove its database grants. Returns `204`. |
| `GET /api/v1/databases/{db}/permissions` | Read the database's `grants` map. |
| `PUT /api/v1/databases/{db}/permissions` | Replace the map with `{"grants":{"<key ID>":"read"}}`. An empty map clears all grants. |

Send `FastDB-Database-ID` to bind a permissions read or write to a
selected registration. On replacement, send the reviewed grants as
`expected_grants` to compare them under the same registry lock as
the replacement. A mismatch returns 409 and applies no changes.

Up to 128 keys may be active. A database accepts up to 32 grants.
Keys have an immutable ID. Reusing a revoked name creates a fresh ID
without inherited grants. Subsequent requests with a revoked credential
receive `401`. A valid key with insufficient permissions receives `403`.
Requests already admitted may finish after a revocation or grant change.

| Grant | Operations |
|---|---|
| `read` | Database, record, collection, schema and index reads, stats and storage, raw scan, query and explain POST, schema validation and compatibility |
| `write` | All read operations plus raw and document mutations, including CAS and atomic batches |
| `admin` | All write operations plus database open, close, config changes, flush and compaction, and collection, schema and index changes inside the granted database |
| Server administrator | All operations, including database registration and confirmed deletion, key issuance and revocation, and grant management |

## Versioned database routes

| Method and path | Result |
|---|---|
| `GET /api/v1/databases` | Name-sorted registrations in a `databases` array |
| `POST /api/v1/databases` | Create and open a database, with status `201` and a `Location` header |
| `GET /api/v1/databases/{db}` | Registration, native handle state, effective settings and the caller's management permission |
| `GET /api/v1/databases/{db}/stats` | Leased native revision, record count, and memory and iterator counters |
| `POST /api/v1/databases/{db}/open` | Open a registered database and return `204` |
| `POST /api/v1/databases/{db}/close` | Close its native handle and return `204` |

Create accepts `name`, `mode`, and optional `profile` and `settings`.
`cache` is the profile for `memory`. `memory_persistent` and `lsm`
support `balanced`, `read_optimized`, `write_optimized`, `durable`,
and `low_memory`. Omitting the profile uses native mode defaults.
Overrides apply after the profile and use decimal strings for byte and
operation limits. WAL durability applies to persistent modes. Block
cache and compaction settings apply to LSM. The OpenAPI schema lists the
supported fields. The native engine validates their combined limits
before registration. The server chooses the storage path under the
private registry root. Statistics encode counters
as decimal strings to preserve integer precision. The registration remains
available after close and server restart. Statistics on a closed handle
return `503 closed`. An active lease makes close return `503 busy`.

```sh
curl -X POST -H 'Content-Type: application/json' \
  --data '{"name":"example","mode":"lsm","profile":"balanced","settings":{"max_memory_bytes":"100663296"}}' \
  http://127.0.0.1:8080/api/v1/databases
curl http://127.0.0.1:8080/api/v1/databases/example/stats
curl -X POST http://127.0.0.1:8080/api/v1/databases/example/close
curl -X POST http://127.0.0.1:8080/api/v1/databases/example/open
```

### Database configuration and maintenance

The following paths are relative to `/api/v1/databases/{db}`.

| Method and path | Request and result |
|---|---|
| `PATCH` | Persist `{"operation_metrics":true}` or false on a closed database, then return its metadata |
| `DELETE` | Remove the registration and its owned data using `{"confirm_id":"<database ID>"}`, then return 204 |
| `GET /storage` | Return a bounded page of manifest-referenced WAL, SSTable and checkpoint files |
| `GET /storage/{file}?generation=...` | Read the exact SSTable key bounds and physical record and tombstone counts. Also supports `HEAD`. |
| `POST /flush` | Flush LSM data or checkpoint persistent memory. Returns `204` synchronously or `202` for a job. |
| `POST /compact` | Run native full LSM compaction. Returns `204` synchronously or `202` for a job. |
| `GET /checkpoints` | Report current native checkpoint file count and bytes for persistent memory. Also supports `HEAD`. |
| `POST /checkpoints` | Publish a persistent-memory checkpoint. Returns `204` synchronously or `202` for a job. |

Close a database before changing operation metrics, then reopen it to
use the new setting. `PATCH`, `POST /open`, and `POST /close` accept an
optional `FastDB-Database-ID` header to apply the action only to the
registration identified by metadata. An active lease makes delete
return `503 busy`. A registration ID from an earlier database returns
`409 conflict`. Unsupported modes return `422 unsupported`.

The storage catalog takes an optional limit from 1 to 256 (default
64). To continue, send the returned decimal-string generation and
next_offset as generation and offset. If the catalog changes,
restart at page one after 409 conflict. Pages contain file IDs,
kinds, byte counts, sequence boundaries, levels and an active-WAL
flag. WAL sequence begin is its preceding revision. The active
WAL's byte count and end sequence can advance within a catalog
generation. Memory mode returns an empty page with generation zero.
Use continuation parameters within the same database incarnation.

The page includes native memtable, WAL, compaction and level counters.
The measurements have their own generation because they are sampled
after copying the page. The latest compaction reports exact input
and output file IDs from the committed manifest edit, including
automatic compactions. It is per open handle and resets on reopen.
File details use the page generation and return 409 after a manifest
edit. Keys are unpadded base64url of the encoded engine keys, including
their namespace prefixes. Counts include physical versions and
tombstones, not just visible user records.

### Maintenance jobs

Send `Prefer: respond-async` on flush, compact, checkpoint, backup
or restore to queue a job. A
`202` response includes the ID, initial state, `Location` and
`Preference-Applied`. Requests without the preference perform maintenance
synchronously.

Send `FastDB-Database-ID` with a selected registration ID when
submitting flush, compact or checkpoint, including asynchronous
requests. A stale registration returns 409 before queue admission.
Queued backup also accepts this guard.

| Method and path | Contract |
|---|---|
| `GET /api/v1/jobs/{id}` | Read state, timestamps and the stable error code for a failed job. Also supports `HEAD`. |
| `DELETE /api/v1/jobs/{id}` | Cancel a queued job with `204`. Running and terminal jobs return `409`. |

A single worker runs up to 16 queued jobs in submission order. It
retains at most 128 records, with terminal records expiring after ten
minutes. Queue or history saturation returns `503 job_queue_full` with
a retry hint. Job state lasts until server restart. Read and cancel
require administrator access to the original database registration.
Restore jobs require server administrator access. Successful backup
and restore jobs return the resulting backup or database ID in `resource_id`.
Before dispatch, the worker rechecks the submitter's grant and acquires
a native lease against that registration ID. A job targeting a retired
registration fails with a conflict.

Shutdown cancels queued work and drains the active native operation.
Cancellation applies before dispatch. A dispatched native flush or
compaction completes normally. Repeating an asynchronous submission
after a missed response can enqueue another maintenance run. Poll the
returned job ID for its result. The native manifest governs recovery
of storage changes.

## Binary key-value routes

Paths in this table are relative to /api/v1/databases/{db}/kv.
Keys use canonical unpadded base64url of nonempty bytes. JSON values
use the same encoding and can be empty. Raw operations are scoped to
the raw namespace. Native key, value, batch and scan limits still apply.

| Method and path | Request and result |
|---|---|
| PUT /{key} | application/octet-stream value, then 204 with the committed revision as a quoted decimal ETag |
| GET /{key} | 200 with binary bytes and revision ETag, including zero-length values |
| HEAD /{key} | Same status, revision and length as GET with an empty response body |
| DELETE /{key} | Idempotent removal with 204 |
| POST /batch | Up to 1,024 atomic operations containing op and key. A put also requires value and can supply ttl_ms. An expect requires revision. A delete takes only its key. |
| POST /compare-and-swap | Atomically update key to value if expected_revision matches |
| POST /scan | Optional prefix or inclusive start and exclusive end, an exclusive after key, and a numeric limit from 1 to 256 (default 100) |

Mutating batch and CAS responses contain the final mutation revision
as a decimal string. Expected revision "0" tests absence. An
expect-only batch returns "0" after all conditions pass. Failed
conditions return 409 and apply zero mutations. TTL milliseconds
and revisions are canonical unsigned decimal strings. An absent
or deleted key returns 404 for GET and HEAD.

Raw GET and HEAD return `FastDB-Expires-At-Ms`, an absolute Unix
timestamp as a decimal string. Zero means the value has no expiry.
GET, HEAD and scan return `FastDB-Database-Incarnation`. When applying a
revision from a raw read, send this incarnation with the atomic batch
and send the stable registration ID as `FastDB-Database-ID`. An identity
mismatch returns 409. A memory database gets a fresh incarnation after
reopen even when native revision numbers repeat. Persistent reopen keeps
the incarnation. Native callers can obtain revision and expiration with
the same read using `fastdb_get_with_metadata`.

Scans return records with key, value and revision, more, and
next_after when further rows exist. Send that cursor with identical
bounds for the next page. Pages use independent coherent native reads
in unsigned byte order. Concurrent mutations can affect later pages.
Omit the prefix and bounds or use an empty prefix to scan the raw
namespace. Large pages can return 413 under the HTTP byte budget.
Reduce the limit to fetch smaller pages. The same configured HTTP
byte budget limits binary GET and HEAD values.

```sh
kv=http://127.0.0.1:8080/api/v1/databases/example/kv
printf '\000\377' | curl -X PUT -H 'Content-Type: application/octet-stream' \
  --data-binary @- "$kv/YQ"
curl "$kv/YQ" | od -An -tx1
curl -H 'Content-Type: application/json' --data '{"prefix":"","limit":10}' "$kv/scan"
```

### Raw JSON Lines export

`POST /api/v1/databases/{db}/export` requires a database administrator
or the bootstrap administrator. Send `application/json` and
`{"format":"raw_jsonl"}`. An optional `prefix` selects logical raw keys
by canonical unpadded base64url. The operation also accepts an explicit
request to export a memory database and writes no server-side export file.

The response streams `application/x-ndjson` in unsigned key order from
one native snapshot. The header identifies format `fastdb-raw-jsonl-v1`
and the capture revision. Each record supplies its own decimal-string
revision, base64url key and base64url value. An empty value is encoded as
the empty string. The stream contains visible raw records from the
capture only. Document data, schema, indexes, internal metadata, TTL
deadlines and older versions are outside this transfer format.

Accept the export after receiving an `end` frame and verifying its
`count` and lowercase hexadecimal `sha256` against the exact `record`
lines, including each line's final LF byte. A storage or limit error
after streaming begins returns an `error` frame with a stable `code`.
Transport failures and cancellation can leave the stream without a
terminal frame. Treat any stream without a verified `end` as incomplete.

The per-request limits are 4,096 records and 4 MiB of response bytes,
including framing. Native snapshot and scan budgets also apply. The
database lease and its single snapshot slot remain held until the
request finishes. Independent prefix exports capture independent
revisions.

### Streaming raw import

`POST /api/v1/databases/{db}/import` requires database administrator
access and `application/x-ndjson`. Send the complete output of a raw
export, including its header and completion frame. The receiver parses
one line at a time, validates canonical binary data, increasing key
order, row revisions, the record count and SHA-256, and requires EOF
immediately after the completion frame.

The receiver stages decoded rows in a bounded batch and applies them
atomically. Invalid, incomplete and over-limit streams apply zero
mutations. Existing raw keys in the stream are replaced and absent
ones are inserted. The server assigns new revisions and reports the
imported row count and final revision. An empty export imports zero
records and reports revision `"0"`. The applicable limits are 4,096
records, the smaller of 4 MiB or the configured request body limit,
and the target database's native limits. For larger transfers, split
the source by prefix and submit each stream independently.

### Durable backups and verified restore

| Method and path | Result |
|---|---|
| `POST /api/v1/databases/{db}/backups` | A durable backup of an open LSM or persistent-memory instance. Returns `201` with its ID, source ID, exact revision and bytes. |
| `GET /api/v1/databases/{db}/backups` | List backups associated with the current registration ID. Also supports `HEAD` and works while the source is closed. |
| `POST /api/v1/backups/{backup}/restore` | Restore the managed artifact into a new database named in `{"name":"restored"}`. Returns `201` with the new registration. An existing name returns `409`. |

The source's database administrators can create and list its backups.
Supply `FastDB-Database-ID` to guard backup creation or listing
against replacement of the source registration.
Restore requires server administrator access. Both POST operations
support `Prefer: respond-async`. The restore destination receives a new
registration ID and starts with no grants. It keeps the source's
native configuration, revisions, absolute TTLs, collections, schema
and indexes. The source registration can be closed or removed before
restore. Volatile databases support explicit raw export instead.

Artifacts are private directories named `backup-<id>` below the server
data root. Each holds `BACKUP.json`, the native manifest and the
authoritative file extents. The root retains up to 16 backups. Creation
permits at most 64 native files and 512 MiB of native data. One backup
or restore runs at a time per server. Offline retention and off-host
storage are operator-managed. Keep each published directory intact and
private when moving it between compatible installations.

Restore verifies file sizes and SHA-256, opens the staged copy with
native recovery to validate format and checksums, and verifies its
revision before publishing the destination. Filesystem durability
requires the assumptions in the native durability guide. See
[the backup publication decision](../../docs/adr/0019-physical-backup-publication.md).

## Collection catalog routes

Paths are relative to `/api/v1/databases/{db}` and require an open
database. Collection names use 1 to 63 lowercase letters, digits,
underscores or hyphens, beginning with a letter or digit. Responses
identify the collection by name, a 32-digit lowercase hexadecimal ID
within its database, and its native metadata revision as a decimal string.

| Method and path | Request and result |
|---|---|
| `POST /collections` | Create from `{"name":"orders"}`, returning 201, metadata and a Location header |
| `GET /collections` | List by name with optional `after` and `limit` from 1 to 256 (default 64). The response includes `collections`, `more` and `next_after` when more entries exist. |
| `GET /collections/{collection}` | Read current collection metadata. Both GET routes also support HEAD. |
| `DELETE /collections/{collection}` | Retire a collection with `{"confirm_id":"<collection ID>"}`, then return 204 |

Recreating a name allocates a new ID within the database incarnation.
Confirmation for the retired ID returns 409 against the new collection.
Drop commits the catalog removal and retirement marker atomically.
One server worker makes a bounded cleanup pass once a second. It leases
each open database for one step and resumes persisted retirements when
the database is opened after restart. Shutdown cancels and drains the
worker before closing the registry.

## Document routes

These paths are relative to `/api/v1/databases/{db}/collections/{collection}`.
Use the `Location` from insert to address a document. To construct the
path directly, encode the UTF-8 `_id` as canonical unpadded base64url.
IDs contain 1 to 256 UTF-8 bytes.

| Method and path | Request and result |
|---|---|
| `POST /documents` | Insert one JSON object. Supply an `_id` string or let FastDB generate it. Returns `201`, `Location`, and the new ETag. A duplicate ID returns `409`. |
| `GET /documents/{id}` | Return `200` and the current ETag, or `404` if absent. |
| `HEAD /documents/{id}` | Return the same status and ETag as GET with an empty body. |
| `PUT /documents/{id}` | Replace the complete document with one JSON object and its current ETag in `If-Match`. Returns `200` and the new ETag. An omitted `_id` keeps the original ID. |
| `PATCH /documents/{id}` | Apply JSON Patch or a typed conditional update with the current ETag in `If-Match`. Returns `200` and the resulting document and ETag. |
| `DELETE /documents/{id}` | Delete with the current ETag in `If-Match`, returning `204`. |

POST and PUT accept `application/json` with UTF-8. The document store
checks the object, nesting, number limits and unique fields. An input
`_rev` or a changed `_id` returns `400`. Successful insert, read and
replace responses contain a `document` object and a decimal-string
`revision`. Integers are emitted at their stored precision. Clients
that use binary floating-point JSON parsers need a lossless parser to
work with integers beyond their exact range.

Send one quoted strong ETag exactly as returned. A missing `If-Match`
returns `428 precondition_required`. Wildcards, weak tags, lists and
malformed tags return `400`. A revision or database incarnation
mismatch returns `412 precondition_failed`. GET the latest version to
resolve an edit conflict. Unique-index conflicts return `409`.
The revision check and the document and index mutations commit together.
Persistent reopen preserves a document's ETag. Opening a new volatile
handle creates a new ETag scope because native revisions can start over.

Strict schema violations return `422 schema_violation` with
`error.violations`. A successful write under a warn policy can include
`warnings`. Both report `instance_path` and `keyword_path` as JSON
Pointers. The response signals truncation when the validator's issue cap
is reached or a pointer exceeds the HTTP diagnostic limit of 512 bytes.

PATCH uses `application/json-patch+json` for a JSON Patch array and
`application/json` for a typed update object with `update` and optional
`condition`. A failed patch test returns `409 conflict`. A failed typed
predicate returns `409 condition_failed`. Both leave the document
unchanged. The store applies path, operation, schema and byte limits.
[Patch and operator semantics](../documents/README.md)

### Retry receipts for typed PATCH

Send an optional `Idempotency-Key` with a typed `application/json`
PATCH and its original `If-Match`. The key must contain 1 to 64 ASCII
letters, digits, dots, underscores or hyphens. A replay under the same
principal, collection incarnation, document ID, original ETag and exact
request body returns the original JSON and ETag, including after WAL
reopen. Reusing a live key for another request returns `409
idempotency_conflict`.

Success writes a receipt and document in one native batch. The receipt
expires in ten minutes. Per database, 256 fixed slots hold at most
64 KiB of receipt data each. A live slot collision returns `429
idempotency_capacity` before any mutation. An oversized receipt returns
`413` before committing. Other versioned routes and JSON Patch return `400
idempotency_unsupported` when sent this header.

A missed response without a receipt can leave the caller uncertain.
Use reads and the current revision to reconcile. Replaying an earlier
conditional edit still requires its original ETag. A successful receipt
lets the caller retrieve the original response during the receipt
lifetime. After a `commit_uncertain` result, the caller can reconcile
after reopen with the same receipt key and precondition.

## Document batches, schema, queries, and indexes

Paths are relative to `/api/v1/databases/{db}/collections/{collection}`.
These routes accept UTF-8 `application/json` when they take a body.

| Method and path | Contract |
|---|---|
| `POST /batch` | Apply up to 128 document mutations in one atomic native batch. Returns `200` with ordered `results`. |
| `GET /schema` | Read the active policy or a positive historical `?version=1`. New collections start schemaless at version `"0"`. |
| `PUT /schema` | Publish `mode` and `schema` with the decimal-string `expected_version`. Optional `expected_collection_id` and `expected_snapshot_revision` bind publication to a selected collection and reviewed revision. Use `allow_incompatible:true` for an explicit override. Returns the published policy and compatibility report. |
| `POST /schema/validate` | Dry-run a JSON document against the active policy. Returns `valid`, `violations` and a truncation flag when applicable. |
| `POST /schema/compatibility` | Review a proposed `mode` and `schema` against a bounded stable view. Returns counts, the snapshot revision and bounded examples. |
| `POST /query` | Run a bounded filter, projection, sort or index scan. Returns `documents`, `more` and execution `stats`. |
| `POST /query/explain` | Return strategy, effective ordering and limits for a query without executing its scan. |
| `GET /indexes` | List the published index definitions and IDs. |
| `POST /indexes` | Create an index from `name`, ordered `fields` and optional `unique`. Returns `201` and its Location. |
| `POST /indexes/{id}/rebuild` | Rebuild the current index by ID, returning `200` and the new ID and Location. |
| `DELETE /indexes/{id}` | Drop the current index by ID, returning `204`. |

Send `Prefer: respond-async` on index creation or rebuild to receive
`202` and track the operation at its `/api/v1/jobs/{id}` location.
The job carries its collection name and, on success, the scoped ID of
the published index. Supply the selected catalog ID as
`FastDB-Collection-ID` and the native incarnation from the index list
as `FastDB-Database-Incarnation` to guard admission. Execution checks the
stored database and collection identities and rechecks the caller's
administrative access. Index conflicts appear in the job's
`error_code`. The synchronous create and rebuild responses are
available through the same routes.

Batch requests contain an `operations` array. Each operation includes a
distinct JSON string `id` and an `op` of `insert`, `replace`, `update` or
`delete`. For insert and replace, `body` is the document. For update,
`body` follows the typed PATCH format. Replace, update and delete require
the quoted ETag string in `if_match`. Insert checks absence and takes
no `if_match`. Delete takes no `body`. Each result includes `id` and a
decimal-string `revision`. Nondeleted rows also include `document` and
`etag`. A failed condition or revision conflict rolls back the batch
and returns `409`. The store caps aggregate document bytes at 1 MiB.

Schema modes are `schemaless`, `strict` and `warn`. Omit `schema` in
schemaless mode and supply an object or boolean JSON Schema for strict
or warn. Compatibility refusals return `409 incompatible_schema` with
`error.compatibility`. An explicit override preserves existing documents.
The validator resolves local references and embedded meta-schemas.
Supply the catalog ID and the `snapshot_revision` returned by the
compatibility preview when publishing a reviewed change. Send the
`FastDB-Database-Incarnation` header from the schema read to guard
against a volatile database reopening. A replaced collection, an
updated schema, or a database write after the review
can cause `409 conflict`. Reload and review the current state before
reconfirming the change.

Document queries wait for the database's snapshot slot within the
same five-second budget used for execution. A deadline expires with
`504 deadline_exceeded`. Query shape, scan and native snapshot memory
limits can still return `413 limit_exceeded`.

Query responses include `next_cursor` when another match exists. Send
the same query with that token in its `cursor` field. Tokens expire after
five minutes and are bound to the server process, database incarnation,
collection, query and database revision. A database write can invalidate
a token with `409`, including writes made during retirement cleanup.
Restart pagination after server restart. Returned rows expose the
full document's revision and ETag even when projected.

Each index field specifies a JSON Pointer `field` and an `asc` or
`desc` direction. To select an index, pass its name in a query's
`index` field together with the matching sort order. Index rebuild
and drop are synchronous and use the store's bounded atomic lifecycle.
An old index ID returns `409` even if a new index uses the same name.
[Document store limits and query syntax](../documents/README.md)
