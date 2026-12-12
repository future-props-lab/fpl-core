# Frozen business database reader

`Reader{Contract}.WithVerifiedDatabase(ctx, Request, callback)` is an offline
provider port. The provider fixes its application ID, source revision, relative
database path and maximum size in code. The maintenance coordinator supplies the
approved complete manifest/database hashes and an existing separate private temp
directory. Ordinary HTTP request fields are not authority to invoke this port.

The reader checks full manifest bytes, duplicate JSON keys, the fixed database
entry/size/SHA/private mode and symlink declarations. It holds original NOFOLLOW
FDs, rejects nonempty WAL/journal/SHM and streams a bounded-buffer, exact SHA copy
into an exclusive private scratch directory. SQLite opens the held scratch FD in
read-only/immutable/query-only mode; it never opens or migrates Source. Source
metadata/ctime and manifest bytes are checked again after the callback. Cleanup
uses the held private parent, without following a replaced pathname.

The callback's `Binding` is private, nonserializable and valid only during the
callback. Its summary contains source evidence, not user credentials or file
paths. The callback must check its own exact schema/ledger, business ownership,
and current/history semantics. Callback facts remain provisional until the whole
method returns nil, including the final source check and cleanup. An escaped
Binding, arbitrary SHA string or naked SQLite handle cannot create a live
attestation. This reader grants no staging, account activation or task execution.

Actual macOS tests use synthetic frozen SQLite bytes and metadata, exact Unicode
and large-number text, forbidden writes, expired/zero evidence, eight simultaneous
reads, mismatched manifest/database hashes, nonempty WAL, symlink/overlap, source
and manifest changes after SQL reads, cancellation and private scratch cleanup.
This does not declare any real business bundle migrated or any user account open.

## Private audit requests

Offline workshop commands call `ReadAuditRequest(path, expectedRevision)` with
the revision pinned by the provider. The input is an absolute, clean path.
Its parent and grandparent must satisfy the private-directory checks. The
reader opens the regular file through a held directory handle, rejects
symlinks and group/other permissions, and limits the file to 32 KiB. It
rejects duplicate keys, unknown fields, trailing JSON, revision mismatches,
and owner IDs outside `[A-Za-z0-9_-]{1,128}`. Failures return a zero request
and `ErrUnverified`. Each workshop maps this to its own CLI error.

`AuditRequest` is private. Its `manifest` and `database` use lower-case
`path`, `bytes` and `sha256` keys. `audit.Request()` converts them into the
existing `FileEvidence` values for `Reader.WithVerifiedDatabase`, which checks
the actual source. The CLI controls the command, allowed output, matching
business owner and public report. Keep these checks in the application.
