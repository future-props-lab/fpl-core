"""Materialize a reproducible, isolated workshop combination for Core integration tests."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parent / "scripts"))
from go_sources import write_go_workspace

SUITE = Path(__file__).resolve().parent
CORE = SUITE.parents[1]


def checkout(source, revision, dest):
    subprocess.run(["git", "clone", "--no-checkout", "--no-hardlinks", str(source), str(dest)], check=True)
    subprocess.run(["git", "-C", str(dest), "checkout", "--detach", revision], check=True)


def prepare(target, providers):
    revision = subprocess.check_output(
        ["git", "-C", str(CORE), "rev-parse", "HEAD"], text=True).strip()
    pins = json.loads(subprocess.check_output(
        ["git", "-C", str(CORE), "show", f"{revision}:tests/integration/workshops.lock.json"]
    ))
    pins["fpl-core"] = revision
    if target.exists():
        raise FileExistsError(f"Choose a new directory: {target}")
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target.parent) as staging:
        root = Path(staging) / "workspace"
        root.mkdir()
        (root / "repos").mkdir()
        for name, revision in pins.items():
            source = CORE if name == "fpl-core" else providers / name if providers else None
            if source is None:
                remote = "dsh-fpl-visual-workshop" if name == "dsh-fpl" else name
                source = f"https://github.com/future-props-lab/{remote}.git"
            checkout(source, revision, root / "repos" / name)
        # Use the detached provider's suite, not uncommitted launchers, caches
        # or scratch files that happen to exist next to this prepare script.
        suite = root / "repos/fpl-core/tests/integration"
        for name in ("scripts", "tests", ".testwithproof", "testwithproof.config.ts"):
            source = suite / name
            if source.is_dir():
                shutil.copytree(source, root / name)
            else:
                shutil.copy2(source, root / name)
        write_go_workspace(root, root / "repos", pins)
        (root / "revisions.json").write_text(json.dumps(pins, indent=2) + "\n")
        root.rename(target)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", type=Path)
    parser.add_argument("--providers", type=Path, help="Existing sibling checkouts for offline verification")
    args = parser.parse_args()
    prepare(args.target.resolve(), args.providers.resolve() if args.providers else None)
