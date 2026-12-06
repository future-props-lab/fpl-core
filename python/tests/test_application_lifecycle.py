from types import SimpleNamespace

import pytest

from dsh_core_worker.application_lifecycle import coordinate, require_admission
from dsh_core_worker.contracts import CoreError, Execution
from dsh_core_worker.store import Store


@pytest.mark.asyncio
async def test_paired_rpc_stops_only_its_scope_and_rejects_foreign_application(tmp_path):
    from dsh_core_worker.bridges import Bridge, Bridges
    from dsh_core_worker.runtime import Runtime

    async def host(*args):
        return False  # The application is not executing queued work yet.

    async def notify(*args):
        pass

    runtime = Runtime(tmp_path, host, notify)
    bridges = Bridges(SimpleNamespace())
    bridges.runtime = runtime
    bridge = Bridge("paired-owner", None)
    bridge.applications["thought"] = {}
    own_scope = bridges.scope(bridge.id, "thought")
    own, _ = runtime.store.admit(
        Execution(request_id="own", application_id=own_scope, model="test"), {}
    )
    other, _ = runtime.store.admit(
        Execution(request_id="other", application_id="another-app", model="test"), {}
    )
    runtime.schedule(own["id"])
    try:
        with pytest.raises(CoreError):
            await bridges.invoke(
                bridge,
                "application.lifecycle",
                {"application_id": "another-app", "action": "stop", "operation": "uninstall"},
            )
        receipt = await bridges.invoke(
            bridge,
            "application.lifecycle",
            {"application_id": "thought", "action": "stop", "operation": "uninstall"},
        )
        assert receipt["blocked"] == []
        assert runtime.store.task(own["id"])["status"] == "cancelled"
        assert runtime.store.task(other["id"])["status"] == "queued"
        with pytest.raises(CoreError):
            runtime.store.admit(
                Execution(request_id="new", application_id=own_scope, model="test"), {}
            )
    finally:
        await runtime.close()


@pytest.mark.asyncio
async def test_owned_queued_task_cancel_and_admission_survive_restart(tmp_path):
    store = Store(tmp_path)
    first, _ = store.admit(
        Execution(request_id="one", application_id="thought", capability="chat", model="test"), {}
    )
    other, _ = store.admit(
        Execution(request_id="two", application_id="other", capability="chat", model="test"), {}
    )

    async def dispatch(method, params):
        assert method == "task.cancel"
        return store.update(params["id"], status="cancelled")

    runtime = SimpleNamespace(store=store, dispatch=dispatch)
    result = await coordinate(runtime, "thought", "stop", "operation")
    assert result["blocked"] == []
    assert store.task(first["id"])["status"] == "cancelled"
    assert store.task(other["id"])["status"] == "queued"
    with pytest.raises(CoreError):
        require_admission(store, "thought")
    assert (await coordinate(runtime, "thought", "stop", "operation"))["blocked"] == []
    store.db.close()
    runtime.store = Store(tmp_path)
    with pytest.raises(CoreError):
        require_admission(runtime.store, "thought")
    await coordinate(runtime, "thought", "resume", "operation")
    require_admission(runtime.store, "thought")
    runtime.store.db.close()


@pytest.mark.asyncio
async def test_running_remote_cancel_is_not_a_stop_proof(tmp_path):
    store = Store(tmp_path)
    task, _ = store.admit(
        Execution(request_id="one", application_id="thought", capability="chat", model="test"), {}
    )
    store.update(task["id"], status="running", provider_task_id="remote-123")

    async def dispatch(method, params):
        return store.update(params["id"], status="cancelled")

    runtime = SimpleNamespace(store=store, dispatch=dispatch)
    result = await coordinate(runtime, "thought", "stop", "operation")
    assert result["blocked"][0]["kind"] == "remote_result_unconfirmed"
    assert (await coordinate(runtime, "thought", "stop", "operation"))["blocked"]
    with pytest.raises(CoreError):
        await coordinate(runtime, "thought", "resume", "different-operation")
    store.db.close()
