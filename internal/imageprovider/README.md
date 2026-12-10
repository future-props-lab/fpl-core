# Native Seedream protocol

This package implements the active `volcengine_image` Source protocol, not a
CodeAgent route. It owns no task, queue, tenant, resource library, credential
store, public endpoint, retry policy or final outcome. SenseAudio remains retired.

Pinned Source evidence:

- `maintenance/reference-python/dsh_core_worker/models.py`: `prepare`, `generate`, scoped reference
  access, per-reference 45 MiB inline limit, immediate results and final generic
  HTTPS/data-URI materialization.
- `extracted/contracts/model_service/generation_tasks.py`:
  `ImageGenerationTaskCreateIn`, prompt trimming, duplicate-array rejection and
  paired canvas fields.
- `extracted/apps/model_service/generation/visual_payload.py`:
  2000-character cleaned prompt, five exact sizes, no seed, ordered reference
  union and fourteen-image limit, PNG/JPEG/WebP reference MIME.
- `visual_submission.py` / `provider_tasks.py`: ordered image arrays, native
  immediate submission and provider endpoint policy.
- `providers/volcengine_image.py`: exact single-model request and single output.

`Prepare` accepts only `doubao-seedream-4-5-251128`. The dimensions are
2048x2048, 2560x1440, 1440x2560, 2304x1728 and 1728x2304. Missing size retains
Source's 1024x1024 schema default and is consequently rejected by this model.
Parameters cannot override model, response format, watermark or delivery mode.
Dynamic JSON numbers are retained as `json.Number`; no float64 conversion occurs.
Numeric parsing is bounded before any `math/big` exponent expansion.

The request is one POST to `<normalized base>/images/generations`, or the Source
Ark default `https://ark.cn-beijing.volces.com/api/v3/images/generations`.
Authorization is Bearer, `response_format="url"`,
`sequential_image_generation="disabled"`, and `watermark=true`. References are
an optional ordered `image` array of data URIs. Each image may be 45 MiB; fourteen
images may therefore require about 840 MiB of encoded HTTP body. The body is
streamed from explicitly supplied scoped openers, not assembled in memory. Size,
full SHA and current authority are checked while streaming. A changed reference
after an external write makes the request unknown; it never permits a second
POST. All files are opened through caller capabilities before starting HTTP.

No host environment, implicit transport, filename or credential store is read.
The caller supplies a controlled RoundTripper, fresh Authorize and temporary
ResolveCredential callbacks. HTTPS configured provider endpoints may be private;
HTTP is restricted to explicit loopback, matching Source provider configuration.
This differs from generated-result URLs, which use the sealed public-HTTPS
downloader. Redirects are not followed. Non-error 3xx JSON bodies retain Source
behavior; HTTP errors cannot mint a result. Header/write/read stalls use Source's
300-second I/O budget, not a total upload duration deadline.

Only a response with exactly one usable `data[0].url` is selected. There is no
provider task ID, polling API, remote cancellation or synthesized cost. HTTP or
body failure remains unknown. A positive private URL/inline result may accompany
a late error and must be recorded before the owner handles that error. Ordinary
formatting and JSON reject the private Observation, Client and Reference values.
`Observation.PrivateJSON` intentionally exposes only small owner-private facts.

The shared `providerresult` reader streams data URI strings into the bound sink.
The image protocol validates single-output selection before minting a result
capability. Unselected or incomplete candidates stay held. `videoresult` remains
the sole staging/publishing implementation, including local-only selected-summary
recovery; imageprovider imports no execution driver or task store. The owner must
save issued proof before Submit, save the selected provider observation, check
fresh authority, and only then call the common materializer. Root integration and
final user delivery are separate acceptance requirements.

Tests include 144 pinned pure Source AST vectors, real local HTTP request and
response contracts, no POST retry/redirect, late revocation, changed inputs,
cancel/disconnect, and inline output through the existing actual resource library.
An actual fourteen-by-45-MiB synthetic upload produced 880,804,357 HTTP bytes with
approximately 1.06 MiB peak heap growth in the non-race run. It uses no real
credentials, provider service, original user media or target profile.
