"""Generate one workshop's browser-only project certification contract."""

import argparse
import json
import subprocess
from pathlib import Path
from tempfile import TemporaryDirectory


def read(path):
    return json.loads(path.read_text(encoding="utf-8"))


def render(value, *, compact=False):
    options = {"separators": (",", ":")} if compact else {"indent": 2}
    return json.dumps(value, ensure_ascii=False, **options) + "\n"


def generate(root, kind):
    if read(root / "package.json")["name"] != f"@dsh-plugin-fpl/dsh-{kind}-workshop":
        raise SystemExit("--kind must match the target workshop")
    source = read(Path(__file__).with_name("contract.json"))
    (route,) = source["paths"]
    operation = source["paths"][route]["patch"]
    parameter = next(p for p in operation["parameters"] if p["name"] == "kind")
    if kind not in parameter["schema"]["enum"]:
        raise SystemExit("Unsupported project certification kind")
    parameter["schema"]["enum"] = [kind]

    spec = read(root / "contracts/source-openapi.json")
    spec["paths"].setdefault(route, {})["patch"] = operation
    schemas = source["components"]["schemas"]
    spec["components"]["schemas"].update(schemas)
    shared = read(root / "src/schemas.json")
    shared.update(schemas)
    ownership = read(root / "contracts/ownership.json")
    entries = [entry for entry in ownership["operations"]
               if entry["method"] == "PATCH" and entry["path"] == route]
    if len(entries) != 1:
        raise SystemExit("Expected one existing certification operation")
    # Keep the historical creative service catalog separate from the host's
    # concrete kind. Never register browser writes as native plugin actions.
    entries[0].update(service="creative", operation_id=operation["operationId"])
    if any(op["path"] == route for op in read(root / "src/operations.json")):
        raise SystemExit("Certification must not be available as a native tool")

    outputs = {
        "contracts/source-openapi.json": render(spec),
        "contracts/ownership.json": render(ownership),
        "src/schemas.json": render(shared, compact=True),
    }
    web = root / "web"
    with TemporaryDirectory() as temp:
        document = Path(temp) / "openapi.json"
        types = Path(temp) / "api.ts"
        document.write_text(outputs["contracts/source-openapi.json"], encoding="utf-8")
        subprocess.run([web / "node_modules/.bin/openapi-typescript", document, "-o", types],
                       cwd=web, check=True)
        outputs["web/src/generated/api.ts"] = types.read_text(encoding="utf-8")
    return outputs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--kind", choices=["galgame", "visual"], required=True)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    root = args.root.resolve()
    changed = []
    for relative, content in generate(root, args.kind).items():
        path = root / relative
        if not path.exists() or path.read_text(encoding="utf-8") != content:
            changed.append(relative)
            if not args.check:
                path.write_text(content, encoding="utf-8")
    if args.check and changed:
        raise SystemExit("Regenerate: " + ", ".join(changed))


if __name__ == "__main__":
    main()
