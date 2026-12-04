# Application editor sessions

`@fpl/core-ui/lifecycle` owns the public window save protocol. The application injects its authenticated request function and registers its existing persistence queue with `useEditorSave`. This layer contains no project/document/storage rules.

- Mount `EditorSessionProvider` inside authentication, keyed by application/account scope. `/ready` must identify that application and advertise `editor-save-barrier`; only explicitly supported legacy providers may opt in without the capability.
- `sessionPort` validates public DTOs; `sessionController` owns polling, acknowledgement and cancellation; `saveRegistry` is per Provider. `browserInteraction` owns IME/dialog/beforeunload checks and independently leased interaction locks. App save failures remain failures; unknown results never become success.
- App request adapters read `getEditorSessionId(application)` for `X-FPL-Editor-Session`. Only the active registration supplies this header. A stale Provider cannot clear a newer binding.
- Close before revoking credentials with `withClosedEditorSession`. If revocation fails, re-register a fresh lease before allowing more edits. Clean pagehide cancels old polling before keepalive close; closed/uncertain IDs retire and BFCache recovery obtains a new lease. Dirty windows retain the unresolved lease instead of claiming a successful close.
- `useEditorSave` must await actual persistence and reject unresolved conflicts/recovery. A timer or optimistic UI update is not a save receipt. Register loading/recovery blockers until the real editor is ready; file transfers block acknowledgement while active. Existing beforeunload protection remains authoritative after flushing.
- A newly connected window that first observes a pending stop refuses acknowledgement until an explicit resume has allowed recovery. Stale/aborted scopes may finish transport I/O but cannot acknowledge a save.

Run `node --test tests/editor-session.test.mjs` for controller/port/registry races. Public React consumption, StrictMode and two-application isolation are exercised by the workspace consumer tests; native CLI + browser acceptance must additionally prove real document writes and restart persistence.
