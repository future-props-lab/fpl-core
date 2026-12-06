"""Application-scoped admission and stop receipts, separate from remote cancellation claims."""

from .contracts import CoreError


def gate(store, application):
    return store.config("lifecycle:" + application, {}).get("value", {})


def require_admission(store, application):
    if gate(store, application).get("paused"):
        raise CoreError("应用正在停止，请稍后重试", "application_stopping", status=409)


async def coordinate(runtime, application, action, operation):
    if (
        action not in {"stop", "resume"}
        or not isinstance(operation, str)
        or not 1 <= len(operation) <= 100
    ):
        raise CoreError("生命周期请求无效")
    key = "lifecycle:" + application
    current = runtime.store.config(key, {})
    value = current["value"]
    if value.get("paused") and value.get("operation") != operation:
        raise CoreError("另一应用停止操作尚未完成", "revision_conflict", status=409)
    if action == "resume":
        runtime.store.save_config(key, {**value, "paused": False}, current["revision"])
        return {"blocked": [], "paused": False}
    runtime.store.save_config(
        key, {**value, "operation": operation, "paused": True}, current["revision"]
    )
    blockers = []
    # Query all owned tasks rather than a bounded recent history window.
    rows = runtime.store.db.execute("SELECT value FROM tasks").fetchall()
    import json

    for row in rows:
        task = json.loads(row[0])
        if task["request"]["application_id"] != application:
            continue
        status = task["status"]
        if status == "completed":
            continue
        proven = value.get("safe_cancelled", [])
        if status == "cancelled" and task["id"] in proven:
            continue
        # A queued job that never began execution has no remote side effect.
        safe = status == "queued" and not task.get("provider_task_id")
        if status not in {"cancelled", "interrupted"}:
            task = await runtime.dispatch("task.cancel", {"id": task["id"]})
        if safe:
            state = runtime.store.config(key, {})
            known = set(state["value"].get("safe_cancelled", [])) | {task["id"]}
            runtime.store.save_config(
                key, {**state["value"], "safe_cancelled": sorted(known)}, state["revision"]
            )
        else:
            blockers.append({"kind": "remote_result_unconfirmed", "id": task["id"]})
    return {"blocked": blockers, "paused": True, "operation": operation}
