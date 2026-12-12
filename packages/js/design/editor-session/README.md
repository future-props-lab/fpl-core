# Editor session coordination

This library coordinates window lifetime. Each application owns its documents,
autosave schedule, conflict handling, recovery drafts and persistence queues.
It does not inspect business fields, open application databases, or choose an
autosave interval.

Wrap the authenticated application/account in `EditorSessionProvider`, inject
its `EditorSessionPort`, and register a `useEditorSave` callback for each editor.
The callback must wait for the real persistence queue, include edits made while
a request is in flight, and reject on loading, recovery, validation or conflict.
It must not submit paid work. Successful completion is the application's save
receipt. A mounted callback alone does not mean the document is dirty.

Applications expose pending edits through `beforeunload`. The default provider
keeps one window identity registered while the page is mounted, including idle
periods. Writes reuse that identity, so stopping immediately after an input event
still notifies the editor before its autosave timer runs. Explicit close drains
the application's save queue and writes. The provider waits for a React passive
effect in the same root so the saved render can remove its unload guard before
verification. Any remaining guard still blocks shutdown. This wait shares the
original deadline and never resubmits the save. A clean page refresh retires
its old identity. Dirty or saving pages retain it for recovery.

A failed stop resumes every window. A native window's discard decision closes
only that window's identity before requesting an ordinary service stop; other
windows still have to save. A visible read-only dialog does not block saving.
The frontend allows 12 seconds for persistence; the backend allows 20 seconds
for polling, saving and the final acknowledgement.

Only clean retirement proofs are retained in tab storage for retry after a
lost close response. Unknown/disconnected dirty leases are not expired on a
timer. Discard is a separate, explicit operator decision. Save completion,
window closure, and backend task settlement are distinct: a saved window can
still report a task or service shutdown failure without claiming unsaved work.

The desktop runtime and development controller manage processes separately.
Controller records coordinate launchers and may be reclaimed only after their
owner exits. Optional Go owner supervision requests the provider's ordinary
save/task barrier, resumes after refusal, and never implicitly discards drafts
or kills a service. Application-owned CLIs remain the authority for recovery.
The desktop shutdown helper also never sends OS termination signals: consent
to discard an editor draft is not consent to bypass task protection. A failed
shutdown retry restores the editor and reports the original provider error.

Explicit emergency stop is a separate API in the desktop runtime's
`forced-stop` module. `stop --force` or a second Ctrl+C in a new development
launcher selects it; SIGHUP/SIGTERM and ordinary discard do not. It verifies
the application's authenticated service instance, records a private
`go-force-stop.json` intent, then signals only that instance. Replacement
instances are never killed. Initial ownership requires a live authenticated
endpoint. After signalling, a hung cleanup with a closed endpoint can be
terminated only while its captured OS process start identity still matches.
The launcher also closes its owned
window and releases its control record.

On the next exclusive Go application boot, the provider library consumes the
explicit intent once, releases the previous windows' save leases and restores
admission. It retains all task journals and unknown remote results. This is
not evidence that remote work completed and never authorizes resubmission.
