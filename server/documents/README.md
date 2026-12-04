# FastDB document storage

The Go document store uses an open native FastDB database and its
collection catalog. Create a collection through `collections.Catalog`
before inserting documents. Hold the database lease throughout a
managed request.

`Insert` accepts a single JSON object. It accepts a supplied nonempty
UTF-8 `_id` or generates a 128-bit random ID encoded in lowercase hex.
Explicit IDs are limited to 256 bytes and must fit the native key
budget with the namespace header. The native batch checks that the
collection incarnation is live and the document ID is absent. Duplicate
IDs return `Conflict`.

Input and stored JSON each fit the smaller of 1 MiB and the native value
limit. Objects and arrays may nest up to 64 levels, counting the root
object. Duplicate names are rejected at every depth after escape
decoding. Strings must have valid UTF-8 and paired surrogate escapes.
Numbers retain their decimal lexemes, with at most 128 bytes in a
number token and exponent magnitude at most 10,000. The store re-encodes
the JSON object and preserves numeric precision.

`Get` returns caller-owned JSON, its ID and the native revision. The
top-level `_rev` field is reserved and the revision is returned as Go
metadata. Reads verify stored identity and recheck the collection
incarnation before returning.

`Replace` and `Delete` require a nonzero expected document revision.
A full replacement keeps the document ID and replaces the rest of the
object. A supplied `_id` must match the selected ID. The native batch
checks the collection incarnation and document revision together.
A stale or missing document returns `Conflict` without a mutation.
`Insert` and `Replace` return the exact committed revision from the
native batch, including under group durability.

## Schema dry runs

`CompileSchema` accepts a JSON Schema object or boolean up to 64 KiB.
The default and supported root draft is 2020-12. Local references and
embedded meta-schemas resolve without filesystem or network access.
Known `format` rules are asserted. Content keywords remain annotations.
The validator is pinned with module checksums. [Validator API](https://pkg.go.dev/github.com/santhosh-tekuri/jsonschema/v6@v6.0.3)

`Schema.Validate` checks a supplied JSON object using the same strict
parser and exact numeric tokens. A mismatch returns `Valid: false` and
up to 32 instance and keyword pointers, with a truncation flag. A parse
or resource error is returned separately. `Store.ValidateSchema` runs the
collection's active policy without writing a document.

## Collection schema policies

New collections start at schemaless version `0`. `GetSchema` returns the
active policy and `SchemaAt` reads an earlier version within the same
collection incarnation. Active and historical policies live in the native
schema namespace and follow the database's durability mode. Recreating
a collection starts a fresh version history.

`CheckCompatibility` reviews a proposed policy without writing. `SetSchema`
requires the expected active version and reviews the proposed policy against
a stable snapshot of existing documents. The report includes
the snapshot revision, checked and invalid counts, and up to 16 example
documents. The review is limited to 10,000 documents and 64 MiB of stored
JSON. Exceeding a review limit returns `LimitExceeded`. An incompatible
change requires `AllowIncompatible` and leaves existing document bytes intact.
The native batch publishes the active and historical records together only
if the collection incarnation and reviewed database revision still match.
A concurrent database mutation can cause `Conflict`. Retry by reviewing a
fresh view with the current active schema version.

Schemaless policies apply the standard document constraints. Strict policies
return a `SchemaViolationError` with bounded validation diagnostics when an
insert or replacement fails validation. Warn policies commit and return
`Warnings` and `WarningsTruncated` in the mutation result. Each write checks
the policy revision in its native batch, so a document validated under an
earlier policy cannot commit after a policy change. Reads and deletes remain
available for existing documents even when an override makes them invalid.

## Atomic JSON Patch

`Store.Patch` takes a document ID, a nonzero expected revision and a JSON
Patch array. It applies `add`, `remove`, `replace`, `move`, `copy` and
`test` in order. The document's current revision must match. The native
batch verifies that revision, the collection incarnation and the active
schema policy before committing the updated JSON. A failed operation
leaves the document and revision intact. Empty patches and patches
containing only tests return the read revision without writing.

Paths use JSON Pointer string syntax, with `~0` for a tilde and `~1` for
a slash. Array indices are zero-based without leading zeroes. Use `-`
to append at a destination with add semantics. Parent containers must
exist. `test` compares numbers by exact decimal value, arrays in order
and object members by name. A mismatch or missing test target returns
`Conflict`. [RFC 6901](https://www.rfc-editor.org/rfc/rfc6901)
[RFC 6902](https://www.rfc-editor.org/rfc/rfc6902)

Root replacements must produce a JSON object and preserve the selected
`_id`, which may be omitted from the replacement object. Use `Delete`
to remove the root. Changes to top-level `_id` or `_rev` are rejected.
Requests are capped at 128 operations and the document byte limit.
Every intermediate document must fit the byte and depth limits. The
active schema validates the final document and can reject it or return
warnings. A successful patch rewrites the serialized document once.

## Typed and conditional updates

`Store.Update` accepts a JSON object with `update` and an optional
`condition`. Both use JSON Pointer string paths.

```json
{
  "condition": {"/available_stock": {"$gte": 1}},
  "update": {"$inc": {"/available_stock": -1, "/reserved_stock": 1}}
}
```

All conditions must match the same pre-update document. `$eq`, `$ne` and
`$in` use the same exact equality as JSON Patch. Order comparisons
`$lt`, `$lte`, `$gt` and `$gte` compare numbers by decimal value and
strings by UTF-8 byte order. Order comparisons across types fail.
`$exists` takes a boolean and distinguishes a missing path from a
present null. Missing paths fail the other predicates. A false
condition returns `ErrConditionFailed`, which wraps `Conflict`.

| Operator | Behavior |
|---|---|
| `$set` | Assigns a value, including null. It creates a missing object member or replaces an existing array element. |
| `$unset` | Takes `true`. It removes an object member if present or sets an existing array element to null, preserving its index. |
| `$inc` | Adds a JSON number exactly. A missing object member starts with the increment. A present nonnumber, including null, is rejected. Results outside the supported decimal encoding return `LimitExceeded`. |
| `$push` | Appends one value, including an array as a single element. It creates an array for a missing object member. |
| `$pull` | Removes every exactly equal element, preserving the order of survivors. A missing object member is a no-op. |
| `$addToSet` | Appends one value when no element is exactly equal. It creates an array for a missing object member. |

`$push`, `$pull` and `$addToSet` require an array when the target
exists. Parent containers and referenced array indices must exist.
Use `$push` to grow an array. Edits to the root, `_id` or `_rev`
are rejected. Each target is distinct and cannot be an ancestor of
another target. Edits run in the lexical order of decoded path
segments. The request and resulting document obey the byte and depth
limits. A request can contain up to 128 edits and predicate terms
combined. Each `$in` list holds at most 128 values.

A nonzero expected revision permits one guarded commit attempt. Zero
opts into up to 32 attempts against the current document with that ID
in the same collection incarnation. If an ID is deleted and recreated
between attempts, this mode can target the new document. Supply a
nonzero revision when editing a particular version. A commit conflict
causes a retry with a fresh document and policy and a fresh evaluation
of the condition. A false condition, a validation error or an uncertain
commit outcome returns immediately. The final native batch checks the
document, collection and schema revisions together. An acknowledged
request writes the full updated document and advances its revision,
including when the operators leave the JSON unchanged.

## Atomic document batches

`Store.WriteBatch` applies inserts, full replacements, typed updates and
deletes in one collection. Each mutation supplies an explicit, distinct
document ID. Inserts require expected revision zero, which checks absence.
Other mutations require the current nonzero revision.
An insert or replacement body may omit `_id`. A supplied `_id` must
match the selected ID. Deletes take an empty body.

`MutationUpdate` takes the same JSON request as `Store.Update`. Its
predicates are evaluated against the document at the supplied revision.
The batch checks that exact revision at commit alongside all other
preconditions. Failed predicates wrap `Conflict` as `ErrConditionFailed`.
Any conflict aborts the entire batch. The caller can read fresh revisions
and decide whether to retry.

The batch checks all preconditions against the pre-commit state. It
also checks the collection incarnation and the active policy for any
insert, replacement or update. Strict validation and revision conflicts reject
the entire batch. Successful results follow input order and return
each committed revision and any warn-mode diagnostics. Deleted
documents have nil result JSON. An uncertain commit outcome is returned
to the caller for reconciliation.

A batch accepts up to 128 mutations and 1 MiB each of input and
serialized document bytes in aggregate. Individual document limits
and native batch operation, memory and WAL limits still apply.

## Bounded document queries

`Store.Query` takes a context, a collection name and a JSON request.
This checkpoint supports `filter` and `limit`.

```json
{
  "filter": {
    "/age": {"$gte": 18},
    "$or": [{"/address/city": {"$eq": "Pune"}}, {"/remote": {"$eq": true}}]
  },
  "limit": 20
}
```

Filter fields use JSON Pointer and share the predicate semantics of
typed updates. Ordinary fields and `$and` children must all match.
At least one `$or` child must match when that group is supplied.
Groups contain a nonempty array of filter objects. An omitted or
empty top-level filter matches all documents. A filter can contain up
to 128 filter objects and predicate terms combined, at up to eight
filter-object levels. Each `$in` list holds up to 128 values.

The scan reads one native snapshot scoped to the collection incarnation.
Results are full documents ordered by ID in UTF-8 byte order. The default
limit is 50 and the maximum is 100. `HasMore` means the scan found an
additional match in that snapshot. Query statistics report the
`collection_scan` plan, the snapshot revision, native pages read, live
documents examined and JSON bytes examined and returned. Lookahead
counts toward the work limits.

Requests fit within 64 KiB. A scan examines at most 4,096 live documents
or 16 MiB of their JSON and returns up to 4 MiB of JSON. The query uses
the earlier of the caller's deadline and a five-second timeout.
Cancellation is checked between native operations and rows. An in-flight
native call runs to completion. A canceled query or one that exceeds a
limit returns an error with no partial results.

Projection, custom sort, continuation cursors and a separate explain
entry point are pending in P5.8.
