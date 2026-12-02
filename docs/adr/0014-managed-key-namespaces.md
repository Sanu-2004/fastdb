# ADR 0014 — Managed key namespaces

Managed server features share the native binary key space. Each stored
key starts with a format version byte and a namespace tag. Collection
namespaces append a fixed 16-byte collection ID before the logical key.
Version 1 uses these tags.

| Tag | Scope | Header bytes |
| --- | --- | --- |
| 1 | Raw user keys | 2 |
| 2 | Collection documents | 18 |
| 3 | Collection schema metadata | 18 |
| 4 | Collection index records | 18 |
| 5 | Database-wide system records | 2 |

The logical key is a nonempty binary suffix. The codec preserves byte
ordering and prefixes within each scope. It checks the complete encoded
length against the configured native key limit before allocating.
Decoding verifies the entire header and copies the suffix. An empty
logical scan prefix expands to the scope header.

An incoming raw key always receives the raw header, even if its bytes
happen to be another record's complete encoded key. Collection scopes
use the stored ID, so a recreated name receives a new scope while old
records await cleanup.

## Collection catalog and cleanup

The managed system namespace stores collection names, an ID allocator,
and retirement markers. Logical keys begin with `c` and a one-byte
record type. Type 1 appends the name and stores the collection ID as its
value. Type 2 appends the retired ID and has an empty value. Type 3
stores an eight-byte big-endian high-water mark. Collection IDs are
eight zero bytes followed by the incremented high-water mark. The
catalog requires eviction to be disabled so metadata remains available.
In memory mode the catalog has the same lifetime as the native handle.

Creation atomically checks name absence and updates the allocator and
name entry. Drop atomically deletes the name and adds a retirement
marker. It requires the current collection ID. Managed document,
schema and index writes add a live-incarnation revision condition to
their native batches. Thus stale work cannot create more records under
a retired ID. The counter survives cleanup and name reuse.

One cleanup step selects one retired ID and deletes at most the
requested record count from one of its document, schema or index
scopes. The administrative key-only scan includes expired PUTs and
omits values. Cleanup reduces batch size when native page or transaction
budgets require it. The configured budgets must admit one encoded key
in a scan and one deletion with the retirement marker in a batch.
Each successful page changes the marker revision in the same commit,
which prevents two workers from committing the same page. When the
scopes are empty, cleanup removes the marker conditionally.
Restart resumes from the stored markers. The caller can run a
cancelable worker that schedules one step per tick. Scans retain the
native cursor traversal cost through tombstones, and physical
reclamation follows the native compaction policy.

The scoped raw API encodes point operations, batch keys and scan bounds
and decodes returned user keys. Prefix cursors use logical keys. Native
callers continue to control their own binary key layout. Request-layer
authorization governs access to the raw, document and administrative
APIs when they are exposed by the server.
