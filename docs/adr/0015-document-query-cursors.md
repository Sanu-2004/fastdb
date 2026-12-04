# 0015 — Revision-bound document query cursors

## Decision

Capture one native snapshot per query call. Issue an HMAC-SHA256
authenticated continuation only when another matching record exists.
The token contains a format version, collection incarnation, database
revision, five-minute expiry, query digest and the last emitted ID.
The digest uses the decoded request with its resolved limit and omits
the cursor field. The signing key lives in the open Go store.

Require continuations to capture the same database revision. Return
`Conflict` after any committed database mutation or token expiry.
Return `InvalidArgument` for a changed request, changed incarnation or
different store. The token lifetime is measured with the wall clock.
An open store retains no cursor table or snapshots between requests.

## Consequences

Both natural order and custom sort remain deterministic over an unchanged
revision. The native snapshot slot is free between pages. A database-wide
mutation can invalidate a cursor even when the queried collection is
unchanged. A restart or a newly opened Go store requires a new query.
Natural ID order resumes with a range seek. Custom sorting scans the
same collection and locates the previous anchor among bounded candidates.

The HTTP server derives one signing key per database incarnation from a
random process secret. Request-scoped stores receive that key through
`OpenWithCursorKey`, so a new request can continue a page without keeping
a native lease or snapshot between requests. An HTTP server restart
creates a new secret. A cursor authenticates continuation data. Each
request still needs authorization for its own database and collection.
