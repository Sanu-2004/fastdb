# ADR 0018 — Atomic retry receipts for typed document updates

Store the receipt in the document update's conditional native batch.
It uses a reserved System namespace prefix and a fixed slot selected
by the digest of the HTTP principal and caller's idempotency key.
The fingerprint includes the collection incarnation, document ID,
expected revision and exact request body digest. Both the document
and slot checks run under the native writer serialization.

Stage the receipt immediately before the document mutation and after
index changes. Its sequence plus one is the committed document revision.
Persist the original JSON and schema warnings so replay returns the
same result after another mutation changes the document. The WAL
publish and recover path treats the receipt and update as one batch.
If commit competition occurs, read the receipt to resolve another
request's completed attempt.

Allow 256 distinct receipt slots per database with a 64 KiB size
limit and a native ten-minute TTL. Refuse live slot collisions. This
keeps metadata bounded and preserves previously issued receipts for
their eligible lifetime. A replay uses the original If-Match and
checks the current collection identity. Receipts follow the database
durability mode and expire with its existing TTL semantics.
