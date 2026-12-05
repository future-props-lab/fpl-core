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
[http-evidence.json](../apphost/mediarender/testdata/http-evidence.json). It contains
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
