"""Export synthetic status/view oracles from the provider's pure functions.

No backend imports, SQL engines, credentials or business rows are loaded.
"""

from __future__ import annotations

import argparse
import ast
from datetime import datetime, timedelta
import hashlib
import itertools
import json
from pathlib import Path
from types import SimpleNamespace
from uuid import NAMESPACE_URL, uuid5


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    args = parser.parse_args()
    source = args.source.read_bytes()
    tree = ast.parse(source, filename=str(args.source))
    names = {"invite_status", "invite_view"}
    functions = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name in names]
    if {node.name for node in functions} != names:
        parser.error("Provider pure invitation functions are missing")
    now = datetime(2026, 12, 3)
    namespace = {"utc_now": lambda: now}
    exec(compile(ast.Module(body=functions, type_ignores=[]), str(args.source), "exec"), namespace)
    cases = []
    for index, (deleted, enabled, delta, used, maximum) in enumerate(
        itertools.product((False, True), (False, True), (-1, 0, 1, 604800000000), (0, 1, 2), (1, 2))
    ):
        fields = {
            "id": str(uuid5(NAMESPACE_URL, f"fpl-synthetic-invitation:{index}")),
            "name": "Synthetic invitation",
            "code_hint": "fpri_syn…test",
            "enabled": enabled,
            "max_uses": maximum,
            "used_count": used,
            "validity_days": 7,
            "expires_at": now + timedelta(microseconds=delta),
            "revision": 3,
            "created_at": now - timedelta(days=1),
            "deleted_at": now - timedelta(days=1) if deleted else None,
        }
        view = namespace["invite_view"](SimpleNamespace(**fields))
        cases.append({"input": fields, "expected": view})
    output = Path(__file__).resolve().parents[1] / "internal/identity/testdata/python-invitations.json"
    output.write_text(json.dumps({"source_sha256": hashlib.sha256(source).hexdigest(), "now": now, "cases": cases},
                                 default=lambda value: value.isoformat(), ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"cases": len(cases), "backend_imports": 0, "business_rows": 0}))


if __name__ == "__main__":
    main()
