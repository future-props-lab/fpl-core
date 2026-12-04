"""Export pure Pydantic declarations; never import/start an archived service.

Only the explicit standard-library/Pydantic imports and selected declaration
nodes execute in isolated namespaces. No business module, database or runner
is imported. The source tree is read only and receives no pycache files.
"""
import argparse
import ast
import hashlib
import json
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument("--source", required=True, type=Path)
args = parser.parse_args()
source = args.source.resolve() / "backend/studio/contracts"
manifest = {}

def declarations(relative, classes=None, names=None, extra=None):
    path = source / relative
    manifest[str(Path("backend/studio/contracts") / relative)] = hashlib.sha256(path.read_bytes()).hexdigest()
    tree = ast.parse(path.read_text())
    nodes = []
    for node in tree.body:
        if isinstance(node, ast.ImportFrom):
            if node.module and node.module.startswith("studio."):
                continue
            if node.module not in {"__future__", "typing", "datetime", "uuid", "pydantic"}:
                raise ValueError("unexpected declaration import")
            nodes.append(node)
        elif isinstance(node, ast.ClassDef) and (classes is None or node.name in classes):
            nodes.append(node)
        elif isinstance(node, ast.Assign) and (names is None or any(isinstance(x, ast.Name) and x.id in names for x in node.targets)):
            nodes.append(node)
        elif isinstance(node, ast.AnnAssign) and names is None:
            nodes.append(node)
    namespace = {"__name__": "__assistant_contracts__", **(extra or {})}
    exec(compile(ast.Module(nodes, type_ignores=[]), str(path), "exec"), namespace)
    return namespace

catalog = declarations("agent_runtime/catalog.py", {"TurnOptions", "TokenUsage"}, {"ReasoningEffort", "OptionId"})
images = declarations("amadeus/images.py", {"GeneratedImage", "ImageGenerationEvent"})
values = declarations("amadeus/conversations.py", extra={key: catalog[key] for key in ("TurnOptions", "TokenUsage")} | {"GeneratedImage": images["GeneratedImage"]})
from pydantic import BaseModel

models = {key: value for key, value in values.items() if isinstance(value, type) and issubclass(value, BaseModel) and value is not BaseModel}
models["ImageGenerationEvent"] = images["ImageGenerationEvent"]
definitions = {}
for name, model in models.items():
    model.model_rebuild(_types_namespace=values)
    schema = model.model_json_schema()
    definitions.update(schema.pop("$defs", {}))
    definitions[name] = schema
for name, model in models.items():
    if model.model_config.get("extra") != "forbid":
        definitions[name]["x-fpl-extra"] = "ignore"
    for key, field in model.model_fields.items():
        if field.default_factory in (list, dict):
            definitions[name]["properties"][key]["default"] = field.default_factory()

def naive_datetime_wire(node):
    if isinstance(node, dict):
        if node.get("format") == "date-time":
            # Original UTC ORM values serialize without a timezone suffix.
            # Go verifies actual timestamps before applying this projection.
            node.pop("format")
            node["pattern"] = r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,6})?$"
            node["x-fpl-naive-utc"] = True
        for value in node.values():
            naive_datetime_wire(value)
    elif isinstance(node, list):
        for value in node:
            naive_datetime_wire(value)
naive_datetime_wire(definitions)

target = Path(__file__).resolve().parents[1] / "internal/assistant"
(target / "contracts.json").write_text(json.dumps({"$defs": definitions}, ensure_ascii=False, indent=2) + "\n")
(target / "contract-manifest.json").write_text(json.dumps({"source": "python-baseline-2026-12-03", "files": manifest}, indent=2) + "\n")
cases = []
for name, value in [
    ("Reference", {"id": "ref", "application": "app", "name": "引用"}),
    ("MessageIn", {"expected_revision": 0, "role": "user", "content": "正文"}),
    ("ConversationPatchIn", {"expected_revision": 1}),
    ("MessageOut", {"id": "message", "role": "user", "content": "正文", "references": [{"id": "ref", "application": "app", "name": "引用"}], "created_at": "2026-12-05T00:00:00"}),
]:
    model = models[name]
    cases.append({"name": name, "input": value, "expected": model.model_validate(value).model_dump(mode="json")})
(target / "testdata").mkdir(exist_ok=True)
(target / "testdata/python-contracts.json").write_text(json.dumps(cases, ensure_ascii=False, indent=2) + "\n")
fingerprint_source = args.source.resolve() / "backend/studio/apps/amadeus/storage/conversations.py"
function = next(node for node in ast.parse(fingerprint_source.read_text()).body if isinstance(node, ast.FunctionDef) and node.name == "action_arguments_sha256")
namespace = {"hashlib": hashlib, "json": json}
exec(compile(ast.Module([function], type_ignores=[]), str(fingerprint_source), "exec"), namespace)
fingerprints = []
for value in [{}, {"中文": [None, True, 1, 1.0, -0.0, 1e-7], "a": "<tag>\n"}, {"large": 9007199254740993, "nested": {"z": 2, "a": 1}}]:
    fingerprints.append({"input": value, "expected": namespace["action_arguments_sha256"](value)})
(target / "testdata/python-approval-fingerprints.json").write_text(json.dumps(fingerprints, ensure_ascii=False, indent=2) + "\n")
manifest["backend/studio/apps/amadeus/storage/conversations.py"] = hashlib.sha256(fingerprint_source.read_bytes()).hexdigest()
instruction_source = args.source.resolve() / "backend/studio/apps/amadeus/storage/instructions.py"
checksum = next(node for node in ast.parse(instruction_source.read_text()).body if isinstance(node, ast.FunctionDef) and node.name == "checksum")
instruction_namespace = {"hashlib": hashlib}
exec(compile(ast.Module([checksum], type_ignores=[]), str(instruction_source), "exec"), instruction_namespace)
instruction_cases = []
for value in [
    {"request_id": "unicode", "expected_revision": 0, "text": "补充 中文\n原样内容"},
    {"request_id": "attachment", "expected_revision": 3, "text": "", "references": [{"id": "file:中文.txt", "application": "app", "name": "中文.txt", "source": "imports"}]},
    {"request_id": "element", "expected_revision": 9, "text": "<tag>正文", "references": [{"id": "selection", "application": "app", "name": "页面", "thumbnail": "data:image/png;base64,synthetic", "target": {"project_resource": "presentation", "project_id": "project", "element_kind": "slide_element", "element_id": "element", "parent_id": "slide"}}]},
]:
    serialized = models["InstructionCreate"].model_validate(value).model_dump(mode="json", exclude={"expected_revision", "request_id"})
    digest = instruction_namespace["checksum"](json.dumps(serialized, ensure_ascii=False, sort_keys=True))
    instruction_cases.append({"input": value, "expected": digest})
(target / "testdata/python-instruction-fingerprints.json").write_text(json.dumps(instruction_cases, ensure_ascii=False, indent=2) + "\n")
manifest["backend/studio/apps/amadeus/storage/instructions.py"] = hashlib.sha256(instruction_source.read_bytes()).hexdigest()
(target / "contract-manifest.json").write_text(json.dumps({"source": "python-baseline-2026-12-03", "files": manifest}, indent=2) + "\n")
print(json.dumps({"definitions": len(definitions), "cases": len(cases), "databases_opened": 0}))
