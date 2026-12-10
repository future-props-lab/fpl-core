# Original background actors

An application can call `Principal.CaptureBackgroundJob(ctx)` after normal Host
routing has authenticated a browser or its own writable DSH pairing. It returns
an opaque `BackgroundJobAuthorization`, not another session. Peer assertions,
readonly plugins and unclassified keys cannot create a job actor.

Keep the original `Principal.Token` separately in private application job
storage. `PrivateJSON` stores only the exact original identity and pairing
binding. The ordinary JSON/fmt surfaces expose neither tokens nor the private
binding. `RestoreBackgroundJobAuthorization` reconstructs metadata only.

Before every external IO or result publication, call
`proof.Refresh(ctx, runtime.Jobs, originalToken)`. The runtime is bound to the
provider's configured Core client and local pairing. Core introspection must
confirm original account, role, session ID, kind and audience; the private owner
mapping is checked again. Plugin jobs additionally require the same current
pairing digest and writable independent plugin session, before and after Core
verification. Rotation, revoke, readonly changes and replacement browser tokens
cannot authorize an old unknown job.

The existing browser-only `JobAuthorization` is unchanged. This capability does
not create a job queue, authorize a model request, bypass approvals, extend an
expiry, cancel a task or permit replay. Those remain owning use-case decisions.
