"""Integration tests run in Core or in a standalone suite prepared from it."""

from pathlib import Path

SUITE = Path(__file__).resolve().parents[1]
CORE = SUITE / "repos/fpl-core" if (SUITE / "repos/fpl-core").is_dir() else SUITE.parents[1]
