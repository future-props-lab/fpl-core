"""Pinned native Source leaf, with an in-memory HTTP stand-in; no backend import."""
import ast
import asyncio
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace

root = Path(__file__).resolve().parents[3]
source = root / "maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/volcengine_image.py"
tree = ast.parse(source.read_text())
nodes = [node for node in tree.body if isinstance(node, (ast.Assign, ast.AsyncFunctionDef))]
captured = []
response_body = {"data": [{"url": "https://cdn.example/output.png"}]}
response_status = 200
class Response:
    status_code = 200
    is_error = False
    def json(self): return response_body
class Client:
    def __init__(self, **kwargs): assert kwargs["timeout"] == 300
    async def __aenter__(self): return self
    async def __aexit__(self, *args): return False
    async def post(self, url, *, headers, json):
        assert headers == {"Authorization": "Bearer synthetic"}
        captured.append({"url": url, "body": json})
        response = Response()
        response.status_code = response_status
        response.is_error = 400 <= response_status < 600
        return response
env = {"httpx": SimpleNamespace(AsyncClient=Client, AsyncBaseTransport=object), "sanitize_provider_message": lambda value: "sanitized"}
exec(compile(ast.fix_missing_locations(ast.Module(body=nodes, type_ignores=[])), "<pure-seedream-contract>", "exec"), env)
vectors = []
for model in [env["SEEDREAM_MODEL"], "unsupported-model"]:
    for size in [*env["SEEDREAM_SIZES"], "1024x1024"]:
        for count in [0, 1, 14, 15]:
            for seed in [None, 0, 9007199254740993]:
                captured.clear()
                case = {"model": model, "prompt": "中文人物与清晨场景", "size": size, "references": count, "seed": seed, "accepted": False}
                refs = ["data:image/png;base64," + "QUJD" for _ in range(count)]
                try:
                    result = asyncio.run(env["generate_image"](base_url="https://ark.example/api/v3/", api_key="synthetic", model=model, payload={"prompt": case["prompt"], "size": size, "seed": seed, "watermark": False}, references=refs))
                    case.update(accepted=True, result=result, request=captured[0])
                except ValueError: pass
                vectors.append(case)
print(json.dumps({"source": str(source.relative_to(root)), "sha256": hashlib.sha256(source.read_bytes()).hexdigest(), "vectors": vectors}, ensure_ascii=False, indent=2))
