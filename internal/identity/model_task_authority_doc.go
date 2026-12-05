package identity

// Model task authorization references are internal persistence IDs. After the
// normal Cookie/app-session boundary authenticates a Session, the caller derives
// ModelTaskCredential(session), freshly verifies it, and binds it using the
// server-owned taskstore credential context. A typed public Execution request
// supplies no credential-ID field. Neither its session_id nor nested parameters
// may replace that context. This helper performs no HTTP parsing and deliberately
// cannot supply Digest when Session is decoded from public JSON (json:"-").
//
// The v1 ID contains only a SHA256 session digest and immutable owner/audience/kind
// labels. It is not encrypted or secret; it must still stay out of public Task
// output. It is not accepted as an HTTP bearer credential or as a browser actor.
// Role, raw token, CSRF, HTTP request and password proof are never persisted here.
// A complete ID is not self-authorizing: the identity database is rechecked.
//
// AuthorizeModelTaskCredential uses one SQL read snapshot to verify the exact
// session digest, owner, audience, original browser/plugin kind, expiry, active
// account, cleared must-change-password condition and live original app grant.
// Unknown/unclassified kinds and provenance drift fail closed. Core audience
// needs its ordinary Core session; app audience additionally needs registration
// and grant. This applies no administrator or recent-password requirement to
// ordinary model work, and a plugin remains a plugin for all other operations.
//
// ModelTaskAuthorizer routes reserved model-session references to this verifier
// and genuine other IDs to the existing Keys.AuthorizeTask fallback unchanged.
// Malformed/unknown-version model-session IDs never fall through. The closure
// holds only Store/fallback; it must not capture a request, bearer token or CSRF.
// The caller must run it before paid dispatch and every further external I/O;
// a fresh check cannot retrospectively cancel a request already sent. Revocation
// therefore stops future work while its actual result/unknown receipt is retained
// independently by the execution owner. These files introduce no new schema,
// session issuance, impersonation or execution authority.
