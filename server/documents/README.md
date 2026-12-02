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
incarnation before returning. Replacement and deletion remain in P5.4.
