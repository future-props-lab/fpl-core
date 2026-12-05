# Historical source originals

`Service` reads only `source-imported-original / old AssetID / revision 0 /
historical`. It neither creates a custody projection nor treats a missing local
file as authorization to search custody.

The composition root supplies `OpenReader(context.Context, Scope)` and an
explicit positive `MaxBytes`. The factory resolves canonical identity to the
verified source owner and constructs `custody.ScopedReader` with the actual
provider receipt, activation/component gate and historical policy. There is no
default factory, owner mapping or production root. Missing configuration is 503.

`httpapi.SourceOriginals` installs two authenticated application-service routes:

- `GET /v1/applications/{application}/source-originals/{asset}`
- `GET /v1/applications/{application}/source-originals/{asset}/content`

They use the existing service Bearer credential and `X-FPL-User-Session` carrying
the original browser or independently paired plugin Core session. Both remain
fresh, app-audience scoped and bound to the active account grant. Cookie/Origin
service impersonation, unclassified sessions, query overrides and Range are
rejected. No caller-supplied owner or physical path is accepted. Metadata schema
1 contains only the asset/application, immutable original descriptor and fixed
historical baseline; it contains no private owner mapping, source rows or paths.

Custody performs full SHA/length/format-proof and file-version checks. This
service reopens through that same scoped reader before/after serving, compares
the immutable projection and held FD version including ctime, and closes the
lease on failure. It does not normalize SVG or promote an unvalidated archive.
After content headers have been written, errors abort the stream instead of
appending a JSON problem to original bytes. Responses are `no-store`.

The public SDK exposes `SourceOriginal(..., maxBytes)` and
`CopySourceOriginal(..., expected, maxBytes, dst)`. Copy checks metadata before
and after the transfer, exact descriptor headers/length and full SHA. It makes
no explicit retry or write. The destination is provisional until nil is
returned; callers must never publish, cache as authoritative or serve partial
bytes after any error. Large output should be a private temporary file, then
the consumer may serve its own authorized Range response from the verified FD.

Synthetic acceptance uses real custody SQL/files, actual ordinary Core users,
browser/plugin sessions, real loopback HTTP and the public SDK. It covers a
greater-than-1MiB PNG with complete byte equality, cross-owner/application and
audience rejection, account grant/service/session/component revocation,
late revocation after partial delivery, unverified PNG rejection and missing
factory. SDK faults cover wrong SHA/length/descriptor/schema, truncation,
trailing JSON, changed final metadata and redirects without following them.
This proves the component, not installation of a real custody root or completion
of a historical migration. No source originals or real accounts are used.

The application-side `apphost.ImportedOriginalReader` implements the explicit
`assets.ImportedOriginals` port. Its provider-owned `Binding` callback must verify
the application's committed import receipt against the complete current asset
row and immutable `protocol.SourceOriginal`. Only storage version 3 is accepted.
The adapter preserves `apphost.Current`'s original browser or plugin token,
rechecks that principal and the binding, and uses the public Core SDK to obtain
verified bytes. There is no replacement login or custody-path access.

Each transfer uses an exclusive 0600 temporary FD in an explicitly configured
existing 0700 directory. Its temporary name is removed before remote IO starts.
Exact length and full SHA are checked independently, then current authorization
and the provider binding are checked again. Only that verified descriptor is
returned; errors, cancellation and process exit leave no reusable byte cache.
The caller closes it after serving. This port is not automatically installed in
an application and does not supply the missing provider import receipt or final
activation authority.
