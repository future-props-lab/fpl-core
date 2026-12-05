# Explicit Assets quarantine maintenance

This standalone native command does not change Core's main service, defaults or
identity state. It starts no service or model, reads no source key, and creates
no account/application grant, current reference pin or activation record. Every
copy remains quarantined with retained migration holds.

Build the command from the selected source/version combination using the
workspace's configured offline Go environment:

```sh
go build -o /absolute/private/bin/fpl-migrate-assets ./cmd/fpl-migrate-assets
```

There is no default source/target and no Git discovery. Commands are:

```sh
fpl-migrate-assets inspect --evidence /absolute/private/approved.json
fpl-migrate-assets init-target --evidence /absolute/private/approved.json --target /absolute/private/new-target
fpl-migrate-assets copy --evidence /absolute/private/approved.json --target /absolute/private/known-target
```

The target may be a new explicit workspace runtime directory such as
`/absolute/workspace/.runtime/go-migration/quarantine-custody`. Its parent must
already exist with mode 0700. Tests use canonical temporary private directories.
Source, target and metadata scratch roots must not contain each other. Every
path is absolute/canonical and has no symbolic-link ancestor; the tool does not
create unknown parents. The evidence file must be an existing regular 0600 file
under a private 0700 directory, outside the frozen Source and target. The explicit
scratch directory is existing 0700 storage outside Source/target, so even inspect
never writes metadata copies into the frozen source.

## Approved evidence

The evidence is one strict, case-sensitive JSON object, at most 64KiB. Duplicate
keys, unknown/missing fields, alternate Go field casing, trailing JSON, noninteger
length/limit fields, symlinks and public files fail. No second owner/maximum flag
can override it. The wire DTO maps explicitly into `AssetsReadRequest`:

```json
{
  "version": 1,
  "owner_id": "<explicit approved owner id>",
  "maximum_bytes": 4294967296,
  "read_request": {
    "snapshot_root": "/absolute/frozen-source",
    "source_revision": "<exact sourceimport.AssetsSourceRevision>",
    "manifest": {
      "path": "/absolute/private/frozen-manifest.json",
      "bytes": 1234,
      "sha256": "<exact lowercase SHA256>"
    },
    "identity": {
      "path": "/absolute/frozen-source/.runtime/independent-services/targets/identity/service.db",
      "bytes": 1234,
      "sha256": "<exact lowercase SHA256>"
    },
    "assets": {
      "path": "/absolute/frozen-source/.runtime/independent-services/targets/assets/service.db",
      "bytes": 1234,
      "sha256": "<exact lowercase SHA256>"
    },
    "temp_dir": "/absolute/private/metadata-temp"
  }
}
```

Example hashes/bytes/owner/revision are placeholders, not discoverable defaults.
Source's existing reader validates actual file hashes, byte counts, source
revision, exact schema/ledger and account-bound plan. Inspect only reports safe
plan hashes/counts/blocker codes, without listing old UUIDs, paths or raw history.
A blocked business plan can still be privately archived/copied in quarantine;
this does not resolve any business or activation blocker.

`maximum_bytes` is an explicit maintenance limit and can exceed the ordinary
256MiB new-generation/upload boundary. It must remain identical on resume:
changing it changes the complete custody input fingerprint and is a conflict.

## Target ownership and failure

`init-target` rejects every existing root, including an empty/partial directory.
It prepares a private sibling containing `facts/` (sourcearchive), `custody/`, a
private lifecycle lock and `migration-assets-target.json`, closes/checks both
components, and exclusively publishes the whole root. The marker binds version,
tool identity, instance and the actually verified complete Source fingerprint.
Different owners of the same Source can reuse it; a different Source requires an
explicit new target, never adoption of a previous root. Half-initialized private
stages and uncertain publication remain intact; nothing automatically overwrites
or recursively removes them.

`copy` only Opens the exact known root/components. Missing/bad markers, source
mismatches, unknown root entries, missing components or schema drift fail; there
is no empty initialization or upgrade fallback. It delegates to migrationassets:
full global typed-facts archive and Verify precede every original admission;
exact input receipts precede original open; pending/rolled_back/unknown outcomes
block without re-reading those source originals. Existing completed copies can
resume after the original path is no longer available. Final readonly audits do
not acquire new copying authority. Caller cancellation and failures retain facts,
stages and real receipts for explicit later inspection/retry.

Stdout is exactly one safe JSON result; stderr on failure is fixed-code JSON
without raw exception strings, file paths, history, owner IDs, tokens or keys.
Exit 0 means this command's operation confirmed, exit 1 means it did not. The
output always has `activated:false`. Copy's `OriginalsComplete` describes only the
owner's exact copy-receipt closure plus full archive verification, not continuous
storage health, provider business closure, current application access or account
activation. Final migration publishing/activation remains an independent owner.

## Explicit read-only frozen-original policy

`read_request.original_mode_policy` is optional. Absent, `""` and `"manifest"`
keep the original strict manifest permission comparison and the original custody
history bytes. `"strip-write-bits-v1"` is an explicit maintenance declaration for
snapshots frozen by removing write permissions: every original must have exactly
`manifest_mode & ~0222` (for example 0600→0400 or 0644→0444). It does not accept
both forms or ignore permission mismatches. The held Source root and every
relative directory must have no write bits; directory FDs/versions remain held
and are checked again after delivery. Symlink rejection, full byte/SHA and file
version checks remain mandatory. No Source chmod or manifest rewrite occurs.

The new declaration is included only for the nondefault policy in the immutable
per-original input history, hence in the full custody fingerprint. Existing
receipts cannot be switched between default and stripped modes by retry. It does
not change the Source/plan/global-fact archive identity, so an already confirmed
complete fact archive can be reused. Select it only by creating a new explicit
approved evidence file; unknown modes, nulls, alternate field casing and duplicate
mode fields fail. It grants no account/application access or activation.


## Explicit archive-only continuation of an old admitted import

Fresh `copy` admissions now use the named opaque quarantine port: full historical
bytes are retained exactly, while the physical blob is private `.bin` with a
durable archive-only policy. No application projection or preview can read it;
ordinary uploads/generated originals keep their existing strict format rules.
Previously committed strict originals and all original input fingerprints remain
unchanged. A pending old `admitted` row is never automatically adopted by copy.

For an existing known target, first run the explicit offline component upgrade:

```
fpl-migrate-assets upgrade-target --evidence /absolute/approved.json --target /absolute/known-target
fpl-migrate-assets audit-unprepared --evidence /absolute/approved.json --target /absolute/known-target --request-id ORIGINAL-STABLE-UUID
fpl-migrate-assets resume-unprepared --evidence /absolute/approved.json --target /absolute/known-target --request-id ORIGINAL-STABLE-UUID
```

The original stable request must belong to the exact current live plan, owner,
maximum and source/mode evidence. `audit-unprepared` requires an already confirmed
full fact archive; it reads metadata/target evidence only, never originals, and
creates no continuation intent. Its hashes/negative report cannot authorize a
copy. `resume-unprepared` independently repeats the full archive and exact-input
checks, then obtains a single process-private audited permit before opening that
original. It can continue remaining missing originals as opaque quarantine and
performs the same final receipt closure checks as copy. A known committed request
is an idempotent read; an unknown request, prepared/rolled-back row, active/lost
intent, bad/matching/linked stage marker or source drift blocks.

A process crash after permit issuance or unknown SQL/FS outcome preserves the
nonce/stage and cannot grant a new copy merely by retry. No rows, originals or
unknown markers are deleted by audit/continuation. `Open` never runs upgrade;
wrong target markers/source binding/schema still fail. All output remains safe
single JSON with `activated:false`; no account keys, grants/pins or identity
activation are installed.
