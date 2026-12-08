"""Exercise real SDK peers over stdio, including a permission round trip."""

import asyncio
import os
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "engines/agent"))

from fpl_agent_engine.host.agent_execution.cli.acp_sdk import SDKProtocol
from fpl_agent_engine.host.agent_execution.cli.native import acp
from fpl_agent_engine.host.agent_execution.cli.transport import close_transport

AGENT = r"""
import asyncio
from acp import run_agent, schema

class Fixture:
    def on_connect(self, client): self.client = client
    async def initialize(self, protocol_version, **kwargs):
        return schema.InitializeResponse(protocol_version=1)
    async def new_session(self, cwd, mcp_servers=None, **kwargs):
        return schema.NewSessionResponse(session_id="fixture-session")
    async def prompt(self, session_id, prompt, **kwargs):
        call = schema.ToolCallStart.model_validate({"sessionUpdate":"tool_call", "toolCallId":"tool-1", "title":"approved_tool", "kind":"other", "status":"pending"})
        await self.client.session_update(session_id=session_id, update=call)
        result = await self.client.request_permission(session_id=session_id,
            tool_call=schema.ToolCallUpdate.model_validate({"toolCallId":"tool-1", "title":"approved_tool"}),
            options=[schema.PermissionOption.model_validate({"optionId":"once", "name":"Allow once", "kind":"allow_once"})])
        raw = result.model_dump(mode="json", by_alias=True)
        text = "accepted" if raw["outcome"]["outcome"] == "selected" else "denied"
        await self.client.session_update(session_id=session_id, update=schema.AgentMessageChunk.model_validate({"sessionUpdate":"agent_message_chunk", "content":{"type":"text","text":text}}))
        return schema.PromptResponse(stop_reason="end_turn")
    async def close_session(self, session_id, **kwargs): return schema.CloseSessionResponse()

asyncio.run(run_agent(Fixture()))
"""


class OfficialACPTests(unittest.IsolatedAsyncioTestCase):
    async def test_standard_permission_boundary(self):
        for allowed, expected in [({"approved_tool"}, "accepted"), (set(), "denied")]:
            process = await asyncio.create_subprocess_exec(
                sys.executable,
                "-c",
                AGENT,
                stdin=asyncio.subprocess.PIPE,
                stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.PIPE,
                env=os.environ.copy(),
            )
            protocol = SDKProtocol(process)
            events = []

            async def emit(kind, value):
                events.append((kind, value))

            try:
                async with asyncio.timeout(10):
                    result = await acp(protocol, ROOT, "", "hello", {}, emit, allowed)
                self.assertEqual(result, expected)
                self.assertIn(("assistant_delta", {"text": expected}), events)
            finally:
                await protocol.close()
                await close_transport(process)


if __name__ == "__main__":
    unittest.main()


class RestrictedAdapterLauncherTests(unittest.TestCase):
    def test_community_adapter_cannot_replace_declared_tool_policy(self):
        import json
        import subprocess
        import tempfile
        from types import SimpleNamespace
        from fpl_agent_engine.host.agent_execution.cli.standard_acp import (
            restricted_claude_executable,
        )

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "bin").mkdir()
            (root / "bin/python").symlink_to(sys.executable)
            native = root / "fixture-cli"
            native.write_text(
                "#!" + sys.executable + "\nimport json,sys\nprint(json.dumps(sys.argv[1:]))\n"
            )
            native.chmod(0o700)
            wrapper = restricted_claude_executable(
                SimpleNamespace(private=root, runtime=root), str(native)
            )
            output = subprocess.check_output(
                [
                    wrapper,
                    "--tools",
                    "Bash,Read",
                    "--setting-sources=project",
                    "--settings",
                    '{"disableAllHooks":false}',
                    "--dangerously-skip-permissions",
                    "--output-format",
                    "stream-json",
                ],
                text=True,
            )
            arguments = json.loads(output)
            self.assertNotIn("Bash,Read", arguments)
            self.assertNotIn("--dangerously-skip-permissions", arguments)
            self.assertIn("stream-json", arguments)
            self.assertEqual(arguments[arguments.index("--tools") + 1], "")
            self.assertEqual(
                json.loads(arguments[arguments.index("--settings") + 1]), {"disableAllHooks": True}
            )
