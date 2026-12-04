# Account file reads

`Service` receives resource and folder read ports; HTTP and the public Go SDK use the same `protocol.LibraryPage` projection. The Core-owned repository reads every retained resource (without the legacy 500-row cap), hidden-resource decisions, and existing hierarchy metadata. It never opens another application's database.

An existing `file-library.sqlite3` must match the registered Python `core-file-library/file-library-v1` history and checksum. Reads preserve folder links, renamed entries, revision and timestamps. A corrupt or ambiguous hierarchy fails; it is not replaced with an empty database. Fresh native profiles with no hierarchy overlay still list their real Core resource facts. Hierarchy mutation, archives and migration are separate capabilities and are not advertised by this read-only adapter.

Applications provide their own owner-scoped project projection through `apphost.ProjectFileBrowser`; Presentation uses its authoritative `Document.AssetIDs` for references. The app host forwards the current app-audience session to Core SDK reads and rechecks that session after reading. DSH application Bearer credentials cannot access these shared Core management paths.

Content reads resolve the same visible library entry before opening an immutable resource. Native and embedded HTTP adapters share the MIME/download/sandbox policy. The embedded adapter uses public SDK chunks, verifies each immutable receipt and the complete SHA256 while writing a private temporary file, then rechecks visibility, revision and audience authorization before serving Range responses. Partial or unverified content never reaches the browser. The bounded in-memory `ResourceBytes` convenience API delegates to this same copy validator.
