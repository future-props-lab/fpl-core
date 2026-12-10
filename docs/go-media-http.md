# Shared image thumbnail and Thought cover evidence

The first HTTP batch uses the same authorized `apphost/mediarender` implementation
for ordinary image thumbnails and community raster covers. It does not implement
video/audio/PDF previews, paid generation, or a formal installation.

| Provider | Exact verified revision |
| --- | --- |
| Core | `c7c325947dabf0f6a390f3b540cadaf4780a0ec1` |
| Presentation | `64f49c544102db61ca86b2b252cc9ac36ddfcb54` |
| Thought | `2d8d1ef5bf7d7af307df9733596d6ef794d71ac4` |

Core HTTP implementation is `a660136`, Presentation wiring `64f49c5`, and Thought
article-scope lease/cover wiring `2d8d1ef`. The media interpreter was independently
prepared from the committed `engines/media/uv.lock` (CPython 3.13.15, Pillow
12.3.0). It did not reuse Presentation's codec environment. Source image vectors
execute the maintained raster function and retain complete expected WebP SHA256.

The actual three-service run passed 41 checks with no route mocks, models or paid
providers. Both applications uploaded the 16 synthetic Source PNG/JPEG/GIF
originals, requested thumbnails through public HTTP, matched complete derived
SHA256, independently decoded real WebP dimensions/alpha/pixels, and checked
HEAD, ETag/304 and unchanged original bytes. Sizes 128/320/640/1280 were exercised;
invalid size/page requests returned 422. PNG opacity and GIF first-frame pixel
expectations were independently read from the actual source original, rather
than guessed from a fixture name. JPEG EXIF orientation and no-enlargement were
also retained.

A separately registered ordinary Core account completed application SSO, read
four published Thought raster cover sizes and conditional HEAD, then received
404 for a previously cached URL after the owner unpublished through public CAS.
After explicit republishing with SVG, three size requests returned exact original
SVG bytes and sandbox CSP; an invalid size remained 422. Community SVG is not
silently rasterized or normalized a second time. Omitted size keeps the original.

Storage/HTTP negative regressions additionally cover original article A being
revoked while article B still references the same file, publication/article
revision changes, viewer revocation, complete asset metadata changes and same-path
FD replacement. Old leases retain the initial article evidence and the original
allow-draft flag. Rendering and identity calls hold no full Store or SQL lock.
Missing configured engines/dependencies return 503, and a requested thumbnail is
never answered with a disguised original or placeholder.

The sanitized machine-readable record is
[http-evidence.json](../packages/go/apphost/mediarender/testdata/http-evidence.json). It contains
only synthetic case names, hashes, pixel measurements, committed revisions and
cleanup outcomes. No account token, cookie, private configuration, source path or
personal resource is included. The original ignored local run identifiers are
`go-pages-vsvch87a` (37 checks) and `go-pages-8icayius` (41 checks); earlier fixture
assertion failures remain in the local test logs.

All three services were stopped using their public provider CLI with
`running=false`, `ready=false`, and `pid=0`. The Core fixture used an explicitly
flagged development bootstrap only to provision synthetic accounts; the cover
reader was a separately registered ordinary user. This is not evidence for
production bootstrap, installed native payloads, browser screenshots or human
approval. Those checks remain separate.


## Verified tool payload and video HTTP batch

Core `f9efb9a509984243ca39bfba49e7f9a42e40da0b`, Presentation
`5a27baf8f90987b58b44ce253d66cd9aa86bd5da`, Thought
`5b64e344e813402741c28b9373181bc97a23efca` and workspace builder
`d4b020ed2f4b5b4264ba36af3c07ff3075a2e267` were fixed for this independent
candidate run. Both application frontends were rebuilt from their committed
sources and exact shared UI pin `81e9425cfa03ec2027c82f229c86d2ca2d4633bc`.
Only these two provider service archives were built, not all five packages.

Each immutable payload contains the locked shared media environment and its
verified `media/bin/ffmpeg` and `ffprobe` closure. Presentation also retains its
separate presentation codec environment. Actual `prepareNativeProgram` unpacked
and checked the inventories and ran fixed CPython 3.13.15/locked uv preparation
against an offline cache, using a private managed interpreter clone. No
application borrowed another application's virtual environment. Each tool
closure has 21 Mach-O files and 123 non-system dependency edges; complete file
SHA256, relocated `@loader_path` links and strict code signatures were verified.
Only verified same-payload paths are passed as `FPL_MEDIA_ENGINE_TOOL_DIRECTORY`;
Host and legacy overrides are masked. Existing Agent/Video launch rules remain.

The actual Core and two native application processes completed public SSO and
uploaded eight synthetic videos each: MP4/MOV/WebM/Matroska, short and long.
All four size variants matched the Source's complete WebP SHA256, dimensions and
independently decoded pixels (64 combinations), including seek-to-second-1 and
short-clip fallback-to-0 behavior. HEAD/conditional 304 used the live authorized
path and complete originals stayed unchanged. Moving only the disposable
candidate's configured FFmpeg out of place produced a real 503 in each
application (2 additional checks); it never returned an original or placeholder.
All three processes then returned stopped/ready-false/pid-zero via public CLI.
No route mocks, model calls or paid tools were used.

Payload SHA256:

| Provider | SHA256 |
| --- | --- |
| Presentation | `bcf72de4d9a887370965acf26331f6d1322142a253b51595f816b59520e7a520` |
| Thought | `8a31c5ba31d3601a77a400b089c19c373e5faca67112044bece91def4780399e` |

The sanitized full API record is
[native-payload-http.json](../packages/go/apphost/mediarender/testdata/native-payload-http.json).
TestWithProof run `2026-12-05T13-15-39-593Z-0d739336` passed with selected API
criterion evidence complete and current. Its parent
`2026-12-05T13-14-49-383Z-070868b5` records the fixture's initial `.local` data
root being correctly refused by native launch; the fixture moved to a private
`.runtime` acceptance root without weakening the product rule. The unstarted
parent application was separately confirmed stopped; historical failure was not
rewritten. Node build/public consumer and 14 regression tests passed; Python
builder tests cover both applications with and without a declared tool closure.

The local integration harness is ignored, so TestWithProof's Git snapshot is
marked limited; exact provider/UI commits, artifact SHA and runner file SHA are
recorded separately. This is a disposable candidate preparation/API result,
not a formal installation or production first-admin proof (synthetic setup used
explicit development local-session bootstrap). It supplies no new browser
screenshots and does not approve existing human review. Audio and PDF previews
remain outside this video batch.
