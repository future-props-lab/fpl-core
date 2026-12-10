"""Copy the two standalone speech workers and their pinned runtime manifests.

Reads maintained Source files only. Never imports a worker, downloads, installs,
opens a database or inspects user model directories. --check performs no writes.
"""
import argparse
import ast
import hashlib
import json
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument("--check", action="store_true")
args = parser.parse_args()
repo = Path(__file__).resolve().parents[1]
source = repo / "maintenance/reference-python/dsh_core_worker/extracted"
engine = repo / "engines/local-speech"
items = {
    "qwen/worker.py": "host/local_models/worker.py",
    "qwen/requirements.txt": "host/local_models/requirements.txt",
    "zonos/worker.py": "host/local_models/zonos_worker.py",
    "zonos/requirements.txt": "host/local_models/zonos_requirements.txt",
    "manifest.json": "config/local_models.json",
}
manifest = {"version": 1, "authority": "Core standalone Source speech workers; no application or database", "files": [], "models_called": 0, "databases_opened": 0}
outputs = {}
for destination, relative in items.items():
    data = (source / relative).read_bytes()
    if destination.endswith(".py"):
        for node in ast.walk(ast.parse(data)):
            imports = [node.module or ""] if isinstance(node, ast.ImportFrom) else [n.name for n in node.names] if isinstance(node, ast.Import) else []
            if any(name.split(".")[0] in {"dsh_core_worker", "studio", "sqlalchemy", "fastapi", "uvicorn"} for name in imports):
                raise ValueError("business/server import in standalone speech worker")
    digest = hashlib.sha256(data).hexdigest()
    manifest["files"].append({"source": relative, "output": destination, "size": len(data), "sha256": digest})
    outputs[engine / destination] = data
encoded = (json.dumps(manifest, ensure_ascii=False, indent=2) + "\n").encode()
outputs[engine / "source-manifest.json"] = encoded
# The Go verifier embeds this same metadata, so a caller cannot substitute a
# different manifest or worker and merely supply matching self-declared hashes.
outputs[repo / "internal/localspeech/manifest.json"] = outputs[engine / "manifest.json"]
outputs[repo / "internal/localspeech/source-manifest.json"] = encoded
for path, data in outputs.items():
    if args.check:
        if not path.is_file() or path.read_bytes() != data:
            raise SystemExit("extracted speech artifact differs: " + str(path.relative_to(repo)))
    else:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
print(json.dumps({"files": len(outputs), "checked": args.check, "models_called": 0, "databases_opened": 0}))
