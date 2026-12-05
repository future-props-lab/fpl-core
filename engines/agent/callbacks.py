"""One bounded, private callback transport shared by professional engines."""
import asyncio
import json
import os
import stat
from pathlib import Path
from fpl_agent_engine.runtime.operation_errors import OperationError

MAX_MESSAGE = 2 * 1024 * 1024

def private_path(path, *, socket=False):
    root = Path(path)
    info = root.lstat()
    valid_type = stat.S_ISSOCK if socket else stat.S_ISDIR
    if not root.is_absolute() or root != root.resolve() or not valid_type(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError("invalid private engine boundary")
    return root

class Callbacks:
    def __init__(self, body):
        self.path = private_path(body.callback_socket, socket=True)
        private_path(str(self.path.parent))
        self.token = body.callback_token

    async def request(self, operation, arguments, binary=None):
        reader, writer = await asyncio.open_unix_connection(str(self.path), limit=MAX_MESSAGE)
        try:
            request = {"token": self.token, "operation": operation, "arguments": arguments}
            if binary is not None:
                request["binary_bytes"] = len(binary)
            encoded = json.dumps(request, ensure_ascii=False).encode() + b"\n"
            if len(encoded) > MAX_MESSAGE:
                raise ValueError("callback message limit")
            async with asyncio.timeout(120):
                writer.write(encoded)
                await writer.drain()
                if binary is not None:
                    for offset in range(0, len(binary), 1024 * 1024):
                        writer.write(binary[offset:offset + 1024 * 1024])
                        await writer.drain()
                raw = await reader.readline()
            if not raw.endswith(b"\n") or len(raw) > MAX_MESSAGE:
                raise ValueError("callback receipt limit")
            value = json.loads(raw)
            if value.get("ok") is not True:
                problem = value.get("error", {})
                error = OperationError("Go 未确认当前操作", problem.get("code", "callback_unconfirmed"), problem.get("status", 503))
                if problem.get("current") is not None:
                    error.current = problem["current"]
                raise error
            return value.get("result")
        finally:
            writer.close()
            await writer.wait_closed()

