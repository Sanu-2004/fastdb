# ADR 0013 — Database registration catalog

The registry stores database names, stable IDs and effective native
configuration under a server-owned Linux data root. Keeping this catalog
in one file lets startup discover registrations before opening native
database handles.

The operator supplies an existing directory owned by the service user
with private permissions, such as mode `0700`. The registry opens it
without following a final symlink and holds an exclusive directory lock.
All catalog operations use that descriptor and fixed relative names.
Database names comprise 1–63 lowercase ASCII letters, digits, underscores
or hyphens and start with a letter or digit. Registration rejects caller
paths and assigns a random 128-bit ID encoded in lowercase hexadecimal.
C configuration validation runs before the entry is published.

`registry.json` is the authoritative versioned catalog. Its version 1
format has a version and an ordered array of registrations. Admission
limits it to 128 entries and 1 MiB. Startup validates the file type,
ownership, version, unique IDs and names, and the settings. After it reads
the authoritative file, it discards an interrupted `registry.tmp`
publication. Startup preserves the authoritative file on error.

Registration writes a private exclusive temporary file, syncs and
closes it, renames it over the catalog, and syncs the directory.
Acknowledgment and in-memory publication follow directory sync.
An error after rename returns `CommitUncertain` and the registry must be
reopened to select the authoritative state. This protocol assumes a local
filesystem with durable file and directory sync and atomic same-directory
rename. The root's ancestors are trusted operator configuration.

This checkpoint persists registration metadata for all three modes.
Database directories, native handle leases, lifecycle recovery,
permissions and confirmed deletion are follow-up work in P5.2.
