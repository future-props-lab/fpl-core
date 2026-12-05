"""A single approved workspace script, without Core identity or storage APIs."""
import asyncio
import base64
import hashlib
import os
import signal
import subprocess
import sys
from pathlib import Path
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field
from callbacks import Callbacks, private_path

class ScriptInput(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)
    schema_version: Literal[1]
    operation: Literal["script"]
    workspace: str
    kind: Literal["python", "shell"]
    name: str = ""
    command: str = Field(default="", max_length=20_000)
    sha256: str = Field(pattern=r"^[a-f0-9]{64}$")
    data: str = Field(default="", max_length=140_000)
    tool_directory: str = ""
    callback_socket: str
    callback_token: str = Field(min_length=32, max_length=128)

def quote(path):
    return '"' + str(path).replace("\\", "\\\\").replace('"', '\\"') + '"'

async def script(body):
    value = ScriptInput.model_validate(body)
    root = private_path(value.workspace)
    callbacks = Callbacks(value)
    sandbox = Path("/usr/bin/sandbox-exec")
    if sys.platform != "darwin" or not sandbox.is_file():
        return {"rejected":"sandbox_unavailable"}
    try:
        probe=subprocess.run([str(sandbox),"-p","(version 1)(allow default)","/usr/bin/true"],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=3,check=False)
        if probe.returncode:return {"rejected":"sandbox_unavailable"}
    except (OSError,subprocess.TimeoutExpired):
        return {"rejected":"sandbox_unavailable"}
    # A user-owned link cannot turn the private temporary directory into a
    # second write scope. private_path rejects every symlink component.
    temporary = root / "tmp"
    temporary.mkdir(mode=0o700, exist_ok=True)
    private_path(str(temporary))
    script_input = None
    additional_read = []
    interpreter_aliases = []
    if value.kind == "python":
        if not value.name or len(value.name) > 200 or value.name in {".", ".."} or any(c in value.name for c in "/\\\x00") or value.command:
            raise ValueError("invalid script name")
        script_input = base64.b64decode(value.data, validate=True)
        if len(script_input) > 100_000 or hashlib.sha256(script_input).hexdigest() != value.sha256:
            raise ValueError("script hash mismatch")
        executable = Path(sys.executable).absolute()
        entry = Path(__file__).with_name("script_runner.py").resolve(strict=True)
        command = [str(executable), "-I", str(entry), "scripts/" + value.name]
        additional_read = [executable.parent, executable.resolve().parent, entry]
        alias=executable
        seen=set()
        while alias.is_symlink():
            if alias in seen or len(seen)>=16:raise ValueError("interpreter link cycle")
            seen.add(alias)
            target=Path(os.readlink(alias))
            alias=Path(os.path.abspath(target if target.is_absolute() else alias.parent/target))
            interpreter_aliases.append(alias)
            additional_read.append(alias.parent)
    else:
        if not value.command or value.name or value.data or hashlib.sha256(value.command.encode()).hexdigest() != value.sha256:
            raise ValueError("command hash mismatch")
        command = ["/bin/bash", "--posix", "--noprofile", "--norc", "-c", value.command]
    media = None
    if value.tool_directory:
        media = Path(value.tool_directory)
        if not media.is_absolute() or media != media.resolve() or not media.is_dir():
            raise ValueError("invalid media deployment")
    read_paths = [root, Path(sys.prefix), Path(sys.base_prefix), Path(sys.prefix).resolve(), Path(sys.base_prefix).resolve(), *additional_read]
    if media is not None:
        read_paths.append(media)
    executables = [Path(command[0]),Path(command[0]).resolve(),*interpreter_aliases]
    if media is not None:
        for name in ("ffmpeg", "ffprobe"):
            tool = media / name
            if tool.is_file():
                executables.extend([tool, tool.resolve()])
    ancestors = sorted({parent for path in [*read_paths, *executables] for parent in path.parents}, key=str)
    profile = "\n".join([
        "(version 1)", "(allow default)", "(deny network*)", "(deny process-exec)",
        '(deny file-read* (subpath "/Users") (subpath "/private/var") (subpath "/private/tmp") (subpath "/Volumes") (subpath "/Network"))',
        "(deny file-write*)",
        "(allow file-read-metadata " + " ".join(f"(literal {quote(p)})" for p in ancestors) + ")",
        "(allow file-read* " + " ".join(f"(subpath {quote(p)})" for p in read_paths) + ")",
        f"(allow file-write* (subpath {quote(root)}))",
        f"(deny file-write* (subpath {quote(root / 'skills')}))",
        "(allow process-exec " + " ".join(f"(literal {quote(p)})" for p in executables) + ")",
    ])
    env = {"PATH": (str(media) + ":" if media else "") + "/usr/bin:/bin", "HOME": str(root), "TMPDIR": str(temporary), "PYTHONDONTWRITEBYTECODE": "1", "PYTHONNOUSERSITE": "1"}
    await callbacks.request("heartbeat", {})
    process = await asyncio.create_subprocess_exec(str(sandbox), "-p", profile, *command, cwd=root, env=env,
        stdin=asyncio.subprocess.PIPE if script_input is not None else asyncio.subprocess.DEVNULL,
        stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.STDOUT, start_new_session=True)
    async def watch():
        while True:
            await asyncio.sleep(1)
            await callbacks.request("heartbeat", {})
    async def collect():
        if script_input is not None:
            process.stdin.write(script_input)
            await process.stdin.drain()
            process.stdin.close()
        output, overflow = bytearray(), False
        while chunk := await process.stdout.read(65_536):
            visible = chunk[:max(0, 1024 * 1024 - len(output))]
            output.extend(visible)
            if visible:
                await callbacks.request("event", {"text": visible.decode(errors="replace")})
            if len(visible) < len(chunk):
                overflow = True
                # This is the owned EOF supervisor; closing/cancelling it reaps
                # its exact child group, never a process found by PID lookup.
                process.send_signal(signal.SIGUSR1)
                break
        await process.wait()
        status_fd=getattr(process,"_fpl_status_fd",None)
        if status_fd is None:raise RuntimeError("script ownership receipt missing")
        raw=os.read(status_fd,64)
        code=int(raw.decode("ascii"))
        return {"exit_code": code, "output": bytes(output).decode(errors="replace"), "truncated": overflow}
    watcher, collecting = asyncio.create_task(watch()), asyncio.create_task(collect())
    try:
        async with asyncio.timeout(120):
            done, _ = await asyncio.wait((watcher, collecting), return_when=asyncio.FIRST_COMPLETED)
            if watcher in done:
                watcher.result()
                raise RuntimeError("script heartbeat ended")
            result = collecting.result()
            if result["exit_code"] == 71 and "sandbox_apply" in result["output"]:
                return {"rejected":"sandbox_unavailable"}
            return result
    finally:
        watcher.cancel()
        collecting.cancel()
        if process.returncode is None:
            process.send_signal(signal.SIGUSR1)
        await asyncio.gather(watcher, collecting, return_exceptions=True)
        await process.wait()
