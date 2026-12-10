"""Freeze pure source template outcomes without importing a running service."""

import ast
import asyncio
import json
import re
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import httpx
from dsh_core_worker.integrations.network import require_safe_integration_http_url

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "maintenance/reference-python/dsh_core_worker/integrations/tool_apis/catalog.py"
tree = ast.parse(SOURCE.read_text())
nodes = [
    node
    for node in tree.body
    if isinstance(node, ast.FunctionDef)
    and node.name == "_render"
    or isinstance(node, ast.Assign)
    and any(isinstance(t, ast.Name) and t.id == "PLACEHOLDER" for t in node.targets)
]
scope = {"re": re, "Any": Any}
exec(compile(ast.Module(body=nodes, type_ignores=[]), str(SOURCE), "exec"), scope)  # noqa: S102 - selected repository-owned pure source
render = scope["_render"]
cases = [
    ("plain", {"nested": [None, True, 12, "plain"]}, {}),
    ("typed-object", "{{value}}", {"value": {"nested": [1, None, False]}}),
    ("typed-list", "{{value}}", {"value": [1, "text"]}),
    ("typed-null", "{{value}}", {"value": None}),
    ("typed-braces", "{{value}}", {"value": "{{unexpanded}}"}),
    ("embedded-braces", "prefix{{value}}", {"value": "{{unexpanded}}"}),
    ("missing", "{{missing}}", {}),
    ("embedded-map", "prefix{{value}}", {"value": {"a": 1}}),
    ("embedded-list", "prefix{{value}}", {"value": [1]}),
    ("nested", {"x": ["{{a}}", {"nested": "prefix{{b}}"}]}, {"a": 2, "b": None}),
]
for index, value in enumerate(
    [
        None,
        True,
        False,
        0,
        -2,
        1.0,
        -0.0,
        1e-5,
        1e-4,
        1e15,
        1e16,
        9007199254740993,
        "中文",
    ]
):
    cases.append((f"scalar-{index}", "before{{value}}after", {"value": value}))
for index, whitespace in enumerate(
    [
        " ",
        "\t\n",
        "\v\f\r",
        "\x1c\x1f",
        "\x85",
        "\xa0",
        "\u1680",
        "\u2003",
        "\u2028",
        "\u202f",
        "\u205f",
        "\u3000",
    ]
):
    cases.append(
        (
            f"whitespace-{index}",
            "{{" + whitespace + "value" + whitespace + "}}",
            {"value": "ok"},
        )
    )
for index, template in enumerate(
    [
        "{{value.x}}",
        "{{0value}}",
        "{{中文}}",
        "{{value",
        "value}}",
        "prefix{{value}}/{{value}}",
    ]
):
    cases.append((f"syntax-{index}", template, {"value": "ok"}))
rows = []
for label, template, inputs in cases:
    row = {"label": label, "template": template, "input": inputs}
    try:
        row["value"] = render(template, inputs)
    except ValueError as error:
        row["error"] = str(error)
    rows.append(row)
(ROOT / "internal/integrations/toolapi/source-templates.json").write_text(
    json.dumps(rows, ensure_ascii=False, indent=2) + "\n"
)
print(f"Extracted {len(rows)} source Tool API template outcomes")

invoke_nodes = [
    node
    for node in tree.body
    if isinstance(node, ast.AsyncFunctionDef) and node.name == "_invoke"
]
scope.update(
    httpx=httpx,
    ToolApiOut=Any,
    TOOL_BASE_URL="https://core.invalid/demo",
    require_safe_integration_http_url=require_safe_integration_http_url,
    RESPONSE_LIMIT=1024 * 1024,
    PREVIEW_LIMIT=32 * 1024,
)
exec(  # noqa: S102 - selected repository-owned adapter; only MockTransport is used
    compile(ast.Module(body=invoke_nodes, type_ignores=[]), str(SOURCE), "exec"), scope
)

wire_cases = [
    ("empty-query-replaces-url", {}, None, {}),
    (
        "scalars",
        {"t": True, "f": False, "none": None, "float": 1e16, "unicode": "中文 +/?&~"},
        None,
        {},
    ),
    (
        "arrays",
        {
            "many": [1, None, False, "中文"],
            "empty": [],
            "nested": [[1, True], {"z": 0, "a": None}],
        },
        None,
        {},
    ),
    ("object-order", {"object": {"z": 1, "a": {"second": 2, "first": 1}}}, None, {}),
    (
        "object-quotes",
        {"object": {"one'quote": 'two"quotes', "both'\"": "\n\x07\x0b\xa0\u200b中文"}},
        None,
        {},
    ),
    (
        "typed-query-input",
        {"object": "{{value}}"},
        None,
        {"value": {"last": 2, "first": 1}},
    ),
    (
        "typed-body",
        {},
        "{{value}}",
        {"value": {"last": [True, None, 1e16, -0.0], "first": "<中文>&"}},
    ),
    ("null-body", {}, "{{value}}", {"value": None}),
    (
        "nested-body",
        {},
        {"last": "prefix{{value}}", "first": ["{{array}}"]},
        {"value": False, "array": [1, None]},
    ),
]


async def freeze_wire():
    rows = []
    wire_cases.append(("proxy-header", {}, None, {}))
    for index, (label, query, body, inputs) in enumerate(wire_cases):
        for auth_kind in ("none", "bearer", "api_key") if index == 0 else ("none",):
            if label == "proxy-header":
                auth_kind = "api_key"
            captured = {}

            async def handler(request, captured=captured):
                captured.update(
                    url=str(request.url),
                    body=(await request.aread()).decode(),
                    authorization=request.headers.get("authorization", ""),
                    api_key=request.headers.get("x-synthetic-key", ""),
                    content_type=request.headers.get("content-type", ""),
                    proxy_authorization=request.headers.get("proxy-authorization", ""),
                )
                return httpx.Response(200, text="source wire proof")

            definition = {
                "method": "POST",
                "url": "https://synthetic.invalid/中文?original=present",
                "auth_kind": auth_kind,
                "auth_header_name": "Proxy-Authorization"
                if label == "proxy-header"
                else "X-Synthetic-Key",
                "query_template": query,
                "body_template": body,
                "parameters_schema": {"type": "object"},
                "sensitive_result": False,
            }
            await scope["_invoke"](
                SimpleNamespace(**definition),
                "synthetic-source-proof",
                inputs,
                httpx.MockTransport(handler),
            )
            rows.append(
                {
                    "label": label + "-" + auth_kind,
                    "definition": definition,
                    "input": inputs,
                    "expected": captured,
                }
            )
    (ROOT / "internal/integrations/toolapi/source-http.json").write_text(
        json.dumps(rows, ensure_ascii=False, indent=2) + "\n"
    )
    print(f"Extracted {len(rows)} source HTTP request outcomes (MockTransport only)")


asyncio.run(freeze_wire())
