package taskstore

// Legacy model interruption maintenance is explicit and offline. Before workers
// are constructed, open the account Store under its normal exclusive process
// lock. Enumerate candidate IDs through the unbounded ControllerBlockers scan;
// never treat the history page's 500-row limit as an account-wide audit.
//
// AuditLegacyModelInterruption is read-only and produces an opaque, root-bound
// proposal. It accepts only stopped protocol-2 ModelOwner tasks with a valid
// interrupted Outcome and positive recorded_at, exact current request/connection
// binding and no precision-review marker. A present issuance proof must match.
// Genuine pre-marker records are eligible for this explicit maintenance action;
// the entire original Task JSON binds the audit, not an inferred new live claim.
// Integration/unknown owners, confirmed completed/failed outcomes, active states,
// malformed proofs and contradictory never-issued proofs stay untouched.
//
// Any active .execution-outcome receipt blocks audit/conversion. First inspect
// and deliver it through the original outcome procedure. This converter does
// not delete, adopt, overwrite or reinterpret an unknown final receipt path.
// A conflicting later confirmation requires separate adjudication, not a broad
// relaxation of immutable Settle. Ordinary Recover never converts old results.
//
// After reviewing the audit summary, ConvertLegacyModelInterruption first writes
// a 0600, rooted, exclusive .model-legacy-interrupted-v1-<id>.json archive/intent.
// It contains the full original Task and the exact original execution_outcome
// JSON bytes (encoded as bytes so whitespace and numeric spelling survive).
// LegacyModelHistory offers only explicit private evidence reads and rejects
// implicit formatting/serialization. The old snapshots may contain secrets.
//
// The same SQL transaction removes the old unknown Outcome representation,
// installs a conservative ever-issued proof plus archive-binding marker and
// appends exactly one review event. Cancellation/interruption, input, connection,
// text and partial result stay intact. Every expected SQL write must affect one
// row. The proof forbids another execution, even if somebody later requeues the
// record. No network, provider query, authorization, active lease or worker is
// created. A later independently authorized real confirmation still goes through
// the existing scope/credential and ordinary immutable Settle procedure.
//
// Any FS failure leaves SQL unchanged. Any rollback/unknown COMMIT leaves the
// archive/intent in place; an independent read-only connection distinguishes the
// durable SQL marker from a failed connection's uncommitted view. Recover calls
// CheckLegacyModelConversions BEFORE FlushOutcomes. Pending, malformed, missing
// or conflicting evidence blocks startup; no automatic conversion/cleanup occurs.
// After repair/restart, ResumeLegacyModelInterruption requires the previously
// reviewed archive SHA and explicitly continues only that exact input. Repeated
// confirmed conversions produce no second event. Keep the original source and
// all archives: there is no GC, deletion or retention release in this API.
