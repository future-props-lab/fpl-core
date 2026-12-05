# Provider result streams

Shared private mechanisms only: bounded JSON tokenization, inline retention
capabilities and per-I/O transport deadlines. Provider-specific request, terminal
state and output selection remain in imageprovider/videoprovider. The common
package imports no task store, model catalog, resource library or execution owner.

`ReadObject(ctx, reader, sink, urlArrays...)` bounds ordinary metadata to 2 MiB,
ordinary candidate URLs to 16 KiB, inline candidates to sixteen and aggregate
unescaped encoded payload to 700 MiB. Candidate paths are explicitly selected by
the provider (`results`/`outputs` for video, `data` for native images). Only private
parser-produced candidates can be selected by `SelectInline`; arbitrary JSON
cannot construct `InlineResult`. The provider must validate its complete response
and exact chosen output before selection. The stager independently verifies its
own root/task/app binding, bytes and fresh authority before publication.

Media strings are never buffered in the JSON decoder. Escapes are streamed and
do not inflate encoded-payload accounting. Source inline shape/base64 validation
and the 350 MiB single-candidate / 256 MiB decoded limits remain with the one
stager implementation. Errors are sanitized; complete positive JSON facts can
survive a late transport error. Real transport interruption stays distinguishable
from malformed completed JSON, preserving the provider's existing read-only
reconciliation behavior without granting a POST retry.

The original videoprovider inline types remain aliases for compatibility.

The generation DTO numeric helper is deliberately field scoped. Image/video
preparation converts only the source-declared integers, workflow binary64 floats
and nullable booleans before workflow validation. It preserves absent/null
values, unknown dynamic JSON and the caller's original request bytes. Integer
JSON tokens retain exact precision; floating JSON tokens follow Python's
binary64 decoding before Pydantic integer checks. Dynamic catalog/import JSON
must not use this helper.

Compatibility evidence has two distinct layers: 55 focused full DTO→workflow
entry vectors (in `videoprovider/testdata/typed_dto_vectors.*`) and 278 pinned
Pydantic primitive vectors here. Both maintenance generators use Python 3.13 and
`python/uv.lock`'s Pydantic 2.14.4 / pydantic-core 2.50.5. Neither set claims
complete DTO or HTTP integration coverage. The original 245 workflow-leaf
vectors remain unchanged and exercise the post-DTO layer directly. Existing
version-1 prepared video snapshots restore through that same workflow layer,
without converting their already-frozen numeric spelling a second time.
