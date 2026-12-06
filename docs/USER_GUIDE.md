# Use FastDB from your first record onward

This guide covers FastDB 0.1.0. Start in Studio with three sample orders.
Continue with the HTTPS API to automate CRUD, read every page of a query,
and calculate grouped totals. Then use the [operator guide](OPERATIONS_GUIDE.md)
to configure, monitor and recover a deployment, or the
[engineering guide](ENGINEERING_GUIDE.md) to understand the internals.

## 1. Choose a database, collection or key space

| If you want to store | Use | Example |
| --- | --- | --- |
| Rows with named fields | A document collection, the closest equivalent to a table | A collection named `orders` containing JSON documents |
| Values looked up by an exact key or a key prefix | The raw key-value space of a database | Key `inventory:bolt` with a binary or UTF-8 value |
| A tree inside an application | Open the native C database in memory mode and use its binary key API | `fastdb_open(NULL, &db)` uses the built-in ordered tree |

A database registration selects the storage mode and owns its collections
and raw key space. FastDB creates and maintains the native tree when it
opens the database. A document has an immutable `_id`, plus a revision that
changes on writes. Fields may contain nested objects, arrays and scalars.
Start schemaless and add validation when you know the shape you want.

## 2. Start Studio and create your first collection

Run this from the repository, with Docker running.

```sh
docker compose -f compose.local.yaml up --build --wait
```

Open [Studio](https://127.0.0.1:8443/studio/). Follow the
[local Compose setup](../deploy/LOCAL_COMPOSE.md#open-studio-and-query-data)
to retrieve the generated administrator key and trust the local CA.
Enter the key in **Bearer key** and choose **Connect**.

1. In Studio, choose **New database**. Name it `guide-orders`, choose
   **LSM** with the **Balanced** profile, and create it. Use a fresh name
   if you already have a database with that name.
2. Open [the API explorer](https://127.0.0.1:8443/docs) in another tab, enter
   the same key and choose **Load API**. This is part of the same server.
3. Filter operations for **Create a collection** and select
   `POST /api/v1/databases/{db}/collections`. Set `db` to your database name
   and enter `{"name":"orders"}` as the JSON payload. Choose **Send request**.
   A successful response has status `201`.
4. In Studio, select your database, choose **Browse collections**, then
   choose **orders**. If the collection list is already open, hide and reopen
   it to reload the catalog.

Choose **New document**, paste one object per creation, and choose
**Create document**. These three rows are the input for the rest of the guide.

| ID | JSON body |
| --- | --- |
| `order-101` | `{"_id":"order-101","status":"open","total":48}` |
| `order-102` | `{"_id":"order-102","status":"shipped","total":30}` |
| `order-103` | `{"_id":"order-103","status":"open","total":65}` |

The document list shows IDs and revisions. Choose **Inspect document**
for the full object and **JSON source** for its stored representation.
To replace the object, choose **Replace document** under **Edit method**,
edit the JSON, and choose **Apply edit**. The **JSON Patch** and
**Typed operators** choices edit selected fields. To practice deletion,
create a fourth throwaway document, inspect it, then choose **Delete
document** and **Confirm delete**. Keep the three sample orders for queries.

## 3. Read all documents, then filter, sort and limit

From `orders`, open **Query workspace**. Enter `{"limit":2}` and choose
**Run query**. Expand each returned row to see the full JSON. Use **Next
page** to read the remaining document. An empty query `{}` also matches all
documents and uses the default page size. With no sort specified, results
are ordered by document ID in ascending UTF-8 byte order.

For open orders sorted by total from high to low, send this query.

```json
{
  "filter": {"/status": {"$eq": "open"}},
  "projection": ["/status", "/total"],
  "sort": [{"field": "/total", "direction": "desc"}],
  "limit": 2
}
```

| ID | Status | Total |
| --- | --- | ---: |
| `order-103` | open | 65 |
| `order-101` | open | 48 |

**Explain query** shows the plan and limits. **Run query** executes it and
shows the examined document count and snapshot revision. A result limit
controls the number of rows returned per page. An unindexed filter or
custom sort can still examine many documents to produce that page.

### Filter and projection recipes

Fields use [JSON Pointer](../server/documents/README.md#atomic-json-patch).
Use `/customer/city` for a nested value, `/items/0/sku` for the first
array element, and `~1` and `~0` in a path segment for literal `/` and `~`.

| Purpose | Example `filter` |
| --- | --- |
| Exact match | `{"/status":{"$eq":"open"}}` |
| Numeric range | `{"/total":{"$gte":40,"$lt":100}}` |
| Listed statuses | `{"/status":{"$in":["open","shipped"]}}` |
| Field is present | `{"/customer/email":{"$exists":true}}` |
| Field is missing | `{"/customer/email":{"$exists":false}}` |
| Present value is null | `{"/customer/email":{"$eq":null}}` |
| At least one branch matches | `{"$or":[{"/status":{"$eq":"open"}},{"/total":{"$gte":100}}]}` |

Ordinary fields and `$and` clauses must all match. `$or` takes a
nonempty array of filter objects and needs at least one match. `$ne`
compares inequality for a present path, and range comparisons require
numbers on both sides or strings on both sides. Use `$exists` to handle
missing fields explicitly.

Omit `projection` for the whole object. An empty projection returns just
`_id` inside the document, with revision metadata outside it. A list of
paths returns those fields and `_id`. Missing projected fields are omitted.
Sort by up to eight distinct scalar paths with `asc` or `desc`. Ascending
sort places missing, null, false, true, numbers then strings in that order.
Document ID breaks ties. See the
[query reference](../server/documents/README.md#bounded-document-queries)
for nested and array behavior and the full limits.

### Continue a query safely

The REST response has `documents` and `more`. When `more` is true, apply
`next_cursor` as `cursor` to the same request. Keep the rest of the query
unchanged. Cursors are opaque and expire after five minutes. A database
write, server restart or other scope change can invalidate a cursor. Restart
from page one after a stale continuation, and discard partial totals that
belonged to its old traversal. In Studio, choose **Restart query** or
**First page**. Collections larger than one bounded scan can require a
selective index or a purposeful subdivision into smaller queries.

## 4. Automate CRUD with the HTTPS API

The API explorer can run every request below after you choose the operation
and fill its inputs. For an executable tutorial, use Node.js 20 or newer.
Copy the JavaScript blocks from this section through the end of section 7
into one file named `fastdb-guide.mjs`, in order. They create a separate
practice database named `guide-api`. For a second run, set `FASTDB_GUIDE_DB`
to another unused name. Creation fails on an existing name before changing
its records.

From the repository, set the connection variables in PowerShell and keep
that shell open for `node fastdb-guide.mjs`. Adjust the URL if you changed
the Compose port.

```powershell
$env:FASTDB_URL = 'https://127.0.0.1:8443'
docker compose -f compose.local.yaml exec -T fastdb cat /run/fastdb/ca.pem |
    Set-Content -Encoding ascii fastdb-local-ca.pem
$env:FASTDB_CA_FILE = (Resolve-Path fastdb-local-ca.pem).Path
$env:FASTDB_BEARER = (docker compose -f compose.local.yaml run --rm --no-deps --entrypoint cat setup /var/lib/fastdb-local/credentials/current/admin.key).Trim()
```

For Bash, use command substitution and export the same variables.

```sh
export FASTDB_URL=https://127.0.0.1:8443
docker compose -f compose.local.yaml exec -T fastdb cat /run/fastdb/ca.pem > fastdb-local-ca.pem
export FASTDB_CA_FILE="$PWD/fastdb-local-ca.pem"
export FASTDB_BEARER="$(docker compose -f compose.local.yaml run --rm --no-deps --entrypoint cat setup /var/lib/fastdb-local/credentials/current/admin.key)"
```

The helper verifies HTTPS with the exported CA, sends the bearer only
to the configured origin, and reports an unexpected HTTP status together
with its error code. The examples use small integer totals. For production
documents with large or high-precision numeric literals, use a lossless
JSON parser or a deliberate application encoding.

```javascript
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { request } from "node:https";

const origin = new URL(process.env.FASTDB_URL ?? "https://127.0.0.1:8443");
const bearer = process.env.FASTDB_BEARER;
const caFile = process.env.FASTDB_CA_FILE;
const name = process.env.FASTDB_GUIDE_DB ?? "guide-api";
assert.ok(bearer && caFile, "Set FASTDB_BEARER and FASTDB_CA_FILE first.");
assert.equal(origin.protocol, "https:");
assert.match(name, /^[a-z0-9][a-z0-9_-]{0,62}$/);
const ca = readFileSync(caFile);

async function api(method, path, { body, headers = {}, want = 200 } = {}) {
  const url = new URL(path, origin);
  assert.equal(url.origin, origin.origin, "Keep authenticated calls on the configured origin.");
  const payload = body === undefined ? undefined
    : Buffer.isBuffer(body) ? body : Buffer.from(JSON.stringify(body));
  const result = await new Promise((resolve, reject) => {
    const req = request(url, {
      method, ca, timeout: 10_000,
      headers: {
        ...(payload && {
          "Content-Type": "application/json",
          "Content-Length": payload.length,
        }),
        ...headers,
        Authorization: "Bearer " + bearer,
      },
    }, (res) => {
      const parts = [];
      res.on("data", (part) => parts.push(part));
      res.on("error", reject);
      res.on("end", () => {
        try {
          const bytes = Buffer.concat(parts);
          const json = bytes.length && res.headers["content-type"]?.includes("application/json");
          resolve({ status: res.statusCode, headers: res.headers, bytes,
            data: json ? JSON.parse(bytes.toString("utf8")) : undefined });
        } catch (error) {
          reject(error);
        }
      });
    });
    req.on("error", reject);
    req.on("timeout", () => req.destroy(new Error("FastDB request timed out.")));
    req.end(payload);
  });
  assert.equal(result.status, want, method + " " + path + " " + (result.data?.error?.code ?? ""));
  return result;
}

const db = "/api/v1/databases/" + name;
const orders = db + "/collections/orders";
const docs = orders + "/documents";
const createdDB = await api("POST", "/api/v1/databases", {
  body: { name, mode: "lsm", profile: "balanced" }, want: 201,
});
await api("POST", db + "/collections", { body: { name: "orders" }, want: 201 });
for (const document of [
  { _id: "order-101", status: "open", total: 48 },
  { _id: "order-102", status: "shipped", total: 30 },
  { _id: "order-103", status: "open", total: 65 },
]) {
  await api("POST", docs, { body: document, want: 201 });
}
```

Document insert returns `201` and a `Location` you can use in later calls.
The location embeds the canonical unpadded base64url of the UTF-8 document
ID. GET returns the full object and a strong `ETag`. Pass that exact ETag,
including quotes, as `If-Match` on replacement, PATCH and deletion.
PUT replaces the full object. PATCH edits it atomically. On `412`, reload and
reconcile the change before retrying. A missing precondition returns `428`.

```javascript
const inserted = await api("POST", docs, {
  body: { _id: "practice-delete", status: "open", total: 10 }, want: 201,
});
const practice = inserted.headers.location;
const current = await api("GET", practice);
assert.equal(current.data.document.total, 10);

const replacement = await api("PUT", practice, {
  headers: { "If-Match": current.headers.etag },
  body: { status: "open", total: 12 },
});
const patched = await api("PATCH", practice, {
  headers: { "If-Match": replacement.headers.etag, "Content-Type": "application/json-patch+json" },
  body: [{ op: "replace", path: "/total", value: 13 }],
});
assert.equal(patched.data.document.total, 13);

const updated = await api("PATCH", practice, {
  headers: { "If-Match": patched.headers.etag },
  body: { condition: { "/status": { "$eq": "open" } }, update: { "$inc": { "/total": 2 } } },
});
assert.equal(updated.data.document.total, 15);
await api("DELETE", practice, { headers: { "If-Match": current.headers.etag }, want: 412 });
await api("DELETE", practice, { headers: { "If-Match": updated.headers.etag }, want: 204 });
await api("GET", practice, { want: 404 });
```

A typed update can combine `$set`, `$unset`, `$inc`, `$push`, `$pull` and
`$addToSet` at different paths. Its condition is evaluated against the
current revision before the write. Use `POST /batch` on a collection
when several distinct documents must change together. Each existing
document operation carries its own ETag. The server validates every
precondition and commits the batch atomically.
[Operator and batch reference](../server/documents/README.md#typed-and-conditional-updates)

## 5. Read every matching page and aggregate in your application

For `COUNT`, `SUM`, `AVG`, `MIN`, `MAX` or a status histogram, run a bounded
query and reduce all its pages in the client. A single page's length measures
only that page. FastDB's query statistics measure work done by the engine.
Run review or reporting jobs against a quiet dataset when concurrent writes
would repeatedly invalidate cursors. Use an intentionally scoped query or
section the input when it exceeds a query budget. Independently run
sections each capture their own revision.

The generator below follows every continuation, checks the page revision
and detects repeated cursors. The first pass reads every order in ID order.
The second groups orders by status and uses integer arithmetic for the
count, sum, minimum and maximum. It renders the exact average as a
fraction. Divide according to your application's rounding rules when
displaying currency.

```javascript
async function* queryRows(shape) {
  let cursor;
  let revision;
  const seen = new Set();
  do {
    const { data: page } = await api("POST", orders + "/query", {
      body: { ...shape, ...(cursor ? { cursor } : {}) },
    });
    revision ??= page.stats.snapshot_revision;
    assert.equal(page.stats.snapshot_revision, revision);
    yield* page.documents;
    if (!page.more) return;
    cursor = page.next_cursor;
    assert.ok(cursor && !seen.has(cursor), "Expected a new continuation.");
    seen.add(cursor);
  } while (cursor);
}

const ids = [];
for await (const row of queryRows({ limit: 2 })) ids.push(row.id);
assert.deepEqual(ids, ["order-101", "order-102", "order-103"]);

const openOrders = [];
for await (const row of queryRows({
  filter: { "/status": { "$eq": "open" } },
  projection: ["/status", "/total"],
  sort: [{ field: "/total", direction: "desc" }],
  limit: 1,
})) {
  openOrders.push([row.id, row.document.total]);
}
assert.deepEqual(openOrders, [["order-103", 65], ["order-101", 48]]);

const byStatus = new Map();
for await (const { document } of queryRows({ projection: ["/status", "/total"], limit: 2 })) {
  assert.equal(typeof document.status, "string");
  assert.ok(Number.isSafeInteger(document.total), "Use lossless parsing for larger amounts.");
  const total = BigInt(document.total);
  const group = byStatus.get(document.status) ?? { count: 0n, sum: 0n, min: total, max: total };
  group.count += 1n;
  group.sum += total;
  if (total < group.min) group.min = total;
  if (total > group.max) group.max = total;
  byStatus.set(document.status, group);
}
const summary = [...byStatus].map(([status, group]) => ({
  status, count: group.count.toString(), sum: group.sum.toString(),
  average: group.sum.toString() + "/" + group.count.toString(),
  min: group.min.toString(), max: group.max.toString(),
}));
assert.deepEqual(summary, [
  { status: "open", count: "2", sum: "113", average: "113/2", min: "48", max: "65" },
  { status: "shipped", count: "1", sum: "30", average: "30/1", min: "30", max: "30" },
]);
console.table(summary);
```

To count distinct values, add the desired scalar to a `Set` for each row.
To aggregate only open orders, add `filter: {"/status":{"$eq":"open"}}` to
the query shape. Keep a bound on the number of groups your application
will hold if group values come from unbounded input.
For a frequently read total, consider storing a summary document. When
the summary and source record share a collection, update both with a
revision-guarded document batch to keep them in sync.

## 6. Choose an index and verify the plan

One compound index can store order by status and then descending total.
Create it through **Manage indexes** in Studio or `POST /indexes`. A
query explicitly supplies the index name and the same field order and
directions. The leading equality on status lets the engine seek to the
matching prefix. An index has maintenance and write costs. Compare its
plan and examined rows with the scan plan for the real workload.

```javascript
const fields = [
  { field: "/status", direction: "asc" },
  { field: "/total", direction: "desc" },
];
await api("POST", orders + "/indexes", {
  body: { name: "by-status-total", fields }, want: 201,
});
const indexed = {
  index: "by-status-total", sort: fields,
  filter: { "/status": { "$eq": "open" } }, projection: ["/status", "/total"], limit: 2,
};
const { data: explanation } = await api("POST", orders + "/query/explain", { body: indexed });
assert.equal(explanation.strategy, "index_scan");
const selected = [];
for await (const row of queryRows(indexed)) selected.push([row.id, row.document.total]);
assert.deepEqual(selected, [["order-103", 65], ["order-101", 48]]);
console.table(selected.map(([id, total]) => ({ id, total })));
```

Use uniqueness only where the field values genuinely identify a record.
Missing and null are separate index values and both take part in unique
constraints. Check existing data before building a unique index. Index
create and rebuild can be submitted as jobs, and the server reports
publication failures without exposing a partly built index.
[Index behavior and bounds](../server/documents/README.md#secondary-indexes)

## 7. Use the raw key-value space

In Studio, choose **Browse keys**, then **New key** to create a raw entry.
Keys and values are bytes. Use hex `61` for the UTF-8 key `a`, or use a
more descriptive key such as `orders:counter`. Choose **Inspect value**
to see the complete value and its revision, then edit it or remove it.
Studio guards raw edits and deletes against the displayed revision.
An empty value is valid and distinct from a missing key.

The REST API encodes key URL segments and scan key/value fields as
unpadded base64url. PUT and GET use raw bytes. A basic PUT is an upsert.
Use compare-and-swap for an update that depends on what you read. Pass the
registration ID and read incarnation when reusing a revision on a write.
Revision `"0"` in a condition means the key must be absent.

```javascript
const kv = db + "/kv";
const encoded = (text) => Buffer.from(text, "utf8").toString("base64url");
const key = encoded("orders:counter");
await api("PUT", kv + "/" + key, {
  body: Buffer.from("3"), headers: { "Content-Type": "application/octet-stream" }, want: 204,
});
const raw = await api("GET", kv + "/" + key);
assert.equal(raw.bytes.toString(), "3");
await api("POST", kv + "/compare-and-swap", {
  body: { key, value: encoded("4"), expected_revision: JSON.parse(raw.headers.etag) },
  headers: {
    "FastDB-Database-ID": createdDB.data.id,
    "FastDB-Database-Incarnation": raw.headers["fastdb-database-incarnation"],
  },
});
const { data: page } = await api("POST", kv + "/scan", {
  body: { prefix: encoded("orders:"), limit: 10 },
});
assert.deepEqual(page.records.map(({ key, value }) => [
  Buffer.from(key, "base64url").toString(), Buffer.from(value, "base64url").toString(),
]), [["orders:counter", "4"]]);
await api("DELETE", kv + "/" + key, { want: 204 });
await api("GET", kv + "/" + key, { want: 404 });
console.log("Completed the FastDB guide in " + name);
```

A raw scan with `{"limit":100}` lists raw records in unsigned byte order.
Continue with `next_after` as the exclusive `after` key while keeping the
same prefix or range. Each raw scan page captures a fresh read. An
inclusive `start` and exclusive `end` can express a range. For atomic
checks, multiple writes or raw TTLs, use the
[raw batch and CAS reference](../server/httpapi/README.md#binary-key-value-routes).

The walkthrough leaves the practice database open so you can inspect
it in Studio.

### Try the ordered tree directly from the CLI

On Linux, build the CLI with `make build` at the repository root.
The CLI with no storage arguments opens a fresh in-memory tree.
This input creates two records, reads `a`, scans the tree, replaces
`a`, deletes `b`, then scans again.

```sh
printf 'put 61 6f6e65\nput 62 74776f\nget 61\nscan\nput 61 6e6577\ndelete 62\nscan\n' | ./build/fastdb-cli
```

The hex keys `61` and `62` are `a` and `b`. The final scan contains
`a` with the bytes `6e6577`, which decode to `new`. For durable CLI
storage, select `--lsm` or `--memory-persistent` with a dedicated
directory. Server-owned databases are accessed through the API.
[CLI quickstart](../README.md#cli-quickstart)

For application credentials, schema changes, maintenance, backups and
common errors, continue with the [operator guide](OPERATIONS_GUIDE.md).
