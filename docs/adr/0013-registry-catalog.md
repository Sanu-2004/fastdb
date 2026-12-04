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

## Lifecycle and handles

Version 1 entries without a state are metadata-only registrations.
`Create` and the first native open of a registration publish `creating`
before allocating a directory. The persistent directory name is derived
from the validated ID. The registry opens it relative to the locked root
with no symlink following and passes a path relative to the verified
descriptor to FastDB. It syncs the root after creating the directory.
Native initialization publishes the initial manifest before the registry
publishes `ready`. Startup resumes any `creating` entry. An ordinary
persistent reopen requires an existing directory and manifest.

Databases open independently with their saved settings. Memory mode
persists the registration and starts empty on native reopen. A lease
pins a ready handle through request work. Database close and registry
shutdown refuse active leases. Native close preserves a handle if it
returns `Busy`. Up to 32 read, write or admin grants are stored per
database and checked at request entry. The optional `api_keys` array
stores service key IDs, names and SHA-256 digests of random 32-byte keys.
The registry publishes key revocation and removal of every associated
grant together. A scoped request pins the authorized registration ID
until its handler returns. Deletion waits for those pins to be released
by returning `Busy`. Earlier catalogs without API keys still open.

Deletion requires the current stable ID as explicit confirmation.
It closes the managed handle and takes the native directory lock before
publishing `deleting`. The registry renames the directory to a private
retired name and syncs the root before removing files. File removal is
descriptor-relative, uses bounded directory reads and unlinks symlinks
as entries. Unexpected nested directories stop deletion and leave its
durable state available for diagnosis. A final root sync precedes removal
of the catalog entry. Startup resumes `deleting` entries and never
reuses the old ID as the identifier for a newly created registration.

This design depends on Linux descriptor paths in `/proc` and a
service-owned root. The registry serializes lifecycle changes within
that root and uses FastDB's native lock to coordinate with other opens.
