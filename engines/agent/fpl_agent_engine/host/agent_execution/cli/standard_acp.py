"""Launch existing ACP servers/adapters with the owned task sandbox."""

import asyncio
import json
import os
import shutil
from contextlib import asynccontextmanager
from pathlib import Path

from .acp_sdk import SDKProtocol
from .codex_profile import profile_environment, profile_path
from .isolation import launch
from .native import acp, acp_choices, acp_option, initialize_acp, set_acp_option
from .transport import (
    CliError,
    MAX_BYTES,
    close_transport,
    environment,
    spawn_transport,
)

ADAPTERS = {"codex": "codex-acp", "claude-code": "claude-agent-acp"}


def restricted_claude_executable(sandbox, executable):
    """Keep the original declared-MCP-only policy across the community adapter.

    The adapter may choose its own SDK flags. The owned launcher removes policy
    overrides and adds the same restricted native CLI flags as the old runner.
    """
    wrapper = sandbox.private / "claude-restricted"
    source = "#!" + str(sandbox.runtime / "bin" / "python") + "\n"
    source += "import os,sys\nargs=[]\nvalues=iter(sys.argv[1:])\n"
    source += "for arg in values:\n"
    source += "    name=arg.split('=',1)[0]\n"
    source += "    if name in {'--tools','--allowedTools','--disallowedTools','--settings','--setting-sources','--permission-mode'}:\n"
    source += "        if '=' not in arg:next(values,None)\n        continue\n"
    source += "    if name in {'--dangerously-skip-permissions','--allow-dangerously-skip-permissions'}:continue\n"
    source += "    args.append(arg)\n"
    source += "args += ['--tools','','--allowedTools','mcp__fpl__*','--setting-sources','','--settings','{\"disableAllHooks\":true}']\n"
    source += "os.execv(" + repr(executable) + ",[" + repr(executable) + ",*args])\n"
    wrapper.write_text(source)
    wrapper.chmod(0o700)
    return str(wrapper)


def adapter_path(kind, native):
    if kind in {"opencode", "dsh", "acp"}:
        return native
    if kind == "pi":
        raise CliError(
            "当前 Pi ACP 适配器不支持客户端 MCP 工具；请通过通用 ACP 连接接入兼容适配器"
        )
    name = ADAPTERS.get(kind)
    found = shutil.which(name) if name else None
    if not found:
        sibling = Path(native).parent / (name or "")
        if name and sibling.is_file() and os.access(sibling, os.X_OK):
            found = str(sibling)
    if not found:
        raise CliError(f"缺少 {name or 'ACP'} 适配器；请安装兼容适配器后重新检测")
    return str(Path(found).resolve())


@asynccontextmanager
async def connection(
    kind, executable, sandbox, config, runtime_path, image_generation=False
):
    adapter = adapter_path(kind, executable)
    async with _launch(
        kind, executable, adapter, sandbox, config, runtime_path, image_generation
    ) as (args, env):
        process = await spawn_transport(
            *sandbox.command(args, read=[Path(executable).resolve()]),
            cwd=sandbox.root,
            env=env,
            start_new_session=True,
            stdin=asyncio.subprocess.PIPE,
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.DEVNULL,
            limit=MAX_BYTES,
        )
        protocol = SDKProtocol(process)
        try:
            yield protocol
        finally:
            await protocol.close()
            await close_transport(process)


@asynccontextmanager
async def _launch(
    kind, executable, adapter, sandbox, config, runtime_path, image_generation=False
):
    if kind in {"opencode", "dsh"}:
        async with launch(kind, executable, sandbox.root, config, sandbox=sandbox) as (
            args,
            env,
        ):
            yield ([executable, "--pure", "acp"] if kind == "opencode" else args), env
        return
    env = environment()
    if kind == "codex":
        profile = sandbox.codex_profile(profile_path(Path(runtime_path)))
        env = profile_environment(profile)
        env.update(
            CODEX_PATH=executable,
            NO_BROWSER="1",
            INITIAL_AGENT_MODE="read-only",
            CODEX_CONFIG=json.dumps(
                {
                    "cli_auth_credentials_store": "file",
                    "approval_policy": "untrusted",
                    "sandbox_mode": "read-only",
                    "web_search": "disabled",
                    "history": {"persistence": "none"},
                    "project_doc_max_bytes": 0,
                    "features": {
                        "image_generation": image_generation,
                        "shell_tool": False,
                        "shell_snapshot": False,
                        "hooks": False,
                        "apps": False,
                        "plugins": False,
                        "multi_agent": False,
                        "memories": False,
                        "skill_search": False,
                        "skip_host_skill_discovery": True,
                    },
                }
            ),
        )
        env = sandbox.environment(env)
    elif kind == "claude-code":
        env = await sandbox.claude_environment(env)
        env.update(
            CLAUDE_CODE_EXECUTABLE=restricted_claude_executable(sandbox, executable),
            CLAUDE_AGENT_ACP_PROTOCOL="v1",
        )
    elif kind == "acp":
        env = sandbox.environment(env)
    else:
        raise CliError("此智能体没有兼容的 ACP 接入")
    yield [adapter], env


async def run(
    kind,
    executable,
    model,
    prompt,
    config,
    emit,
    sandbox,
    runtime_path,
    *,
    instructions=None,
    reasoning_effort=None,
    model_variant=None,
    harness_effort=None,
    service_tier=None,
    image_input=(),
    save_image=None,
):
    allowed = set()
    for server, entry in config.get("mcpServers", {}).items():
        for tool in json.loads(entry.get("env", {}).get("FPL_TOOL_DEFINITIONS", "[]")):
            allowed.update(
                {f"{server}_{tool['name']}", f"mcp__{server}__{tool['name']}"}
            )
    async with connection(
        kind,
        executable,
        sandbox,
        config,
        runtime_path,
        image_generation=save_image is not None,
    ) as protocol:
        return await acp(
            protocol,
            sandbox.root,
            model,
            prompt,
            config,
            emit,
            allowed,
            kind=kind,
            instructions=instructions,
            reasoning_effort=reasoning_effort,
            model_variant=model_variant,
            harness_effort=harness_effort,
            service_tier=service_tier,
            image_input=image_input,
            save_image=save_image,
        )


async def probe(kind, executable, runtime_path, *, selected_model=None):
    """SDK initialize/session discovery only; never sends a prompt."""
    from .workspace import workspace

    async def deny(value):
        if "id" in value:
            await protocol.send(
                {
                    "id": value["id"],
                    "error": {"code": -32601, "message": "Probe has no tools"},
                }
            )

    async with workspace(runtime_path) as local:
        async with connection(kind, executable, local, {}, runtime_path) as protocol:
            await initialize_acp(protocol, deny)
            created = await protocol.rpc(
                "session/new", {"cwd": str(local.root), "mcpServers": []}, deny
            )
            session = created.get("sessionId")
            if not session:
                raise CliError("ACP 没有返回会话")
            models = [
                {"id": value, "label": label}
                for value, label in acp_choices(acp_option(created, "model")).items()
            ]
            if selected_model:
                created = await set_acp_option(
                    protocol, deny, session, created, "model", selected_model
                )
                return [
                    {"id": value, "label": label}
                    for value, label in acp_choices(
                        acp_option(created, "reasoning_effort")
                    ).items()
                ]
            # Options are model-dependent; expose only the currently selected model's options.
            current = acp_option(created, "model").get("currentValue")
            effort = acp_option(created, "reasoning_effort") or acp_option(
                created, "thought_level"
            )
            for row in models:
                if row["id"] == current:
                    row["reasoning_efforts"] = [
                        v
                        for v in acp_choices(effort)
                        if v
                        in {
                            "none",
                            "minimal",
                            "low",
                            "medium",
                            "high",
                            "xhigh",
                            "max",
                            "ultra",
                        }
                    ]
                    row["fast_available"] = "fast" in acp_choices(
                        acp_option(created, "service_tier")
                    )
            # session/close is optional in ACP v1; process teardown owns cleanup.
            return models
