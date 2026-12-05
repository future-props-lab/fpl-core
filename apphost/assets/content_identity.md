# Exact original content identities

`Store.ContentIdentities` is a read-only observation. The provider supplies an explicit existing `ProjectScope`; ordinary originals plus that scope are candidates, other application project columns are excluded. `assetapi.Library.IdentityScope` is required to enable the corresponding POST `/v1/files/content-identities` route. It grants no project writes or execution permits.

Source is `visual-workshop/python/fpl_visual/media/content_audits.py:identities`, `content_fingerprints.py`, and `contracts/asset_library/content_identity.py`. The fingerprint Source file SHA256 is `8c859ec34c3ce60a787770d7af3db4594fec8a3329289d6a04e2393e206359c1`.

The request forbids extra fields and accepts 1–200 string IDs, deduplicating in input order. All seeds must belong to the current owner. Candidate image/video/audio rows have the same owner and a seed byte size. Full original bytes are hashed outside SQL transactions; the key remains SHA256 of UTF-8 `owner:kind:decimal-size:original-sha256`. Equivalent IDs are sorted and include the seed itself. Unsupported-scope or unavailable/changed originals are reported only in `unavailable_ids`; DB/authorization failure is not replaced by an empty result.

Each read uses the held original, unchanged descriptor/ctime and a current metadata/path re-open, plus current authorization before/after I/O and before HTTP delivery. There is no persistent cache, file removal, dedupe decision, original rewrite, schema change or background process in this component.

Tests cover real >1 MiB originals differing only at the tail, identical bytes with different names, another owner/provider scope, missing/symlink/changed metadata and same-size overwrite with mtime restored, request shape, cancellation and HTTP revocation after measurement. Unicode and a value larger than JavaScript's exact integer range are compared with the actual Source AST result.
