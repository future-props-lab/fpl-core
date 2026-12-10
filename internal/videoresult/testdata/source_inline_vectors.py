"""Extract only the pinned pure data URI branch; never import/start the backend."""
import ast
import base64
import hashlib
import json
import re
from pathlib import Path
from types import SimpleNamespace

root = Path(__file__).resolve().parents[3]
models = root / "maintenance/reference-python/dsh_core_worker/models.py"
resources = root / "maintenance/reference-python/dsh_core_worker/resources.py"
tree = ast.parse(models.read_text())
generate = next(node for node in ast.walk(tree) if isinstance(node, ast.AsyncFunctionDef) and node.name == "generate")
branch = next(node for node in ast.walk(generate) if isinstance(node, ast.If) and ast.unparse(node.test) == "url.startswith('data:')")
put = next(node for node in ast.walk(ast.parse(resources.read_text())) if isinstance(node, ast.FunctionDef) and node.name == "put")
validation = put.body[:2]
assert all(isinstance(node, ast.If) for node in validation)
class CoreError(Exception):
    def __init__(self, *args, **kwargs): super().__init__("invalid")

cases = []
for header in ["data:video/mp4;base64", "data:application/octet-stream;base64", "data:Video/MP4;charset=UTF-8;base64suffix", "data:text/plain;before;base64;after", "data:;base64", "data:video/mp4 ;base64", "data:video/mp4;BASE64", "data:视频/mp4;base64", "data:"+"a"*159+"/b;base64"]:
    for payload in ["", "AAAA", "AA==", "AB==", "AAA=", "AAB=", "AAAA=", "AAAA==", "AAAA===", "AA===", "AA====", "AAA==", "=AAA", "AA=A", "AA==AA", "AA==\n", "\nAA==", "AA\r==", "A", "AA", "AAA", "é", "====", "SGVsbG8=", "a-_="]:
        uri = header + "," + payload
        env = {"url": uri, "self": SimpleNamespace(max_bytes=256*1024*1024), "CoreError": CoreError, "base64": base64, "re": re}
        # Source uses mime_type in Resources.put, fed by the generate branch.
        binding = compile("mime_type=mime", "<argument-binding>", "exec")
        branch_code = compile(ast.fix_missing_locations(ast.Module(body=branch.body, type_ignores=[])), "<source-pure-inline>", "exec")
        checks = compile(ast.fix_missing_locations(ast.Module(body=validation, type_ignores=[])), "<source-pure-resource-validation>", "exec")
        result = {"uri": uri, "accepted": False}
        try:
            exec(branch_code, env)
            exec(binding, env)
            exec(checks, env)
            result.update(accepted=True, mime=env["mime"], size=len(env["data"]), sha256=hashlib.sha256(env["data"]).hexdigest())
        except (CoreError, ValueError): pass
        cases.append(result)
print(json.dumps({"source_sha256": {str(path.relative_to(root)): hashlib.sha256(path.read_bytes()).hexdigest() for path in [models, resources]}, "python": "3.13", "vectors": cases}, ensure_ascii=False, indent=2))
