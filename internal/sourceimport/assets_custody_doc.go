package sourceimport

// Custody integration order:
//
//   - Obtain a live AssetsSnapshot and private AssetsPlan from the approved
//     frozen source evidence. A JSON summary or closed snapshot is not a plan.
//   - VisitArchiveFacts (or sourcearchive.WriteAssets) to durably archive all
//     typed source tables once, including global and unassigned facts.
//     Preserve unknown intent states/large integers/invalid UTF-8 and old IDs;
//     archive acknowledgement and unclassified/global rows are separate gates.
//   - Explicitly BindCustodyOriginals with that same approved read request.
//     This rechecks the metadata closure and binds a rooted original reader.
//   - CopyCustodyOriginals into an injected trusted target. The adapter must
//     validate the full input binding in LookupCustody and durably retain its
//     own outcomes. It maps only the immutable DTOs, not source DB handles.
//
// Copying does not attest that the separate history archive is complete. Each
// RawHistory is a versioned reference to the plan/source plus the complete typed
// asset row. The complete typed history is streamed once through VisitArchiveFacts,
// never guessed from the planner's conservative Services candidates or repeated
// inside every alias. Copy returns no activation or grant capability. The caller
// must require the independent complete archive/business/target receipts before
// activating an account. Galgame/annotation/motion and unknown/unassigned facts
// remain protected evidence; copying is always quarantined.
//
// Binding and planning read metadata only. Explicit copying fully hashes one
// rooted source FD before target delivery; a target independently validates the
// FD/version/hash as part of its single canonical write. Both use bounded buffers,
// and both leave the FD offset unchanged. Repeated/unknown target receipts cause
// no original open or target submission. On any late drift/error, progress keeps
// the target's actual last receipt, and no following original is opened. Receipt
// lookup/reconciliation remains available at the target even after this source
// capability is revoked. No source original or key is modified or discovered.
