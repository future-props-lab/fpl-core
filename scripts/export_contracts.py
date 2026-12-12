"""Generate SDK types from the maintained public HTTP contract without a Python service."""

import json
import runpy
import subprocess
from pathlib import Path

root = Path(__file__).resolve().parents[1]
canonical = root / "contracts/http/openapi.json"
value = json.loads(canonical.read_text())
if not value.get("openapi") or not isinstance(value.get("paths"), dict):
    raise ValueError("Invalid public HTTP contract")

frontend = root / "web/src/generated/openapi.json"
if frontend.resolve() != canonical.resolve():
    frontend.write_bytes(canonical.read_bytes())
runpy.run_path(str(root / "scripts/contracts/generate_sdk.py"), run_name="__main__")

# web/src/generated/api.ts links here and core-client copies this declaration.
subprocess.run(
    [
        "node",
        root / "web/node_modules/openapi-typescript/bin/cli.js",
        canonical,
        "-o",
        canonical.with_suffix(".d.ts"),
    ],
    cwd=root,
    check=True,
)
print("Generated public Core SDK types")
