"""Professional CLI turn over one private Go-owned callback socket.

There is no account/session, SQL, service URL or job lease in this process.
Business effects and durable delivery decisions remain callbacks into Go.
"""
import asyncio
import json
import os
import secrets
import stat
from pathlib import Path
from time import monotonic
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field
from fpl_agent_engine.contracts.amadeus.tools import TOOLS
from fpl_agent_engine.host.agent_execution.cli.dialogue import run_dialogue
from fpl_agent_engine.host.agent_execution.cli.instructions import LiveInstructions
from fpl_agent_engine.host.agent_execution.cli.instruction_delivery import deliver_instructions
from fpl_agent_engine.runtime.operation_errors import OperationError
from fpl_agent_engine.host.agent_execution.cli.transport import CliError

MAX_MESSAGE = 2 * 1024 * 1024

class DialogueInput(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)
    schema_version: Literal[1]
    operation: Literal["dialogue"]
    runtime_path: str
    callback_socket: str
    callback_token: str = Field(min_length=32, max_length=128)
    agent_id: Literal["codex", "claude-code", "opencode", "dsh", "pi"]
    executable: str
    model: str = Field(default="", max_length=160)
    prompt: str = Field(min_length=1, max_length=400_000)
    reasoning_effort: str | None = None
    model_variant: str | None = None
    harness_effort: str | None = None
    service_tier: str | None = None
    image_attachments: list[str] = Field(default_factory=list, max_length=20)
    image_generation_enabled: bool = False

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

class Turn:
    def __init__(self, callbacks):
        self.callbacks = callbacks
        self.lock = asyncio.Lock()
        self.paused = asyncio.Event()
        self.pending, self.last = [], float("-inf")

    async def flush_pending(self):
        if self.pending:
            text = "".join(self.pending)
            self.pending.clear()
            await self.callbacks.request("event", {"kind": "assistant_delta", "payload": {"text": text}, "idempotency_key": secrets.token_hex(16)})
            self.last = monotonic()

    async def emit(self, kind, payload):
        async with self.lock:
            if self.paused.is_set():
                return
            if kind == "assistant_delta":
                if text := payload.get("text"):
                    self.pending.append(text)
                    if monotonic() - self.last >= 0.15:
                        await self.flush_pending()
                return
            await self.flush_pending()
            await self.callbacks.request("event", {"kind": kind, "payload": payload, "idempotency_key": secrets.token_hex(16)})

    async def call(self, name, arguments):
        async with self.lock:
            if self.paused.is_set():
                raise RuntimeError("turn already paused")
            await self.flush_pending()
        result = await self.callbacks.request("tool", {"name": name, "arguments": arguments})
        if not isinstance(result, dict) or "result" not in result:
            raise RuntimeError("invalid tool result")
        if result.get("paused") is True:
            self.paused.set()
        return result["result"]

    async def flush(self):
        async with self.lock:
            if not self.paused.is_set():
                await self.flush_pending()

async def dialogue(body):
    value = DialogueInput.model_validate(body)
    runtime = private_path(value.runtime_path)
    executable = Path(value.executable)
    if not executable.is_absolute() or not executable.is_file():
        raise ValueError("invalid configured CLI")
    callbacks = Callbacks(value)
    turn = Turn(callbacks)
    instructions = LiveInstructions(timeout=900)

    async def claim(ready):
        return await callbacks.request("instruction.claim", {"ready": ready})

    async def settle(receipt):
        return await callbacks.request("instruction.receipt", receipt.model_dump(mode="json"))

    async def watch():
        while True:
            await callbacks.request("heartbeat", {})
            await asyncio.sleep(1)

    async def save_image(item_id, data):
        try:
            return await callbacks.request("image.save", {"item_id": item_id}, binary=data)
        except (OSError, RuntimeError, OperationError):
            receipt = await callbacks.request("image.receipt", {"item_id": item_id})
            if receipt is None:
                raise RuntimeError("image outcome not confirmed") from None
            return receipt

    process = asyncio.create_task(run_dialogue(
        value.agent_id, value.executable, value.model, value.prompt,
        TOOLS, turn.call, turn.emit, runtime_path=runtime,
        instructions=instructions, reasoning_effort=value.reasoning_effort,
        model_variant=value.model_variant, harness_effort=value.harness_effort,
        service_tier=value.service_tier, image_attachments=value.image_attachments,
        image_generation_enabled=value.image_generation_enabled,
        save_image=save_image if value.image_generation_enabled else None,
    ))
    watcher = asyncio.create_task(watch())
    paused = asyncio.create_task(turn.paused.wait())
    inputs = asyncio.create_task(deliver_instructions(instructions, claim, settle, turn.flush))
    try:
        async with asyncio.timeout(900):
            done, _ = await asyncio.wait((process, watcher, paused, inputs), return_when=asyncio.FIRST_COMPLETED)
            if paused in done:
                return {"status": "paused"}
            if watcher in done:
                await watcher
            if inputs in done:
                await inputs
            await process
            await turn.flush()
        return {"status": "completed"}
    except CliError:
        return {"status": "failed"}
    except (TimeoutError, OSError, RuntimeError, ValueError, OperationError):
        return {"status": "unknown"}
    except Exception:
        return {"status": "failed"}
    finally:
        instructions.close()
        for task in (process, watcher, paused, inputs):
            if not task.done():
                task.cancel()
        await asyncio.gather(process, watcher, paused, inputs, return_exceptions=True)
