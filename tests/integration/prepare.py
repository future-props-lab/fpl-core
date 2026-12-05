"""Materialize a reproducible, isolated workshop combination for Core integration tests."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

SUITE = Path(__file__).resolve().parent
CORE = SUITE.parents[1]


def checkout(source, revision, dest):
    subprocess.run(["git", "clone", "--no-checkout", "--no-hardlinks", str(source), str(dest)], check=True)
    subprocess.run(["git", "-C", str(dest), "checkout", "--detach", revision], check=True)


def prepare(target, providers):
    pins = json.loads((SUITE / "workshops.lock.json").read_text())
    pins["fpl-core"] = subprocess.check_output(["git", "-C", str(CORE), "rev-parse", "HEAD"], text=True).strip()
    if target.exists():
        raise FileExistsError(f"Choose a new directory: {target}")
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target.parent) as staging:
        root = Path(staging) / "workspace"
        root.mkdir()
        for name in ("scripts", "tests", ".testwithproof", "testwithproof.config.ts"):
            source = SUITE / name
            if source.is_dir():
                shutil.copytree(source, root / name, ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
            else:
                shutil.copy2(source, root / name)
        (root / "repos").mkdir()
        for name, revision in pins.items():
            source = CORE if name == "fpl-core" else providers / name if providers else None
            if source is None:
                remote = "dsh-fpl-visual-workshop" if name == "dsh-fpl" else name
                source = f"https://github.com/future-props-lab/{remote}.git"
            checkout(source, revision, root / "repos" / name)
        modules = ["repos/" + name for name in pins if (root / "repos" / name / "go.mod").exists()]
        modules.extend(("repos/fpl-core/packages/go/toolkit", "repos/fpl-core/compat/go/fpl-kit"))
        core_mod = (root / "repos/fpl-core/go.mod").read_text().splitlines()
        go = next(line for line in core_mod if line.startswith("go "))
        toolkit = next(line.strip() for line in core_mod if line.strip().startswith("github.com/future-props-lab/fpl-core/packages/go/toolkit "))
        work = go + "\n\nuse (\n" + "".join("\t./" + path + "\n" for path in modules) + ")\n\n"
        work += "replace github.com/future-props-lab/fpl-kit v0.1.0 => ./repos/fpl-core/compat/go/fpl-kit\n"
        work += "replace github.com/future-props-lab/fpl-core v0.6.0 => ./repos/fpl-core\n"
        work += f"replace {toolkit} => ./repos/fpl-core/packages/go/toolkit\n"
        (root / "go.work").write_text(work)
        (root / "revisions.json").write_text(json.dumps(pins, indent=2) + "\n")
        root.rename(target)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", type=Path)
    parser.add_argument("--providers", type=Path, help="Existing sibling checkouts for offline verification")
    args = parser.parse_args()
    prepare(args.target.resolve(), args.providers.resolve() if args.providers else None)
