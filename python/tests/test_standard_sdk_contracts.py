"""The public Python SDK consumes the same common protocol as the Go client."""

import asyncio
import hashlib
import json
import subprocess
import sys
from pathlib import Path

import httpx
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "engines/agent/sdk/src"))
from future_props_lab import AsyncClient, Client
from future_props_lab.generated import models


def output(status="waiting_input"):
    return {
        "id": "original",
        "request": {
            "request_id": "once",
            "application_id": "core",
            "session_id": "",
            "kind": "agent",
            "capability": "chat",
            "connection_id": "remote",
            "model": "custom",
            "prompt": "hello",
            "parameters": {},
            "resource_ids": [],
            "tools": [],
        },
        "status": status,
        "progress": 0,
        "text": "answer",
        "result": None,
        "error": None,
        "created_at": 1,
        "updated_at": 1,
        "provider_task_id": "remote-task",
        "can_resume": True,
    }


def test_public_sdk_new_protocol_types_and_retired_surface():
    for kind in ["openai", "openai_responses", "a2a"]:
        assert models.ProviderIn(kind=kind, name="custom", expected_catalog_revision=0).kind == kind
    request = models.Execution(
        request_id="once",
        application_id="core",
        messages=[
            models.HistoryMessage(
                role="user", parts=[models.ContentPart(type="image", resource_id="image")]
            )
        ],
    )
    assert request.resource_ids == [] and request.parameters == {}
    assert request.messages[0].parts[0].resource_id == "image"
    with pytest.raises(ValueError):
        models.Execution(request_id="once", application_id="core", capability="voice")
    with Client(
        base_url="http://fixture",
        transport=httpx.MockTransport(lambda r: httpx.Response(200, json=output())),
    ) as client:
        assert not hasattr(client.testing, "realtime_options")
        assert not hasattr(client.models, "attach_local_model")
        assert not hasattr(client, "realtime")
        assert client.tasks.get("original").status == "waiting_input"


def test_sync_sdk_loss_does_not_retry_and_continuation_is_structured():
    calls = []

    def handle(r):
        calls.append(r)
        if r.url.path == "/v1/tasks":
            raise httpx.ReadError("lost response")
        assert json.loads(r.content)["request_id"] == "reply-once"
        return httpx.Response(200, json=output("waiting_auth"))

    with Client(base_url="http://fixture", transport=httpx.MockTransport(handle)) as client:
        with pytest.raises(httpx.ReadError):
            client.tasks.submit(models.Execution(request_id="once", application_id="core"))
        assert len(calls) == 1
        task = client.tasks.continue_agent(
            "original",
            models.AgentInput(
                request_id="reply-once",
                text="next",
                parts=[models.ContentPart(type="data", data={"approved": True})],
            ),
        )
        assert task.status == "waiting_auth" and calls[-1].url.path == "/v1/tasks/original/input"


def test_async_sdk_uses_original_task_and_no_get_body():
    async def run():
        def handle(r):
            assert r.method == "GET" and not r.content
            return httpx.Response(200, json=output())

        async with AsyncClient(
            base_url="http://fixture", transport=httpx.MockTransport(handle)
        ) as client:
            assert (await client.tasks.get("original")).id == "original"

    asyncio.run(run())


def test_protocol_generation_is_idempotent():
    paths = [
        ROOT / "engines/agent/sdk/src/future_props_lab/generated" / p
        for p in ["models.py", "resources/models.py", "resources/testing.py"]
    ]
    before = [hashlib.sha256(p.read_bytes()).hexdigest() for p in paths]
    subprocess.run(
        [sys.executable, str(ROOT / "scripts/contracts/generate_sdk.py")],
        check=True,
        capture_output=True,
    )
    assert before == [hashlib.sha256(p.read_bytes()).hexdigest() for p in paths]
