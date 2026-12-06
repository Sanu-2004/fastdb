# FastDB Studio

Studio is a React and TypeScript browser client for FastDB. The initial
workspace shows actual server readiness and the database registrations
visible to the current API credential.

## Run locally

Start `fastdb-server` on `127.0.0.1:8080`, then run these commands from
`studio` with Node.js 24 or later.

```sh
npm ci
npm test
npm run dev
```

Open the loopback URL printed by Vite. The development proxy forwards
API, readiness and documentation requests to FastDB. Set
`FASTDB_DEV_BACKEND` before starting Vite to use another server origin.
Enter a bearer key with database access in authenticated mode. Explicit
loopback development mode accepts an empty key. Connect and disconnect
update the current browser session. Reloading clears the bearer key.
Only the appearance preference is saved.

## Database dashboard

Select a database in the registry to see its native revision, memtable
record count, charged engine memory, open iterators and iterator memory.
Use **Refresh stats** after a write or a lifecycle change. The record
counter tracks entries in active and frozen memtables, including
tombstones. The memory counter includes reserved engine workspace.
The dashboard reports when a registration is closed and can refresh
again after it reopens.

![Studio showing two database registrations and live storage counters](../docs/images/studio-overview.png)

## Create and manage databases

A server administrator can choose **New database**, select a storage
mode and native profile, and review creation settings. Leave an
override blank to use the profile value. The wizard shows the applicable
WAL, cache, and compaction controls and accepts byte and batch limits.
The server validates the resulting configuration before registering
the database.

Select a registration to see its native handle state and effective
settings. Database administrators can confirm opening or closing it
and edit operation metrics while the handle is closed. Closing a
memory database discards its records. Server administrators can
permanently delete a database by typing its name. Studio sends the
stable registration ID with these mutations to prevent an old selection
from modifying a replacement database with the same name.

## Browse raw keys

Select a database and choose **Browse keys** to scan with the current
credential. Search by UTF-8 text or hexadecimal byte pairs and choose
a page size of 10, 20, or 50. The table shows up to 24 bytes of each
key and value as hex, along with the record's exact revision. An empty
value has its own label. **Next page** resumes after the last key the
server returned. Each page is a fresh read, so concurrent writes can
change subsequent pages.

Choose **Inspect value** to load the complete value, revision and
expiration. Hex, base64url and decimal bytes represent arbitrary data.
UTF-8 and JSON views require lossless UTF-8. The JSON view preserves
the source, including whitespace and large integer literals. Switching
views without editing preserves the original bytes.

An account with database write access can create a key from hex, edit
a value, or confirm deletion. Creation requires that the key be absent.
Replacement and deletion check the displayed revision and the database
incarnation in the same batch as the mutation. A conflict leaves the
draft available and requires reloading the value before retrying.
Set a TTL in milliseconds or choose no expiry. Replacing a value
that has an expiry requires choosing the replacement's expiration.
Large writes still use the server's conditional batch size limit.

## Browse collections and documents

Choose **Browse collections** for the selected database, then pick a
collection to list document IDs and revisions. Studio reads at most
25 rows per page and sends the opaque continuation supplied by the
server. The document list requests an ID-only projection. If the
server rejects a stale cursor, use **First page** to restart.

**Inspect document** loads the full document and its revision. Expand
objects and arrays in the tree or open **JSON source** to see the full
object, including exact integer literals. The tree shows up to 50
members per expanded branch. Writers can create a document, replace
its JSON, apply JSON Patch, submit typed operators, or confirm deletion.

Use **Edit field** on a tree member to stage a replacement at its
JSON Pointer. JSON Patch also supports adding and removing array
members. Typed operators take an `update` object and an optional
`condition`. For example, `{"update":{"$inc":{"/quantity":1}}}`
increments an existing quantity.

Edits and deletes use the scoped ETag from the last document read.
If another request changes the document, the editor keeps the draft
and disables writes until you reload. Schema errors and warnings show
the document and schema paths reported by FastDB.

![Studio inspecting a synthetic order with its current revision and JSON value](../docs/images/studio-document.png)

## Inspect a collection schema

From a collection, choose **View schema** to read the active policy,
its version, and its JSON source. Paste a sample and choose
**Validate sample** to dry-run the active policy on the server. The
report shows the failing document and schema paths.

Enter a positive **Schema version** to inspect a stored policy.
Database administrators can use **Edit schema** to choose a mode and
edit the proposed JSON Schema. **Check compatibility** reviews a stable
database snapshot and shows counts and example violations. Publishing
uses the active schema version, collection ID, and reviewed revision.
If any guard fails, reload the active schema and check compatibility
again. Reselect the collection if it was recreated.

For an incompatible proposal, review the report and select **Confirm
incompatible change** before publishing. This publishes the new policy
for future writes. Use a separate document migration to repair
existing records.

## Run and explain collection queries

Choose **Query workspace** inside a collection and enter a structured
JSON query. **Run query** shows the returned documents, their revisions,
and FastDB's execution statistics. **Explain query** shows the planned
strategy, ordering and limits. The workspace preserves exact numeric
literals in the query and returned JSON.
Use **Next page** to continue with FastDB's cursor or **First page** to
read from a fresh snapshot. A changed database can invalidate a cursor.
Use **Restart query** when Studio reports a stale continuation.

```json
{
  "filter": {"/quantity": {"$gte": 2}},
  "projection": ["/quantity"],
  "sort": [{"field": "/quantity", "direction": "desc"}],
  "limit": 25
}
```

## Manage collection indexes

Choose **Manage indexes** to inspect published field order and uniqueness.
Database administrators can create compound indexes with up to four JSON
Pointer fields, rebuild an existing index, and confirm a drop.

Creation and rebuild return a server job ID. Studio polls the job at
bounded intervals, shows its current status or error code, and refreshes
the catalog after success. A uniqueness conflict appears as a failed job.
Queued work can be canceled. Use **Track job ID** when reopening the
view. FastDB retains completed status for ten minutes in the running
server process.

## Inspect storage files

Select a persistent database and choose **Browse storage files**. The
catalog shows the current manifest generation and up to 25 referenced
files, including WAL segments, SSTables and checkpoints. Each row shows
the file ID, size and sequence bounds. SSTables also show their level.
The active WAL is labeled and its size and end sequence can advance
within the same generation.

Use **Next page** to continue with the same manifest generation. After
a catalog change, **Refresh catalog** starts a fresh traversal.

Select an SSTable ID to read its exact binary key bounds as base64url,
physical record count, and tombstone count. The storage view shows
actual native memtable and WAL measurements, SSTable totals by level,
and input/output IDs from the latest published compaction. Enable
**Live updates** for up to 15 refreshes at two-second intervals.
Memory databases label disk storage as disabled and offer **Read
memory stats** to show the active memtable.

## Run storage maintenance

Database administrators can confirm **Flush** or **Compact** on
an open LSM database, or **Checkpoint** on an open persistent-memory
database. The Maintenance panel shows the real job ID, current
state, and error code if the operation fails. Automatic job refresh
is bounded. If it pauses, choose **Refresh job** to continue tracking.

For a persistent database, **Browse backups** lists managed backups.
Choose **Create backup** while the database is open. A server
administrator can select a backup and confirm a **Restore** into a
new database name. The job reports the server's actual result, and
the registry adds a verified restored registration when it succeeds.

On an open database, administrators can explicitly **Export raw data**
or **Import raw data**. Export reads a bounded snapshot incrementally,
shows bytes received, and checks the completion frame and SHA-256
before download. Use Studio over HTTPS or loopback for checksum
verification. Import sends the selected file directly to the server.
FastDB validates the entire file before applying one atomic batch.
An import can replace matching raw keys with new revisions and no
expiration. The raw format contains no documents, schemas, indexes,
or TTL deadlines. Transfers cap each stream at 4 MiB or 4,096 records.
The server's configured body and native limits also apply to imports.

Use **Edit permissions** as a server administrator to review existing
named keys and grant read, write, admin, or no access for the selected
database. Confirm the changes before saving. If the reviewed grants
changed in the meantime, reload them and confirm the new draft.

## Serve the production bundle

Build Studio, then point the Linux server at the resulting directory.
The server loads the bundle at startup, so restart it after replacing
the build. The API keeps the server's normal authentication rules.

```sh
# From studio/
npm ci
npm run build
fastdb-server -data-root /path/to/private/data \
  -studio-dir "$PWD/dist"
```

Supply your normal server auth configuration. Open `/studio/` on the
server's origin. `-studio-dir` can also be set as `FASTDB_STUDIO_DIR` or
`studio_dir` in YAML. By default the server does not mount Studio.
Use a trusted build directory separate from database data. The server
accepts `index.html` and top-level JavaScript and CSS in `assets/`.
It limits the asset directory to 256 entries and loads at most 32 MiB
across the bundle. The index can be up to 1 MiB and each asset up to
8 MiB. Startup rejects an invalid bundle before opening the listener.

## Browser tests

Run the reproducible Chromium suite with the pinned Docker test stage.
It builds Studio, starts disposable authenticated FastDB instances and
visits the bundle served by FastDB itself.

```sh
# From the repository root
docker build --target studio-browser -t fastdb-studio-browser .
```

For a local run on Linux, put the compiled `fastdb-server` on `PATH`
or set `FASTDB_SERVER` to its executable. Install Chromium using
`npx playwright install chromium` once or set `FASTDB_CHROMIUM` to an
installed Chromium executable. Run `npm run build` and
`npm run test:browser` from `studio/`.

Run `npm run test:browser -- restart-lifecycle` to exercise graceful
shutdown and startup against the same disposable data directory. The
test reopens all three storage modes, verifies their expected data
retention and persisted access grants, and confirms deletion in Studio.

To regenerate the screenshots from the production bundle, build Studio
and run the capture script from the repository root with the same
`FASTDB_SERVER` and `FASTDB_CHROMIUM` settings as the browser suite.
The script starts a disposable server and seeds synthetic data. It
writes `studio-overview.png` and `studio-document.png` to the named
output directory.

```sh
npm --prefix studio run build
node studio/tests/capture-docs.mjs docs/images
```
