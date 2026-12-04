# 0017 — Managed index publication and maintenance

## Records and ordering

Keep the index catalog in the collection's index namespace. The logical
key begins with `i`, a format byte and a record kind. The catalog uses
kind `c` and stores the format version, ID high-water mark and published
definitions. Entry and unique-claim keys use kinds `e` and `u` followed
by the index ID as a big-endian 64-bit integer and a scalar tuple.
Entry keys add the document ID as the final ascending string component.
Both entry and claim values contain the raw document ID.

## Publication

Read one bounded snapshot and stage all index changes and the new catalog
in one native batch. The batch verifies the reviewed database revision.
In the same commit, rewrite the live collection record with the same ID
and a new native revision. All document mutations already guard the
collection record, so a writer staged against an earlier index catalog
cannot commit. A conflicting or oversized build exposes no partial index.
Rebuild publishes a fresh ID alongside removal of the earlier entries.
Drop atomically removes the definition and its live entries.

New index IDs advance past the guarded database snapshot revision as
well as the collection catalog's ID high-water mark. Publication
consumes native revisions, so a new collection or rebuilt index cannot
reuse an earlier published ID in the same database. Existing catalog
records and on-disk encodings stay valid. HTTP index IDs include the
database incarnation, which changes on volatile reopen and database
recreation.

All document, entry and claim mutations in a write share one WAL frame.
Check unique claims at the native commit point. A mixed batch resolves
each claim's departing and arriving owners before staging the changes
so valid swaps can commit together. Stage document mutations last to
preserve their exact per-document revision results.

## Reads and limits

An explicit hint selects the index when its field order matches the
requested sort. Scan the ordered entry keys and re-read the documents
from the same snapshot. Verify tuple equality before applying residual
predicates. The equality prefix optimization uses only flat conjunctive
terms on a leading field sequence.

Lifecycle writes use existing native batch and WAL budgets and cap work
per scanned scope. A large collection can exceed the current rebuild
budget. Limit refusal preserves the previous index. The supported
maintenance path uses one atomic native commit and no background job.
Native expiration can leave stale claims and entries. A claimant verifies
that the previous owner has expired or moved and guards that observation.
A bounded rebuild discards stale entries. Collection retirement cleans
the collection's entire index namespace.
