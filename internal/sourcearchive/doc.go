package sourcearchive

// Assets migration archive protocol v1
//
// This component is private maintenance storage. Initialize requires a missing
// target under an explicitly private parent. Open checks its component marker,
// fixed directories and lifetime lock without creating a missing component.
// WriteAssets accepts a live sourceimport plan; report/summary JSON has no power
// to supply archive bytes. VisitArchiveFacts includes every provider table and
// its schema/columns, every SQLite typed row, the old migration ledger, all
// owners, global rows and unknown tables. Identifier and TEXT/BLOB bytes retain
// base64 encoding; integers do not pass through float64. This is a table-fact
// archive, not a physical SQLite backup or a trigger/view/index backup.
//
// Storage is owner-only (0700 directories and 0600 files). Framed facts stream
// through bounded buffers into an exclusive stage. Each table has an exact
// schema hash/row count; the manifest binds total counts, owner classification,
// complete facts hash/byte count, full source fingerprint and first plan/owner.
// The key depends on the full source fingerprint/scope, never an owner subset.
// A second owner's live plan may reuse that same verified full-source archive;
// its receipt keeps the original provenance and never claims account activation.
//
// Intent precedes source streaming. Complete byte/hash verification and another
// live-source check precede exclusive directory publication. Verify and
// LookupAssets fully re-read the completed archive, including after restart.
// Partial stages and intents remain on error, cancellation or source drift.
// No automatic retry of a partial stream, cleanup, overwrite, permission grant,
// hold release, business activation, ordinary upload or serving route exists.
// A pending intent returns ErrPending and requires explicit later maintenance.
// This first version deliberately does not resume partial streams. Publication
// acknowledgement failure may leave a complete target; query it, never recopy.
// A receipt accompanying an error is retained evidence, not success of that
// call's source-validation boundary. No cross-filesystem ACID claim is made.
//
// Trusted migration orchestration must require this archive proof together with
// independent provider business closure before activation. Custody aliases,
// current reference pins and application grants have separate owners/protocols;
// neither historical rows nor unknown-state records become current permissions.
