# Operate and tune FastDB

Use this after the [first-record guide](USER_GUIDE.md). The examples
apply to FastDB 0.1.0. The [engineering guide](ENGINEERING_GUIDE.md)
explains the storage and concurrency guarantees behind them.

## Select a mode and a starting profile

| Storage mode | Where records live | What survives close or restart | Good starting point |
| --- | --- | --- | --- |
| `memory` | RAM | Server registration can remain. The next open starts with empty data and a fresh incarnation. | Scratch data and explicitly disposable caches |
| `memory_persistent` | RAM, with WAL and checkpoints on disk | Committed persistent data under the selected durability policy | A working dataset that fits in RAM and needs persistence |
| `lsm` | Active and frozen memory trees, WAL, and sorted disk tables | Committed persistent data under the selected durability policy | Persistent datasets that can exceed the engine memory cap |

Choose `cache` for memory mode, or start with `balanced` for persistent
modes. The `read_optimized` profile gives LSM a block cache and larger
Bloom filters. `write_optimized` uses durable group commit and enables
background flush for LSM. `durable` uses synchronous WAL and sets disk
headroom. `low_memory` lowers several resource caps together, so check
key, value, scan and fan-in limits against your workload.
[Exact profile settings](CONFIGURATION.md#storage-profiles)

## Configure at the right layer

### Server settings

A running server reads startup settings in precedence order from defaults,
YAML, environment, then explicit CLI flags. Server settings take effect on
restart. In managed Compose, set `FASTDB_SECRETS_DIR` and supply your TLS
chain, key, and administrator digest via the
[deployment guide](DEPLOYMENT.md). Keep the data path private. Use a
scoped credential for client traffic and the bootstrap administrator for
provisioning. For a local machine, the
[workstation Compose file](../deploy/LOCAL_COMPOSE.md) generates private
credentials and publishes HTTPS on loopback.

The server controls listener and TLS settings, body size, simultaneous
requests, rate limits and graceful shutdown. For example,
`FASTDB_MAX_REQUEST_BYTES=4194304` sets the request body cap to 4 MiB.
Each request still has the relevant route, query and database limits.
Raise `stop_grace_period` if you increase `shutdown_timeout` so Compose
gives shutdown time to finish.
[Server configuration keys, environment variables and defaults](../server/httpapi/README.md#configuration)

### Database settings

At database creation, choose a profile and add only the overrides
appropriate for the mode. Studio exposes these under **New database**.
The API accepts the following example body on `POST /api/v1/databases`.

```json
{
  "name": "orders-prod",
  "mode": "lsm",
  "profile": "balanced",
  "settings": {"max_memory_bytes": "100663296"}
}
```

Use decimal strings for byte and operation settings in the create request.
Other types, such as booleans, follow the OpenAPI schema. Inspect effective
settings by choosing the registration in Studio or using
`GET /api/v1/databases/{db}`. Studio can change operation metrics on an
existing closed registration. For native applications, configure other
open-time options before `fastdb_open`, and check committed file requirements
before reopening under a smaller budget. A storage mode change for
existing data is an explicit migration.
[Native options and mode applicability](CONFIGURATION.md) · [REST maintenance and configuration](../server/httpapi/README.md#database-configuration-and-maintenance)

### Collection settings and validation

Collections start schemaless at version `"0"`. Use **View schema** to
inspect it and **Validate sample** to test a sample document. Use
**Edit schema** to draft a policy and **Check compatibility** to review
existing data. `strict` rejects invalid writes, `warn` returns diagnostics
with accepted writes, and `schemaless` applies the base JSON document
rules. Schema policies and histories are per collection.

Review compatibility again if the editor reports a changed schema version,
collection identity, or database snapshot. An incompatible override
publishes the policy for future writes and leaves old records unchanged.
Plan any necessary data rewrite as a separate migration.
[Schema versions and validation](../server/documents/README.md#collection-schema-policies)

The following JavaScript is optional. Append it and the backup example
below to the [executable user tutorial](USER_GUIDE.md#4-automate-crud-with-the-https-api)
and run on a fresh practice database name. This publishes a strict policy
only after the compatibility check passes.

```javascript
const schemaPath = orders + "/schema";
const active = await api("GET", schemaPath);
const collection = await api("GET", orders);
const proposed = {
  mode: "strict",
  schema: {
    type: "object",
    required: ["_id", "status", "total"],
    properties: {
      _id: { type: "string" },
      status: { enum: ["open", "shipped"] },
      total: { type: "integer", minimum: 0 },
    },
  },
};
const { data: review } = await api("POST", schemaPath + "/compatibility", { body: proposed });
assert.equal(review.invalid, 0);
const { data: published } = await api("PUT", schemaPath, {
  headers: { "FastDB-Database-Incarnation": active.headers["fastdb-database-incarnation"] },
  body: {
    ...proposed,
    expected_version: active.data.version,
    expected_collection_id: collection.data.id,
    expected_snapshot_revision: review.snapshot_revision,
  },
});
assert.equal(published.mode, "strict");
await api("POST", docs, { body: { _id: "bad-order", status: "open", total: -1 }, want: 422 });
```

## Create credentials with the minimum useful scope

Keep the bootstrap bearer in a private store. Its server configuration
contains the SHA-256 digest of the original 32 random bytes. API requests
use the unpadded base64url bearer, so keep that value separate from the
digest. For an application, create a named key with `POST /api/v1/auth/keys`
and save the returned secret when you receive it. Use **Edit permissions**
in Studio or the permissions endpoint to add the grant on each database.

| Grant | Use |
| --- | --- |
| `read` | List visible databases, read documents and values, scan, query and explain |
| `write` | Read and mutate raw records and documents |
| `admin` | Manage the granted database lifecycle, collection catalog, schema, indexes and maintenance |
| Server administrator | Register and delete databases, manage keys and grants, and restore into a new registration |

The permissions update replaces the grant map. Read the current map and
send it as `expected_grants` along with the intended replacement to detect
concurrent changes. To rotate a named key, issue and grant the replacement,
switch callers, then revoke the old ID. New requests using the revoked key
fail authentication. Requests already admitted can finish.
[Grant routes and access boundaries](../server/httpapi/README.md#named-keys-and-database-grants)

## Keep storage healthy

- **Open and close.** Persistent database registrations survive a server
  restart. Open one from the Studio dashboard or call `POST /open` on
  the registration before operating on its records. Close a registration
  before changing operation metrics. A busy response can mean a request
  or maintenance lease is still active.
- **Flush and checkpoint.** Use **Flush** on LSM to publish memtable data
  as SSTables. Use **Checkpoint** on persistent memory to publish a compact
  version of its live state and allow older WAL segments to retire.
- **Compact.** Use **Compact** for an explicit LSM job. Monitor the files,
  write amplification and tail latency when doing so. A successful sync
  WAL commit already establishes the configured durability before flush.
- **Track jobs.** In Studio, read the job ID and state. In API clients,
  send `Prefer: respond-async` on supported operations and poll the
  returned `Location`. Treat `202` as admission and use the terminal
  job state to decide whether the operation succeeded.
- **Monitor.** `/health` and `/ready` are server probes. Use `/metrics`
  with the configured administrator credential. Inspect native stats
  and **Browse storage files** for charged memtable bytes, WAL activity,
  cache and Bloom behavior, manifest generations and compaction outputs.
  An LSM memtable record count is a physical in-memory counter. Query
  visible documents for an application-facing count.

[Job and metric contracts](../server/httpapi/README.md#maintenance-jobs) · [Studio storage views](../studio/README.md#inspect-storage-files)

### Use expiration and retry receipts deliberately

For a raw record with a temporary lifetime, choose a TTL in Studio's
key editor or include `ttl_ms` on a raw batch put. It is a decimal
string in milliseconds. Use `FastDB-Expires-At-Ms` on a raw read to
inspect the stored absolute deadline. An expired newer value masks
older versions. Managed JSON documents follow their document lifecycle,
so implement document retention through an application cleanup job if
you need it.

For a typed PATCH that might lose its response, generate one
`Idempotency-Key` for the intended edit. Keep the original body and
`If-Match`, and retry the identical request with the same key when
reconciling. Successful receipts expire after ten minutes and are
bounded per database. Treat a different logical edit as a new request
with its own precondition and key.
[Typed PATCH retry receipts](../server/httpapi/README.md#retry-receipts-for-typed-patch)

### Tune from observations

Use **Explain query** and execution stats to compare candidate scans.
Project fields you need and use a suitable explicit index for selective
paths that repeat. Each index adds atomic maintenance work to writes.
Smaller pages can address a response byte limit. Selective filters or
indexes address excess work, and a scan or sort may still hit its own
budget at a small result limit.

Track engine-accounted bytes separately from process RSS and OS page
cache. Measure throughput, P99, worst operation, WAL sync, compaction
output, and reopen time together. Use the intended filesystem, value sizes,
read/write mix and durability policy for decisions. The FIFO foreground
queue reduces overtaking by other LSM point operations. Maintenance and
filesystem latency can still delay operations.
[Benchmarks and reproducible workloads](BENCHMARKS.md) · [Recorded tail-latency tradeoffs](verification/NATIVE_CHECKPOINT.md#back-to-back-sync-lsm-comparison-v178)

## Back up and prove a restore

For persistent modes, choose **Create backup** while the source is open.
Restore to a new name through **Browse backups** or the restore route.
Record the source revision and inspect the restored documents, schemas,
indexes and raw values. Exercise a continued write, restart, reopen and
read it back before depending on the procedure. A restore receives a
fresh registration ID and its own grants.

```javascript
const { data: backup } = await api("POST", db + "/backups", {
  headers: { "FastDB-Database-ID": createdDB.data.id }, want: 201,
});
const restoredName = name.slice(0, 55) + "-restore";
const { data: restored } = await api("POST", "/api/v1/backups/" + backup.id + "/restore", {
  body: { name: restoredName }, want: 201,
});
assert.notEqual(restored.id, createdDB.data.id);
const restoredOrders = "/api/v1/databases/" + restoredName + "/collections/orders";
const { data: restoredPage } = await api("POST", restoredOrders + "/query", { body: indexed });
assert.deepEqual(restoredPage.documents.map(row => row.id), ["order-103", "order-101"]);
console.log("Verified the indexed query on " + restoredName);
```

Keep published backup directories intact and protected when copying them
to independent storage. The server verifies their manifest, sizes,
checksums and native reopen during restore. Use raw JSON Lines export
and import for logical binary key transfer. That format carries current
raw keys and values, with new revisions assigned on import. Use physical
backup when you need persistent collections, schema, indexes, and TTL
deadlines preserved. Verify the terminal count and checksum before
accepting an exported stream.
[Backup and restore API](../server/httpapi/README.md#durable-backups-and-verified-restore) · [Raw export and import contracts](../server/httpapi/README.md#raw-json-lines-export) · [Recovery drill](DEPLOYMENT.md#verify-recovery-in-an-isolated-deployment)

## Diagnose common responses

| What you see | What to check or do |
| --- | --- |
| Browser TLS warning | Trust the correct local CA or provision the intended TLS chain. Match the certificate identity to the URL. |
| `401 unauthorized` | Check the bearer value and environment. A digest cannot act as a bearer key. |
| `403 forbidden` | Review the database grant and same-origin request settings. |
| `404` | Check the database or collection name and the encoded document ID or raw key. An expired raw value also reads as missing. |
| `409` | Inspect the error code. A stale cursor needs a fresh traversal. A failed batch condition needs rereads of relevant records. An index or schema conflict needs review. |
| `412` or `428` on a document edit | Re-read the document and send its exact current ETag in `If-Match`. Review your draft before overwriting newer data. |
| `413 limit_exceeded` | Check request and response bytes, scan or sort work, native memory, and batch limits. Reduce the applicable work or adjust a supported budget. |
| `422 schema_violation` | Inspect the JSON Pointer diagnostics and repair the affected fields. |
| `429 rate_limited` | Respect `Retry-After` and reduce request rate. For idempotency capacity, see the typed PATCH receipt rules. |
| `503 closed` or `503 busy` | Open the registration or wait for its in-flight work to drain. Check the error code before retrying. |
| `503 commit_uncertain` | Close and reopen the persistent handle, then reconcile the current record, revision or receipt before retrying a write. |
| `504 deadline_exceeded` on a query | Reduce query concurrency or cost. HTTP queries share one per-database snapshot slot and a five-second admission and execution budget. |

For a Compose service that fails readiness, inspect
`docker compose -f compose.local.yaml ps` and
`docker compose -f compose.local.yaml logs --tail 60 fastdb`.
Keep the same project name and volumes when reopening your data. Preserve
the data and credential volumes during troubleshooting.

Continue to [FastDB engineering](ENGINEERING_GUIDE.md) for the write path,
recovery protocol and storage format.
