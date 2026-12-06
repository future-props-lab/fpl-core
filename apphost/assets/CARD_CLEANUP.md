# Visual card cleanup

`Store.InspectVisualCardFile(ctx, owner, id, refresh)` supplies the deletion
preview with read-only original metadata and current reference protection. It
requires the Visual policy and refreshed account authority before and after
the read. Missing/foreign originals reveal no metadata; files owned by another
workshop or protected by current/prepared/history pins remain skipped. This is
a preview hint: it does not reserve a version or authorize later deletion.

`Store.RemoveVisualCardFile(ctx, owner, id, expectedRevision, refresh)` is an
explicit provider call for an existing, durable Visual cleanup reservation.
The store must declare the `visual` reference policy. The application owns the
cleanup request, card decision, pending reservation and reference delivery.

The method checks current account authority inside the metadata transaction,
the original revision, other workshop placement and all current/prepared/history
reference pins. Changed or referenced files return `skipped`; unavailable or
unconfirmed writes return an error without an acknowledgement. A successful
metadata removal creates the ordinary recoverable file-deletion journal in the
same transaction. Retrying an already absent file returns `deleted` without a
second journal entry. Imported bytes retain the immutable custody deletion rule.

This does not remove cards, unlink live documents, release unknown reference
outcomes, or start a background cleanup on read. Callers must preserve their
pending reservation across a lost response and reconcile it on explicit retry.
