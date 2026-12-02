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
use the stored ID, so a recreated name can receive a new scope while
old records await cleanup. The collection catalog will assign IDs in
a later P5.3 slice.

The codec applies to server-managed keys. Native callers continue to
control their own binary key layout. Collection lifecycle operations and
request routing through the scoped codec remain part of P5.3.
