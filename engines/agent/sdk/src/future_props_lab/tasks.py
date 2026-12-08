"""Core's common task protocol; retries require the original durable receipt."""

from .encoding import UNSET
from .generated import models


class Tasks:
    def __init__(self, client):
        self._client = client

    def submit(self, body: models.Execution | dict) -> models.TaskOut:
        return self._client._call(
            "POST",
            "/v1/tasks",
            parameters=[],
            body=body,
            media_type="application/json",
            response_type=models.TaskOut,
        )

    def get(self, task_id: str) -> models.TaskOut:
        return self._operation(task_id, "GET", "")

    def cancel(self, task_id: str) -> models.TaskOut:
        return self._operation(task_id, "POST", "/cancel")

    def reconcile(self, task_id: str) -> models.TaskOut:
        return self._operation(task_id, "POST", "/reconcile")

    def continue_agent(
        self, task_id: str, body: models.AgentInput | dict
    ) -> models.TaskOut:
        return self._operation(task_id, "POST", "/input", body)

    def _operation(self, task_id, method, suffix, body=UNSET):
        return self._client._call(
            method,
            "/v1/tasks/{task_id}" + suffix,
            parameters=[("task_id", "path", task_id)],
            body=body,
            media_type="application/json",
            response_type=models.TaskOut,
        )


class AsyncTasks:
    def __init__(self, client):
        self._client = client

    async def submit(self, body: models.Execution | dict) -> models.TaskOut:
        return await self._client._call(
            "POST",
            "/v1/tasks",
            parameters=[],
            body=body,
            media_type="application/json",
            response_type=models.TaskOut,
        )

    async def get(self, task_id: str) -> models.TaskOut:
        return await self._operation(task_id, "GET", "")

    async def cancel(self, task_id: str) -> models.TaskOut:
        return await self._operation(task_id, "POST", "/cancel")

    async def reconcile(self, task_id: str) -> models.TaskOut:
        return await self._operation(task_id, "POST", "/reconcile")

    async def continue_agent(
        self, task_id: str, body: models.AgentInput | dict
    ) -> models.TaskOut:
        return await self._operation(task_id, "POST", "/input", body)

    async def _operation(self, task_id, method, suffix, body=UNSET):
        return await self._client._call(
            method,
            "/v1/tasks/{task_id}" + suffix,
            parameters=[("task_id", "path", task_id)],
            body=body,
            media_type="application/json",
            response_type=models.TaskOut,
        )
