"""Refresh standalone tool generators from each workshop's pinned Core commit."""

import argparse
from pathlib import Path

from check_core_pins import GENERATOR_COPY, WORKSHOPS, pinned_generator, read_lock


def sync(app, core):
    target = app / GENERATOR_COPY
    if target.is_symlink() or target.parent.is_symlink() or not (app / "native-tools.config.json").is_file():
        raise ValueError(f"{app.name}: expected a workshop with a local scripts directory")
    revision = read_lock(app)["revision"]
    payload = pinned_generator(core, revision)
    if not target.exists() or target.read_bytes() != payload:
        target.write_bytes(payload)
    return revision


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repos", required=True, type=Path)
    parser.add_argument("--application", choices=WORKSHOPS, action="append")
    args = parser.parse_args()
    for name in args.application or WORKSHOPS:
        revision = sync(args.repos / name, args.repos / "fpl-core")
        print(f"{name}: {revision}")
