# Assets migration composition

This internal maintenance package composes the existing Source reader, complete
fact archive and single-copy custody providers. It owns no SQL, manifest, final
publication/activation gate, application grant, ordinary upload endpoint or CLI.
It does not read source keys and does not select an account from report JSON.

The caller explicitly opens initialized `sourcearchive.Store` and `custody.Store`
components, supplies a live `sourceimport.AssetsPlan` plus its approved
`AssetsReadRequest`, and chooses the maintenance byte limit:

```go
service, err := migrationassets.New(archive, originals)
result, err := service.Run(ctx, livePlan, approvedReadRequest, maxOriginalBytes)
report := result.Summary()
```

The caller owns both target stores and the Source snapshot; Run closes only its
short-lived original-reader capability. Storage initialization and any custody
Upgrade are explicit operations outside this package. No fallback empty stores,
network dependency installation, source discovery or profile activation occurs.
`maxOriginalBytes` is an explicit maintenance limit, not the ordinary 256MiB
new-generation/upload limit. Resuming requires exactly the same limit because the
custody request fingerprints it along with all other original facts.

## Order and scope

1. Obtain the binding from the still-live plan. A summary or copied report cannot
   construct it. One Service serializes identical owner/plan runs; other owners
   can use the same complete global fact archive.
2. Lookup or write the full-source typed fact archive. Any error, including a
   receipt accompanying uncertain publication, stops this call before originals.
   Fully Verify it, matching Source fingerprint, scope and whole-snapshot counts.
3. Bind the approved metadata/rooted source capability using the existing reader
   and planner. Only then run CopyCustodyOriginals through the private adapter.
4. Lookup every exact target input fingerprint before opening that source
   original. A committed receipt is reused. Admitted, prepared, unknown-COMMIT or
   rolled_back evidence blocks; no automatic re-copy or cleanup is attempted.
5. Verify the complete fact archive again. Use the same existing Source iterator
   with a strictly read-only target for final source-metadata/receipt closure.
   Its missing-record lookup fails before original open; Import is forbidden.
   No source original bytes or target publication are repeated in that audit.

Metadata may be reopened for fresh Source verification on an explicit repeat;
committed or pending target receipts never reopen the corresponding original FD.
This is not a cross-database/filesystem transaction. Earlier real receipts remain
queryable when a later file, cancellation, source drift or final audit fails.
The result does not pretend that historical copy receipts continuously verify
private disk health: ordinary content reads still perform custody's full-byte
integrity checks. A new full-source change requires explicit reconciliation;
it cannot overwrite an existing old-UUID alias by inventing a new request.

## Byte and evidence bindings

The adapter fixes owner, plan and complete Source fingerprint from the live plan.
It checks the deterministic UUID5 request identity and enforces quarantine. It
passes RawPlacement/RawHistory byte for byte; the latter is the existing typed
asset-row/plan/Source reference to the complete global archive. It does not parse
provider documents, rebuild SQLite cells or replace opaque old history.

`ImportStatus.Fingerprint` must match the SHA of the entire same canonical
`custody.ImportRequest` that the real custody provider froze, including maximum,
original name/MIME/length/SHA, old UUID, owner, source/row hashes, placement and
history. Even an existing committed request with a different field is a conflict.
Only committed, exact owner/blob bindings enter the derived owner receipt digest.
That digest sorts 32-byte receipt hashes, uses length-delimited domain/owner/plan
and archive bindings, and is independent of scan order and first-vs-resume counts.
There is no third persistent receipt/state authority in this composition package.

The global physical archive key depends on the complete Source fingerprint and
is shared across owner plans. Its first plan/owner provenance stays unchanged.
Each owner's custody requests and derived report receipt remain separate, even
when archive storage is reused. Same-owner equal hashes share one original;
cross-owner originals remain isolated by the existing custody provider.

## Reporting boundary

Result holds a private, non-reconstructible copy summary. JSON/formatting reveal
only hashes/counts/known receipt state, not raw account IDs, asset UUIDs, original
paths, credentials or historical rows. `OriginalsComplete` means this owner's
expected exact committed receipt set and full archive verification closed in this
call. It is not account activation, provider business closure, a current pin,
permission to serve an alias, GC authorization, unknown-task replay or success of
any other owner's migration. A failed/cancelled call never sets it, even when some
real copy receipts already committed. All aliases remain quarantined and every
migration hold remains retained.

Synthetic validation covers the full ordered composition, complete unknown/global
history, original UUIDs/raw typed rows, account-isolated completion/shared archive,
strict changed-input conflicts, eight concurrent repeated runs, actual SQLite
admission/rollback/deferred-FK COMMIT failures, missing-source repeat/restart,
archive corruption/pending guards, wrong original SHA, cancelled/revoked/forged
plans, and a real streamed 257MiB WAV. Late Source metadata drift retains the real
large original receipt; an explicit repeat completes by lookup without its source
original. No frozen real source, key, account or formal target is used.


`Run` uses `custody.ImportQuarantined` for new originals, preserving source bytes
rather than requiring modern upload normalization. Opaque blobs carry durable
archive-only policy and cannot gain provider projections/reads. Existing strict
committed receipts keep their exact fingerprint. Ordinary Run still stops at
admitted/prepared/rolled_back receipts before reopening an original.

`AuditUnprepared` is a metadata-only report after verification of an existing full
archive. `ResumeUnprepared(..., originalRequestID)` is explicit maintenance: it
preflights the entire held plan's derived inputs before any original copy, checks
the selected original receipt's full fingerprint and state, and only then permits
an exact admitted continuation backed by custody's one-use nonce. Its optional
source iterator extension never treats a pending receipt as missing or completed.
Unknown/foreign requests and lost intents cannot reopen a Source. Remaining new
originals are copied through the same quarantined path; final closure/activation
semantics remain unchanged.

`MetadataReader` resolves only an existing committed custody alias. It decodes
the exact 17-column `visual_assets` typed row retained by the real Source reader
and verifies its row hash, raw placement, history, source bundle, owner, old UUID
and blob descriptor. `WithPrivate` lends independent values, including JSON-hidden
project/folder/storage/time fields and the byte-identical source row, only to
trusted maintenance code. It rechecks the alias before and after the callback;
callback errors and late invalidation are both retained. No blob bytes are opened,
no application row is written and no format proof, projection or account
activation is created. The metadata handle and evidence cannot be serialized.
