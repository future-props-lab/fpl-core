# Shared conversation attachments

`useConversationAttachments` owns one assistant window’s attachment imports, file list, previews and browser downloads. It uses the assistant’s public routes and record types. The application provides its authenticated request adapter, canonical owner identity, conversation selection, error display and model preference callback. The adapter preserves session, CSRF, build and editor-save headers. Changing services requires a new window or controller.

## Preview modes

- The default `previewMode: "media"` accepts supported images up to 50 MiB. Known image extensions supply the MIME type only for a missing or generic binary content type. Supported text files use strict UTF-8 decoding and a 1 MiB limit.
- Audio annotation and Galgame use `previewMode: "text"`. They display all formats as text, replacing malformed UTF-8 sequences and never creating an image URL. A listing or response over 1 MiB produces `预览文件不能超过 1 MiB`.

The hook checks the listing before requesting a preview and counts response bytes while reading. It stops the stream on overflow or dismissal. Preview URLs are revoked on replacement, dismissal or teardown. Download URLs have a 30-second grace period for the browser to consume the file. A failed click or a change of scope releases them immediately.

## Selection and imports

The application owns permissions, draft references, busy state, `captureSelection` and `selectionSignal`. Opening another file supersedes the pending preview. Closing the list cancels the list read independently so a preview opened from that list can continue. Changing the owner or conversation and unmounting the window cancel pending reads. Both the captured selection and the active batch guard against late import receipts.

Files are imported sequentially with a 50 MiB per-file limit. A draft first creates one conversation. The application preserves its model preference and synchronously adopts the new selection. The hook then captures the new selection before continuing. It checks the shared reference limit against the latest references and this batch’s newly added keys. Previously successful references survive a later file failure.

An already dispatched creation or import POST is never aborted or automatically replayed. The server may retain the file after the user changes conversations or the draft reaches its reference limit. A stale receipt cannot attach the file to a replacement draft or clear its busy state.

## Verification

From `web/`, run `CORE_TEST_BROWSER_CHANNEL=chrome pnpm exec playwright test e2e/assistant-attachments.spec.ts`. This component fixture uses synthetic responses, including reads that ignore abort. It covers preview limits, URL cleanup, list dismissal, owner and conversation changes, unmounting, serial imports, duplicate clicks and changing reference capacity. Real authenticated file transfers require separate workspace integration tests.
