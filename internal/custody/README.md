# Original custody leaf

This internal component is a trusted migration port. It preserves one canonical
physical original per `(owner, SHA256)` and immutable source aliases. It is not a
browser upload endpoint, resource-library grant, application asset registry or
execution capability. Nothing installs it into a running tenant in this batch.

`Initialize(ctx, root)` explicitly provisions a new private component directory.
An existing directory, including an empty one, is rejected. `Open` checks the
marker, complete migration registry, required tables and existing private byte
root before acquiring its lifetime lock. It never migrates or creates storage.
The custody migrations extend the original Assets `assets` ledger in the same
SQLite database; the exact Assets migration prefix remains mandatory.

`Import(ctx, ImportRequest, sourceFD)` accepts only an account-bound, independently
verified source manifest. The importer supplies the old canonical UUID, owner,
source revision and manifest/identity/assets/row hashes, exact placement/history
bytes and their hashes, original name/MIME and complete original SHA/length.
These DTOs remain private maintenance inputs; they are not permission claims.
Placement JSON is retained byte for byte, including whitespace and integer
spelling. History is opaque bytes, including non-UTF-8 source evidence. All five
dispositions, including `owned`, produce **no application scope**. Galgame,
recording, historical, deferred and unassigned aliases can therefore be retained
without authorizing an active application to modify them.

Only a newly acknowledged import admission may prepare bytes. Assets
`PrepareOriginal` owns the anchored FD write, complete hash/format/version
validation, fsync, private stage marker and safe known-rollback deletion. The
source descriptor offset is unchanged and copying uses bounded buffers. The
explicit `ByteSize`/`MaxBytes` pair permits originals above the ordinary 256 MiB
upload limit. Assets' existing supported-original format policy still applies;
unsupported or historical invalid files are blocked, not silently normalized or
exposed as generic public resources.

A keyed lock serializes one owner's equal hashes. An existing canonical original
and the incoming FD are both verified before another alias is attached. Different
owners have distinct physical originals. A new blob's inner Assets row is
library-only and uses a random internal ID; the old source UUID belongs to the
alias. No caller receives the inner database or an application read permission.
Alias, blob, migration hold and final receipt publish in one SQLite transaction;
every expected insert/update must affect exactly one row. There is no distributed
transaction with a provider's business database, and provider activation belongs
to a later migration manifest step.

The import identity is `(owner, requestID)` bound to the complete frozen input.
The same identity cannot change source facts or old UUID. Repeating it only reads
the existing receipt and never reads the supplied FD, including after restart.
States are `admitted`, `prepared`, `committed` and `rolled_back`; only committed
means an alias has published. A receipt's `MigrationHold` also conservatively
indicates retained admission/stage evidence for an incomplete import. The explicit
`custody_holds` row is published with each committed alias. There is no GC in any
state, and no inactive or pin-free source item is automatically declared writable.

A failed COMMIT fences that open writer. Reconciliation uses an independent
read-only connection, because the failed writer might still see uncommitted SQL.
A real completed receipt takes precedence over loss of its acknowledgement.
Otherwise the prepared receipt and stage remain. Another alias cannot prepare a
second physical original while an equal-hash prepared stage remains unresolved.
`Close` only closes handles and the lifetime lock. Reopening never grants a live
stage lease, resumes byte copying or automatically deletes unknown files. A known
transaction rollback may discard only its own exclusive stage through Assets;
DB/cleanup errors retain the original evidence. Failed explicit initialization
can retain an inert private `.custody-init-*` directory; normal Open never adopts
or scans it. Explicit reconciliation/cleanup and remote retention protocols are
future work, not hidden startup recovery.

`ImportStatus` and `InspectAlias` are maintenance reconciliation reads. They verify
frozen source bindings, alias provenance, migration hold, owner and library-only
physical metadata. The component exposes neither content HTTP nor application
write scopes. Existing Resource permission semantics remain unchanged.

Validation uses synthetic sources only: 257 MiB streamed WAV/offset preservation,
same-hash and same-request concurrency, cross-account separation, raw source
history preservation, wrong hash/size/FD and cancellation, directory/schema
refusal, actual SQLite IGNORE/ABORT/deferred-FK COMMIT errors, lost acknowledgement,
DB shutdown after byte preparation and restart without restaging. The original
Assets/retention race suites remain applicable to the reused byte mechanism.
