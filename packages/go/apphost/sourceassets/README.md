# Reading imported originals

For provider startup, pass the fixed bindings and policies to
`workshop.OpenLibrary`. It verifies the SDK application, opens the matching
Assets store and only attaches a resolver for explicit imported rows. Native
libraries do not need a cache. The host supplies the current principal for
each read.

For a custom assembly, use `New(Config{...})` and attach the resolver with
`assets.Store.WithImportedOriginals` when a store has explicit
`assets.ImportedStorageVersion` rows. Ordinary local files keep their own
reader. Startup requires an existing private cache root and a positive byte
limit. The resolver never searches historical paths or another application's
database.

- Supply the owning application's verified `SourceBindings` lookup. The
  shared `SourceOriginalBindings` store uses the application's own Assets
  connection, application ID and service. The default receipt kind is
  `fpl-source-original-binding-v1`. Visual sets both fields of `ReceiptFormat`
  to retain its `visual-source-original-binding-v1` namespace and UTC
  microsecond layout. Configure the same format at import, publication and
  runtime. Never choose it from a request or fall back to another namespace.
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

The offline importer retains the provider's original row and projection.
The application supplies its staging and source checks. Initial publication
checks the distinct folder, link, reference set, pin and asset keys against
the owning account. An existing pin is identified by both set and asset.
Organization changes after publication may advance the revision, rename a
file or move it to a folder. A revision rollback or a change of project,
owner, application or physical content invalidates the binding.

Resolver tests use private temporary files and a simulated SDK. The storage
tests include synthetic, frozen v1 bytes. Each application verifies its
receipt namespace and service assembly separately.
