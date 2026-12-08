"""Refresh adopted SDK protocol models from Core's maintained OpenAPI.

The adopted workshop SDK contains frozen, provider-owned historical DTOs. Keep
those definitions and resources; replace only Core-owned protocol schemas and
remove retired active methods. Running twice produces identical source.
"""

from __future__ import annotations

import ast
import json
import keyword
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SDK = ROOT / "engines/agent/sdk/src/future_props_lab/generated"
SEEDS = {
    "ProviderIn",
    "ProviderOut",
    "ModelEntryIn",
    "ModelEntryOut",
    "AgentOut",
    "Execution",
    "AgentInput",
    "TaskOut",
    "HistoryMessage",
}


def annotation(s):
    if "$ref" in s:
        return s["$ref"].rsplit("/", 1)[-1]
    if "const" in s:
        return f"Literal[{s['const']!r}]"
    if s.get("enum"):
        return "Literal[" + ", ".join(repr(x) for x in s["enum"]) + "]"
    for tag in ("anyOf", "oneOf"):
        if tag in s:
            return " | ".join(dict.fromkeys(annotation(x) for x in s[tag]))
    kind = s.get("type")
    if kind == "array":
        return "list[" + annotation(s.get("items", {})) + "]"
    if kind == "object":
        return (
            "dict[str, "
            + (
                annotation(s["additionalProperties"])
                if isinstance(s.get("additionalProperties"), dict)
                else "Any"
            )
            + "]"
        )
    if kind == "string":
        return {"date-time": "datetime", "date": "date"}.get(s.get("format"), "str")
    return {"integer": "int", "number": "float", "boolean": "bool", "null": "None"}.get(
        kind, "Any"
    )


def definition(name, schema):
    lines = [f"class {name}(WireModel):"]
    required = set(schema.get("required", []))
    for key, s in schema.get("properties", {}).items():
        field = key if key.isidentifier() and not keyword.iskeyword(key) else key + "_"
        default = (
            repr(s["default"])
            if "default" in s
            else ("..." if key in required else "None")
        )
        default_arg = (
            (
                "default_factory=list"
                if s.get("type") == "array"
                else "default_factory=dict"
                if s.get("type") == "object"
                else f"default={default}"
            )
            if key not in required and "default" not in s
            else f"default={default}"
        )
        extras = [default_arg, f"alias={key!r}"]
        for source, target in [
            ("minimum", "ge"),
            ("maximum", "le"),
            ("exclusiveMinimum", "gt"),
            ("exclusiveMaximum", "lt"),
            ("minLength", "min_length"),
            ("maxLength", "max_length"),
            ("minItems", "min_length"),
            ("maxItems", "max_length"),
            ("pattern", "pattern"),
        ]:
            if source in s:
                extras.append(f"{target}={s[source]!r}")
        if s.get("writeOnly") or key in {"api_key", "password", "secret", "token"}:
            extras.append("repr=False")
        lines.append(f"    {field}: {annotation(s)} = Field(" + ", ".join(extras) + ")")
    return "\n".join(lines if len(lines) > 1 else lines + ["    pass"]) + "\n"


def main():
    schemas = json.loads((ROOT / "contracts/http/openapi.json").read_text())[
        "components"
    ]["schemas"]
    selected = set()

    def include(name):
        if name in selected:
            return
        selected.add(name)

        def visit(value):
            if isinstance(value, dict):
                if "$ref" in value:
                    include(value["$ref"].rsplit("/", 1)[-1])
                for v in value.values():
                    visit(v)
            elif isinstance(value, list):
                for v in value:
                    visit(v)

        visit(schemas[name])

    for name in SEEDS:
        include(name)
    path = SDK / "models.py"
    source = path.read_text()
    lines = source.splitlines(keepends=True)
    tree = ast.parse(source)
    found = set()
    edits = []
    for node in tree.body:
        if isinstance(node, ast.ClassDef) and node.name in selected:
            found.add(node.name)
            edits.append(
                (
                    node.lineno - 1,
                    node.end_lineno,
                    definition(node.name, schemas[node.name]),
                )
            )
    for start, end, value in sorted(edits, reverse=True):
        lines[start:end] = [value]
    source = "".join(lines)
    # Rebuild all dependent frozen DTOs against the refreshed definitions.
    boundary = source.index("\nAccessAction.model_rebuild()")
    source = (
        source[:boundary].rstrip()
        + "\n\n"
        + "".join(definition(n, schemas[n]) + "\n" for n in sorted(selected - found))
    )
    names = [
        n.name
        for n in ast.parse(source).body
        if isinstance(n, ast.ClassDef) and n.name != "WireModel"
    ]
    source += "\n".join(n + ".model_rebuild()" for n in names) + "\n"
    path.write_text(source)
    for name in ["models", "testing"]:
        path = SDK / "resources" / f"{name}.py"
        source = path.read_text()
        lines = source.splitlines(keepends=True)
        edits = []
        for cls in ast.parse(source).body:
            if not isinstance(cls, ast.ClassDef):
                continue
            for node in cls.body:
                if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                    text = "".join(lines[node.lineno - 1 : node.end_lineno])
                    if "/realtime" in text or "/v1/local-models" in text:
                        edits.append((node.lineno - 1, node.end_lineno))
        for start, end in sorted(edits, reverse=True):
            del lines[start:end]
        path.write_text("".join(lines))
    print(
        f"Refreshed {len(selected)} Core protocol SDK schemas; removed retired active methods"
    )


if __name__ == "__main__":
    main()
