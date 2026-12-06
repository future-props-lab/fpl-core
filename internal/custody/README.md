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

## Verified provider baseline projections

The appended `custody-provider-projections-v1` migration adds immutable facts
without modifying the original Assets SQL or custody import registry. New
`Initialize` includes it; an existing v1 component must be closed and explicitly
`Upgrade(ctx, root)` before normal `Open` will accept it. Upgrade accepts only the
exact previous ledger and required tables. Open never migrates missing storage.

`Provider(owner, application, verifier)` fixes a trusted maintenance caller to
one account/application. `Project` binds the old asset UUID, resource kind/id and
revision, provider import receipt SHA, plan SHA, complete alias source evidence
and `current`/`historical` mode. The verifier must check the actual provider-owned
receipt against every field. It returns only `committed` with an explicit
`CurrentEligible` conclusion for current facts; unknown, preparing, deferred or
unassigned results do not become current by changing an input flag. Custody does
not parse application documents or guess plan identity from opaque raw history.
The alias/source/hold are rechecked in the insertion transaction. Same facts are
idempotent; rebinding the same reference key is rejected. SQL IGNORE/ABORT and
unknown COMMIT cannot produce a false acknowledged projection. Independent
read-only reconciliation can retain an actual completed fact after loss of its
acknowledgement, without acquiring any new byte-copy/execution capability.

`Reader(owner, application, scopeAuthorizer, activationChecker, policy)` fixes
scope from the later authenticated peer; no request field selects another
account/application. Both gates are mandatory. Every `Open` requires the exact
verified projection, current fresh user/business reference authorization and the
single external activation authority, before and after hashing. Historical facts
add a mandatory explicit historical policy at both edges; they do not satisfy a
current request. Application registration and deployment availability belong to the injected
trusted boundaries; this component has no workshop allowlist. Unregistered,
deferred, public or anonymous actors must be denied at those real boundaries;
no public/anonymous authentication path is provided here. The normal runtime's changing current
reference/revision must still be checked by the scope authorizer: this immutable
baseline is not a replacement for remote Prepare/Record/Commit/outbox updates.

Reads resolve only this owner's verified alias to its existing canonical blob.
They reuse Assets' rooted NOFOLLOW content opening and the original streaming
format/SHA/size/FD-version validator, recheck the returned descriptor/path after
fresh external gates, and return the old UUID/name/MIME/SHA/byte count plus exact
projection. Physical storage keys, raw cross-application placement and raw source
history are not returned to applications. The returned `*os.File` belongs to the
caller and starts at offset zero. The implementation hashes the whole file on
**each Open**, including 257 MiB originals. This first version deliberately has no
integrity cache, so repeated Range/chunk opens cost a full read each time; future
bounded FD-version caches must not cache authorization, activation or policy.

Projection creation/read never changes an alias's immutable disposition,
releases migration holds, creates live reference pins, garbage collects files,
activates accounts, grants execution or exposes a content HTTP route. Normal
runtime retention/remote outbox and publication rules remain separate work.


## Exact opaque migration archives and explicit unprepared continuation

`Import` and ordinary `assets.PrepareOriginal` retain their original strict format
rules. `ImportQuarantined` is a named maintenance-only alternative: it preserves
historical bytes without parsing, sanitizing, transforming, extracting or running
them. The physical metadata is fixed to opaque / application/octet-stream / .bin,
with no project/folder selectors; old filename, MIME and full source history stay
in the immutable alias. Hash/size/source FD version/offset/private permissions,
fsync, unknown-COMMIT retention and one-owner/SHA sharing remain unchanged.
An appended migration records the archive-only blob binding separately from its
physical kind. Both `Provider.Project` and `ScopedReader.Open` reject either fact,
even when all injected authorization/activation ports approve, unless that exact
alias has the separate byte-preserving validation below. Archive copying creates
neither validation nor activation.

`admitted` alone does not prove no original was copied. Ordinary repeated imports
still return only the original receipt. Explicit stopped maintenance may call
`AuditUnprepared(owner, request)`: it requires the exact canonical original input,
empty stage fields, no alias/hold, no equal-hash preparation, and two identical
complete rooted stage inventories. Matching/unknown/malformed/linked markers
block. It then records a random durable intent and returns one process-private
`UnpreparedPermit`; no public DTO or report can rebuild it. `ResumeUnprepared`
rechecks the same facts under the owner/hash lock, atomically claims this nonce,
and preserves the original request ID, old UUID and input fingerprint while
writing opaque bytes. Intent transitions follow preparation/publication in the
same SQL transactions. A lost claim/COMMIT or a process restart never reissues
live copy power. `Close` on a demonstrably unused permit records an aborted intent,
allowing a fresh explicit audit; closing after use never removes evidence.

The new registry requires explicit offline `Upgrade`; `Open` checks only and does
not migrate, adopt or clear existing pending rows. Existing strict committed
receipts and their original fingerprints remain unchanged.

## Explicit byte-preserving original validation

`ValidateOriginal(ctx, owner, assetID, maximum, authorize)` is stopped maintenance,
not a browser or automatic startup route. The maintenance authority verifies the
exact immutable alias at both edges. The component opens its existing private
canonical FD, applies the shared original-format rules with an explicit size
limit, streams the full SHA, and rechecks alias/source/FD/ctime before publishing
one immutable validation in an appended migration. No source file is reopened or
copied. A lost SQL acknowledgement retains the proof and returns the error; a
later explicit call can read it. Normal Open never upgrades an older registry.

The proof is per old alias, not per shared blob: filename/MIME/source/history are
bound by the complete alias digest. Another alias for identical bytes must pass
its own validation. Canonical MIME comes from that validation, while the original
filename, physical opaque metadata, archive policy, old input fingerprint,
placement/history and migration hold remain unchanged. SVG that would require
normalization, unsupported formats, corrupt bytes or cancelled/revoked maintenance
remain blocked. No sanitization or derived preview is claimed by this method.

A validated alias may then pass the *separate* provider receipt checks for a
baseline projection. Content still requires the exact business reference, fresh
user/app authorization and account activation; historical access also requires
the existing historical policy. Validation alone creates none of those rights.
Scoped reads continue to verify full bytes on every open. The current change has
synthetic SQLite/FD/concurrency/rollback/restart tests, not a claim that all real
historical originals or any account have been activated.

`ValidatePreservedOriginal` adds a distinct stopped-migration policy for safe
legacy SVG. `preserved-safe-svg-v1` validates the complete original XML using
the same element/attribute/style/reference allowlist, rejects style overrides
and duplicate style declarations, and retains the original bytes and full SHA.
It accepts differences in XML serialization without claiming the original was
normalized. Ordinary uploads and `ValidateOriginal` retain their existing rules.
Each runtime read loads this actual immutable proof, revalidates the SVG under
that policy and streams its complete SHA/FD check before returning original bytes.
Unsupported or active SVG still remains archive-only; a successful validation
creates no application projection or account scope.
