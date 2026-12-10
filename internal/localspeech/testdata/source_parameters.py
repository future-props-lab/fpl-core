"""Pinned real Pydantic Source parameter DTO vectors; no inference imports."""
import ast
import hashlib
import json
from pathlib import Path
import pydantic
assert pydantic.__version__ == "2.14.4"
root = Path(__file__).resolve().parents[3]
schema = root / "maintenance/reference-python/dsh_core_worker/extracted/contracts/model_service/schemas/local_models.py"
config = root / "maintenance/reference-python/dsh_core_worker/extracted/config/local_models.py"
languages = next(ast.literal_eval(n.value) for n in ast.parse(config.read_text()).body if isinstance(n, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "LANGUAGES" for t in n.targets))
tree = ast.parse(schema.read_text())
tree.body = [n for n in tree.body if not isinstance(n, ast.ImportFrom) or not (n.module or "").startswith("dsh_core_worker")]
namespace = {"LANGUAGES": languages}
exec(compile(tree, str(schema), "exec"), namespace)
vectors = []
for model, cls in [("qwen3-tts-0.6b-base", namespace["SpeechSynthesisParameters"]), ("zonos3-mini", namespace["ZonosSynthesisParameters"])]:
    cases = [("default", {}), ("reference", {"reference_text": "参考"}), ("empty_reference", {"reference_text": ""}), ("null_reference", {"reference_text": None}), ("whitespace_reference", {"reference_text": " \t"}), ("bad_language", {"language": "auto"}), ("null_language", {"language": None}), ("Italian", {"language": "Italian"}), ("unknown", {"dynamic": {"precise": 9007199254740993}})]
    for key in ["seed", "emotion_strength"]:
        for value in [True, False, 0, 1, 1.0, "1", "1.0", "1e0", " 1 ", "1_0", 1.5, -1, 4294967295, 4294967296, None, "NaN", {}, []]:
            cases.append((key + ":" + json.dumps(value), {key: value}))
    cases += [("clone", {"clone_mode": "reference"}), ("emotion", {"emotion": "scared", "emotion_strength": "0.3"}), ("unknown_clone", {"clone_mode": "other"}), ("null_emotion", {"emotion": None})]
    for name, params in cases:
        params = {"reference_text": "参考", **params} if model != "zonos3-mini" and name not in {"default", "empty_reference", "null_reference", "whitespace_reference"} else params
        value = {"text": "你好", "reference_asset_id": "ref", **params}
        try:
            output = cls.model_validate(value).model_dump(mode="json")
            output.pop("reference_asset_id")
            accepted = True
        except pydantic.ValidationError:
            output, accepted = None, False
        vectors.append(dict(name=name, model=model, prompt="你好", parameters=params, accepted=accepted, output=output))
result = {"layer": "real Source Pydantic local speech parameter DTO, not all Execution/reference/runtime fields", "pydantic": pydantic.__version__, "source": str(schema.relative_to(root)), "source_sha256": hashlib.sha256(schema.read_bytes()).hexdigest(), "vectors": vectors}
print(json.dumps(result, ensure_ascii=False, indent=2))
