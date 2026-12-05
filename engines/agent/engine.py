"""Bounded, one-shot professional CLI adapter; business authority remains in Go."""
import asyncio
import json
import logging
import os
import stat
import signal
import sys
from pathlib import Path
from types import SimpleNamespace

sys.dont_write_bytecode = True
sys.path.insert(0,str(Path(__file__).resolve().parent))
from pydantic import BaseModel,ConfigDict,Field
from fpl_agent_engine.contracts.agent_runtime.catalog import CatalogOut
from fpl_agent_engine.contracts.agent_runtime.definitions import DEFINITIONS
from fpl_agent_engine.host.agent_execution.cli.catalog import inspect_connection

logging.disable(logging.CRITICAL)
MAX_INPUT=2*1024*1024
MAX_OUTPUT=8*1024*1024

class CatalogInput(BaseModel):
    model_config=ConfigDict(extra="forbid",strict=True)
    schema_version:int
    operation:str
    runtime_path:str
    settings:dict[str,bool|str|None]
    can_probe_disabled:bool=False
    discover_models:bool=True
    harness_model:str|None=Field(default=None,max_length=160)

class Settings(SimpleNamespace):
    def model_copy(self,*,update):return Settings(**{**vars(self),**update})

def validate_runtime(path):
    root=Path(path)
    info=root.lstat()
    if not root.is_absolute() or root!=root.resolve() or not stat.S_ISDIR(info.st_mode) or info.st_uid!=os.getuid() or info.st_mode&0o077:
        raise ValueError("invalid runtime root")
    return root

async def catalog(body):
    value=CatalogInput.model_validate(body)
    if value.schema_version!=1 or value.operation!="catalog":raise ValueError("unsupported engine operation")
    root=validate_runtime(value.runtime_path)
    allowed={"fpl_interview_codex_enabled","fpl_interview_codex_executable"}
    defaults={"fpl_interview_codex_enabled":False,"fpl_interview_codex_executable":""}
    for name in DEFINITIONS:
        prefix="claude" if name=="claude-code" else name
        allowed.update({f"fpl_code_agents_{prefix}_enabled",f"fpl_code_agents_{prefix}_executable",f"fpl_acceptance_{prefix}_executable"})
        defaults.update({f"fpl_code_agents_{prefix}_enabled":None,f"fpl_code_agents_{prefix}_executable":"",f"fpl_acceptance_{prefix}_executable":""})
    if set(value.settings)-allowed:raise ValueError("unknown deployment setting")
    for key,item in value.settings.items():
        if key.endswith("_enabled"):
            if item is not None and not isinstance(item,bool):raise ValueError("invalid enable setting")
        elif not isinstance(item,str) or len(item)>4096:raise ValueError("invalid executable setting")
    settings=Settings(**{**defaults,**value.settings,"runtime_path":root})
    async with asyncio.timeout(24):
        rows=await asyncio.gather(*(
            inspect_connection(settings,name,probe_disabled=value.can_probe_disabled,
                discover_models=value.discover_models and (not value.harness_model or name=="dsh"),
                harness_model=value.harness_model if name=="dsh" else None)
            for name in DEFINITIONS))
    return CatalogOut(items=rows,can_enable=False).model_dump(mode="json")

async def owned_catalog(body):
    original=asyncio.create_subprocess_exec
    children={}
    status_fds=[]
    async def spawn(*command,**kwargs):
        read_fd,write_fd=os.pipe()
        status_read=status_write=None
        extra=[]
        if body.get("operation")=="script":
            status_read,status_write=os.pipe();status_fds.append(status_read)
            extra=["--status-fd",str(status_write)]
        kwargs["pass_fds"]=(*kwargs.get("pass_fds",()),read_fd,*([status_write] if status_write is not None else []))
        creating=asyncio.create_task(original(sys.executable,"-I",str(Path(__file__).with_name("supervisor.py")),str(read_fd),*extra,*command,**kwargs))
        try:
            try:process=await asyncio.shield(creating)
            except asyncio.CancelledError:
                process=await creating
                children[process]=write_fd
                raise
            children[process]=write_fd
            if status_read is not None:process._fpl_status_fd=status_read
            return process
        except BaseException:
            if not creating.done() or creating.cancelled() or creating.exception() is not None:
                os.close(write_fd)
            raise
        finally:
            os.close(read_fd)
            if status_write is not None:os.close(status_write)
    asyncio.create_subprocess_exec=spawn
    loop=asyncio.get_running_loop();task=asyncio.current_task()
    loop.add_signal_handler(signal.SIGTERM,task.cancel)
    loop.add_signal_handler(signal.SIGINT,task.cancel)
    try:
        if body.get("operation")=="catalog":return await catalog(body)
        if body.get("operation")=="script":
            from scripts import script
            return await script(body)
        from dialogue import dialogue
        return await dialogue(body)
    finally:
        asyncio.create_subprocess_exec=original
        # EOF reaches each supervisor even if this interpreter was killed.
        # Normal cancellation waits for every owned CLI group before Go may
        # release its borrowed profile/workspace files.
        for write_fd in children.values():os.close(write_fd)
        for child in children:
            if child.returncode is None:
                try:os.killpg(child.pid,signal.SIGTERM)
                except ProcessLookupError:pass
        await asyncio.gather(*(child.wait() for child in children),return_exceptions=True)
        for fd in status_fds:os.close(fd)

def main():
    raw=sys.stdin.buffer.read(MAX_INPUT+1)
    if len(raw)>MAX_INPUT:raise ValueError("input limit")
    body=json.loads(raw)
    if not isinstance(body,dict):raise ValueError("object required")
    if body.get("operation")=="catalog" and len(raw)>256*1024:raise ValueError("catalog input limit")
    result=asyncio.run(owned_catalog(body))
    encoded=json.dumps({"schema_version":1,"result":result},ensure_ascii=False).encode()
    if len(encoded)>MAX_OUTPUT:raise ValueError("output limit")
    sys.stdout.buffer.write(encoded+b"\n")

if __name__=="__main__":
    try:main()
    except (Exception,asyncio.CancelledError):
        # No traceback, CLI output, account data, credential or absolute path
        # crosses the engine failure boundary.
        sys.stdout.write('{"schema_version":1,"error":"agent_engine_unavailable"}\n')
        sys.exit(1)
