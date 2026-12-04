# Account file reads

`Service` receives resource and folder read ports; HTTP and the public Go SDK use the same `protocol.LibraryPage` projection. The Core-owned repository reads every retained resource (without the legacy 500-row cap), hidden-resource decisions, and existing hierarchy metadata. It never opens another application's database.

An existing `file-library.sqlite3` must match the registered Python `core-file-library/file-library-v1` history and checksum. Reads preserve folder links, renamed entries, revision and timestamps. A corrupt or ambiguous hierarchy fails; it is not replaced with an empty database. Fresh native profiles with no hierarchy overlay still list their real Core resource facts. Hierarchy mutation, archives and migration are separate capabilities and are not advertised by this read-only adapter.

Applications provide their own owner-scoped project projection through `apphost.ProjectFileBrowser`; Presentation uses its authoritative `Document.AssetIDs` for references. The app host forwards the current app-audience session to Core SDK reads and rechecks that session after reading. DSH application Bearer credentials cannot access these shared Core management paths.

Content reads resolve the same visible library entry before opening an immutable resource. Native and embedded HTTP adapters share the MIME/download/sandbox policy. The embedded adapter uses public SDK chunks, verifies each immutable receipt and the complete SHA256 while writing a private temporary file, then rechecks visibility, revision and audience authorization before serving Range responses. Partial or unverified content never reaches the browser. The bounded in-memory `ResourceBytes` convenience API delegates to this same copy validator.

`WriteService` validates finite public mutations and delegates to a replaceable transactional repository. Pure hierarchy rules live in `change.go`/`apply.go`; the storage adapter implements source selection and persistence. Folder create/rename/move/remove and entry rename/move/hide retain exact revisions, Unicode duplicate checks, parent-cycle protection and nonempty-folder protection. Entry removal only hides the library presentation; immutable originals and existing task/project references remain.

Native hierarchy changes use a single owner-store transaction. An existing original hierarchy is updated in its checked original SQLite transaction, preserving opaque folder metadata and source fields. The owner-store transaction prevents a competing native source from being selected concurrently; no write initializes or upgrades the original library. Ambiguous commit acknowledgements remain errors. Clients must inspect the current revision before retrying; the SDK does not automatically replay writes. Archives and multipart import remain separate capabilities.

Embedded uploads use the finite `/v1/core/rpc` adapter for `resource.upload.begin/append/status/finish/abort` only. The caller supplies no account, session or application override; the current application audience is forwarded through typed public SDK ports. CSRF, strict parameters, bounded base64 segments and the Core upload ownership checks remain in effect. `UploadProgress` lives in the public protocol and the SDK retains its compatible type alias.

`ExportService` prepares a bounded portable inventory through explicit read ports. It retains original insertion order for duplicate-name allocation, separates visible names from immutable receipts, records revisions in a snapshot fingerprint, resolves only the selected subtree, and rejects cycles/missing roots or exceeded transfer capacity. This plan alone does not advertise a working ZIP HTTP endpoint; ZIP assembly and archive import/resume remain separate implementation work.


## Verified ZIP export

`ExportService.Plan` supplies portable display names plus immutable original receipts via the public SDK. `BuildArchive` is the single ZIP builder; its injected copier can use either owned Core resources or the audience SDK. It rejects unsafe/duplicate paths and oversized plans, verifies every byte count and complete SHA256 in a private temporary file, and checks cancellation while writing. Native Core and application gateways re-read the plan fingerprint and verify current authentication before sending the ZIP. Shared HTTP policy returns a private, non-cacheable `files.zip`; partial/corrupt exports are never streamed as successes.

`GET /v1/file-library/folder-export` and application `GET /v1/core/file-library/folder-export` support the existing selected-folder contract. This batch covers export only. Directory/ZIP import and their resumable receipts remain separate work.
