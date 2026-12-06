# Scoped connections between independent application accounts

`apphost.ApplicationConnections` lets a receiving application approve a named
source application/account for a provider-defined scope. It exports a random
connection credential only. Receiving Core sessions, signing keys and application
pairing credentials stay in the receiving application's private root.

The receiving provider supplies its own scope canonicalizer and registers only
the declared capabilities. Approval requires a current local browser principal,
write authority and CSRF; existing connections, plugins and peers cannot create
connections. The original browser authorization is captured with
`BackgroundJobAuthorization`, refreshed against the receiving `Runtime.Jobs`
before every operation and publication. Different source and receiving account
IDs remain different. A new login does not silently replace an unknown job's
original connection.

`POST /v1/app/connections` returns the one-time credential and public connection
metadata. `DELETE /v1/app/connections/{id}` revokes an owned connection. The
receiver stores only the connection token hash, alongside its own private
original-session proof. Grants expire with that original session; expired or
revoked connections fail closed and preserve undecided operations.

Incoming service calls use `Authorization: Bearer <credential>` plus
`X-FPL-Source-Account`. Cookie, Origin and Sec-Fetch-Site are rejected. The
provider must enforce its canonical scope before accessing a destination or
reading large bodies. `Authenticate` returns only the receiving owner, approved
source identity, scope and a fresh-authority callback; it creates no browser
principal or general peer grant.

Use `EditorBarrier.AdmitConnection` for connected writes; connected clients
cannot claim editor save leases or browser flush exceptions. Read-only status
remains available during a save barrier. `AdmitIncoming` bounds concurrent
write streams to two; callers retain their bodies and must not retry an
uncertain write automatically.

The first provider is Visual's Video segment handoff. Its exact scope,
paths/framing, original-copy IDs, target CAS, durable receipts and status-only
reconciliation are documented by that provider in
`visual-workshop/docs/video-segment-handoff-go.md`. The public original store
uses `StageVisualSegmentFile`, `InspectVisualSegmentBatch` and
`SettleVisualSegmentBatch`; staged files are invisible, complete manifests are
verified, and publication advances the destination canvas reference projection
only after the provider's durable commit decision. Reads/restarts never publish
or erase an unknown batch.

This library does not create a connection at startup or share credentials
between roots. The provider's business transaction remains responsible for the
scope, original decision, target fence, canvas/output changes and exact receipt.


Validation (2026-12-06): the full `-race` checks for apphost, assets and
protocol passed. `applicationWebHandler` forwards only the declared internal v1
prefix to provider authentication even when a SPA web root is installed; unknown
private prefixes return 404. A real HTTP test covers browser approval, separate
source identity, credential rejection, authenticated JSON and static-page fallback.
Visual's provider tests cover transaction/CAS/unknown-decision boundaries; the
Video-owned two-account browser run `2026-12-06T14-28-06-274Z-f0006de9` passed with
Core `36fe809` and Visual `45e2f6d`, including actual MP4 copies/decoding and a lost
commit response reconciled through status only. Human screenshot review remains
pending. Real accounts were not connected by these isolated tests.
