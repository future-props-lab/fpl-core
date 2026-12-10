# Inline provider results

This is a subordinate, private staging capability. ModelOwner still owns task
identity, issued evidence, cancellation/unknown state, selected provider
observations and final outcomes. No task is replayed or automatically recovered.

## Pinned Source behavior

`maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/autodl_video.py`
`get_task` accepts the first nonempty string URL with `type == "video"` after a
completed status. `zealman_video.py` `result_status` similarly selects a video
result and applies `urljoin`; an absolute `data:` URI survives that operation.
`maintenance/reference-python/dsh_core_worker/models.py` `generate` then handles both protocol results
through the same inline branch. This is not limited to immediate image results.

That branch requires case-sensitive `data:`, the first comma, a header containing
`;base64`, at most **350 MiB of encoded payload**, and Python 3.13
`base64.b64decode(..., validate=True)`. MIME is the header substring before the
first semicolon. `Resources.put` requires its ASCII MIME syntax and length <=160,
and decoded bytes <=256 MiB; empty resources are allowed. Unlike HTTPS generated
media downloading, this branch does not require video MIME or magic bytes.
Names retain `generated.<MIME subtype>`. Go therefore uses ordinary StdEncoding
plus explicit CR/LF/non-ASCII rejection, not `.Strict()` (Python accepts nonzero
padding bits). No URI is interpreted as a local path.

`testdata/source_inline_vectors.py` extracts only these pure AST statements into
a standard-library-only fixture. It never imports the backend. The 225 vectors
pin both source-file SHA-256 values. Actual streaming tests exercise the 256 MiB
decoded boundary and 350 MiB encoded boundary without allocating the media.

## Complete connection

The generic reader/capability types now live in `internal/providerresult`;
`videoprovider` retains compatible aliases. The image provider selects its native
`data[0].url` through the same mechanism.

1. Owner calls `Stager.BindInline(ctx, task, app, authorize, observe)` and supplies
   the returned sink to a per-task `Client.WithInlineSink` copy.
2. Provider GET JSON is parsed incrementally. A candidate URL string is unescaped
   directly into the sink, even if its `type` or enclosing status appears later.
   Ordinary URLs retain the 16 KiB limit. Nonmedia metadata, including decoded
   inline headers, retains a 2 MiB aggregate limit. There are at most 16 inline
   candidates and 700 MiB aggregate unescaped encoded payload per response.
   JSON `\u`/`\/` spellings do not inflate payload accounting. Excess input is
   rejected without deleting received originals. No media-sized JSON buffer or
   string is created. Bound streaming GETs use 30-second per-I/O deadlines rather
   than an erroneous 30-second total transfer deadline; caller cancellation stays
   effective.
3. The sink writes an EXCL 0600 candidate original and private bound intent in the
   existing 0700 staging root. It validates/decodes/hashes incrementally, fsyncs,
   then retains a small final candidate receipt and observation. Incomplete,
   invalid, unselected and over-budget candidates remain held. They do not create
   a main publication record, resource, output, or execution authority.
4. Only the protocol's actual selected completed video result mints opaque
   `Observation.InlineResult`. The owner first saves `Observation.PrivateJSON`
   (only retention UUID, exact unescaped source SHA, decoded SHA, MIME, counts and
   completeness). Normal formatting/JSON cannot serialize the capability.
   Even legacy/unbound observations refuse to serialize a raw data URI.
5. After successful private observation and fresh authority, owner calls
   `MaterializeInline`. The stager validates its private retention/root/task/app,
   exact small receipt and full original hash. The selected candidate original is
   adopted directly by the same main-record and resource publisher used by HTTPS
   results: no media copy, second publisher or separate task queue. Library Put
   acknowledgement rules, late revocation, immutable resources and local-only
   recovery are unchanged. HTTPS still verifies MIME/magic. `Materialize` retains video-only validation;
   `MaterializeMedia` follows Source's generic image/audio/video downloader and
   persists `download_policy=media_any` for exact recovery. New records persist
   `name_policy=source_mime_subtype_v1` and use `generated.<MIME subtype>`; old
   started/published Go receipts retain their prior exact naming contract without
   another Put.

Each partial or complete original is retained. No automatic cleanup, RemoveAll,
provider cancellation, paid resubmission, credential forwarding, or public result
URL is introduced. A full JSON value received before a body/close failure may
return a positive capability **and** an error; the error must not erase facts or
authorize immediate publication.

## Local-only crash recovery

`RecoverIfPresent` returns `found=false` only when the exact main receipt is
absent. Invalid roots, bindings, unknown/damaged or partial receipts return
`found=true` with an error, preventing a caller from treating them as permission
to perform another GET.

If the owner durably saved a **selected completed** inline summary but exited
before materialization, it may pass that exact summary from its verified private
ModelEvidence to `RecoverSelectedInline`. This method is not an HTTP/payload
authority. It loads only `task.inline-<retention UUID>.json`, verifies root/task/
application and every summary field including the owner's decoded SHA, fully
hashes the original, and reuses the normal publisher. It neither searches for
candidates nor obtains a URL, performs a provider GET, or grants execution.
Unselected candidates without such owner evidence remain held. Recovery after
`publication_started` uses the existing library receipt only, never another Put.

Tests use local HTTP/TLS, synthetic source vectors and a temporary actual resource
library. The 32 MiB encoded / 24 MiB decoded HTTP test measures heap growth below
16 MiB and observations below 2 KiB; observed non-race growth was approximately
0.4 MiB. Another test streams 4 MiB of encoded payload using 24 MiB of JSON Unicode
escape spelling. No production model, source secret or target profile is used.
Root Driver/ModelEvidence wiring remains a separate integration requirement.
