"""Official ACP SDK transport, with Core's existing event/permission ports.

The small queue bridges the old host callback contract; IDs in this queue are
local receipts. The SDK owns wire JSON-RPC IDs, validation and dispatch.
"""

import asyncio
import json

from acp import RequestError, connect_to_agent
from acp import schema
from acp.utils import model_to_kwargs

from .transport import MAX_BYTES, CliError


class _Callbacks:
    def __init__(self, protocol):
        self.protocol = protocol

    def on_connect(self, _connection):
        pass

    async def session_update(self, session_id, update, **_kwargs):
        await self.protocol.put(
            {
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": update.model_dump(
                        mode="json", by_alias=True, exclude_none=True
                    ),
                },
            }
        )

    async def request_permission(self, session_id, tool_call, options, **_kwargs):
        identity = f"permission-{self.protocol.permission_sequence}"
        self.protocol.permission_sequence += 1
        future = asyncio.get_running_loop().create_future()
        self.protocol.permissions[identity] = future
        try:
            await self.protocol.put(
                {
                    "id": identity,
                    "method": "session/request_permission",
                    "params": {
                        "sessionId": session_id,
                        "toolCall": tool_call.model_dump(
                            mode="json", by_alias=True, exclude_none=True
                        ),
                        "options": [
                            v.model_dump(mode="json", by_alias=True, exclude_none=True)
                            for v in options
                        ],
                    },
                }
            )
            return schema.RequestPermissionResponse.model_validate(await future)
        finally:
            self.protocol.permissions.pop(identity, None)

    async def read_text_file(self, **_kwargs):
        raise RequestError.method_not_found("fs/read_text_file")

    async def write_text_file(self, **_kwargs):
        raise RequestError.method_not_found("fs/write_text_file")


class SDKProtocol:
    METHODS = {
        "initialize": ("initialize", schema.InitializeRequest),
        "session/new": ("new_session", schema.NewSessionRequest),
        "session/prompt": ("prompt", schema.PromptRequest),
        "session/cancel": ("cancel", schema.CancelNotification),
        "session/set_config_option": (
            "set_config_option",
            schema.SetSessionConfigOptionSelectRequest,
        ),
        "session/set_mode": ("set_session_mode", schema.SetSessionModeRequest),
        "session/close": ("close_session", schema.CloseSessionRequest),
    }

    def __init__(self, process):
        self.sequence = self.permission_sequence = self.total = 0
        self.permissions = {}
        self.tasks = set()
        self.queue = asyncio.Queue(maxsize=128)
        self.connection = connect_to_agent(
            _Callbacks(self), process.stdin, process.stdout
        )

    async def put(self, value):
        self.total += len(json.dumps(value, ensure_ascii=False).encode())
        if self.total > MAX_BYTES:
            raise CliError("ACP 输出超过限制")
        await self.queue.put(value)

    async def send(self, value):
        if "method" not in value:
            pending = self.permissions.get(value.get("id"))
            if pending and not pending.done():
                if "error" in value:
                    pending.set_result({"outcome": {"outcome": "cancelled"}})
                else:
                    pending.set_result(value["result"])
            return
        method = value["method"]
        if method not in self.METHODS:
            raise CliError("ACP SDK 不支持此会话方法，请升级兼容适配器")
        name, request_type = self.METHODS[method]
        request = request_type.model_validate(value.get("params", {}))
        kwargs = model_to_kwargs(request, request_type)

        async def invoke():
            try:
                result = await getattr(self.connection, name)(**kwargs)
                if "id" in value:
                    if hasattr(result, "model_dump"):
                        result = result.model_dump(
                            mode="json", by_alias=True, exclude_none=True
                        )
                    await self.put({"id": value["id"], "result": result or {}})
            except asyncio.CancelledError:
                raise
            except Exception:
                if "id" in value:
                    await self.put(
                        {
                            "id": value["id"],
                            "error": {"code": -32000, "message": "ACP request failed"},
                        }
                    )

        if "id" not in value:
            await invoke()
        else:
            task = asyncio.create_task(invoke())
            self.tasks.add(task)
            task.add_done_callback(self.tasks.discard)

    async def read(self):
        return await self.queue.get()

    async def rpc(self, method, params, event):
        self.sequence += 1
        identity = self.sequence
        await self.send({"id": identity, "method": method, "params": params})
        while value := await self.read():
            if value.get("id") == identity and "method" not in value:
                if "error" in value:
                    raise CliError("ACP 请求未确认，请核对适配器、模型和登录状态")
                return value["result"]
            await event(value)
        raise CliError("ACP 连接提前结束，未重发原请求")

    async def close(self):
        for future in self.permissions.values():
            if not future.done():
                future.set_result({"outcome": {"outcome": "cancelled"}})
        for task in tuple(self.tasks):
            task.cancel()
        await asyncio.gather(*self.tasks, return_exceptions=True)
        await self.connection.close()
