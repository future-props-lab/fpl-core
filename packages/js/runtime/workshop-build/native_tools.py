"""Standalone workshop tool generator, maintained in Core packages/js/runtime/workshop-build/native_tools.py.

Workshop copies are generated. Change the Core source and run sync_native_tools.py
to update them. Generating tools locally needs only Python and the four contracts.
"""

import argparse
import json
from pathlib import Path

ASSET_OPERATIONS = {("POST", "/v1/files"), ("GET", "/v1/files/{asset_id}/content")}


def index(rows):
    operations = {}
    for row in rows:
        key = row["method"], row["path"]
        if key in operations:
            raise ValueError(f"Duplicate operation: {key}")
        operations[key] = row
    return operations


def public_operation(tool, allowed, ownership, spec):
    method, path = key = tool["method"], tool["path"]
    owner = ownership.get(key, {})
    service = owner.get("service")
    public = allowed.get(key)
    if service == "assets":
        permitted = key in ASSET_OPERATIONS and tool.get("service") == service
    else:
        permitted = public is not None and service and public.get("service", service) == service
    if not permitted or tool.get("service", service) != service:
        raise ValueError(f"Tool outside public operations or wrong service: {method} {path}")
    operation = spec["paths"][path][method.lower()]
    for declaration in (owner, public or {}):
        if "operation_id" in declaration and declaration["operation_id"] != operation.get("operationId"):
            raise ValueError(f"Operation ID mismatch: {method} {path}")
    return operation


def bundled(schema, schemas):
    definitions = {}

    def visit(value):
        if isinstance(value, list):
            return [visit(v) for v in value]
        if not isinstance(value, dict):
            return value
        result = {}
        for key, item in value.items():
            if key == "$ref" and item.startswith("#/components/schemas/"):
                name = item.removeprefix("#/components/schemas/")
                if name not in definitions:
                    definitions[name] = {}  # Reserve before visiting recursive references.
                    definitions[name] = visit(schemas[name])
                result[key] = "#/$defs/" + name
            else:
                result[key] = visit(item)
        return result

    result = visit(schema)
    if definitions:
        result["$defs"] = definitions
    return result


def object_schema(properties, required):
    return {"type": "object", "properties": properties, "required": required, "additionalProperties": False}


def multipart(shape, schemas):
    if "$ref" in shape:
        shape = schemas[shape["$ref"].rsplit("/", 1)[1]]
    groups = {"body": {}, "files": {}}
    required = {"body": [], "files": []}
    for name, field in shape.get("properties", {}).items():
        binary = field.get("format") == "binary" or field.get("contentMediaType") == "application/octet-stream"
        key = "files" if binary else "body"
        groups[key][name] = {"type": "string", "minLength": 1, "description": "当前账号可读取的 Core 资源 ID"} if binary else field
        if name in shape.get("required", []):
            required[key].append(name)
    return {key: object_schema(fields, required[key]) for key, fields in groups.items() if fields}


def component(value, components, kind):
    """Resolve OpenAPI declarations locally. Schema recursion belongs to bundled()."""
    prefix = f"#/components/{kind}/"
    seen = set()
    while "$ref" in value:
        ref = value["$ref"]
        if not isinstance(ref, str) or not ref.startswith(prefix) or ref in seen:
            raise ValueError(f"Invalid local {kind} reference")
        seen.add(ref)
        name = ref.removeprefix(prefix)
        value = components.get(kind, {}).get(name)
        if not name or "/" in name or not isinstance(value, dict):
            raise ValueError(f"Invalid local {kind} reference")
    return value


def input_schema(operation, components):
    schemas = components.get("schemas", {})
    parameters = [component(p, components, "parameters") for p in operation.get("parameters", [])]
    groups = {}
    for key in ("path", "query"):
        params = [p for p in parameters if p["in"] == key]
        if params:
            groups[key] = object_schema(
                {p["name"]: p.get("schema", {}) for p in params},
                [p["name"] for p in params if p.get("required")],
            )
    body = component(operation.get("requestBody", {}), components, "requestBodies")
    content = body.get("content", {})
    if "multipart/form-data" in content and "application/json" not in content:
        groups.update(multipart(content["multipart/form-data"]["schema"], schemas))
    required = [name for name, group in groups.items() if group["required"]]
    if "application/json" in content:
        groups["body"] = content["application/json"].get("schema", {})
        if body.get("required"):
            required.append("body")
    return bundled(object_schema(groups, required), schemas)


def output_schema(operation, components):
    response = next((v for code, v in operation.get("responses", {}).items() if code.startswith("2")), {})
    response = component(response, components, "responses")
    data = response.get("content", {}).get("application/json")
    if data and data.get("schema", {}).get("format") != "binary":
        return bundled(data.get("schema", {}), components.get("schemas", {}))
    resource = object_schema({
        name: {"type": "integer" if name == "byte_size" else "string"}
        for name in ("id", "name", "mime_type", "byte_size", "sha256")
    }, ["id"])
    resource["additionalProperties"] = True
    return object_schema({"resource": resource}, ["resource"])


def render(root):
    def read(name):
        return json.loads((root / name).read_text(encoding="utf-8"))

    spec = read("contracts/source-openapi.json")
    components = spec.get("components", {})
    allowed = index(read("src/operations.json"))
    ownership = index(read("contracts/ownership.json")["operations"])
    rows = []
    names = set()
    for tool in read("native-tools.config.json"):
        if not tool["name"] or tool["name"] in names:
            raise ValueError(f"Missing or duplicate tool name: {tool['name']}")
        names.add(tool["name"])
        action = public_operation(tool, allowed, ownership, spec)
        detail = "返回所属服务的当前持久状态。" if tool["method"] == "GET" else "编辑前读取当前版本，使用原请求 ID 核对未知结果；不自动重提付费任务。"
        rows.append({
            **tool, "description": tool["title"] + "。" + detail,
            "inputSchema": input_schema(action, components),
            "outputSchema": output_schema(action, components),
        })
    return (json.dumps(rows, ensure_ascii=False, indent=2) + "\n").encode(), len(rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Compare without writing")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    output = root / "src/native-tools.json"
    payload, count = render(root)
    if args.check:
        if not output.is_file() or output.read_bytes() != payload:
            raise SystemExit("Outdated src/native-tools.json")
    else:
        output.write_bytes(payload)
    print("Checked" if args.check else "Generated", count, "native tools for", root.name)


if __name__ == "__main__":
    main()
