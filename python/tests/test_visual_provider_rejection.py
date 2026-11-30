from types import SimpleNamespace

import pytest

from dsh_core_worker import models
from dsh_core_worker.contracts import CoreError


@pytest.mark.asyncio
async def test_visual_provider_rejection_is_reported_without_an_automatic_retry(monkeypatch):
    calls = []

    async def reject(*args, **kwargs):
        calls.append(kwargs)
        raise ValueError("AutoDL 请求失败（HTTP 400）: 工作流不可用")

    monkeypatch.setattr(models, "submit_visual_generation", reject)
    task = dict(id="task", provider_task_id="", result_url="", connection=dict(payload={}))
    request = SimpleNamespace(model="motion", application_id="visual")
    with pytest.raises(CoreError, match="工作流不可用") as error:
        await models.Models(None, None, None).generate(task, request, {}, None, None)
    assert error.value.code == "generation_rejected"
    assert len(calls) == 1
    assert task["provider_task_id"] == ""
