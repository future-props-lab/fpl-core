def watchdog():
    return ()
'Run one dialogue turn with caller-owned tools and events.'
import os
import sys
from pathlib import Path
from fpl_agent_engine.runtime.operation_errors import OperationError
from .codex_profile import profile_path
from .standard_acp import run as run_acp
from .tool_relay import ToolRelay
from .workspace import WORKSPACE_TOOLS, workspace

async def codex_image_input(names, call):
    parts = []
    remaining = 6 * 1024 * 1024
    for name in names:
        if remaining < 1:
            break
        try:
            [image] = await call('read_file', {'kind': 'imports', 'name': name})
        except OperationError as exc:
            if exc.code not in {'not_found', 'unsupported_file', 'image_too_large'}:
                raise
            continue
        data = image['data']
        if len(data) > remaining:
            continue
        remaining -= len(data)
        parts.extend([{'type': 'text', 'text': f'会话图片附件 {name}'}, {'type': 'image', 'url': f"data:{image['mimeType']};base64,{data}"}])
    return parts

async def run_dialogue(agent, executable, model, prompt, tools, call, emit, *, runtime_path, root=None, tool_timeout=120, instructions=None, reasoning_effort=None, model_variant=None, harness_effort=None, service_tier=None, image_attachments=(), image_generation_enabled=False, save_image=None):
    supervisor = watchdog()
    del root
    async with workspace(runtime_path) as local:

        async def local_call(name, args):
            if name in {'execute_workspace', 'save_workspace_file'}:
                await call('operations', {})
                if name == 'execute_workspace':
                    return await local.execute(args)
                return await local.save(args, call)
            return await call(name, args)
        all_tools = [*tools, *WORKSPACE_TOOLS]
        task_relay = ToolRelay(tools, call, emit, timeout=tool_timeout)
        relay = ToolRelay(all_tools, local_call, emit, timeout=tool_timeout)
        try:
            local.attach(await task_relay.start())
            config = await relay.start()
            local.attach(config, task=False)
            prompt += '\n[临时工作区]\n可用 execute_workspace 编写并执行脚本。Python 使用 from future_props_lab import task_client；CLI 使用 fpl --task。只可读写本轮临时目录；源码、数据库、其他会话及个人文件不可直接访问。项目、Skill 和集成通过声明的工具或任务 SDK/CLI 读取。项目写入会暂停等待审批，不要自动重跑脚本。文件在本轮结束时清理；需要保留时使用 save_workspace_file 显式保存 UTF-8 文件。'
            image_input = []
            for part in await codex_image_input(image_attachments, call):
                if part['type'] == 'image':
                    header, data = part['url'].split(',', 1)
                    image_input.append({'type':'image', 'data':data, 'mimeType':header[5:].split(';')[0]})
                else:
                    image_input.append(part)
            return await run_acp(agent, executable, model, prompt, config, emit, local, runtime_path,
                instructions=instructions, reasoning_effort=reasoning_effort, service_tier=service_tier,
                model_variant=model_variant, harness_effort=harness_effort, image_input=image_input, save_image=save_image if image_generation_enabled else None)
        finally:
            await relay.close()
            await task_relay.close()
