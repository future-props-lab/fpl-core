# Reading imported originals

Use `New(Config{...})` and attach the resolver with
`assets.Store.WithImportedOriginals` when a store has explicit
`assets.ImportedStorageVersion` rows. Ordinary local files keep their own
reader. Startup requires an existing private cache root and a positive byte
limit. The resolver never searches historical paths or another application's
database.

- Supply the owning application's verified `SourceBindings` lookup. For
  example, Visual keeps its own `visual-source-original-binding-v1` receipts,
  projections and checks. Sharing the reader does not migrate receipt keys.
- Bind `SubjectProvider` to the host's fixed application, current account,
  verified historical owner, original user session and fresh authorization
  check. Pass the Core SDK as `CoreOriginals`. Never derive the application
  from the requested asset or exchange an app credential for a user session.
- Keep the schema-1 `Binding` encoding stable. Its exact JSON bytes participate
  in both persisted receipts and cache filenames. The locator is a fingerprint
  identifier, never a path. Display name, folder and revision can change
  independently of the physical original.

Every open checks current authority, binding and Core metadata. Cache paths
partition by application, account, historical owner, asset and complete binding.
A hit still requires a private regular file, exact length, complete SHA-256 and
stable descriptor version. Authorization and metadata are rechecked before
returning the owned descriptor at offset zero. The Assets store then rereads
its row. The caller must close the file.

A miss streams the bounded SDK copy through the toolkit's private preparation
helper. Publication requires verified bytes and a fresh binding and authority
check. A concurrent winner must verify before reuse. An unsafe or corrupt
prior file stays untouched and the read fails. Cleanup removes only the
current call's preparation file.

Resolver tests use private temporary files and a simulated SDK. The owner
tests its own receipt lookup and service assembly separately.
