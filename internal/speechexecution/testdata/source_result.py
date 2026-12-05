"""Result-envelope oracle only: actual Source execute AST, no business imports.

Schema/runtime/resource doubles deliberately do not claim inference or DTO
coverage. Parameter DTO vectors live in localspeech/testdata separately.
"""
import ast
import asyncio
import hashlib
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace

source = Path(__file__).resolve().parents[3] / "python/dsh_core_worker/local_models.py"
raw = source.read_bytes()
tree = ast.parse(raw)
cls = next(node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == "LocalModels")
execute = next(node for node in cls.body if isinstance(node, ast.AsyncFunctionDef) and node.name == "execute")
module = ast.fix_missing_locations(ast.Module(body=[execute], type_ignores=[]))

class Schema:
    @staticmethod
    def model_validate(values):
        return SimpleNamespace(model_dump=lambda: dict(values))

scope = {"asyncio":asyncio, "definition": lambda model: {"id": model}, "ZONOS_MODEL_ID": "zonos3-mini",
         "SpeechSynthesisParameters": Schema, "ZonosSynthesisParameters": Schema}
exec(compile(module, "source_local_models_execute", "exec"), scope)

async def run(model, metrics, resource):
    async def synthesize(_model, values, validate):
        await validate()
        Path(values["output_path"]).write_bytes(b"synthetic audio")
        return metrics
    def put(data, name, mime, app):
        assert data == b"synthetic audio" and name == "speech.wav" and mime == "audio/wav" and app == "visual"
        return resource
    owner = SimpleNamespace(store=SimpleNamespace(config=lambda *_: {"value":{"enabled":[model]}}),
        resources=SimpleNamespace(path=lambda _: ("synthetic-reference", {"id":"ref"}), put=put),
        installer=SimpleNamespace(is_installed=lambda _: True), runtime=SimpleNamespace(synthesize=synthesize))
    request = SimpleNamespace(model=model, application_id="visual", capability="speech_synthesis", resource_ids=["ref"], prompt="synthetic", parameters={})
    with tempfile.TemporaryDirectory() as root:
        return await scope["execute"](owner, request, None, Path(root))

resource = {"id":"resource", "name":"speech.wav", "mime_type":"audio/wav", "byte_size":15, "application_id":"visual", "sha256":"a"*64}
vectors=[]
for model in ("qwen3-tts-0.6b-base", "qwen3-tts-1.7b-base", "zonos3-mini"):
    metrics={"ok":True,"sample_rate":24000,"duration_seconds":0.001,"elapsed_seconds":0.01,"peak_memory_bytes":0,"process_peak_memory_bytes":10}
    if model=="zonos3-mini":
        metrics.update(seed=7,clone_mode="embedding",emotion="neutral",controls=None)
    result=asyncio.run(run(model,metrics,resource))
    vectors.append({"model":model,"metrics":{k:v for k,v in metrics.items() if k!="ok"},"resource":resource,"output":result})
print(json.dumps({"source":"python/dsh_core_worker/local_models.py","source_sha256":hashlib.sha256(raw).hexdigest(),"layer":"LocalModels.execute result envelope only","vectors":vectors},ensure_ascii=False,indent=2))
