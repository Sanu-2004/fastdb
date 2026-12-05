# Physical backup capture and restore publication

FastDB captures the authoritative manifest and opens its referenced native
files while holding the engine mutex. It records the active WAL's exact
committed byte extent and the engine revision under the same lock. POSIX
descriptors keep the captured inodes readable when storage maintenance or
source deletion retires their names. Server copy work starts after releasing
the engine mutex. The service allows one bounded transfer at a time.

The server copies only the captured bytes, syncing each file and its
versioned metadata with SHA-256 checksums. It syncs the staging directory,
renames it to the opaque backup ID and syncs the registry root before
reporting success. A root sync failure after publication reports
`commit_uncertain`. Startup removes unpublished staging directories.

Restore reads only managed artifacts using directory-relative regular-file
opens. It checks sizes and digests during the bounded copy, then opens the
copy with native recovery before it publishes a new registration. This
validates manifest and WAL checksums, walks SSTables and checkpoints, checks
Bloom corruption diagnostics and compares the recovered revision with the
capture. The content keeps native revisions and expiration timestamps.
Registry identities, grants and API keys belong to the server and stay
outside the artifact.

The temporary `restoring` catalog state reserves the new identity before
moving the verified directory. Startup discards an interrupted restore
that still has this state. After the directory rename is durable, one
catalog edit makes it ready. A crash after the ready edit leaves a verified
database to open on restart.

Raw JSON Lines is a separate logical transfer format. Import verifies the
complete stream within a bounded decoded batch before committing a single
native atomic raw batch.
